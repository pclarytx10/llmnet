package daemonapi

import (
	"context"
	"net"

	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"

	pb "github.com/pclarytx10/llmnet/internal/daemonpb"
)

// Dial returns a client for the daemon on socket, and a function to close it.
// The connection is made on the first call.
func Dial(socket string) (pb.DaemonClient, func() error, error) {
	// A dialer rather than a unix: target, because the macOS path has a space.
	cc, err := grpc.NewClient("passthrough:///llmnetd",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			var d net.Dialer
			return d.DialContext(ctx, "unix", socket)
		}))
	if err != nil {
		return nil, nil, err
	}
	return pb.NewDaemonClient(cc), cc.Close, nil
}
