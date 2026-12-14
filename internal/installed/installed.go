// Package installed is how the CLI and the MCP server read what is installed:
// through the daemon, which logs who looked, or straight from the store when
// there is no daemon.
package installed

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"time"

	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/status"

	"github.com/pclarytx10/llmnet/internal/daemonapi"
	pb "github.com/pclarytx10/llmnet/internal/daemonpb"
	"github.com/pclarytx10/llmnet/internal/store"
	"github.com/pclarytx10/llmnet/internal/trust"
)

// Source reads for one kind of client: daemonapi.ClientCLI or ClientMCP.
type Source string

// ask calls the daemon and reports whether it answered. No answer means the
// caller reads the store itself; a refusal is an error. A client told which
// store to use by $LLMNET_STORE never asks: a daemon may hold a different one.
func (s Source) ask(ctx context.Context, call func(context.Context, pb.DaemonClient) error) (bool, error) {
	if os.Getenv("LLMNET_STORE") != "" {
		return false, nil
	}
	socket, err := daemonapi.DefaultSocket()
	if err != nil {
		return false, nil
	}
	c, closeClient, err := daemonapi.Dial(socket, string(s))
	if err != nil {
		return false, nil
	}
	defer closeClient()
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	err = call(ctx, c)
	switch status.Code(err) {
	case codes.OK:
		return true, nil
	case codes.Unavailable, codes.Unimplemented, codes.DeadlineExceeded:
		return false, nil
	}
	return true, errors.New(status.Convert(err).Message())
}

func direct() (*store.Store, error) {
	root, err := store.DefaultRoot()
	if err != nil {
		return nil, err
	}
	return store.Open(root)
}

// List returns the receipts of installed models, newest first.
func (s Source) List(ctx context.Context) ([]store.Receipt, error) {
	var out []store.Receipt
	answered, err := s.ask(ctx, func(ctx context.Context, c pb.DaemonClient) error {
		r, err := c.ListModels(ctx, &pb.ListModelsRequest{})
		if err != nil {
			return err
		}
		for _, b := range r.Receipts {
			var receipt store.Receipt
			if err := json.Unmarshal(b, &receipt); err != nil {
				return err
			}
			out = append(out, receipt)
		}
		return nil
	})
	if answered {
		return out, err
	}
	st, err := direct()
	if err != nil {
		return nil, err
	}
	return st.List()
}

// Path returns an installed model's directory and receipt.
func (s Source) Path(ctx context.Context, id string) (string, *store.Receipt, error) {
	var dir string
	receipt := &store.Receipt{}
	answered, err := s.ask(ctx, func(ctx context.Context, c pb.DaemonClient) error {
		r, err := c.GetModel(ctx, &pb.GetModelRequest{ModelId: id})
		if err != nil {
			return err
		}
		dir = r.Path
		return json.Unmarshal(r.Receipt, receipt)
	})
	if answered {
		return dir, receipt, err
	}
	st, err := direct()
	if err != nil {
		return "", nil, err
	}
	dir, receipt, err = st.Path(id)
	if err != nil {
		return "", nil, err
	}
	// Without a daemon to ask, apply the same rules here.
	config, err := trust.ConfigDir()
	if err != nil {
		return "", nil, err
	}
	rules, err := trust.Load(config)
	if err != nil {
		return "", nil, err
	}
	if err := rules.Allows(receipt.ModelID); err != nil {
		return "", nil, err
	}
	return dir, receipt, nil
}
