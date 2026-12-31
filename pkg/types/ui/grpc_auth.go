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
		return &GRPCPrincipal{ID: "internal", Name: "HTTP server", Admin: true}, true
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
			return &GRPCPrincipal{ID: service.ID, Name: service.Name}, true
		}
	}
	return nil, false
}

// CanWrite reports whether a service may mutate the requested namespace.
func (a *GRPCAuthorizer) CanWrite(principal *GRPCPrincipal, namespace string) bool {
	if a == nil || a.store == nil || principal == nil {
		return false
	}
	// Only the internal HTTP principal may mutate the reserved template namespace.
	// Service grants, including broad regular expressions, must not bypass this restriction.
	if namespace == adminNamespace {
		return principal.Admin
	}
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	return principal.Admin || grantMatchesAny(a.store.state.Grants, "service", principal.ID, namespace)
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

// grantMatchesAny checks service grants using the same policy as HTTP access.
func grantMatchesAny(grants []accessGrant, ownerType, ownerID, namespace string) bool {
	for _, grant := range grants {
		if grant.OwnerType == ownerType && grant.OwnerID == ownerID && grantMatches(grant, namespace) {
			return true
		}
	}
	return false
}
