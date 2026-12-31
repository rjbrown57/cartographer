// Package authn defines transport-independent authentication contracts.
// Identity providers verify credentials; Cartographer owns local identity
// mapping, roles, and namespace authorization.
package authn

import (
	"context"
	"errors"
	"strings"
)

// Kind identifies the credential, independently of its transport.
type Kind string

const (
	Bearer   Kind = "bearer"
	Session  Kind = "session"
	Password Kind = "password"
	// BootstrapSession and InternalToken are reserved for trusted server-only
	// flows, never for a pluggable identity provider.
	BootstrapSession Kind = "bootstrap-session"
	InternalToken    Kind = "internal-token"
)

const (
	User    = "user"
	Service = "service"
)

// Credential is the unverified input to a provider. Secret must never be logged
// or persisted in plaintext. Subject is optional (for local password
// authentication it is the internal user ID).
type Credential struct {
	Kind    Kind
	Secret  string
	Subject string
}

// Identity is the result of credential verification. ID is a stable internal
// Cartographer account/service ID, not a raw external claim. An external
// provider must establish the account binding before returning this identity.
// CredentialID is a non-secret key ID or hashed session ID.
type Identity struct {
	Type         string
	ID           string
	CredentialID string
}

// Principal is the verified identity enriched with current local role data.
// It is not a namespace authorization decision.
type Principal struct {
	Type         string
	ID           string
	Name         string
	Admin        bool
	Method       Kind
	CredentialID string
}

var (
	// ErrNotHandled means the provider does not recognize this credential family.
	// Only this result permits another provider to try the credential.
	ErrNotHandled = errors.New("authentication provider does not handle credential")
	// ErrInvalidCredentials includes invalid, expired and revoked credentials.
	ErrInvalidCredentials = errors.New("invalid credentials")
)

// ParseBearer validates the shape of an explicitly supplied authorization
// header. Absence is handled by the transport; a malformed header is never an
// anonymous credential.
func ParseBearer(header string) (string, error) {
	scheme, token, ok := strings.Cut(header, " ")
	token = strings.TrimSpace(token)
	if !ok || !strings.EqualFold(scheme, "bearer") || token == "" || strings.ContainsAny(token, " \t\r\n") {
		return "", ErrInvalidCredentials
	}
	return token, nil
}

// Provider verifies credentials and returns a bound internal identity, never
// administrator privileges or namespace permissions.
type Provider interface {
	Verify(context.Context, Credential) (Identity, error)
}

// PrincipalResolver loads the current local identity and role. In particular,
// it must reject deleted, disabled or expired accounts/services.
type PrincipalResolver interface {
	ResolvePrincipal(context.Context, Identity) (Principal, error)
}

// Authenticator is the shared request-facing authentication contract.
type Authenticator interface {
	Authenticate(context.Context, Credential) (Principal, error)
}

// Chain composes providers and a local resolver at one wiring point. A rejection
// or operational error is terminal; only ErrNotHandled permits fallback.
type Chain struct {
	Providers  []Provider
	Principals PrincipalResolver
}

var _ Authenticator = Chain{}

// Authenticate verifies the credential, resolves current local account data,
// and records the credential method from the caller, not provider claims.
func (c Chain) Authenticate(ctx context.Context, credential Credential) (Principal, error) {
	if credential.Secret == "" || credential.Kind == BootstrapSession || credential.Kind == InternalToken || c.Principals == nil {
		return Principal{}, ErrInvalidCredentials
	}
	for _, provider := range c.Providers {
		if err := ctx.Err(); err != nil {
			return Principal{}, err
		}
		identity, err := provider.Verify(ctx, credential)
		if errors.Is(err, ErrNotHandled) {
			continue
		}
		if err != nil {
			return Principal{}, err
		}
		if err := ctx.Err(); err != nil {
			return Principal{}, err
		}
		if identity.ID == "" || (identity.Type != User && identity.Type != Service) {
			return Principal{}, ErrInvalidCredentials
		}
		principal, err := c.Principals.ResolvePrincipal(ctx, identity)
		if err != nil {
			return Principal{}, err
		}
		if err := ctx.Err(); err != nil {
			return Principal{}, err
		}
		if principal.ID != identity.ID || principal.Type != identity.Type || principal.Type == Service && principal.Admin {
			return Principal{}, ErrInvalidCredentials
		}
		principal.Method = credential.Kind
		principal.CredentialID = identity.CredentialID
		return principal, nil
	}
	return Principal{}, ErrInvalidCredentials
}
