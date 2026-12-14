// Package daemonapi serves the daemon core over gRPC on a Unix socket, and
// connects clients to it. This is standard mode: the daemon runs as the user
// and only that user can connect.
package daemonapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"

	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/peer"
	"google.golang.org/grpc/status"
	"google.golang.org/protobuf/proto"
	"google.golang.org/protobuf/types/known/timestamppb"

	"github.com/pclarytx10/llmnet/internal/authz"
	"github.com/pclarytx10/llmnet/internal/daemon"
	pb "github.com/pclarytx10/llmnet/internal/daemonpb"
	"github.com/pclarytx10/llmnet/internal/store"
	"github.com/pclarytx10/llmnet/internal/trust"
)

// A manifest and a .torrent, each at the core's 16 MiB limit, plus framing.
const maxMessage = 33 << 20

// Serve runs a standard-mode daemon on socket until ctx ends: only the
// user running it can connect.
func Serve(ctx context.Context, socket string, o daemon.Options) error {
	return serve(ctx, socket, o, false)
}

// askPerson has a person approve in a dialog the system draws. It is nil where
// there is no such dialog, and a variable so that tests can answer it.
var askPerson = func() func(form []byte, prompt string) error {
	if !authz.Supported {
		return nil
	}
	return authz.Ask
}()

// ServeSystem runs a higher-security daemon, as its own user: any local user
// can connect and ask. Approving takes root, or on macOS a person who
// authenticates in the system's dialog.
func ServeSystem(ctx context.Context, socket string, o daemon.Options) error {
	return serve(ctx, socket, o, true)
}

func serve(ctx context.Context, socket string, o daemon.Options, system bool) error {
	// Two daemons on one state directory would both run its jobs.
	unlock, err := lock(o.StateDir)
	if err != nil {
		return err
	}
	defer unlock()
	l, err := listen(socket, system)
	if err != nil {
		return err
	}
	m, err := daemon.Open(o)
	if err != nil {
		l.Close()
		return err
	}
	defer m.Close()

	s := grpc.NewServer(grpc.Creds(peerCreds{insecure.NewCredentials(), system}), grpc.MaxRecvMsgSize(maxMessage))
	pb.RegisterDaemonServer(s, &server{m: m, system: system, ask: askPerson})
	stop := context.AfterFunc(ctx, s.Stop)
	defer stop()
	log.Printf("listening on %s", socket)
	if system {
		if authz.Supported {
			log.Print("higher-security mode: approving takes the macOS dialog, or root")
			if err := authz.CheckRight(); err != nil {
				log.Printf("warning: %v", err)
			}
		} else {
			log.Print("higher-security mode: only root can approve")
		}
	} else {
		log.Print("standard mode: approvals hold against agents limited to MCP, not against an agent with a shell running as you")
	}
	if err := s.Serve(l); err != nil && ctx.Err() == nil {
		return err
	}
	return nil
}

func lock(dir string) (func(), error) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	f, err := os.OpenFile(filepath.Join(dir, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return nil, err
	}
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		f.Close()
		return nil, fmt.Errorf("another daemon is using %s", dir)
	}
	return func() { f.Close() }, nil
}

// listen makes the socket in a directory this daemon's user owns: private in
// standard mode, open to every user in higher-security mode.
func listen(socket string, system bool) (net.Listener, error) {
	dirMode, socketMode := os.FileMode(0o700), os.FileMode(0o600)
	if system {
		dirMode, socketMode = 0o755, 0o666
	}
	dir := filepath.Dir(socket)
	if err := os.MkdirAll(dir, dirMode); err != nil {
		return nil, err
	}
	st, err := os.Lstat(dir)
	if err != nil {
		return nil, err
	}
	sys, ok := st.Sys().(*syscall.Stat_t)
	if !st.IsDir() || !ok || int(sys.Uid) != os.Getuid() {
		return nil, fmt.Errorf("%s must be a directory you own", dir)
	}
	if err := os.Chmod(dir, dirMode); err != nil {
		return nil, err
	}
	// A socket left by a daemon that stopped is removed; a live one is not.
	if c, err := net.DialTimeout("unix", socket, time.Second); err == nil {
		c.Close()
		return nil, fmt.Errorf("a daemon is already listening on %s", socket)
	}
	if st, err := os.Lstat(socket); err == nil {
		if st.Mode()&os.ModeSocket == 0 {
			return nil, fmt.Errorf("%s exists and is not a socket", socket)
		}
		if err := os.Remove(socket); err != nil {
			return nil, err
		}
	}
	l, err := net.Listen("unix", socket)
	if err != nil {
		return nil, fmt.Errorf("listen on %s (Unix socket paths are limited to about 100 characters): %w", socket, err)
	}
	if err := os.Chmod(socket, socketMode); err != nil {
		l.Close()
		return nil, err
	}
	return l, nil
}

// peerCreds records who connected, and in standard mode refuses other users.
// The uid comes from the kernel. The process name is only a label.
type peerCreds struct {
	credentials.TransportCredentials
	anyUser bool
}

type peerInfo struct {
	credentials.CommonAuthInfo
	caller daemon.Caller
}

func (peerInfo) AuthType() string { return "peercred" }

func (p peerCreds) ServerHandshake(c net.Conn) (net.Conn, credentials.AuthInfo, error) {
	u, ok := c.(*net.UnixConn)
	if !ok {
		return nil, nil, errors.New("not a Unix socket")
	}
	raw, err := u.SyscallConn()
	if err != nil {
		return nil, nil, err
	}
	var info peerInfo
	var perr error
	if err := raw.Control(func(fd uintptr) {
		info.caller.UID, info.caller.Process, perr = peerIDs(int(fd))
	}); err != nil {
		return nil, nil, err
	}
	if perr != nil {
		return nil, nil, perr
	}
	if !p.anyUser && info.caller.UID != os.Getuid() {
		return nil, nil, fmt.Errorf("refusing uid %d", info.caller.UID)
	}
	return c, info, nil
}

func (p peerCreds) Clone() credentials.TransportCredentials { return p }

func caller(ctx context.Context) daemon.Caller {
	if p, ok := peer.FromContext(ctx); ok {
		if i, ok := p.AuthInfo.(peerInfo); ok {
			c := i.caller
			c.Client = clientName(ctx)
			return c
		}
	}
	return daemon.Caller{UID: -1}
}

// clientName reads which llmnet client says it is calling. A label for the
// audit log: any program can claim either one.
func clientName(ctx context.Context) string {
	md, _ := metadata.FromIncomingContext(ctx)
	for _, ua := range md.Get("user-agent") {
		for _, name := range []string{ClientCLI, ClientMCP} {
			if strings.HasPrefix(ua, "llmnet-"+name+" ") {
				return name
			}
		}
	}
	return ""
}

type server struct {
	pb.UnimplementedDaemonServer
	m      *daemon.Manager
	system bool
	ask    func(form []byte, prompt string) error // nil if only root can approve
}

// mayStop guards deny and cancel in higher-security mode, where other users
// can connect: only root or whoever asked.
func (s *server) mayStop(ctx context.Context, id string) error {
	if !s.system {
		return nil
	}
	owner, err := s.m.Submitter(id)
	if err != nil {
		return apiError(err, codes.Internal)
	}
	if uid := caller(ctx).UID; uid != 0 && uid != owner {
		return status.Error(codes.PermissionDenied, "only root or the user who asked can do that")
	}
	return nil
}

func (s *server) RequestInstall(ctx context.Context, r *pb.RequestInstallRequest) (*pb.Job, error) {
	j, err := s.m.Submit(daemon.Request{Manifest: r.Manifest, Torrent: r.Torrent, Local: r.LocalFiles}, caller(ctx))
	if err != nil {
		return nil, apiError(err, codes.InvalidArgument)
	}
	if j.State == daemon.StatePending {
		log.Printf("install request %s for %s is waiting: run `%s`", j.Code, j.Name, ApproveCommand(j.ID))
	}
	return toProto(j), nil
}

func (s *server) RequestRemove(ctx context.Context, r *pb.RequestRemoveRequest) (*pb.Job, error) {
	j, err := s.m.SubmitRemove(r.ModelId, caller(ctx))
	if err != nil {
		return nil, apiError(err, codes.InvalidArgument)
	}
	if j.State == daemon.StatePending {
		log.Printf("request %s to remove %s is waiting: run `%s`", j.Code, j.Name, ApproveCommand(j.ID))
	}
	return toProto(j), nil
}

func (s *server) Upload(stream grpc.ClientStreamingServer[pb.UploadRequest, pb.Job]) error {
	first, err := stream.Recv()
	if err != nil {
		return err
	}
	msg := first
	j, err := s.m.Upload(first.JobId, caller(stream.Context()), func() (string, []byte, error) {
		m := msg
		if m == nil {
			var err error
			if m, err = stream.Recv(); err != nil {
				return "", nil, err
			}
		}
		msg = nil
		return m.Path, m.Data, nil
	})
	if err != nil {
		return apiError(err, codes.InvalidArgument)
	}
	return stream.SendAndClose(toProto(j))
}

func (s *server) ListModels(ctx context.Context, _ *pb.ListModelsRequest) (*pb.ListModelsResponse, error) {
	list, err := s.m.Models(caller(ctx))
	if err != nil {
		return nil, status.Error(codes.Internal, "the store can't be read")
	}
	out := &pb.ListModelsResponse{}
	for _, r := range list {
		b, err := json.Marshal(r)
		if err != nil {
			return nil, status.Error(codes.Internal, err.Error())
		}
		out.Receipts = append(out.Receipts, b)
	}
	return out, nil
}

func (s *server) GetModel(ctx context.Context, r *pb.GetModelRequest) (*pb.Model, error) {
	dir, receipt, err := s.m.Model(r.ModelId, caller(ctx))
	if err != nil {
		return nil, status.Error(codes.NotFound, err.Error())
	}
	b, err := json.Marshal(receipt)
	if err != nil {
		return nil, status.Error(codes.Internal, err.Error())
	}
	return &pb.Model{Path: dir, Receipt: b}, nil
}

func (s *server) GetJob(ctx context.Context, r *pb.GetJobRequest) (*pb.Job, error) {
	s.m.Read("GetJob", r.JobId, caller(ctx))
	j, err := s.m.Get(r.JobId)
	if err != nil {
		return nil, apiError(err, codes.Internal)
	}
	return toProto(j), nil
}

func (s *server) ListJobs(ctx context.Context, _ *pb.ListJobsRequest) (*pb.ListJobsResponse, error) {
	s.m.Read("ListJobs", "", caller(ctx))
	out := &pb.ListJobsResponse{}
	for _, j := range s.m.List() {
		out.Jobs = append(out.Jobs, toProto(j))
	}
	return out, nil
}

func (s *server) InstallStatus(r *pb.GetJobRequest, stream grpc.ServerStreamingServer[pb.Job]) error {
	s.m.Read("InstallStatus", r.JobId, caller(stream.Context()))
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	var last *pb.Job
	for {
		j, err := s.m.Get(r.JobId)
		if err != nil {
			return apiError(err, codes.Internal)
		}
		if now := toProto(j); !proto.Equal(now, last) {
			if err := stream.Send(now); err != nil {
				return err
			}
			last = now
		}
		if Finished(last.State) {
			return nil
		}
		select {
		case <-tick.C:
		case <-stream.Context().Done():
			return stream.Context().Err()
		}
	}
}

func (s *server) Approve(ctx context.Context, r *pb.ApproveRequest) (*pb.Job, error) {
	c := caller(ctx)
	var j daemon.Job
	var err error
	switch {
	case !s.system || c.UID == 0:
		j, err = s.m.Approve(r.JobId, r.ModelId, c)
	case s.ask != nil && len(r.Authorization) > 0:
		j, err = s.m.ApproveAsking(r.JobId, r.ModelId, c, func(j daemon.Job) error {
			return s.ask(r.Authorization, approvalPrompt(j))
		})
	default:
		return nil, status.Errorf(codes.PermissionDenied, "approving needs root: run `%s`", SudoApproveCommand(r.JobId))
	}
	if err != nil {
		return nil, apiError(err, codes.Internal)
	}
	log.Printf("request %s approved", j.Code)
	return toProto(j), nil
}

// approvalPrompt is the dialog's text, made only from the verified job. The
// name is limited to the characters repo names use.
func approvalPrompt(j daemon.Job) string {
	tier := j.Tier
	switch j.Tier {
	case "mirror_attested":
		tier = "checked by a witness, not signed by its publisher"
	case "publisher_signed":
		tier = "signed by its publisher"
	}
	if j.Kind == daemon.KindRemove {
		return fmt.Sprintf("llmnet wants to REMOVE the model %s. Check that the request code is %s.", j.Name, j.Code)
	}
	if j.Unconfirmed != "" {
		tier += "; Hugging Face did NOT confirm its files"
	}
	return fmt.Sprintf("llmnet wants to install the model %s (%s). Check that the request code is %s.", j.Name, tier, j.Code)
}

func (s *server) Deny(ctx context.Context, r *pb.DenyRequest) (*pb.Job, error) {
	if err := s.mayStop(ctx, r.JobId); err != nil {
		return nil, err
	}
	j, err := s.m.Deny(r.JobId, caller(ctx))
	if err != nil {
		return nil, apiError(err, codes.Internal)
	}
	log.Printf("request %s denied", j.Code)
	return toProto(j), nil
}

func (s *server) Cancel(ctx context.Context, r *pb.CancelRequest) (*pb.Job, error) {
	if err := s.mayStop(ctx, r.JobId); err != nil {
		return nil, err
	}
	j, err := s.m.Cancel(r.JobId, caller(ctx))
	if err != nil {
		return nil, apiError(err, codes.Internal)
	}
	log.Printf("request %s cancelled", j.Code)
	return toProto(j), nil
}

func apiError(err error, otherwise codes.Code) error {
	code := otherwise
	switch {
	case errors.Is(err, daemon.ErrNotFound), errors.Is(err, daemon.ErrNotInstalled):
		code = codes.NotFound
	case errors.Is(err, daemon.ErrNotPending), errors.Is(err, daemon.ErrMismatch), errors.Is(err, daemon.ErrNotRunning), errors.Is(err, daemon.ErrOtherJob), errors.Is(err, daemon.ErrNotAwaiting), errors.Is(err, daemon.ErrNotYours), errors.Is(err, daemon.ErrNoSpace), errors.Is(err, trust.ErrRefused):
		code = codes.FailedPrecondition
	case errors.Is(err, authz.ErrRefused):
		code = codes.PermissionDenied
	case errors.Is(err, authz.ErrNoDialog):
		code = codes.FailedPrecondition
	case errors.Is(err, daemon.ErrBusy), errors.Is(err, daemon.ErrPrompting), errors.Is(err, daemon.ErrRate), errors.Is(err, daemon.ErrAskedTooOften):
		code = codes.ResourceExhausted
	case errors.Is(err, store.ErrAlreadyInstalled):
		code = codes.AlreadyExists
	}
	return status.Error(code, err.Error())
}

var states = map[daemon.State]pb.Job_State{
	daemon.StatePending:     pb.Job_STATE_PENDING_APPROVAL,
	daemon.StateDownloading: pb.Job_STATE_DOWNLOADING,
	daemon.StateInstalling:  pb.Job_STATE_INSTALLING,
	daemon.StateInstalled:   pb.Job_STATE_INSTALLED,
	daemon.StateFailed:      pb.Job_STATE_FAILED,
	daemon.StateDenied:      pb.Job_STATE_DENIED,
	daemon.StateExpired:     pb.Job_STATE_EXPIRED,
	daemon.StateCancelled:   pb.Job_STATE_CANCELLED,
	daemon.StateRemoving:    pb.Job_STATE_REMOVING,
	daemon.StateRemoved:     pb.Job_STATE_REMOVED,
}

// Finished reports whether a job will not change again.
func Finished(s pb.Job_State) bool {
	switch s {
	case pb.Job_STATE_INSTALLED, pb.Job_STATE_REMOVED, pb.Job_STATE_FAILED, pb.Job_STATE_DENIED, pb.Job_STATE_EXPIRED, pb.Job_STATE_CANCELLED:
		return true
	}
	return false
}

func toProto(j daemon.Job) *pb.Job {
	return &pb.Job{
		Id: j.ID, LocalFiles: j.Local, Kind: j.Kind, Code: j.Code, State: states[j.State], ModelId: j.ModelID, Name: j.Name,
		Tier: j.Tier, Signer: j.Signer, Upstream: j.UpstreamLine(), License: j.License,
		SizeBytes: j.SizeBytes, FileCount: int32(j.FileCount),
		Created: timestamppb.New(j.Created), Expires: timestamppb.New(j.Expires),
		DoneBytes: j.Done, TotalBytes: j.Total, Path: j.Path, Error: j.Error,
	}
}
