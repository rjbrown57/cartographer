package ui

import (
	"context"
	"crypto/subtle"
	"strings"
	"time"

	"github.com/rjbrown57/cartographer/pkg/types/authn"
)

// localCredentialProvider implements Cartographer's existing persisted credentials.
// It has no knowledge of Gin, gRPC, namespace permissions or request routing.
type localCredentialProvider struct{ store *accessStore }

var _ authn.Provider = (*localCredentialProvider)(nil)

// newAuthenticator is the single composition point for public providers. The
// same chain is shared by HTTP and gRPC; add a future verified identity provider
// here, not in either transport adapter.
func newAuthenticator(store *accessStore) authn.Authenticator {
	return authn.Chain{Providers: []authn.Provider{&localCredentialProvider{store: store}}, Principals: &localPrincipalResolver{store: store}}
}

// Verify verifies an existing local password, API key or browser session.
func (a *localCredentialProvider) Verify(ctx context.Context, credential authn.Credential) (authn.Identity, error) {
	if err := ctx.Err(); err != nil {
		return authn.Identity{}, err
	}
	if a == nil || a.store == nil || credential.Secret == "" {
		return authn.Identity{}, authn.ErrInvalidCredentials
	}
	switch credential.Kind {
	case authn.Bearer:
		return a.authenticateKey(credential.Secret)
	case authn.Session:
		return a.authenticateSession(credential.Secret)
	case authn.Password:
		return a.authenticatePassword(credential.Subject, credential.Secret)
	default:
		return authn.Identity{}, authn.ErrNotHandled
	}
}

// authenticateKey resolves personal and service bearer keys in one lookup.
func (a *localCredentialProvider) authenticateKey(secret string) (authn.Identity, error) {
	hash := credentialHash(secret)
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	now := time.Now()
	for _, key := range a.store.state.Keys {
		if subtle.ConstantTimeCompare([]byte(key.Hash), []byte(hash)) != 1 {
			continue
		}
		// A recognized key that is expired or disabled cannot fall through to
		// another authentication provider.
		if key.ExpiresAt != nil && !now.Before(*key.ExpiresAt) {
			return authn.Identity{}, authn.ErrInvalidCredentials
		}
		switch key.OwnerType {
		case authn.User:
			if _, ok := activeUser(a.store.state, key.OwnerID, now); ok {
				return authn.Identity{Type: authn.User, ID: key.OwnerID, CredentialID: key.ID}, nil
			}
		case authn.Service:
			if service, ok := a.store.state.Services[key.OwnerID]; ok && !service.Disabled {
				return authn.Identity{Type: authn.Service, ID: service.ID, CredentialID: key.ID}, nil
			}
		}
		return authn.Identity{}, authn.ErrInvalidCredentials
	}
	// Issued Cartographer API keys are reserved to the local provider, even
	// after revocation. Other bearer formats may belong to future providers.
	if strings.HasPrefix(secret, "carto_") {
		return authn.Identity{}, authn.ErrInvalidCredentials
	}
	return authn.Identity{}, authn.ErrNotHandled
}

// authenticateSession validates the current persisted browser session and user.
func (a *localCredentialProvider) authenticateSession(secret string) (authn.Identity, error) {
	hash := credentialHash(secret)
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	now := time.Now()
	if session, ok := a.store.state.Sessions[hash]; ok && sessionActive(session, now) {
		if _, active := activeUser(a.store.state, session.UserID, now); active {
			return authn.Identity{Type: authn.User, ID: session.UserID, CredentialID: hash}, nil
		}
	}
	return authn.Identity{}, authn.ErrInvalidCredentials
}

// authenticatePassword verifies a local password without holding the store lock
// during bcrypt. Session issuance rechecks the password snapshot transactionally.
func (a *localCredentialProvider) authenticatePassword(userID, password string) (authn.Identity, error) {
	a.store.mu.RLock()
	user, ok := a.store.state.Users[userID]
	a.store.mu.RUnlock()
	if !ok || !validPassword(user, password, time.Now()) {
		return authn.Identity{}, authn.ErrInvalidCredentials
	}
	return authn.Identity{Type: authn.User, ID: user.ID}, nil
}

// localPrincipalResolver is the sole source of current identity and admin role
// data. External providers cannot grant administrator rights via token claims.
type localPrincipalResolver struct{ store *accessStore }

var _ authn.PrincipalResolver = (*localPrincipalResolver)(nil)

// ResolvePrincipal maps a verified internal ID to an active local principal.
func (r *localPrincipalResolver) ResolvePrincipal(ctx context.Context, identity authn.Identity) (authn.Principal, error) {
	if err := ctx.Err(); err != nil {
		return authn.Principal{}, err
	}
	r.store.mu.RLock()
	defer r.store.mu.RUnlock()
	switch identity.Type {
	case authn.User:
		if user, ok := activeUser(r.store.state, identity.ID, time.Now()); ok {
			return authn.Principal{Type: authn.User, ID: user.ID, Name: user.Name, Admin: user.Admin}, nil
		}
	case authn.Service:
		if service, ok := r.store.state.Services[identity.ID]; ok && !service.Disabled {
			return authn.Principal{Type: authn.Service, ID: service.ID, Name: service.Name}, nil
		}
	}
	return authn.Principal{}, authn.ErrInvalidCredentials
}

// userByUsername looks up the local account before applying login throttling and
// checking the password. It returns a snapshot for transactional session issuance.
func (s *accessStore) userByUsername(username string) storedUser {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, user := range s.state.Users {
		if strings.EqualFold(user.Username, strings.TrimSpace(username)) {
			return user
		}
	}
	return storedUser{}
}
