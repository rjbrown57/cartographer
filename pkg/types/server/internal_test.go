package server

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/pem"
	"fmt"
	"math/big"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
	"google.golang.org/grpc"
	"google.golang.org/grpc/credentials"
	"google.golang.org/grpc/credentials/insecure"
)

// writeTestGRPCCertificate creates a self-signed TLS server certificate trusted
// only by the external test client; the HTTP transport does not need it.
func writeTestGRPCCertificate(t *testing.T, directory string) (string, string, *x509.CertPool) {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1),
		NotBefore:    now.Add(-time.Minute),
		NotAfter:     now.Add(time.Hour),
		KeyUsage:     x509.KeyUsageDigitalSignature,
		ExtKeyUsage:  []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth},
		IPAddresses:  []net.IP{net.ParseIP("127.0.0.1")},
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	keyDER, err := x509.MarshalECPrivateKey(key)
	if err != nil {
		t.Fatal(err)
	}
	certPEM := pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
	certFile, keyFile := filepath.Join(directory, "cert.pem"), filepath.Join(directory, "key.pem")
	if err := os.WriteFile(certFile, certPEM, 0600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(keyFile, pem.EncodeToMemory(&pem.Block{Type: "EC PRIVATE KEY", Bytes: keyDER}), 0600); err != nil {
		t.Fatal(err)
	}
	roots := x509.NewCertPool()
	if !roots.AppendCertsFromPEM(certPEM) {
		t.Fatal("could not trust test certificate")
	}
	return certFile, keyFile, roots
}

// TestHTTPWorksWithGRPCTLS verifies normal HTTP read and authenticated write
// routes on a real server while the public gRPC listener enforces TLS.
func TestHTTPWorksWithGRPCTLS(t *testing.T) {
	dir := t.TempDir()
	cert, key, roots := writeTestGRPCCertificate(t, dir)
	t.Setenv("CARTOGRAPHER_ADMIN_TOKEN", "tls-test-bootstrap")
	configFile := filepath.Join(dir, "cartographer.yaml")
	config := fmt.Sprintf(`cartographer:
  address: 127.0.0.1
  port: 0
  web:
    address: 127.0.0.1
    port: 0
    siteName: TLS Test
  backend:
    path: %q
  tls:
    certFile: %q
    keyFile: %q
`, filepath.Join(dir, "data.db"), cert, key)
	if err := os.WriteFile(configFile, []byte(config), 0600); err != nil {
		t.Fatal(err)
	}

	server := NewCartographerServer(&CartographerServerOptions{ConfigFile: configFile})
	t.Cleanup(func() {
		if err := server.Close(); err != nil {
			t.Error(err)
		}
	})
	go server.Serve()

	request := func(method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if body != "" {
			r.Header.Set("Content-Type", "application/json")
		}
		if cookie != nil {
			r.AddCookie(cookie)
			r.Header.Set("X-Cartographer-Request", "1")
		}
		w := httptest.NewRecorder()
		server.WebServer.Server.ServeHTTP(w, r)
		return w
	}
	if response := request(http.MethodGet, "/v1/ping", "", nil); response.Code != http.StatusOK || response.Body.String() != "Pong" {
		t.Fatalf("HTTP ping through internal gRPC failed: %d %s", response.Code, response.Body.String())
	}
	response := request(http.MethodPost, "/v1/access/bootstrap", `{"token":"tls-test-bootstrap","username":"root","password":"good test password"}`, nil)
	if response.Code != http.StatusCreated {
		t.Fatalf("bootstrap failed: %d %s", response.Code, response.Body.String())
	}
	var session *http.Cookie
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "cartographer_session" {
			session = cookie
		}
	}
	if session == nil {
		t.Fatal("missing session cookie")
	}
	response = request(http.MethodPost, "/v1/notes", `{"id":"tls-note","title":"TLS note","body":"protected content","namespace":"default"}`, session)
	if response.Code != http.StatusCreated {
		t.Fatalf("HTTP note write through internal gRPC failed: %d %s", response.Code, response.Body.String())
	}
	if anonymous := request(http.MethodGet, "/v1/get?namespace=default&id=tls-note", "", nil); anonymous.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous read returned %d", anonymous.Code)
	}
	response = request(http.MethodGet, "/v1/get?namespace=default&id=tls-note", "", session)
	if response.Code != http.StatusOK || !strings.Contains(response.Body.String(), "protected content") {
		t.Fatalf("HTTP note read through internal gRPC failed: %d %s", response.Code, response.Body.String())
	}

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	target := server.Listener.Addr().String()
	externalConn, err := grpc.NewClient(target, grpc.WithTransportCredentials(credentials.NewTLS(&tls.Config{RootCAs: roots, MinVersion: tls.VersionTLS13})))
	if err != nil {
		t.Fatal(err)
	}
	defer externalConn.Close()
	if _, err := proto.NewCartographerClient(externalConn).Ping(ctx, &proto.PingRequest{}); err != nil {
		t.Fatalf("verified TLS gRPC failed: %v", err)
	}

	plaintextConn, err := grpc.NewClient(target, grpc.WithTransportCredentials(insecure.NewCredentials()))
	if err != nil {
		t.Fatal(err)
	}
	defer plaintextConn.Close()
	if _, err := proto.NewCartographerClient(plaintextConn).Ping(ctx, &proto.PingRequest{}); err == nil {
		t.Fatal("public gRPC listener accepted a plaintext client")
	}
}
