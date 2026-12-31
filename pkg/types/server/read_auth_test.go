package server

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/codes"
	"google.golang.org/grpc/credentials/insecure"
	"google.golang.org/grpc/metadata"
	"google.golang.org/grpc/status"
)

func TestReadAuthPolicies(t *testing.T) {
	for _, tc := range []struct {
		name                     string
		disableRead, disableGRPC bool
	}{
		{"secure-default", false, false},
		{"public-reads-only", true, false},
		{"grpc-bypass-only", false, true},
		{"both-bypassed", true, true},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CARTOGRAPHER_ADMIN_TOKEN", "read-test-bootstrap")
			dir := t.TempDir()
			cfg := filepath.Join(dir, "cartographer.yaml")
			content := fmt.Sprintf("cartographer:\n  address: 127.0.0.1\n  port: 0\n  web:\n    port: 0\n  backend:\n    path: %q\n  auth:\n    disableReadAuth: %t\n    disableGrpcAuth: %t\n", filepath.Join(dir, "data.db"), tc.disableRead, tc.disableGRPC)
			if err := os.WriteFile(cfg, []byte(content), 0600); err != nil {
				t.Fatal(err)
			}
			srv := NewCartographerServer(&CartographerServerOptions{ConfigFile: cfg})
			t.Cleanup(func() {
				if err := srv.Close(); err != nil {
					t.Error(err)
				}
			})
			go srv.Serve()
			conn, err := grpc.NewClient(srv.Listener.Addr().String(), grpc.WithTransportCredentials(insecure.NewCredentials()))
			if err != nil {
				t.Fatal(err)
			}
			defer conn.Close()
			cl := proto.NewCartographerClient(conn)
			ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
			defer cancel()
			req := &proto.CartographerGetRequest{Type: proto.RequestType_REQUEST_TYPE_DATA, Request: &proto.CartographerRequest{Namespace: "default"}}
			streamReq := &proto.CartographerStreamGetRequest{Type: proto.RequestType_REQUEST_TYPE_DATA, Request: &proto.CartographerRequest{Namespace: "default"}}
			addReq := &proto.CartographerAddRequest{Request: &proto.CartographerRequest{Namespace: "default", Notes: []*proto.Note{{Id: "grpc-note", Title: "gRPC note"}}}}
			request := func(method, path, body string, cookie *http.Cookie, token string, expected int) *httptest.ResponseRecorder {
				t.Helper()
				r := httptest.NewRequest(method, path, strings.NewReader(body))
				r.Header.Set("Content-Type", "application/json")
				r.Header.Set("X-Cartographer-Request", "1")
				if cookie != nil {
					r.AddCookie(cookie)
				}
				if token != "" {
					r.Header.Set("Authorization", "Bearer "+token)
				}
				w := httptest.NewRecorder()
				srv.WebServer.Server.ServeHTTP(w, r)
				if w.Code != expected {
					t.Fatalf("%s %s: %d, want %d: %s", method, path, w.Code, expected, w.Body.String())
				}
				return w
			}
			httpReads := []string{"/v1/get?namespace=default", "/v1/get/tags", "/v1/get/namespaces", "/v1/get/tags/test", "/v1/admin/templates", "/v1/about", "/metrics"}
			for _, path := range httpReads {
				expected := http.StatusUnauthorized
				if tc.disableRead {
					expected = http.StatusOK
				}
				request(http.MethodGet, path, "", nil, "", expected)
			}
			request(http.MethodGet, "/healthz", "", nil, "", http.StatusOK)
			request(http.MethodGet, "/v1/ping", "", nil, "", http.StatusOK)
			session := request(http.MethodGet, "/v1/access/session", "", nil, "", http.StatusOK)
			var policy struct {
				ReadAuthRequired bool `json:"readAuthRequired"`
			}
			if err := json.Unmarshal(session.Body.Bytes(), &policy); err != nil || policy.ReadAuthRequired == tc.disableRead {
				t.Fatalf("incorrect browser policy: %s", session.Body.String())
			}
			request(http.MethodPost, "/v1/notes", `{"id":"anonymous","namespace":"default"}`, nil, "", http.StatusUnauthorized)
			readCode := codes.Unauthenticated
			if tc.disableRead || tc.disableGRPC {
				readCode = codes.OK
			}
			if _, err := cl.Get(ctx, req); status.Code(err) != readCode {
				t.Fatalf("anonymous Get: %v", err)
			}
			streamCtx, cancelStream := context.WithCancel(ctx)
			stream, err := cl.StreamGet(streamCtx, streamReq)
			if err == nil {
				_, err = stream.Recv()
			}
			cancelStream()
			if status.Code(err) != readCode {
				t.Fatalf("anonymous StreamGet: %v", err)
			}
			if _, err := cl.Ping(ctx, &proto.PingRequest{}); err != nil {
				t.Fatal(err)
			}
			writeCode := codes.Unauthenticated
			if tc.disableGRPC {
				writeCode = codes.OK
			}
			if _, err := cl.Add(ctx, addReq); status.Code(err) != writeCode {
				t.Fatalf("anonymous Add: %v", err)
			}

			boot := request(http.MethodPost, "/v1/access/bootstrap", `{"token":"read-test-bootstrap","username":"root","password":"strong read test password"}`, nil, "", http.StatusCreated)
			var cookie *http.Cookie
			for _, c := range boot.Result().Cookies() {
				if c.Name == "cartographer_session" {
					cookie = c
				}
			}
			if cookie == nil {
				t.Fatal("missing session")
			}
			request(http.MethodPost, "/v1/notes", `{"id":"read-note","title":"Private note","body":"private data","namespace":"default"}`, cookie, "", http.StatusCreated)
			for _, path := range httpReads {
				request(http.MethodGet, path, "", cookie, "", http.StatusOK)
			}
			type issued struct {
				Secret string `json:"secret"`
				Key    struct {
					ID string `json:"id"`
				} `json:"key"`
			}
			var svc struct {
				ID string `json:"id"`
			}
			if err := json.Unmarshal(request(http.MethodPost, "/v1/access/services", `{"name":"read-only"}`, cookie, "", http.StatusCreated).Body.Bytes(), &svc); err != nil || svc.ID == "" {
				t.Fatal("service creation failed", err)
			}
			var serviceKey, personalKey issued
			if err := json.Unmarshal(request(http.MethodPost, "/v1/access/services/"+svc.ID+"/keys", `{"name":"read-key"}`, cookie, "", http.StatusCreated).Body.Bytes(), &serviceKey); err != nil || serviceKey.Secret == "" {
				t.Fatal("service credential failed", err)
			}
			if err := json.Unmarshal(request(http.MethodPost, "/v1/access/keys", `{"name":"personal"}`, cookie, "", http.StatusCreated).Body.Bytes(), &personalKey); err != nil || personalKey.Secret == "" {
				t.Fatal("personal key failed", err)
			}
			request(http.MethodPost, "/v1/access/grants", `{"ownerType":"service","ownerId":"`+svc.ID+`","namespace":"default","role":"reader"}`, cookie, "", http.StatusCreated)
			for _, token := range []string{serviceKey.Secret, personalKey.Secret} {
				w := request(http.MethodGet, httpReads[0], "", nil, token, http.StatusOK)
				if !strings.Contains(w.Body.String(), "private data") {
					t.Fatal("authenticated data missing")
				}
				if !tc.disableRead && !strings.Contains(w.Header().Get("Cache-Control"), "no-store") {
					t.Fatal("protected response cacheable")
				}
				authCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+token)
				if _, err := cl.Get(authCtx, req); err != nil {
					t.Fatal(err)
				}
				if !tc.disableGRPC {
					// No service grant, and personal API keys are read-only over gRPC.
					if _, err := cl.Add(authCtx, addReq); status.Code(err) != codes.PermissionDenied && status.Code(err) != codes.Unauthenticated {
						t.Fatalf("read credential granted write access: %v", err)
					}
				}
			}
			if !tc.disableRead && !tc.disableGRPC {
				request(http.MethodPost, "/v1/notes", `{"id":"secret-note","title":"Secret note","body":"other data","namespace":"hidden"}`, cookie, "", http.StatusCreated)
				request(http.MethodPost, "/v1/notes", `{"id":"team-note","title":"Team note","namespace":"team-a"}`, cookie, "", http.StatusCreated)
				// Service reader sees only its granted namespace, even by exact ID, search, tag, and stream.
				authCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+serviceKey.Secret)
				namespaceReq := &proto.CartographerGetRequest{Type: proto.RequestType_REQUEST_TYPE_NAMESPACE, Request: &proto.CartographerRequest{}}
				list, err := cl.Get(authCtx, namespaceReq)
				if err != nil || strings.Join(list.GetResponse().GetMsg(), ",") != "default" {
					t.Fatalf("service namespace list: %v, %v", list, err)
				}
				for _, path := range []string{"/v1/get?namespace=hidden&id=secret-note", "/v1/get?namespace=hidden&term=secret", "/v1/get/tags?namespace=hidden", "/v1/get/tags/test?namespace=hidden", "/v1/get?namespace=cartographer-admin"} {
					request(http.MethodGet, path, "", nil, serviceKey.Secret, http.StatusForbidden)
				}
				if w := request(http.MethodGet, "/v1/get/namespaces", "", nil, serviceKey.Secret, http.StatusOK); strings.Contains(w.Body.String(), "hidden") || strings.Contains(w.Body.String(), "team-a") {
					t.Fatalf("namespace leak: %s", w.Body.String())
				}
				if w := request(http.MethodGet, "/metrics", "", nil, serviceKey.Secret, http.StatusOK); strings.Contains(w.Body.String(), `namespace="hidden"`) || strings.Contains(w.Body.String(), `namespace="team-a"`) {
					t.Fatalf("metrics exposed private labels")
				}
				for _, kind := range []proto.RequestType{proto.RequestType_REQUEST_TYPE_DATA, proto.RequestType_REQUEST_TYPE_TAG} {
					if _, err := cl.Get(authCtx, &proto.CartographerGetRequest{Type: kind, Request: &proto.CartographerRequest{Namespace: "hidden"}}); status.Code(err) != codes.PermissionDenied {
						t.Fatalf("unauthorized gRPC read: %v", err)
					}
				}
				hiddenStream, err := cl.StreamGet(authCtx, &proto.CartographerStreamGetRequest{Request: &proto.CartographerRequest{Namespace: "hidden"}})
				if err == nil {
					_, err = hiddenStream.Recv()
				}
				if status.Code(err) != codes.PermissionDenied {
					t.Fatalf("unauthorized stream: %v", err)
				}
				// Explicit reader grant for a human is inherited by cookie and personal API key.
				var reader struct {
					ID string `json:"id"`
				}
				created := request(http.MethodPost, "/v1/access/users", `{"username":"reader","password":"strong reader password"}`, cookie, "", http.StatusCreated)
				if err := json.Unmarshal(created.Body.Bytes(), &reader); err != nil || reader.ID == "" {
					t.Fatal("create user", err)
				}
				request(http.MethodPost, "/v1/access/grants", `{"ownerType":"user","ownerId":"`+reader.ID+`","namespace":"team-a","role":"reader"}`, cookie, "", http.StatusCreated)
				login := request(http.MethodPost, "/v1/access/session", `{"username":"reader","password":"strong reader password"}`, nil, "", http.StatusOK)
				var readerCookie *http.Cookie
				for _, c := range login.Result().Cookies() {
					if c.Name == "cartographer_session" {
						readerCookie = c
					}
				}
				if readerCookie == nil {
					t.Fatal("missing reader cookie")
				}
				w := request(http.MethodGet, "/v1/get/namespaces", "", readerCookie, "", http.StatusOK)
				var namespacesReply proto.CartographerGetResponse
				if err := json.Unmarshal(w.Body.Bytes(), &namespacesReply); err != nil || strings.Join(namespacesReply.GetResponse().GetMsg(), ",") != "team-a" {
					t.Fatalf("reader namespace list: %s", w.Body.String())
				}
				request(http.MethodGet, "/v1/get?namespace=team-a", "", readerCookie, "", http.StatusOK)
				request(http.MethodGet, "/v1/get?namespace=hidden", "", readerCookie, "", http.StatusForbidden)
				request(http.MethodPost, "/v1/notes", `{"id":"bad","title":"No write","namespace":"team-a"}`, readerCookie, "", http.StatusForbidden)
				request(http.MethodPost, "/v1/notes", `{"id":"bad","title":"No claim","namespace":"team-empty"}`, readerCookie, "", http.StatusForbidden)
				request(http.MethodPost, "/v1/access/grants", `{"ownerType":"service","ownerId":"`+svc.ID+`","namespace":"reserved-empty","role":"writer"}`, cookie, "", http.StatusCreated)
				request(http.MethodPost, "/v1/notes", `{"id":"bad","title":"No claim","namespace":"reserved-empty"}`, readerCookie, "", http.StatusForbidden)

				// A pre-provisioned namespace is listed before any notes exist and
				// still listed after the last note has been deleted.
				if list, err := cl.Get(authCtx, namespaceReq); err != nil || strings.Join(list.GetResponse().GetMsg(), ",") != "default,reserved-empty" {
					t.Fatalf("empty namespace missing: %v %v", list, err)
				}
				if _, err := cl.Add(authCtx, &proto.CartographerAddRequest{Request: &proto.CartographerRequest{Namespace: "reserved-empty", Notes: []*proto.Note{{Id: "temporary", Title: "Temporary"}}}}); err != nil {
					t.Fatalf("write to provisioned empty namespace: %v", err)
				}
				if _, err := cl.Delete(authCtx, &proto.CartographerDeleteRequest{Namespace: "reserved-empty", Ids: []string{"temporary"}}); err != nil {
					t.Fatalf("delete last note: %v", err)
				}
				if list, err := cl.Get(authCtx, namespaceReq); err != nil || strings.Join(list.GetResponse().GetMsg(), ",") != "default,reserved-empty" {
					t.Fatalf("last note deletion removed namespace: %v %v", list, err)
				}
				request(http.MethodPost, "/v1/admin/namespaces", `{"namespace":"unassigned"}`, readerCookie, "", http.StatusForbidden)

				request(http.MethodPost, "/v1/admin/templates", `{"id":"bad","name":"Bad","body":"No"}`, readerCookie, "", http.StatusForbidden)
				request(http.MethodGet, "/v1/admin/templates", "", readerCookie, "", http.StatusOK)
				var readerKey issued
				if err := json.Unmarshal(request(http.MethodPost, "/v1/access/keys", `{"name":"reader"}`, readerCookie, "", http.StatusCreated).Body.Bytes(), &readerKey); err != nil || readerKey.Secret == "" {
					t.Fatal("reader key", err)
				}
				readerCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+readerKey.Secret)
				if list, err := cl.Get(readerCtx, namespaceReq); err != nil || strings.Join(list.GetResponse().GetMsg(), ",") != "team-a" {
					t.Fatalf("personal reader list: %v %v", list, err)
				}
				// Legacy omitted role remains writer; removing it doesn't remove the separate reader grant.
				request(http.MethodPost, "/v1/access/grants", `{"ownerType":"user","ownerId":"`+reader.ID+`","namespace":"team-a"}`, cookie, "", http.StatusCreated)
				request(http.MethodPost, "/v1/notes", `{"id":"writer-note","title":"Writer","namespace":"team-a"}`, readerCookie, "", http.StatusCreated)
				request(http.MethodDelete, "/v1/access/grants?ownerType=user&ownerId="+reader.ID+"&namespace=team-a&role=writer", "", cookie, "", http.StatusOK)
				request(http.MethodGet, "/v1/get?namespace=team-a", "", readerCookie, "", http.StatusOK)
				request(http.MethodPost, "/v1/notes", `{"id":"bad","title":"No write","namespace":"team-a"}`, readerCookie, "", http.StatusForbidden)
				// Anonymous is a virtual, read-only owner with no password or keys.
				request(http.MethodPost, "/v1/access/grants", `{"ownerType":"anonymous","ownerId":"anonymous","namespace":"team-a","role":"writer"}`, cookie, "", http.StatusForbidden)
				request(http.MethodPost, "/v1/access/grants", `{"ownerType":"anonymous","ownerId":"anonymous","namespace":"team-a","role":"reader"}`, cookie, "", http.StatusCreated)
				publicGet := &proto.CartographerGetRequest{Type: proto.RequestType_REQUEST_TYPE_DATA, Request: &proto.CartographerRequest{Namespace: "team-a"}}
				if _, err := cl.Get(ctx, publicGet); err != nil {
					t.Fatalf("anonymous published namespace: %v", err)
				}
				for _, header := range []string{"Basic bogus", "Bearer ", "Bearer invalid"} {
					invalid := metadata.AppendToOutgoingContext(ctx, "authorization", header)
					if _, err := cl.Get(invalid, publicGet); status.Code(err) != codes.Unauthenticated {
						t.Fatalf("invalid supplied authorization became Anonymous: %q %v", header, err)
					}
					stream, err := cl.StreamGet(invalid, &proto.CartographerStreamGetRequest{Request: &proto.CartographerRequest{Namespace: "team-a"}})
					if err == nil {
						_, err = stream.Recv()
					}
					if status.Code(err) != codes.Unauthenticated {
						t.Fatalf("invalid supplied stream authorization became Anonymous: %q %v", header, err)
					}
				}

				if _, err := cl.Get(ctx, req); status.Code(err) != codes.Unauthenticated {
					t.Fatalf("anonymous private namespace: %v", err)
				}
				if list, err := cl.Get(ctx, namespaceReq); err != nil || strings.Join(list.GetResponse().GetMsg(), ",") != "team-a" {
					t.Fatalf("anonymous namespace list: %v %v", list, err)
				}
				if list, err := cl.Get(authCtx, namespaceReq); err != nil || strings.Join(list.GetResponse().GetMsg(), ",") != "default,reserved-empty,team-a" {
					t.Fatalf("authenticated public inheritance: %v %v", list, err)
				}
				request(http.MethodGet, "/v1/get?namespace=team-a", "", nil, "", http.StatusOK)
				request(http.MethodGet, "/v1/get/tags/test?namespace=team-a", "", nil, "", http.StatusOK)
				request(http.MethodGet, "/v1/get?namespace=hidden", "", nil, "", http.StatusUnauthorized)
				request(http.MethodGet, "/v1/admin/templates", "", nil, "", http.StatusUnauthorized)
				request(http.MethodGet, "/metrics", "", nil, "", http.StatusUnauthorized)
				request(http.MethodPost, "/v1/notes", `{"id":"bad","title":"No write","namespace":"team-a"}`, nil, "", http.StatusUnauthorized)
				anonPolicy := request(http.MethodGet, "/v1/access/session", "", nil, "", http.StatusOK)
				if !strings.Contains(anonPolicy.Body.String(), `"anonymousReadAvailable":true`) {
					t.Fatalf("missing anonymous policy: %s", anonPolicy.Body.String())
				}
				anonStream, err := cl.StreamGet(ctx, &proto.CartographerStreamGetRequest{Request: &proto.CartographerRequest{Namespace: "team-a"}})
				if err != nil {
					t.Fatal(err)
				}
				if _, err = anonStream.Recv(); err != nil {
					t.Fatal(err)
				}
				request(http.MethodDelete, "/v1/access/grants?ownerType=anonymous&ownerId=anonymous&namespace=team-a&role=reader", "", cookie, "", http.StatusOK)
				if _, err = anonStream.Recv(); status.Code(err) != codes.Unauthenticated {
					t.Fatalf("anonymous stream after revoke: %v", err)
				}
				request(http.MethodGet, "/v1/get?namespace=team-a", "", nil, "", http.StatusUnauthorized)
				// A valid service key loses its read access immediately when just the grant is revoked.
				grantStream, err := cl.StreamGet(authCtx, streamReq)
				if err != nil {
					t.Fatal(err)
				}
				if _, err = grantStream.Recv(); err != nil {
					t.Fatal(err)
				}
				request(http.MethodDelete, "/v1/access/grants?ownerType=service&ownerId="+svc.ID+"&namespace=default&role=reader", "", cookie, "", http.StatusOK)
				if _, err = grantStream.Recv(); status.Code(err) != codes.PermissionDenied {
					t.Fatalf("revoked grant stream: %v", err)
				}
				request(http.MethodGet, httpReads[0], "", nil, serviceKey.Secret, http.StatusForbidden)
				if _, err := cl.Get(authCtx, req); status.Code(err) != codes.PermissionDenied {
					t.Fatalf("revoked scoped Get: %v", err)
				}
				request(http.MethodPost, "/v1/access/grants", `{"ownerType":"service","ownerId":"`+svc.ID+`","namespace":"default","role":"reader"}`, cookie, "", http.StatusCreated)
				// Credential revocation still terminates the stream as Unauthenticated.
				stream, err := cl.StreamGet(authCtx, streamReq)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := stream.Recv(); err != nil {
					t.Fatal(err)
				}
				request(http.MethodDelete, "/v1/access/services/"+svc.ID+"/keys/"+serviceKey.Key.ID, "", cookie, "", http.StatusOK)
				if _, err := stream.Recv(); status.Code(err) != codes.Unauthenticated {
					t.Fatalf("idle stream retained revoked credential: %v", err)
				}
				if _, err := cl.Get(authCtx, req); status.Code(err) != codes.Unauthenticated {
					t.Fatalf("revoked Get: %v", err)
				}
				request(http.MethodGet, httpReads[0], "", nil, serviceKey.Secret, http.StatusUnauthorized)
				request(http.MethodDelete, "/v1/access/keys/"+personalKey.Key.ID, "", cookie, "", http.StatusOK)
				personalCtx := metadata.AppendToOutgoingContext(ctx, "authorization", "Bearer "+personalKey.Secret)
				if _, err := cl.Get(personalCtx, req); status.Code(err) != codes.Unauthenticated {
					t.Fatalf("revoked personal key Get: %v", err)
				}
				request(http.MethodGet, httpReads[0], "", nil, personalKey.Secret, http.StatusUnauthorized)

				request(http.MethodDelete, "/v1/access/session", "", cookie, "", http.StatusOK)
				request(http.MethodGet, httpReads[0], "", cookie, "", http.StatusUnauthorized)
			}
		})
	}
}
