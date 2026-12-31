package ui

import (
	"crypto/subtle"
	"strings"
	"time"

	"github.com/rjbrown57/cartographer/pkg/types/config"
	bolt "go.etcd.io/bbolt"
)

// GRPCPrincipal identifies a service authenticated on the gRPC transport.
type GRPCPrincipal struct {
	ID    string
	Type  string
	Name  string
	Admin bool
}

// GRPCAuthorizer resolves service credentials and applies namespace grants for gRPC.
type GRPCAuthorizer struct {
	store         *accessStore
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
	return &GRPCAuthorizer{store: store, internalToken: token}, nil
}

// Authenticate resolves an opaque service secret without exposing stored secrets.
func (a *GRPCAuthorizer) Authenticate(secret string) (*GRPCPrincipal, bool) {
	if a == nil || a.store == nil || strings.TrimSpace(secret) == "" {
		return nil, false
	}
	if a.internalToken != "" && subtle.ConstantTimeCompare([]byte(secret), []byte(a.internalToken)) == 1 {
		return &GRPCPrincipal{ID: "internal", Type: "internal", Name: "HTTP server", Admin: true}, true
	}
	hash := credentialHash(strings.TrimSpace(secret))
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	for _, key := range a.store.state.Keys {
		if key.Hash != hash || key.OwnerType != "service" || key.ExpiresAt != nil && !time.Now().Before(*key.ExpiresAt) {
			continue
		}
		service, ok := a.store.state.Services[key.OwnerID]
		if ok && !service.Disabled {
			return &GRPCPrincipal{ID: service.ID, Type: "service", Name: service.Name}, true
		}
	}
	return nil, false
}

// AuthenticateRead resolves service or personal keys. Only Authenticate may
// establish a service identity for mutations.
func (a *GRPCAuthorizer) AuthenticateRead(secret string) (*GRPCPrincipal, bool) {
	if principal, ok := a.Authenticate(secret); ok {
		return principal, true
	}
	if a == nil || a.store == nil || strings.TrimSpace(secret) == "" {
		return nil, false
	}
	hash := credentialHash(strings.TrimSpace(secret))
	now := time.Now()
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	for _, key := range a.store.state.Keys {
		if key.OwnerType != "user" || subtle.ConstantTimeCompare([]byte(key.Hash), []byte(hash)) != 1 || key.ExpiresAt != nil && !now.Before(*key.ExpiresAt) {
			continue
		}
		if user, active := activeUser(a.store.state, key.OwnerID, now); active {
			return &GRPCPrincipal{ID: user.ID, Type: "user", Name: user.Name, Admin: user.Admin}, true
		}
	}
	return nil, false
}

// CanRead checks current grants, including writer grants.
// ResolveReadPrincipal allows unauthenticated callers only if the instance has
// explicitly published namespace reader grants for the virtual anonymous owner.
func (a *GRPCAuthorizer) ResolveReadPrincipal(secret string) (*GRPCPrincipal, bool) {
	if secret != "" {
		return a.AuthenticateRead(secret)
	}
	if a == nil || a.store == nil {
		return nil, false
	}
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	if hasAnonymousReadGrants(a.store.state.Grants) {
		return &GRPCPrincipal{ID: anonymousOwner, Type: anonymousOwner, Name: "Anonymous"}, true
	}
	return nil, false
}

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

// AuditMutation records a successful gRPC mutation in the shared access audit trail.
func (a *GRPCAuthorizer) AuditMutation(principal *GRPCPrincipal, operation, namespace string) {
	if a == nil || principal == nil {
		return
	}
	_ = a.store.mutateAccessState(func(state *accessState) error {
		appendAudit(state, accessPrincipal{Type: "service", ID: principal.ID, Name: principal.Name}, operation, namespace, "")
		return nil
	})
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
