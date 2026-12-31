package authn

import (
	"context"
	"errors"
	"testing"
)

type providerFunc func(context.Context, Credential) (Identity, error)

func (f providerFunc) Verify(ctx context.Context, credential Credential) (Identity, error) {
	return f(ctx, credential)
}

type resolverFunc func(context.Context, Identity) (Principal, error)

func (f resolverFunc) ResolvePrincipal(ctx context.Context, identity Identity) (Principal, error) {
	return f(ctx, identity)
}

func TestChainOnlyFallsBackWhenCredentialNotHandled(t *testing.T) {
	for _, tc := range []struct {
		name     string
		first    error
		fallback bool
	}{
		{"unrecognized format", ErrNotHandled, true},
		{"revoked or expired", ErrInvalidCredentials, false},
		{"provider unavailable", errors.New("upstream unavailable"), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			called := false
			chain := Chain{Providers: []Provider{
				providerFunc(func(context.Context, Credential) (Identity, error) { return Identity{}, tc.first }),
				providerFunc(func(context.Context, Credential) (Identity, error) {
					called = true
					return Identity{Type: User, ID: "mapped", CredentialID: "reference"}, nil
				}),
			}, Principals: resolverFunc(func(_ context.Context, identity Identity) (Principal, error) {
				return Principal{Type: identity.Type, ID: identity.ID, Name: "Local account", Admin: true, Method: InternalToken}, nil
			})}
			got, err := chain.Authenticate(context.Background(), Credential{Kind: Bearer, Secret: "token"})
			if tc.fallback {
				if err != nil || !called || got.ID != "mapped" || !got.Admin || got.Method != Bearer || got.CredentialID != "reference" {
					t.Fatalf("identity not resolved: %+v %v", got, err)
				}
			} else if called || !errors.Is(err, tc.first) {
				t.Fatalf("invalid fallback=%t error=%v", called, err)
			}
		})
	}
}

func TestChainRejectsUnmappedOrReservedIdentity(t *testing.T) {
	for _, tc := range []struct {
		name        string
		identity    Identity
		principal   Principal
		resolverErr error
	}{
		{"missing identity", Identity{Type: User}, Principal{}, nil},
		{"internal identity", Identity{Type: "internal", ID: "internal"}, Principal{}, nil},
		{"disabled", Identity{Type: User, ID: "user"}, Principal{}, ErrInvalidCredentials},
		{"mismatched mapping", Identity{Type: User, ID: "user"}, Principal{Type: User, ID: "other"}, nil},
		{"service administrator", Identity{Type: Service, ID: "service"}, Principal{Type: Service, ID: "service", Admin: true}, nil},
	} {
		t.Run(tc.name, func(t *testing.T) {
			chain := Chain{Providers: []Provider{providerFunc(func(context.Context, Credential) (Identity, error) { return tc.identity, nil })}, Principals: resolverFunc(func(context.Context, Identity) (Principal, error) { return tc.principal, tc.resolverErr })}
			if _, err := chain.Authenticate(context.Background(), Credential{Kind: Bearer, Secret: "token"}); !errors.Is(err, ErrInvalidCredentials) {
				t.Fatalf("unexpected result: %v", err)
			}
		})
	}
	chain := Chain{Providers: []Provider{providerFunc(func(context.Context, Credential) (Identity, error) {
		t.Fatal("provider called for reserved/cancelled credential")
		return Identity{}, nil
	})}, Principals: resolverFunc(func(context.Context, Identity) (Principal, error) { return Principal{}, nil })}
	for _, kind := range []Kind{BootstrapSession, InternalToken} {
		if _, err := chain.Authenticate(context.Background(), Credential{Kind: kind, Secret: "token"}); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := chain.Authenticate(ctx, Credential{Kind: Bearer, Secret: "token"}); !errors.Is(err, context.Canceled) {
		t.Fatal(err)
	}
}

func TestParseBearer(t *testing.T) {
	for _, valid := range []string{"Bearer token", "bearer token", "BEARER  token"} {
		if token, err := ParseBearer(valid); err != nil || token != "token" {
			t.Fatalf("invalid parse of %q: %q %v", valid, token, err)
		}
	}
	for _, invalid := range []string{"", "Bearer", "Bearer ", "Basic token", "Bearer token token"} {
		if _, err := ParseBearer(invalid); !errors.Is(err, ErrInvalidCredentials) {
			t.Fatalf("accepted malformed header %q", invalid)
		}
	}
}
