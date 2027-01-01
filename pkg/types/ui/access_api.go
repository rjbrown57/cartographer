package ui

import (
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/rjbrown57/cartographer/pkg/types/authn"
)

type accessUserRequest struct {
	Username          string     `json:"username"`
	Name              string     `json:"name"`
	Email             string     `json:"email"`
	Password          string     `json:"password"`
	PasswordExpiresAt *time.Time `json:"passwordExpiresAt"`
	Admin             bool       `json:"admin"`
}

type accessKeyRequest struct {
	OwnerType string     `json:"ownerType"`
	OwnerID   string     `json:"ownerId"`
	Name      string     `json:"name"`
	ExpiresAt *time.Time `json:"expiresAt"`
}

type accessServiceRequest struct {
	Name string `json:"name"`
}

// accessError maps storage and policy failures to HTTP status codes.
func accessError(c *gin.Context, err error) {
	status := http.StatusBadRequest
	switch {
	case errors.Is(err, errAccessConflict):
		status = http.StatusConflict
	case errors.Is(err, errAccessNotFound):
		status = http.StatusNotFound
	case errors.Is(err, errAccessForbidden):
		status = http.StatusForbidden
	default:
		status = http.StatusInternalServerError
	}
	message := err.Error()
	if status == http.StatusInternalServerError {
		message = "Unable to update access state"
	}
	c.JSON(status, gin.H{"status": status, "message": message})
}

// requireSignedIn protects self-service account and key operations.
func (a *accessManager) requireSignedIn() gin.HandlerFunc {
	return func(c *gin.Context) {
		actor := a.principal(c)
		if actor == nil || actor.Type != "user" {
			denyAccess(c, actor)
			return
		}
		if !safeMutation(c, actor) {
			return
		}
		c.Set("accessActor", *actor)
		c.Next()
	}
}

// currentActor retrieves the principal placed on a protected request.
func currentActor(c *gin.Context) accessPrincipal {
	value, _ := c.Get("accessActor")
	actor, _ := value.(accessPrincipal)
	return actor
}

// sessionResponse returns current browser capabilities for desktop and note views.
func (a *accessManager) sessionResponse(actor *accessPrincipal) accessSessionResponse {
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	response := accessSessionResponse{ReadAuthRequired: !a.disableReadAuth, Admin: actor != nil && actor.Admin, Configured: a.legacy.configured() || len(a.store.state.Users) > 0, Bootstrap: len(a.store.state.Users) == 0 && a.legacy.configured(), PublicReaderNamespaces: []string{}, ReaderNamespaces: []string{}, WriterNamespaces: []string{}}
	for _, grant := range a.store.state.Grants {
		if grant.OwnerType == anonymousOwner && grant.OwnerID == anonymousOwner && grant.Role == grantReader {
			response.PublicReaderNamespaces = append(response.PublicReaderNamespaces, grant.Namespace)
		}
	}
	slices.Sort(response.PublicReaderNamespaces)
	response.AnonymousReadAvailable = len(response.PublicReaderNamespaces) > 0
	if actor == nil {
		return response
	}
	response.CanCreateNamespace = actor.Admin
	if actor.Type == "user" {
		user := a.store.state.Users[actor.ID].accessUser
		response.User = &user
	}
	for _, grant := range a.store.state.Grants {
		if grant.OwnerType == actor.Type && grant.OwnerID == actor.ID {
			if grantAllowsWrite(grant) {
				response.WriterNamespaces = append(response.WriterNamespaces, grant.Namespace)
			} else if grant.Role == grantReader {
				response.ReaderNamespaces = append(response.ReaderNamespaces, grant.Namespace)
			}
		}
	}
	slices.Sort(response.ReaderNamespaces)
	slices.Sort(response.WriterNamespaces)
	response.CanManageTemplates = actor.Admin || actor.Type == "user" && len(response.WriterNamespaces) > 0
	return response
}

// getAccessSession reports login and namespace permissions without exposing secrets.
func (a *accessManager) getAccessSession(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	c.JSON(http.StatusOK, a.sessionResponse(a.principal(c)))
}

// getNamespaceWritePermission reports whether the current browser may write a namespace.
func (a *accessManager) getNamespaceWritePermission(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	namespace := c.Query("namespace")
	if namespace == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Namespace is required"})
		return
	}
	actor := a.principal(c)
	c.JSON(http.StatusOK, gin.H{"canWrite": actor != nil && a.canWrite(actor, namespace)})
}

// setAccessCookie issues an opaque browser-session cookie like the prior admin flow.
func setAccessCookie(c *gin.Context, token string) {
	http.SetCookie(c.Writer, &http.Cookie{Name: accessSessionCookie, Value: token, Path: "/", HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: c.Request.TLS != nil})
}

// clearAccessCookie removes the browser's current session cookie.
func clearAccessCookie(c *gin.Context) {
	http.SetCookie(c.Writer, &http.Cookie{Name: accessSessionCookie, Value: "", Path: "/", MaxAge: -1, HttpOnly: true, SameSite: http.SameSiteLaxMode, Secure: c.Request.TLS != nil})
}

// bootstrapAccess creates the first administrator using the configured admin token.
func (a *accessManager) bootstrapAccess(c *gin.Context) {
	var request struct {
		Token string `json:"token"`
		accessUserRequest
	}
	if err := c.ShouldBindJSON(&request); err != nil || !a.legacy.authenticateAdminToken(request.Token) {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "Invalid bootstrap token"})
		return
	}
	username := strings.TrimSpace(request.Username)
	if username == "" || strings.ContainsAny(username, " \t\r\n") {
		c.JSON(http.StatusBadRequest, gin.H{"message": "A username without spaces is required"})
		return
	}
	hash, err := hashPassword(request.Password)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": err.Error()})
		return
	}
	token, err := randomCredential("")
	if err != nil {
		accessError(c, err)
		return
	}
	user := storedUser{accessUser: accessUser{ID: uuid.NewString(), Username: username, Name: strings.TrimSpace(request.Name), Email: strings.TrimSpace(request.Email), Admin: true}, PasswordHash: hash}
	if user.Name == "" {
		user.Name = username
	}
	err = a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		if len(state.Users) > 0 {
			return errAccessConflict
		}
		state.Users[user.ID] = user
		now := time.Now().UTC()
		pruneExpiredAccessSessions(state, now)
		state.Sessions[credentialHash(token)] = accessSession{Hash: credentialHash(token), UserID: user.ID, CreatedAt: now}
		record(accessPrincipal{Type: "user", ID: user.ID, Name: user.Name, Admin: true}, "access.bootstrap", "", user.ID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	clearAdminCookie(c)
	setAccessCookie(c, token)
	c.JSON(http.StatusCreated, a.sessionResponse(&accessPrincipal{Type: "user", ID: user.ID, Name: user.Name, Admin: true}))
}

// loginAccess exchanges local username and password for an individual session.
func (a *accessManager) loginAccess(c *gin.Context) {
	var request struct{ Username, Password string }
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid login payload"})
		return
	}
	user := a.store.userByUsername(request.Username)
	if user.ID == "" {
		c.JSON(http.StatusUnauthorized, gin.H{"message": "Invalid username or password"})
		return
	}
	attemptKey := loginAttemptKey(c, user.ID)
	if !a.loginAllowed(attemptKey) {
		c.JSON(http.StatusTooManyRequests, gin.H{"message": "Too many sign-in attempts. Try again later."})
		return
	}
	verified, verifyErr := a.authenticator.Authenticate(c.Request.Context(), authn.Credential{Kind: authn.Password, Subject: user.ID, Secret: request.Password})
	if verifyErr != nil || verified.Type != authn.User || verified.ID != user.ID {
		a.recordLoginAttempt(attemptKey, false)
		c.JSON(http.StatusUnauthorized, gin.H{"message": "Invalid username or password"})
		return
	}
	token, err := randomCredential("")
	if err != nil {
		accessError(c, err)
		return
	}
	a.recordLoginAttempt(attemptKey, true)
	err = a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		current, ok := activeUser(*state, user.ID, time.Now())
		if !ok || current.PasswordHash != user.PasswordHash {
			return errAccessForbidden
		}
		now := time.Now().UTC()
		pruneExpiredAccessSessions(state, now)
		state.Sessions[credentialHash(token)] = accessSession{Hash: credentialHash(token), UserID: user.ID, CreatedAt: now}
		user = current
		record(accessPrincipal{Type: "user", ID: user.ID, Name: user.Name}, "access.login", "", user.ID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	setAccessCookie(c, token)
	c.JSON(http.StatusOK, a.sessionResponse(&accessPrincipal{Type: "user", ID: user.ID, Name: user.Name, Admin: user.Admin}))
}

// logoutAccess invalidates only the current browser session.
func (a *accessManager) logoutAccess(c *gin.Context) {
	if cookie, err := c.Cookie(accessSessionCookie); err == nil {
		if err := a.store.mutateAccessState(func(state *accessState) error {
			delete(state.Sessions, credentialHash(cookie))
			return nil
		}); err != nil {
			accessError(c, err)
			return
		}
	}
	clearAccessCookie(c)
	clearAdminCookie(c)
	c.JSON(http.StatusOK, a.sessionResponse(nil))
}

// getAccessState returns administration data or the caller's own keys and grants.
func (a *accessManager) getAccessState(c *gin.Context) {
	c.Header("Cache-Control", "no-store")
	actor := a.principal(c)
	if actor == nil || actor.Type != "user" {
		denyAccess(c, actor)
		return
	}
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	keys := make([]accessKey, 0)
	for _, key := range a.store.state.Keys {
		if actor.Admin || key.OwnerType == "user" && key.OwnerID == actor.ID {
			keys = append(keys, key.accessKey)
		}
	}
	slices.SortFunc(keys, func(a, b accessKey) int { return a.CreatedAt.Compare(b.CreatedAt) })
	response := gin.H{"keys": keys, "grants": a.store.state.Grants, "namespaces": a.store.state.Namespaces}
	if actor.Admin {
		response["users"] = sortedUsers(a.store.state)
		services := make([]accessService, 0, len(a.store.state.Services))
		for _, service := range a.store.state.Services {
			services = append(services, service.accessService)
		}
		response["services"] = services
	} else {
		response["grants"] = slices.Collect(func(yield func(accessGrant) bool) {
			for _, grant := range a.store.state.Grants {
				if grant.OwnerType == "user" && grant.OwnerID == actor.ID && !yield(grant) {
					return
				}
			}
		})
		owned := make(map[string]accessNamespace)
		for name := range a.store.state.Namespaces {
			if a.disableReadAuth || canReadNamespace(a.store.state.Grants, actor.Type, actor.ID, actor.Admin, name) {
				owned[name] = accessNamespace{Name: name}
			}
		}
		response["namespaces"] = owned
	}
	c.JSON(http.StatusOK, response)
}

// changeAccessPassword verifies the current password and revokes other sessions.
func (a *accessManager) changeAccessPassword(c *gin.Context) {
	actor := currentActor(c)
	var request struct{ CurrentPassword, Password string }
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid password payload"})
		return
	}
	hash, err := hashPassword(request.Password)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": err.Error()})
		return
	}
	err = a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		user, ok := state.Users[actor.ID]
		if !ok || !validPassword(user, request.CurrentPassword, time.Now()) {
			return errAccessForbidden
		}
		user.PasswordHash = hash
		user.PasswordExpiresAt = nil
		state.Users[user.ID] = user
		for id, session := range state.Sessions {
			if session.UserID == user.ID && !(actor.Method == authn.Session && id == actor.CredentialID) {
				delete(state.Sessions, id)
			}
		}
		record(actor, "access.password.change", "", actor.ID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// createAccessUser lets an admin add a local account with an optional password expiry.
func (a *accessManager) createAccessUser(c *gin.Context) {
	actor := currentActor(c)
	var request accessUserRequest
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid user payload"})
		return
	}
	request.Username = strings.TrimSpace(request.Username)
	if request.Username == "" || strings.ContainsAny(request.Username, " \t\r\n") || request.PasswordExpiresAt != nil && !request.PasswordExpiresAt.After(time.Now()) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid username or password expiry"})
		return
	}
	hash, err := hashPassword(request.Password)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": err.Error()})
		return
	}
	user := storedUser{accessUser: accessUser{ID: uuid.NewString(), Username: request.Username, Name: strings.TrimSpace(request.Name), Email: strings.TrimSpace(request.Email), PasswordExpiresAt: request.PasswordExpiresAt, Admin: request.Admin}, PasswordHash: hash}
	if user.Name == "" {
		user.Name = user.Username
	}
	err = a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		if usernameExists(*state, user.Username) {
			return errAccessConflict
		}
		state.Users[user.ID] = user
		record(actor, "user.create", "", user.ID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusCreated, user.accessUser)
}

// adminCount counts active administrators before a demotion or deletion.
func adminCount(state accessState) int {
	count := 0
	for _, user := range state.Users {
		if user.Admin {
			count++
		}
	}
	return count
}

// durableAdminCount keeps one administrator whose password will not expire.
func durableAdminCount(state accessState) int {
	count := 0
	for _, user := range state.Users {
		if user.Admin && user.PasswordExpiresAt == nil {
			count++
		}
	}
	return count
}

// updateAccessUser changes a user's profile or admin status while retaining an admin.
func (a *accessManager) updateAccessUser(c *gin.Context) {
	actor := currentActor(c)
	var request struct {
		Name  string `json:"name"`
		Email string `json:"email"`
		Admin bool   `json:"admin"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid user payload"})
		return
	}
	err := a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		user, ok := state.Users[c.Param("id")]
		if !ok {
			return errAccessNotFound
		}
		if user.Admin && !request.Admin && adminCount(*state) <= 1 {
			return errAccessForbidden
		}
		user.Name = strings.TrimSpace(request.Name)
		if user.Name == "" {
			user.Name = user.Username
		}
		user.Email = strings.TrimSpace(request.Email)
		user.Admin = request.Admin
		state.Users[user.ID] = user
		if durableAdminCount(*state) == 0 {
			return errAccessForbidden
		}
		record(actor, "user.update", "", user.ID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// deleteAccessUser removes an account and credentials.
func (a *accessManager) deleteAccessUser(c *gin.Context) {
	actor := currentActor(c)
	err := a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		user, ok := state.Users[c.Param("id")]
		if !ok {
			return errAccessNotFound
		}
		if user.Admin && adminCount(*state) <= 1 {
			return errAccessForbidden
		}
		delete(state.Users, user.ID)
		if durableAdminCount(*state) == 0 {
			return errAccessForbidden
		}
		for id, session := range state.Sessions {
			if session.UserID == user.ID {
				delete(state.Sessions, id)
			}
		}
		for id, key := range state.Keys {
			if key.OwnerType == "user" && key.OwnerID == user.ID {
				delete(state.Keys, id)
			}
		}
		state.Grants = slices.DeleteFunc(state.Grants, func(grant accessGrant) bool { return grant.OwnerType == "user" && grant.OwnerID == user.ID })
		record(actor, "user.delete", "", user.ID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// resetAccessPassword replaces a password and revokes the user's sessions and keys.
func (a *accessManager) resetAccessPassword(c *gin.Context) {
	actor := currentActor(c)
	var request struct {
		Password          string     `json:"password"`
		PasswordExpiresAt *time.Time `json:"passwordExpiresAt"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || request.PasswordExpiresAt != nil && !request.PasswordExpiresAt.After(time.Now()) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid password reset"})
		return
	}
	hash, err := hashPassword(request.Password)
	if err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": err.Error()})
		return
	}
	err = a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		user, ok := state.Users[c.Param("id")]
		if !ok {
			return errAccessNotFound
		}
		user.PasswordHash = hash
		user.PasswordExpiresAt = request.PasswordExpiresAt
		state.Users[user.ID] = user
		if durableAdminCount(*state) == 0 {
			return errAccessForbidden
		}
		for id, session := range state.Sessions {
			if session.UserID == user.ID {
				delete(state.Sessions, id)
			}
		}
		for id, key := range state.Keys {
			if key.OwnerType == "user" && key.OwnerID == user.ID {
				delete(state.Keys, id)
			}
		}
		record(actor, "user.password.reset", "", user.ID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// addAccessGrant gives one principal an explicit grant (and provisions the namespace if new).
func (a *accessManager) addAccessGrant(c *gin.Context) {
	actor := currentActor(c)
	var request struct {
		accessGrant
		Regex bool `json:"regex"`
	}
	if err := c.ShouldBindJSON(&request); err != nil {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid grant"})
		return
	}
	grant := request.accessGrant
	role, ok := normalizeGrantRole(grant.Role)
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid grant role"})
		return
	}
	grant.Role = role
	if request.Regex || !validAccessNamespace(grant.Namespace) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "An explicit namespace name is required; regex grants are no longer supported"})
		return
	}
	err := a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		if err := validateGrantOwner(state, grant.OwnerType, grant.OwnerID, grant.Role); err != nil {
			return err
		}
		if slices.ContainsFunc(state.Grants, func(existing accessGrant) bool {
			normalized, ok := normalizeGrantRole(existing.Role)
			existing.Role = normalized
			return ok && existing == grant
		}) {
			return errAccessConflict
		}
		if _, exists := state.Namespaces[grant.Namespace]; !exists {
			state.Namespaces[grant.Namespace] = accessNamespace{Name: grant.Namespace, CreatorID: actor.ID}
			record(actor, "namespace.create", grant.Namespace, grant.Namespace)
		}
		state.Grants = append(state.Grants, grant)
		record(actor, "grant.add", grant.Namespace, grant.OwnerID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusCreated, grant)
}

// deleteAccessGrant removes one exact namespace writer grant.
func (a *accessManager) deleteAccessGrant(c *gin.Context) {
	actor := currentActor(c)
	ownerType, ownerID, namespace := c.Query("ownerType"), c.Query("ownerId"), c.Query("namespace")
	if c.Query("regex") == "true" || !validAccessNamespace(namespace) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "An explicit namespace name is required"})
		return
	}
	role, ok := normalizeGrantRole(c.Query("role"))
	if !ok {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid grant role"})
		return
	}
	err := a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		before := len(state.Grants)
		state.Grants = slices.DeleteFunc(state.Grants, func(grant accessGrant) bool {
			normalized, valid := normalizeGrantRole(grant.Role)
			return valid && grant.OwnerType == ownerType && grant.OwnerID == ownerID && grant.Namespace == namespace && normalized == role
		})
		if len(state.Grants) == before {
			return errAccessNotFound
		}
		record(actor, "grant.delete", namespace, ownerID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// issueAccessKey gives the caller a personal bearer key.
func (a *accessManager) issueAccessKey(c *gin.Context) {
	actor := currentActor(c)
	var request accessKeyRequest
	if err := c.ShouldBindJSON(&request); err != nil || strings.TrimSpace(request.Name) == "" || request.ExpiresAt != nil && !request.ExpiresAt.After(time.Now()) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid key request"})
		return
	}
	if request.OwnerType == "user" && request.OwnerID == "" {
		request.OwnerID = actor.ID
	}
	if request.OwnerType == "" {
		request.OwnerType, request.OwnerID = "user", actor.ID
	}
	if request.OwnerType != "user" || request.OwnerID != actor.ID {
		c.JSON(http.StatusForbidden, gin.H{"message": "Cannot issue a key for this owner"})
		return
	}
	secret, err := randomCredential("carto_")
	if err != nil {
		accessError(c, err)
		return
	}
	key := storedKey{accessKey: accessKey{ID: uuid.NewString(), OwnerType: request.OwnerType, OwnerID: request.OwnerID, Name: strings.TrimSpace(request.Name), ExpiresAt: request.ExpiresAt, CreatedAt: time.Now().UTC()}, Hash: credentialHash(secret)}
	err = a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		if _, ok := state.Users[key.OwnerID]; !ok {
			return errAccessNotFound
		}
		state.Keys[key.ID] = key
		record(actor, "key.issue", "", key.ID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"key": key.accessKey, "secret": secret})
}

// revokeAccessKey removes one key owned by the caller or any key for an admin.
func (a *accessManager) revokeAccessKey(c *gin.Context) {
	actor := currentActor(c)
	err := a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		key, ok := state.Keys[c.Param("id")]
		if !ok {
			return errAccessNotFound
		}
		if !actor.Admin && !(key.OwnerType == "user" && key.OwnerID == actor.ID) {
			return errAccessForbidden
		}
		delete(state.Keys, key.ID)
		record(actor, "key.revoke", "", key.ID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// revokeAccessUserKeys revokes every personal API key for one account.
func (a *accessManager) revokeAccessUserKeys(c *gin.Context) {
	actor := currentActor(c)
	err := a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		if _, ok := state.Users[c.Param("id")]; !ok {
			return errAccessNotFound
		}
		for id, key := range state.Keys {
			if key.OwnerType == "user" && key.OwnerID == c.Param("id") {
				delete(state.Keys, id)
			}
		}
		record(actor, "key.revoke.all", "", c.Param("id"))
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// listAccessServices returns service principals for administrators.
func (a *accessManager) listAccessServices(c *gin.Context) {
	a.store.mu.RLock()
	defer a.store.mu.RUnlock()
	services := make([]accessService, 0, len(a.store.state.Services))
	for _, service := range a.store.state.Services {
		services = append(services, service.accessService)
	}
	c.JSON(http.StatusOK, gin.H{"services": services})
}

// createAccessService creates a named machine principal.
func (a *accessManager) createAccessService(c *gin.Context) {
	actor := currentActor(c)
	var request accessServiceRequest
	if err := c.ShouldBindJSON(&request); err != nil || strings.TrimSpace(request.Name) == "" {
		c.JSON(http.StatusBadRequest, gin.H{"message": "A service name is required"})
		return
	}
	service := storedService{accessService: accessService{ID: uuid.NewString(), Name: strings.TrimSpace(request.Name), CreatedAt: time.Now().UTC()}}
	err := a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		for _, existing := range state.Services {
			if strings.EqualFold(existing.Name, service.Name) {
				return errAccessConflict
			}
		}
		state.Services[service.ID] = service
		record(actor, "service.create", "", service.ID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusCreated, service.accessService)
}

// deleteAccessService disables a service and revokes every credential it owns.
func (a *accessManager) deleteAccessService(c *gin.Context) {
	actor := currentActor(c)
	id := c.Param("id")
	err := a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		if _, ok := state.Services[id]; !ok {
			return errAccessNotFound
		}
		delete(state.Services, id)
		for keyID, key := range state.Keys {
			if key.OwnerType == "service" && key.OwnerID == id {
				delete(state.Keys, keyID)
			}
		}
		state.Grants = slices.DeleteFunc(state.Grants, func(grant accessGrant) bool { return grant.OwnerType == "service" && grant.OwnerID == id })
		record(actor, "service.delete", "", id)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}

// issueAccessServiceKey issues a show-once credential for a service principal.
func (a *accessManager) issueAccessServiceKey(c *gin.Context) {
	actor := currentActor(c)
	var request struct {
		Name      string     `json:"name"`
		ExpiresAt *time.Time `json:"expiresAt"`
	}
	if err := c.ShouldBindJSON(&request); err != nil || strings.TrimSpace(request.Name) == "" || request.ExpiresAt != nil && !request.ExpiresAt.After(time.Now()) {
		c.JSON(http.StatusBadRequest, gin.H{"message": "Invalid service key request"})
		return
	}
	secret, err := randomCredential("carto_")
	if err != nil {
		accessError(c, err)
		return
	}
	key := storedKey{accessKey: accessKey{ID: uuid.NewString(), OwnerType: "service", OwnerID: c.Param("id"), Name: strings.TrimSpace(request.Name), ExpiresAt: request.ExpiresAt, CreatedAt: time.Now().UTC()}, Hash: credentialHash(secret)}
	err = a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		if _, ok := state.Services[key.OwnerID]; !ok {
			return errAccessNotFound
		}
		state.Keys[key.ID] = key
		record(actor, "service.key.issue", "", key.ID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusCreated, gin.H{"key": key.accessKey, "secret": secret})
}

// revokeAccessServiceKey revokes one credential owned by a service principal.
func (a *accessManager) revokeAccessServiceKey(c *gin.Context) {
	actor := currentActor(c)
	err := a.store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		key, ok := state.Keys[c.Param("keyId")]
		if !ok || key.OwnerType != "service" || key.OwnerID != c.Param("id") {
			return errAccessNotFound
		}
		delete(state.Keys, key.ID)
		record(actor, "service.key.revoke", "", key.ID)
		return nil
	})
	if err != nil {
		accessError(c, err)
		return
	}
	c.JSON(http.StatusOK, gin.H{"status": "ok"})
}
