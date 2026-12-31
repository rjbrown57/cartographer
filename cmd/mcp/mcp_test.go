package mcpcmd

import (
	"context"
	"encoding/json"
	"net"
	"strconv"
	"strings"
	"testing"
	"time"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
	"github.com/rjbrown57/cartographer/pkg/types/client"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

type authenticatedTestServer struct {
	proto.UnimplementedCartographerServer
	expectedToken string
}

// Add requires a bearer credential before echoing back the added note.
func (s *authenticatedTestServer) Add(ctx context.Context, in *proto.CartographerAddRequest) (*proto.CartographerAddResponse, error) {
	values := metadata.ValueFromIncomingContext(ctx, "authorization")
	if len(values) != 1 || values[0] != "Bearer "+s.expectedToken {
		return nil, status.Error(codes.Unauthenticated, "service authentication required")
	}
	return &proto.CartographerAddResponse{Response: &proto.CartographerResponse{Notes: in.GetRequest().GetNotes()}}, nil
}

// TestMCPCommandAuthenticatedWrite exercises the actual MCP CLI and gRPC metadata path.
func TestMCPCommandAuthenticatedWrite(t *testing.T) {
	for _, test := range []struct {
		name          string
		envToken      string
		flagToken     string
		expectedToken string
	}{
		{"environment", "test-secret", "", "test-secret"},
		{"flag precedence", "unused-test-secret", "test-override", "test-override"},
	} {
		t.Run(test.name, func(t *testing.T) {
			t.Setenv(client.ServiceTokenEnv, test.envToken)
			listener, err := net.Listen("tcp", "127.0.0.1:0")
			if err != nil {
				t.Fatal(err)
			}
			server := grpc.NewServer()
			proto.RegisterCartographerServer(server, &authenticatedTestServer{expectedToken: test.expectedToken})
			go func() { _ = server.Serve(listener) }()
			t.Cleanup(func() {
				server.Stop()
				_ = listener.Close()
			})

			command := newMCPCommand()
			args := []string{"--address", "127.0.0.1", "--port", strconv.Itoa(listener.Addr().(*net.TCPAddr).Port)}
			if test.flagToken != "" {
				args = append(args, "--token", test.flagToken)
			}
			command.SetArgs(args)
			command.SetIn(strings.NewReader(`{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"cartographer_add_note","arguments":{"namespace":"default","id":"authenticated-note","title":"Test","body":"Body"}}}` + "\n"))
			var output strings.Builder
			command.SetOut(&output)
			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			if err := command.ExecuteContext(ctx); err != nil {
				t.Fatal(err)
			}
			var response struct {
				Result struct {
					IsError bool `json:"isError"`
					Content []struct {
						Text string `json:"text"`
					} `json:"content"`
				} `json:"result"`
			}
			if err := json.NewDecoder(strings.NewReader(output.String())).Decode(&response); err != nil {
				t.Fatal(err)
			}
			if response.Result.IsError || len(response.Result.Content) != 1 || !strings.Contains(response.Result.Content[0].Text, "authenticated-note") {
				t.Fatalf("MCP write failed: %+v", response.Result)
			}
		})
	}
}
