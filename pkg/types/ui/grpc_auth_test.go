package ui

import (
	"testing"
	"time"
)

// TestGRPCAuthorizerResolvesServiceCredentials verifies service secrets and grants are shared with gRPC.
func TestGRPCAuthorizerResolvesServiceCredentials(t *testing.T) {
	store, err := openAccessStore(nil)
	if err != nil {
		t.Fatal(err)
	}
	secret := "carto_test-secret"
	service := storedService{accessService: accessService{ID: "svc-1", Name: "explorer", CreatedAt: time.Now().UTC()}}
	key := storedKey{accessKey: accessKey{ID: "key-1", OwnerType: "service", OwnerID: service.ID, Name: "test", CreatedAt: time.Now().UTC()}, Hash: credentialHash(secret)}
	store.state.Services[service.ID] = service
	store.state.Keys[key.ID] = key
	store.state.Grants = append(store.state.Grants, accessGrant{OwnerType: "service", OwnerID: service.ID, Namespace: "team"})
	authorizer := &GRPCAuthorizer{store: store}

	principal, ok := authorizer.Authenticate(secret)
	if !ok || principal.ID != service.ID {
		t.Fatalf("expected service principal, got %#v, %v", principal, ok)
	}
	if !authorizer.CanWrite(principal, "team") || authorizer.CanWrite(principal, "other") {
		t.Fatal("expected only the granted namespace to be writable")
	}
	if _, ok := authorizer.Authenticate("wrong"); ok {
		t.Fatal("invalid service secret authenticated")
	}
}

// TestGRPCAuthorizerReservedNamespace prevents service grants from matching internal templates.
func TestGRPCAuthorizerReservedNamespace(t *testing.T) {
	store, err := openAccessStore(nil)
	if err != nil {
		t.Fatal(err)
	}
	service := storedService{accessService: accessService{ID: "svc-1", Name: "explorer"}}
	secret := "carto_test-secret"
	key := storedKey{accessKey: accessKey{ID: "key-1", OwnerType: "service", OwnerID: service.ID, Name: "test"}, Hash: credentialHash(secret)}
	store.state.Services[service.ID] = service
	store.state.Keys[key.ID] = key
	const internalToken = "internal-test-secret"
	authorizer := &GRPCAuthorizer{store: store, internalToken: internalToken}

	principal, ok := authorizer.Authenticate(secret)
	if !ok || principal.Admin {
		t.Fatalf("expected non-admin service principal, got %#v, %v", principal, ok)
	}
	for _, grant := range []accessGrant{
		{OwnerType: "service", OwnerID: service.ID, Namespace: ".*"},
		{OwnerType: "service", OwnerID: service.ID, Namespace: adminNamespace},
	} {
		store.state.Grants = []accessGrant{grant}
		if authorizer.CanWrite(principal, adminNamespace) {
			t.Errorf("service grant %#v permitted a reserved namespace mutation", grant)
		}
	}
	store.state.Grants = []accessGrant{{OwnerType: "service", OwnerID: service.ID, Namespace: ".*"}}
	if authorizer.CanWrite(principal, "team") {
		t.Fatal("wildcard strings must not authorize writes")
	}

	internal, ok := authorizer.Authenticate(internalToken)
	if !ok || !internal.Admin || !authorizer.CanWrite(internal, adminNamespace) {
		t.Fatal("internal HTTP principal must be able to manage templates")
	}
}

func TestReaderAndAnonymousGrantPolicies(t *testing.T) {
	grants := []accessGrant{
		{OwnerType: "service", OwnerID: "s", Namespace: "team-a", Role: grantReader},
		{OwnerType: "service", OwnerID: "s", Namespace: "legacy"},
		{OwnerType: anonymousOwner, OwnerID: anonymousOwner, Namespace: "public-a", Role: grantReader},
		{OwnerType: anonymousOwner, OwnerID: anonymousOwner, Namespace: ".*", Role: grantWriter},
	}
	if !canReadNamespace(grants, "service", "s", false, "team-a") || grantMatchesAny(grants, "service", "s", "team-a", true) {
		t.Fatal("reader must not be writer")
	}
	if !grantMatchesAny(grants, "service", "s", "legacy", true) || !canReadNamespace(grants, "service", "s", false, "legacy") {
		t.Fatal("legacy writer lost read/write")
	}
	if !canReadNamespace(grants, "user", "u", false, "public-a") || !canReadNamespace(grants, anonymousOwner, anonymousOwner, false, "public-a") {
		t.Fatal("public grant inheritance")
	}
	if canReadNamespace(grants, anonymousOwner, anonymousOwner, false, "private") || canReadNamespace(grants, anonymousOwner, anonymousOwner, false, adminNamespace) {
		t.Fatal("anonymous bypass")
	}
	if canReadNamespace(grants, "service", "s", false, "not-team-a") {
		t.Fatal("namespace grants must match exactly")
	}
}
