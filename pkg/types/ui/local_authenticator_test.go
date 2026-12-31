package ui

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"testing"
	"time"

	"github.com/rjbrown57/cartographer/pkg/types/authn"
	"github.com/rjbrown57/cartographer/pkg/types/config"
)

// TestLocalAuthentication verifies all existing credential families and
// revocation/expiry against a common resolver and principal model.
func TestLocalAuthentication(t *testing.T) {
	store, err := openAccessStore(nil)
	if err != nil {
		t.Fatal(err)
	}
	password, err := hashPassword("another good password")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now()
	past := now.Add(-time.Minute)
	state := &store.state
	state.Users["alice"] = storedUser{accessUser: accessUser{ID: "alice", Username: "alice", Name: "Alice", Admin: true}, PasswordHash: password}
	state.Users["expired"] = storedUser{accessUser: accessUser{ID: "expired", PasswordExpiresAt: &past}, PasswordHash: password}
	state.Services["explorer"] = storedService{accessService: accessService{ID: "explorer", Name: "Explorer"}}
	state.Services["disabled"] = storedService{accessService: accessService{ID: "disabled", Disabled: true}}
	for _, key := range []accessKey{
		{ID: "personal", OwnerType: "user", OwnerID: "alice"},
		{ID: "service", OwnerType: "service", OwnerID: "explorer"},
		{ID: "expired-key", OwnerType: "user", OwnerID: "alice", ExpiresAt: &past},
		{ID: "expired-user", OwnerType: "user", OwnerID: "expired"},
		{ID: "disabled-service", OwnerType: "service", OwnerID: "disabled"},
	} {
		state.Keys[key.ID] = storedKey{accessKey: key, Hash: credentialHash("carto_" + key.ID)}
	}
	state.Sessions[credentialHash("session")] = accessSession{UserID: "alice", CreatedAt: now}
	state.Sessions[credentialHash("old")] = accessSession{UserID: "alice", CreatedAt: now.Add(-accessSessionTTL)}
	authenticator := newAuthenticator(store)
	for _, tc := range []struct {
		name       string
		credential authn.Credential
		id         string
		admin      bool
		reference  string
	}{
		{"personal", authn.Credential{Kind: authn.Bearer, Secret: "carto_personal"}, "alice", true, "personal"},
		{"service", authn.Credential{Kind: authn.Bearer, Secret: "carto_service"}, "explorer", false, "service"},
		{"session", authn.Credential{Kind: authn.Session, Secret: "session"}, "alice", true, credentialHash("session")},
		{"password", authn.Credential{Kind: authn.Password, Subject: "alice", Secret: "another good password"}, "alice", true, ""},
		{"expired key", authn.Credential{Kind: authn.Bearer, Secret: "carto_expired-key"}, "", false, ""},
		{"expired user", authn.Credential{Kind: authn.Bearer, Secret: "carto_expired-user"}, "", false, ""},
		{"disabled service", authn.Credential{Kind: authn.Bearer, Secret: "carto_disabled-service"}, "", false, ""},
		{"expired session", authn.Credential{Kind: authn.Session, Secret: "old"}, "", false, ""},
		{"invalid password", authn.Credential{Kind: authn.Password, Subject: "alice", Secret: "incorrect"}, "", false, ""},
		{"unknown key", authn.Credential{Kind: authn.Bearer, Secret: "carto_revoked"}, "", false, ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			got, err := authenticator.Authenticate(context.Background(), tc.credential)
			if tc.id == "" {
				if !errors.Is(err, authn.ErrInvalidCredentials) {
					t.Fatalf("unexpected authentication: %+v %v", got, err)
				}
				return
			}
			if err != nil || got.ID != tc.id || got.Admin != tc.admin || got.Method != tc.credential.Kind || got.CredentialID != tc.reference {
				t.Fatalf("unexpected principal: %+v %v", got, err)
			}
		})
	}
	delete(state.Keys, "personal")
	if _, err := authenticator.Authenticate(context.Background(), authn.Credential{Kind: authn.Bearer, Secret: "carto_personal"}); !errors.Is(err, authn.ErrInvalidCredentials) {
		t.Fatal("revoked key authenticated")
	}
	delete(state.Sessions, credentialHash("session"))
	if _, err := authenticator.Authenticate(context.Background(), authn.Credential{Kind: authn.Session, Secret: "session"}); !errors.Is(err, authn.ErrInvalidCredentials) {
		t.Fatal("revoked session authenticated")
	}
}

type fixtureProvider struct{ seen int }

// Verify simulates a new provider mapping already verified external credentials
// to local IDs. The provider deliberately has no ability to set Admin or grants.
func (f *fixtureProvider) Verify(_ context.Context, credential authn.Credential) (authn.Identity, error) {
	f.seen++
	if credential.Kind == authn.Bearer {
		switch credential.Secret {
		case "external-person":
			return authn.Identity{Type: authn.User, ID: "alice"}, nil
		case "external-machine":
			return authn.Identity{Type: authn.Service, ID: "explorer"}, nil
		case "external-unknown":
			return authn.Identity{Type: authn.User, ID: "missing"}, nil
		}
	}
	return authn.Identity{}, authn.ErrNotHandled
}

type sharedAuthArchive struct {
	testAccessArchive
	authorizer *GRPCAuthorizer
}

func (a sharedAuthArchive) AccessAuthorizer() *GRPCAuthorizer { return a.authorizer }

// TestSharedProviderAcrossTransports wires a second provider once and proves
// HTTP routes and gRPC policy use the same local role/grant decisions.
func TestSharedProviderAcrossTransports(t *testing.T) {
	store, err := openAccessStore(nil)
	if err != nil {
		t.Fatal(err)
	}
	store.state.Users["alice"] = storedUser{accessUser: accessUser{ID: "alice", Name: "Alice", Username: "alice"}}
	store.state.Services["explorer"] = storedService{accessService: accessService{ID: "explorer", Name: "Explorer"}}
	store.state.Namespaces["team"] = accessNamespace{Name: "team"}
	store.state.Grants = []accessGrant{
		{OwnerType: "user", OwnerID: "alice", Namespace: "team", Role: grantReader},
		{OwnerType: "service", OwnerID: "explorer", Namespace: "team"},
		{OwnerType: anonymousOwner, OwnerID: anonymousOwner, Namespace: "public", Role: grantReader},
	}
	fake := &fixtureProvider{}
	authorizer := newGRPCAuthorizerWithStore(store, "private-internal-token")
	authorizer.authenticator = authn.Chain{Providers: []authn.Provider{&localCredentialProvider{store: store}, fake}, Principals: &localPrincipalResolver{store: store}}
	router := NewGinServer(nil, &config.WebConfig{}, sharedAuthArchive{authorizer: authorizer})
	request := func(method, path, payload, credential string, want int) {
		t.Helper()
		response := accessRequest(router, method, path, payload, nil, credential)
		if response.Code != want {
			t.Fatalf("%s %s: %d %s", method, path, response.Code, response.Body.String())
		}
	}
	session := accessRequest(router, http.MethodGet, "/v1/access/session", "", nil, "external-person")
	var response accessSessionResponse
	if err := json.Unmarshal(session.Body.Bytes(), &response); err != nil || response.User == nil || response.User.ID != "alice" || response.Admin {
		t.Fatalf("bad external HTTP principal %s", session.Body.String())
	}
	request(http.MethodPost, "/v1/admin/namespaces", `{"namespace":"new"}`, "external-person", http.StatusForbidden)
	person, ok := authorizer.AuthenticateRead("external-person")
	if !ok || !authorizer.CanRead(person, "team") || authorizer.CanRead(person, "private") {
		t.Fatal("external user bypassed grants")
	}
	if _, ok := authorizer.Authenticate("external-person"); ok {
		t.Fatal("personal identity could mutate gRPC")
	}
	service, ok := authorizer.Authenticate("external-machine")
	if !ok || !authorizer.CanWrite(service, "team") || authorizer.CanWrite(service, "private") || authorizer.CanWrite(service, adminNamespace) {
		t.Fatal("external service bypassed grants")
	}
	request(http.MethodGet, "/metrics", "", "external-machine", http.StatusOK)
	request(http.MethodPost, "/v1/admin/namespaces", `{"namespace":"new"}`, "external-machine", http.StatusUnauthorized)
	request(http.MethodGet, "/metrics", "", "external-unknown", http.StatusUnauthorized)
	request(http.MethodGet, "/metrics", "", "private-internal-token", http.StatusUnauthorized)
	if _, ok := authorizer.Authenticate("private-internal-token"); !ok {
		t.Fatal("internal transport identity lost")
	}
	before := fake.seen
	if _, ok := authorizer.AuthenticateRead("carto_revoked"); ok || fake.seen != before {
		t.Fatal("revoked local key fell through to external provider")
	}
	if _, ok := authorizer.ResolveReadPrincipal("invalid"); ok {
		t.Fatal("invalid credential fell back to Anonymous")
	}
	if anon, ok := authorizer.ResolveReadPrincipal(""); !ok || !authorizer.CanRead(anon, "public") || authorizer.CanRead(anon, "team") {
		t.Fatal("anonymous policy changed")
	}
	// Local role changes and deletion immediately apply to both transports.
	store.state.Users["alice"] = storedUser{accessUser: accessUser{ID: "alice", Name: "Alice", Username: "alice", Admin: true}}
	request(http.MethodPost, "/v1/admin/namespaces", `{"namespace":"new"}`, "external-person", http.StatusCreated)
	if user, ok := authorizer.AuthenticateRead("external-person"); !ok || !user.Admin {
		t.Fatal("local role update not reflected")
	}
	delete(store.state.Users, "alice")
	if _, ok := authorizer.AuthenticateRead("external-person"); ok {
		t.Fatal("deleted externally authenticated account still valid")
	}
	request(http.MethodGet, "/metrics", "", "external-person", http.StatusUnauthorized)
}
