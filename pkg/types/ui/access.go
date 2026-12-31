package ui

import (
	"bytes"
	"crypto/subtle"
	"encoding/json"
	"errors"
	"hash/fnv"
	"io"
	"net"
	"net/http"
	"regexp"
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
	store          *accessStore
	legacy         *adminAuthenticator
	attemptMu      sync.Mutex
	loginAttempts  map[string]loginAttempt
	namespaceLocks [64]sync.Mutex
}

type loginAttempt struct {
	Failures int
	Until    time.Time
}

type accessSessionResponse struct {
	Admin              bool        `json:"admin"`
	Configured         bool        `json:"configured"`
	Bootstrap          bool        `json:"bootstrap"`
	User               *accessUser `json:"user,omitempty"`
	WriterNamespaces   []string    `json:"writerNamespaces"`
	WriterPatterns     []string    `json:"writerPatterns"`
	CanCreateNamespace bool        `json:"canCreateNamespace"`
	CanManageTemplates bool        `json:"canManageTemplates"`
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
	return &accessManager{store: store, legacy: newAdminAuthenticator(webConfig), loginAttempts: make(map[string]loginAttempt)}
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

// lockNamespaceWrite serializes HTTP mutations of one namespace through a bounded lock table.
func (a *accessManager) lockNamespaceWrite(namespace string) func() {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(namespace))
	lock := &a.namespaceLocks[hash.Sum32()%uint32(len(a.namespaceLocks))]
	lock.Lock()
	return lock.Unlock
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
	if actor == nil {
		return false
	}
	if actor.Admin {
		return true
	}
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	return grantMatchesAny(a.store.state.Grants, actor.Type, actor.ID, namespace)
}

// grantMatches checks an exact namespace or a full regular-expression match.
func grantMatches(grant accessGrant, namespace string) bool {
	if !grant.Regex {
		return grant.Namespace == namespace
	}
	pattern, err := regexp.Compile("^(?:" + grant.Namespace + ")$")
	return err == nil && pattern.MatchString(namespace)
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
		if grant.OwnerType == "user" && grant.OwnerID == actor.ID {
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

// namespaceExists checks the live note index and the HTTP-created namespace registry.
func (a *accessManager) namespaceExists(carto *client.CartographerClient, namespace string) (bool, error) {
	a.store.mu.RLock()
	_, known := a.store.state.Namespaces[namespace]
	a.store.mu.RUnlock()
	if known {
		return true, nil
	}
	if carto == nil {
		return false, nil
	}
	result, err := carto.Client.Get(carto.Ctx, &proto.CartographerGetRequest{Request: &proto.CartographerRequest{}, Type: proto.RequestType_REQUEST_TYPE_NAMESPACE})
	if err != nil {
		return false, err
	}
	return slices.Contains(result.GetResponse().GetMsg(), namespace), nil
}

// requireNoteWriter checks namespace writes before the existing HTTP handler calls gRPC.
func (a *accessManager) requireNoteWriter(carto *client.CartographerClient) gin.HandlerFunc {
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
		newNamespace := false
		if c.Request.Method == http.MethodPost {
			// Hold this namespace through the write and creator grant so another writer sees the result.
			defer a.lockNamespaceWrite(namespace)()
			exists, err := a.namespaceExists(carto, namespace)
			if err != nil {
				c.AbortWithStatus(http.StatusInternalServerError)
				return
			}
			newNamespace = !exists
		}
		if newNamespace {
			if actor.Type != "user" {
				denyAccess(c, actor)
				return
			}
		} else if !a.canWrite(actor, namespace) {
			denyAccess(c, actor)
			return
		}
		c.Set("accessActor", *actor)
		c.Next()
		if c.Writer.Status() < 400 {
			if newNamespace {
				_ = a.store.mutateAccessState(func(state *accessState) error {
					if _, exists := state.Namespaces[namespace]; !exists {
						state.Namespaces[namespace] = accessNamespace{Name: namespace, CreatorID: actor.ID}
						grant := accessGrant{OwnerType: "user", OwnerID: actor.ID, Namespace: namespace}
						if !slices.Contains(state.Grants, grant) {
							state.Grants = append(state.Grants, grant)
						}
					}
					return nil
				})
			}
			a.auditSuccess(c, *actor, "note."+strings.ToLower(c.Request.Method), namespace, target)
		}
	}
}

// requireNamespaceDelete allows the creator with a grant or an instance admin.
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
		a.store.mu.RLock()
		owner := a.store.state.Namespaces[namespace].CreatorID
		a.store.mu.RUnlock()
		if actor == nil || !actor.Admin && !(actor.Type == "user" && actor.ID == owner && a.canWrite(actor, namespace)) {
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
