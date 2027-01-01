package server

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
	"github.com/rjbrown57/cartographer/pkg/types/config"
	"github.com/rjbrown57/cartographer/pkg/types/ui"
	bolt "go.etcd.io/bbolt"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
	"google.golang.org/grpc/test/bufconn"
)

// TestSharedAccessStateKeepsRevocationWithoutAuditWrites interleaves a real gRPC note mutation
// with HTTP service-key revocation against the same persisted BoltDB access state.
func TestSharedAccessStateKeepsRevocationWithoutAuditWrites(t *testing.T) {
	t.Setenv("CARTOGRAPHER_ADMIN_TOKEN", "test-bootstrap-token")
	c := newArchiveServer(t)
	var err error
	c.authorizer, err = ui.NewGRPCAuthorizer(&config.ServerConfig{}, c.AccessDB())
	if err != nil {
		t.Fatal(err)
	}
	entered := make(chan struct{})
	release := make(chan struct{})
	// Pause a request after authorization but before its successful operation log.
	block := func(ctx context.Context, req any, info *grpc.UnaryServerInfo, next grpc.UnaryHandler) (any, error) {
		if add, ok := req.(*proto.CartographerAddRequest); ok && add.GetRequest().GetNotes()[0].GetId() == "in-flight" {
			close(entered)
			select {
			case <-release:
			case <-ctx.Done():
				return nil, ctx.Err()
			}
		}
		return next(ctx, req)
	}
	lis := bufconn.Listen(1 << 20)
	grpcServer := grpc.NewServer(grpc.ChainUnaryInterceptor(grpcAuthInterceptor(c.authorizer, false), block))
	proto.RegisterCartographerServer(grpcServer, c)
	go func() { _ = grpcServer.Serve(lis) }()
	t.Cleanup(func() { grpcServer.Stop(); _ = lis.Close() })
	conn, err := grpc.NewClient("passthrough:///access-test",
		grpc.WithTransportCredentials(insecure.NewCredentials()),
		grpc.WithContextDialer(func(ctx context.Context, _ string) (net.Conn, error) { return lis.DialContext(ctx) }))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	client := proto.NewCartographerClient(conn)

	router := ui.NewGinServer(nil, &config.WebConfig{}, c)
	var cookie *http.Cookie
	// request exercises the real access API through Gin.
	request := func(method, path, body string, expected int) *httptest.ResponseRecorder {
		t.Helper()
		req := httptest.NewRequest(method, path, bytes.NewBufferString(body))
		req.Header.Set("X-Cartographer-Request", "1")
		req.Header.Set("Content-Type", "application/json")
		if cookie != nil {
			req.AddCookie(cookie)
		}
		resp := httptest.NewRecorder()
		router.ServeHTTP(resp, req)
		if resp.Code != expected {
			t.Fatalf("%s %s: %d, want %d (%s)", method, path, resp.Code, expected, resp.Body.String())
		}
		return resp
	}
	bootstrap := request(http.MethodPost, "/v1/access/bootstrap", `{"token":"test-bootstrap-token","username":"root","password":"test administrator password"}`, http.StatusCreated)
	for _, value := range bootstrap.Result().Cookies() {
		if value.Name == "cartographer_session" {
			cookie = value
		}
	}
	if cookie == nil {
		t.Fatal("bootstrap did not issue a session")
	}
	var service struct {
		ID string `json:"id"`
	}
	created := request(http.MethodPost, "/v1/access/services", `{"name":"test-writer"}`, http.StatusCreated)
	if err := json.Unmarshal(created.Body.Bytes(), &service); err != nil || service.ID == "" {
		t.Fatalf("service response: %v", err)
	}
	var credential struct {
		Secret string `json:"secret"`
		Key    struct {
			ID string `json:"id"`
		} `json:"key"`
	}
	key := request(http.MethodPost, "/v1/access/services/"+service.ID+"/keys", `{"name":"ingest"}`, http.StatusCreated)
	if err := json.Unmarshal(key.Body.Bytes(), &credential); err != nil || credential.Key.ID == "" || credential.Secret == "" {
		t.Fatalf("key response: %v", err)
	}
	request(http.MethodPost, "/v1/access/grants", `{"ownerType":"service","ownerId":"`+service.ID+`","namespace":"team"}`, http.StatusCreated)

	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	ctx = metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+credential.Secret)
	// add invokes the actual gRPC interceptor and normal persistent Add implementation.
	add := func(id string) error {
		_, err := client.Add(ctx, &proto.CartographerAddRequest{Request: &proto.CartographerRequest{Namespace: "team", Notes: []*proto.Note{{Id: id, Title: id, Body: "test"}}}})
		return err
	}
	// Public gRPC note mutations must not modify the persisted access snapshot.
	accessSnapshot := func() []byte {
		t.Helper()
		var data []byte
		if err := c.AccessDB().View(func(tx *bolt.Tx) error {
			data = append([]byte(nil), tx.Bucket([]byte("http_access")).Get([]byte("state"))...)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(data, &fields); err != nil {
			t.Fatal(err)
		}
		if _, ok := fields["audit"]; ok {
			t.Fatal("audit history was persisted")
		}
		return data
	}
	before := accessSnapshot()
	if err := add("first"); err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(before, accessSnapshot()) {
		t.Fatal("successful gRPC note mutation changed the access snapshot")
	}
	result := make(chan error, 1)
	go func() { result <- add("in-flight") }()
	select {
	case <-entered:
	case <-ctx.Done():
		t.Fatal("gRPC request failed to reach the authorized handler")
	}
	request(http.MethodDelete, "/v1/access/services/"+service.ID+"/keys/"+credential.Key.ID, "", http.StatusOK)
	revoked := accessSnapshot()
	close(release)
	if err := <-result; err != nil {
		t.Fatalf("already-authorized mutation should complete: %v", err)
	}
	if err := add("revoked"); status.Code(err) != codes.Unauthenticated {
		t.Fatalf("revoked service key was restored by the in-flight operation: %v", err)
	}

	if !bytes.Equal(revoked, accessSnapshot()) {
		t.Fatal("in-flight gRPC mutation changed persisted access state")
	}
	state := request(http.MethodGet, "/v1/access/state", "", http.StatusOK)
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(state.Body.Bytes(), &fields); err != nil {
		t.Fatal(err)
	}
	if _, ok := fields["audit"]; ok {
		t.Fatal("access API returned audit history")
	}
	// Load a fresh authorizer from disk to verify the key stayed revoked durably.
	reopened, err := ui.NewGRPCAuthorizer(&config.ServerConfig{}, c.AccessDB())
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := reopened.Authenticate(credential.Secret); ok {
		t.Fatal("revoked key survived reopening persisted state")
	}
}
