package ui

import (
	"context"
	"crypto/subtle"
	"strings"

	"github.com/rjbrown57/cartographer/pkg/types/authn"
	"github.com/rjbrown57/cartographer/pkg/types/config"
	bolt "go.etcd.io/bbolt"
)

// GRPCPrincipal is an alias of the shared, verified Cartographer identity.
type GRPCPrincipal = authn.Principal

// GRPCAuthorizer resolves service credentials and applies namespace grants for gRPC.
type GRPCAuthorizer struct {
	store         *accessStore
	authenticator authn.Authenticator
	internalToken string
}

// NewGRPCAuthorizer opens the persisted access state used by gRPC authentication.
func NewGRPCAuthorizer(_ *config.ServerConfig, db *bolt.DB, internalToken ...string) (*GRPCAuthorizer, error) {
	store, err := openAccessStore(db)
	if err != nil {
		return nil, err
	}
	token := ""
	if len(internalToken) > 0 {
		token = internalToken[0]
	}
	return newGRPCAuthorizerWithStore(store, token), nil
}

// newGRPCAuthorizerWithStore builds the shared public provider chain once.
func newGRPCAuthorizerWithStore(store *accessStore, internalToken string) *GRPCAuthorizer {
	return &GRPCAuthorizer{store: store, authenticator: newAuthenticator(store), internalToken: internalToken}
}

// authenticateBearer handles the private server identity and delegates public
// bearer verification to the same provider used by HTTP.
func (a *GRPCAuthorizer) authenticateBearer(ctx context.Context, secret string) (*GRPCPrincipal, bool) {
	if a == nil || a.store == nil || ctx.Err() != nil || strings.TrimSpace(secret) == "" {
		return nil, false
	}
	secret = strings.TrimSpace(secret)
	if a.internalToken != "" && subtle.ConstantTimeCompare([]byte(secret), []byte(a.internalToken)) == 1 {
		return &GRPCPrincipal{ID: "internal", Type: "internal", Name: "HTTP server", Admin: true, Method: authn.InternalToken}, true
	}
	actor, err := a.authenticator.Authenticate(ctx, authn.Credential{Kind: authn.Bearer, Secret: secret})
	if err != nil || (actor.Type != authn.User && actor.Type != authn.Service) {
		return nil, false
	}
	return &actor, true
}

// Authenticate resolves a service key for mutations. Personal keys remain
// read-only on gRPC, regardless of the account's local Writer/Admin grants.
func (a *GRPCAuthorizer) Authenticate(secret string) (*GRPCPrincipal, bool) {
	return a.AuthenticateContext(context.Background(), secret)
}

// AuthenticateContext verifies a mutation credential using the request context.
func (a *GRPCAuthorizer) AuthenticateContext(ctx context.Context, secret string) (*GRPCPrincipal, bool) {
	actor, ok := a.authenticateBearer(ctx, secret)
	if !ok || (actor.Type != authn.Service && actor.Type != "internal") {
		return nil, false
	}
	return actor, true
}

// AuthenticateRead resolves either a service or a personal key.
func (a *GRPCAuthorizer) AuthenticateRead(secret string) (*GRPCPrincipal, bool) {
	return a.authenticateBearer(context.Background(), secret)
}

// ResolveReadPrincipal allows an anonymous caller only if an administrator
// has published at least one namespace explicitly.
func (a *GRPCAuthorizer) ResolveReadPrincipal(secret string) (*GRPCPrincipal, bool) {
	return a.ResolveReadPrincipalContext(context.Background(), secret)
}

// ResolveReadPrincipalContext resolves a read identity with the request context.
func (a *GRPCAuthorizer) ResolveReadPrincipalContext(ctx context.Context, secret string) (*GRPCPrincipal, bool) {
	if secret != "" {
		return a.authenticateBearer(ctx, secret)
	}
	if a == nil || a.store == nil || ctx.Err() != nil {
		return nil, false
	}
	return a.store.anonymousReadPrincipal()
}

// anonymousReadPrincipal resolves the virtual public identity as an authorization
// policy, not a credential provider; both transports apply the same policy.
func (s *accessStore) anonymousReadPrincipal() (*authn.Principal, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	if hasAnonymousReadGrants(s.state.Grants) {
		return &authn.Principal{ID: anonymousOwner, Type: anonymousOwner, Name: "Anonymous"}, true
	}
	return nil, false
}

// CanRead checks the current grants, including writer grants.
func (a *GRPCAuthorizer) CanRead(principal *GRPCPrincipal, namespace string) bool {
	if a == nil || principal == nil {
		return false
	}
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	return canReadNamespace(a.store.state.Grants, principal.Type, principal.ID, principal.Admin, namespace)
}

// ReadableNamespaces filters lists with one snapshot of the current grants.
func (a *GRPCAuthorizer) ReadableNamespaces(principal *GRPCPrincipal, namespaces []string) []string {
	result := make([]string, 0, len(namespaces))
	if a == nil || principal == nil {
		return result
	}
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	for _, ns := range namespaces {
		if ns == adminNamespace && principal.Type != "internal" {
			continue
		}
		if canReadNamespace(a.store.state.Grants, principal.Type, principal.ID, principal.Admin, ns) {
			result = append(result, ns)
		}
	}
	return result
}

// CanWrite reports whether a service may mutate the requested namespace.
func (a *GRPCAuthorizer) CanWrite(principal *GRPCPrincipal, namespace string) bool {
	if a == nil || a.store == nil || principal == nil || (principal.Type != "service" && principal.Type != "internal") {
		return false
	}
	// Only the internal HTTP principal may mutate the reserved template namespace.
	// Service grants must not bypass this restriction.
	if namespace == adminNamespace {
		return principal.Type == "internal"
	}
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	return principal.Admin || grantMatchesAny(a.store.state.Grants, "service", principal.ID, namespace, true)
}

// LockNamespaceWrite coordinates public service writes with HTTP deletion.
// Internal HTTP calls already hold the namespace lock (or write templates),
// so they must not acquire it again.
func (a *GRPCAuthorizer) LockNamespaceWrite(namespace string) func() {
	return a.store.lockNamespaceWrite(namespace)
}

// LogMutation records a successful public gRPC mutation without writing access state.
// Internal HTTP operations are already logged with their actual HTTP actor.
func (a *GRPCAuthorizer) LogMutation(principal *GRPCPrincipal, operation, namespace string) {
	if a == nil || principal == nil || principal.Type == "internal" {
		return
	}
	logAccessEvent(*principal, operation, namespace, "")
}

// A missing role is a writer grant from earlier Cartographer versions.
const (
	anonymousOwner = "anonymous"
	grantReader    = "reader"
	grantWriter    = "writer"
)

func grantAllowsWrite(grant accessGrant) bool { return grant.Role == "" || grant.Role == grantWriter }
func grantAllowsRead(grant accessGrant) bool {
	return grantAllowsWrite(grant) || grant.Role == grantReader
}

func normalizeGrantRole(role string) (string, bool) {
	switch role {
	case "", grantWriter:
		return "", true
	case grantReader:
		return grantReader, true
	default:
		return "", false
	}
}

func canReadNamespace(grants []accessGrant, ownerType, ownerID string, admin bool, namespace string) bool {
	if admin {
		return true
	}
	if namespace == adminNamespace {
		return false
	}
	if publicNamespace(grants, namespace) {
		return true
	}
	if ownerID == "" || ownerType == anonymousOwner {
		return false
	}
	return grantMatchesAny(grants, ownerType, ownerID, namespace, false)
}

func hasAnonymousReadGrants(grants []accessGrant) bool {
	for _, grant := range grants {
		if grant.OwnerType == anonymousOwner && grant.OwnerID == anonymousOwner && grant.Role == grantReader {
			return true
		}
	}
	return false
}

func publicNamespace(grants []accessGrant, namespace string) bool {
	for _, grant := range grants {
		if grant.OwnerType == anonymousOwner && grant.OwnerID == anonymousOwner && grant.Role == grantReader && grantMatches(grant, namespace) {
			return true
		}
	}
	return false
}

// grantMatchesAny checks the requested capability and full namespace match.
func grantMatchesAny(grants []accessGrant, ownerType, ownerID, namespace string, write bool) bool {
	for _, grant := range grants {
		if grant.OwnerType == ownerType && grant.OwnerID == ownerID && grantMatches(grant, namespace) && ((!write && grantAllowsRead(grant)) || (write && grantAllowsWrite(grant))) {
			return true
		}
	}
	return false
}
