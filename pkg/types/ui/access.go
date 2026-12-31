package ui

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/gin-gonic/gin"
	proto "github.com/rjbrown57/cartographer/pkg/proto/cartographer/v1"
	"github.com/rjbrown57/cartographer/pkg/types/client"
	"github.com/rjbrown57/cartographer/pkg/types/config"
	bolt "go.etcd.io/bbolt"
)

const accessSessionCookie = "cartographer_session"
const accessRequestHeader = "X-Cartographer-Request"
const maxLoginAttemptEntries = 4096

var errAccessConflict = errors.New("access record already exists")
var errAccessNotFound = errors.New("access record not found")
var errAccessForbidden = errors.New("access change is forbidden")

type accessPrincipal struct {
	Type    string
	ID      string
	Name    string
	Admin   bool
	KeyID   string
	Session string
	Legacy  bool
}

type accessManager struct {
	store           *accessStore
	disableReadAuth bool
	legacy          *adminAuthenticator
	attemptMu       sync.Mutex
	loginAttempts   map[string]loginAttempt
}

type loginAttempt struct {
	Failures int
	Until    time.Time
}

type accessSessionResponse struct {
	AnonymousReadAvailable bool        `json:"anonymousReadAvailable"`
	PublicReaderNamespaces []string    `json:"publicReaderNamespaces"`
	ReadAuthRequired       bool        `json:"readAuthRequired"`
	Admin                  bool        `json:"admin"`
	Configured             bool        `json:"configured"`
	Bootstrap              bool        `json:"bootstrap"`
	User                   *accessUser `json:"user,omitempty"`
	ReaderNamespaces       []string    `json:"readerNamespaces"`
	WriterNamespaces       []string    `json:"writerNamespaces"`
	CanCreateNamespace     bool        `json:"canCreateNamespace"`
	CanManageTemplates     bool        `json:"canManageTemplates"`
}

// newAccessManager binds HTTP authentication to persisted access state.
func newAccessManager(webConfig *config.WebConfig, db *bolt.DB) (*accessManager, error) {
	store, err := openAccessStore(db)
	if err != nil {
		return nil, err
	}
	return newAccessManagerWithStore(webConfig, store), nil
}

// newAccessManagerWithStore binds HTTP authentication to the server's shared access store.
func newAccessManagerWithStore(webConfig *config.WebConfig, store *accessStore) *accessManager {
	return &accessManager{store: store, disableReadAuth: webConfig.Auth.DisableReadAuth, legacy: newAdminAuthenticator(webConfig), loginAttempts: make(map[string]loginAttempt)}
}

// pruneLoginAttempts removes elapsed windows while the attempt mutex is held.
func (a *accessManager) pruneLoginAttempts(now time.Time) {
	for key, attempt := range a.loginAttempts {
		if !now.Before(attempt.Until) {
			delete(a.loginAttempts, key)
		}
	}
}

// loginAllowed throttles a known account and peer without unbounded tracking state.
func (a *accessManager) loginAllowed(key string) bool {
	a.attemptMu.Lock()
	defer a.attemptMu.Unlock()
	now := time.Now()
	attempt, exists := a.loginAttempts[key]
	if exists && !now.Before(attempt.Until) {
		delete(a.loginAttempts, key)
		exists = false
	}
	if exists {
		return attempt.Failures < 5
	}
	if len(a.loginAttempts) >= maxLoginAttemptEntries {
		a.pruneLoginAttempts(now)
	}
	return len(a.loginAttempts) < maxLoginAttemptEntries
}

// loginAttemptKey scopes password throttling to a known user ID and direct peer.
func loginAttemptKey(c *gin.Context, userID string) string {
	peer, _, err := net.SplitHostPort(c.Request.RemoteAddr)
	if err != nil {
		peer = c.Request.RemoteAddr
	}
	return userID + ":" + peer
}

// recordLoginAttempt resets a successful login or temporarily blocks failures.
func (a *accessManager) recordLoginAttempt(key string, success bool) {
	a.attemptMu.Lock()
	defer a.attemptMu.Unlock()
	if success {
		delete(a.loginAttempts, key)
		return
	}
	attempt := a.loginAttempts[key]
	now := time.Now()
	if !now.Before(attempt.Until) {
		if _, exists := a.loginAttempts[key]; !exists && len(a.loginAttempts) >= maxLoginAttemptEntries {
			a.pruneLoginAttempts(now)
			if len(a.loginAttempts) >= maxLoginAttemptEntries {
				return
			}
		}
		attempt = loginAttempt{Until: now.Add(15 * time.Minute)}
	}
	attempt.Failures++
	a.loginAttempts[key] = attempt
}

// lockNamespaceWrite coordinates HTTP writes and namespace deletion with
// authenticated gRPC service writes through the shared access store.
func (a *accessManager) lockNamespaceWrite(namespace string) func() {
	return a.store.lockNamespaceWrite(namespace)
}

// hasUsers reports whether bootstrap has already completed.
func (a *accessManager) hasUsers() bool {
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	return len(a.store.state.Users) > 0
}

// principal validates a bearer key or browser cookie against current persisted state.
func (a *accessManager) principal(c *gin.Context) *accessPrincipal {
	header := c.GetHeader("Authorization")
	if header != "" {
		if !strings.HasPrefix(header, "Bearer ") {
			return nil
		}
		hash := credentialHash(strings.TrimPrefix(header, "Bearer "))
		a.store.mu.RLock()
		defer a.store.mu.RUnlock()
		for _, key := range a.store.state.Keys {
			if subtle.ConstantTimeCompare([]byte(key.Hash), []byte(hash)) != 1 || key.ExpiresAt != nil && !time.Now().Before(*key.ExpiresAt) {
				continue
			}
			if key.OwnerType == "user" {
				user, ok := activeUser(a.store.state, key.OwnerID, time.Now())
				if ok {
					return &accessPrincipal{Type: "user", ID: user.ID, Name: user.Name, Admin: user.Admin, KeyID: key.ID}
				}
			}
		}
		return nil
	}
	if cookie, err := c.Cookie(accessSessionCookie); err == nil {
		hash := credentialHash(cookie)
		a.store.mu.RLock()
		defer a.store.mu.RUnlock()
		now := time.Now()
		if session, ok := a.store.state.Sessions[hash]; ok && sessionActive(session, now) {
			if user, active := activeUser(a.store.state, session.UserID, now); active {
				return &accessPrincipal{Type: "user", ID: user.ID, Name: user.Name, Admin: user.Admin, Session: hash}
			}
		}
		return nil
	}
	if !a.hasUsers() && a.legacy.isAdminRequest(c) {
		return &accessPrincipal{Type: "bootstrap", Name: "Bootstrap admin", Admin: true, Legacy: true}
	}
	return nil
}

// canWrite reports whether the caller has an exact namespace grant.
func (a *accessManager) canWrite(actor *accessPrincipal, namespace string) bool {
	if actor == nil || !validAccessNamespace(namespace) {
		return false
	}
	if actor.Admin {
		return true
	}
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	return grantMatchesAny(a.store.state.Grants, actor.Type, actor.ID, namespace, true)
}

// grantMatches checks exact namespace names only.
func grantMatches(grant accessGrant, namespace string) bool {
	return grant.Namespace == namespace
}

// canManageTemplates grants shared template changes to admins and human writers.
func (a *accessManager) canManageTemplates(actor *accessPrincipal) bool {
	if actor == nil {
		return false
	}
	if actor.Admin {
		return true
	}
	if actor.Type != "user" {
		return false
	}
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	for _, grant := range a.store.state.Grants {
		if grant.OwnerType == "user" && grant.OwnerID == actor.ID && grantAllowsWrite(grant) {
			return true
		}
	}
	return false
}

// denyAccess sends an authentication or authorization error for a protected route.
func denyAccess(c *gin.Context, actor *accessPrincipal) {
	status := http.StatusForbidden
	if actor == nil {
		status = http.StatusUnauthorized
	}
	c.AbortWithStatusJSON(status, gin.H{"status": status, "message": "Access denied"})
}

// safeMutation rejects cross-origin cookie requests that lack the app's request header.
func safeMutation(c *gin.Context, actor *accessPrincipal) bool {
	if actor == nil || actor.KeyID != "" || actor.Legacy || c.Request.Method == http.MethodGet {
		return true
	}
	if c.GetHeader(accessRequestHeader) != "1" || c.GetHeader("Sec-Fetch-Site") == "cross-site" {
		c.AbortWithStatusJSON(http.StatusForbidden, gin.H{"status": http.StatusForbidden, "message": "Request verification required"})
		return false
	}
	return true
}

// requireDataReader authenticates HTTP data reads and makes their verified
// principal available to scoped reads. Service keys remain read-only on HTTP.
func (a *accessManager) requireDataReader(allowAnonymous bool) gin.HandlerFunc {
	return func(c *gin.Context) {
		c.Header("Cache-Control", "private, no-store")
		if !a.disableReadAuth {
			actor := a.principal(c)
			if actor == nil {
				header := c.GetHeader("Authorization")
				resolver := GRPCAuthorizer{store: a.store}
				if strings.HasPrefix(header, "Bearer ") {
					if service, ok := resolver.Authenticate(strings.TrimPrefix(header, "Bearer ")); ok {
						actor = &accessPrincipal{Type: "service", ID: service.ID, Name: service.Name}
					}
				}
			}
			if actor == nil && allowAnonymous && c.GetHeader("Authorization") == "" {
				resolver := GRPCAuthorizer{store: a.store}
				if public, ok := resolver.ResolveReadPrincipal(""); ok {
					actor = &accessPrincipal{Type: public.Type, ID: public.ID, Name: public.Name}
				}
			}
			if actor == nil {
				denyAccess(c, nil)
				return
			}
			c.Set("accessActor", *actor)
		}
		c.Next()
	}
}

// canRead applies the same namespace policy as public gRPC. The public-read
// setting intentionally bypasses namespace isolation as well as authentication.
func (a *accessManager) canRead(actor accessPrincipal, namespace string) bool {
	if a.disableReadAuth {
		return true
	}
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	return canReadNamespace(a.store.state.Grants, actor.Type, actor.ID, actor.Admin, namespace)
}

func (a *accessManager) requireNamespaceReader() gin.HandlerFunc {
	return func(c *gin.Context) {
		namespace, err := proto.GetNamespace(c.Query("namespace"))
		if err != nil {
			c.AbortWithStatusJSON(http.StatusBadRequest, gin.H{"message": "Invalid namespace"})
			return
		}
		actor := currentActor(c)
		if !a.canRead(actor, namespace) {
			if actor.Type == anonymousOwner {
				denyAccess(c, nil)
			} else {
				denyAccess(c, &actor)
			}
			return
		}
		c.Next()
	}
}

// requireAccessAdmin protects instance-wide HTTP operations.
func (a *accessManager) requireAccessAdmin() gin.HandlerFunc {
	return func(c *gin.Context) {
		actor := a.principal(c)
		if actor == nil || !actor.Admin {
			denyAccess(c, actor)
			return
		}
		if !safeMutation(c, actor) {
			return
		}
		c.Set("accessActor", *actor)
		c.Next()
		a.auditSuccess(c, *actor, "admin."+strings.ToLower(c.Request.Method), "", c.FullPath())
	}
}

// requireTemplateWriter protects shared template mutations.
func (a *accessManager) requireTemplateWriter() gin.HandlerFunc {
	return func(c *gin.Context) {
		actor := a.principal(c)
		if !a.canManageTemplates(actor) {
			denyAccess(c, actor)
			return
		}
		if !safeMutation(c, actor) {
			return
		}
		c.Set("accessActor", *actor)
		c.Next()
		a.auditSuccess(c, *actor, "template."+strings.ToLower(c.Request.Method), "", c.Param("id"))
	}
}

// requireNoteWriter checks namespace writes before the existing HTTP handler calls gRPC.
func (a *accessManager) requireNoteWriter(_ *client.CartographerClient) gin.HandlerFunc {
	return func(c *gin.Context) {
		actor := a.principal(c)
		if actor == nil {
			denyAccess(c, actor)
			return
		}
		if !safeMutation(c, actor) {
			return
		}
		namespace := c.Query("namespace")
		target := c.Query("id")
		if c.Request.Method == http.MethodPost {
			body, err := io.ReadAll(io.LimitReader(c.Request.Body, 4<<20))
			if err != nil {
				c.AbortWithStatus(http.StatusBadRequest)
				return
			}
			c.Request.Body = io.NopCloser(bytes.NewReader(body))
			var payload struct {
				Namespace string `json:"namespace"`
				ID        string `json:"id"`
			}
			if err := json.Unmarshal(body, &payload); err != nil {
				c.AbortWithStatus(http.StatusBadRequest)
				return
			}
			namespace = payload.Namespace
			target = payload.ID
		}
		var err error
		namespace, err = proto.GetNamespace(namespace)
		if err != nil || namespace == adminNamespace {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		defer a.lockNamespaceWrite(namespace)()
		if !a.canWrite(actor, namespace) {
			denyAccess(c, actor)
			return
		}
		// Administrators can provision a namespace directly or when saving its
		// first note. Non-admins must already have an explicit writer grant.
		if c.Request.Method == http.MethodPost && actor.Admin {
			if err := (&GRPCAuthorizer{store: a.store}).RegisterNamespace(namespace); err != nil {
				accessError(c, err)
				return
			}
		}
		c.Set("accessActor", *actor)
		c.Next()
		if c.Writer.Status() < 400 {
			a.auditSuccess(c, *actor, "note."+strings.ToLower(c.Request.Method), namespace, target)
		}
	}
}

// requireNamespaceDelete allows only an instance admin to remove a namespace.
func (a *accessManager) requireNamespaceDelete() gin.HandlerFunc {
	return func(c *gin.Context) {
		actor := a.principal(c)
		namespace, err := proto.GetNamespace(c.Param("namespace"))
		if err != nil || namespace == adminNamespace {
			c.AbortWithStatus(http.StatusBadRequest)
			return
		}
		// Coordinate deletion with HTTP creation and writes in the same namespace.
		defer a.lockNamespaceWrite(namespace)()
		if actor == nil || !actor.Admin {
			denyAccess(c, actor)
			return
		}
		if !safeMutation(c, actor) {
			return
		}
		c.Set("accessActor", *actor)
		c.Next()
		if c.Writer.Status() < 400 {
			_ = a.store.mutateAccessState(func(state *accessState) error {
				delete(state.Namespaces, namespace)
				state.Grants = slices.DeleteFunc(state.Grants, func(grant accessGrant) bool { return grant.Namespace == namespace })
				appendAudit(state, *actor, "namespace.delete", namespace, namespace)
				return nil
			})
		}
	}
}

// auditSuccess persists successful HTTP changes with a verified actor snapshot.
func (a *accessManager) auditSuccess(c *gin.Context, actor accessPrincipal, operation, namespace, target string) {
	if c.Writer.Status() >= 400 {
		return
	}
	_ = a.store.mutateAccessState(func(state *accessState) error {
		appendAudit(state, actor, operation, namespace, target)
		return nil
	})
}
