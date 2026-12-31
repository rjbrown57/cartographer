package server

import (
	"context"
	"errors"
	"net"

	"github.com/rjbrown57/cartographer/pkg/log"
	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
	"github.com/rjbrown57/cartographer/pkg/types/client"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/test/bufconn"
)

type internalGRPCTransport struct {
	server *grpc.Server
	client *client.CartographerClient
}

// newInternalGRPCTransport connects HTTP handlers to the same service through a
// private, in-memory gRPC listener. The public listener's TLS settings and
// advertised address are irrelevant to this connection, and the internal bearer
// credential never travels over the network.
func newInternalGRPCTransport(service proto.CartographerServer, token string, options ...grpc.ServerOption) (*internalGRPCTransport, error) {
	listener := bufconn.Listen(1 << 20)
	server := grpc.NewServer(options...)
	proto.RegisterCartographerServer(server, service)

	conn, err := grpc.NewClient("passthrough:///cartographer-internal",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) {
			return listener.DialContext(ctx)
		}),
	)
	if err != nil {
		_ = listener.Close()
		server.Stop()
		return nil, err
	}

	ctx := context.Background()
	if token != "" {
		ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
	}
	transport := &internalGRPCTransport{
		server: server,
		client: &client.CartographerClient{
			Client:     proto.NewCartographerClient(conn),
			ClientConn: conn,
			Ctx:        ctx,
		},
	}
	go func() {
		if err := server.Serve(listener); err != nil && !errors.Is(err, grpc.ErrServerStopped) {
			log.Errorf("Internal gRPC transport failed: %v", err)
		}
	}()
	return transport, nil
}

// close releases the private connection and waits for the unary HTTP RPCs
// already in flight before the backend can be closed.
func (t *internalGRPCTransport) close() {
	_ = t.client.ClientConn.Close()
	t.server.GracefulStop()
}
