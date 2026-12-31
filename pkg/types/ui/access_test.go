package ui

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rjbrown57/cartographer/pkg/types/backend"
	"github.com/rjbrown57/cartographer/pkg/types/config"
	bolt "go.etcd.io/bbolt"
)

// TestLoginAttemptBounds keeps anonymous username guesses out of the throttle map.
func TestLoginAttemptBounds(t *testing.T) {
	gin.SetMode(gin.TestMode)
	access, err := newAccessManager(&config.WebConfig{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/login", access.loginAccess)
	for i := 0; i < 25; i++ {
		response := accessRequest(router, http.MethodPost, "/login", fmt.Sprintf(`{"username":"unknown-%d","password":"wrong"}`, i), nil, "")
		if response.Code != http.StatusUnauthorized {
			t.Fatalf("unknown username response: %d", response.Code)
		}
	}
	if len(access.loginAttempts) != 0 {
		t.Fatalf("unknown usernames created %d throttle entries", len(access.loginAttempts))
	}
	hash, err := hashPassword("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	if err := access.store.mutateAccessState(func(state *accessState) error {
		state.Users["known-user"] = storedUser{accessUser: accessUser{ID: "known-user", Username: "known"}, PasswordHash: hash}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	for i := 0; i < 5; i++ {
		if response := accessRequest(router, http.MethodPost, "/login", `{"username":"known","password":"wrong"}`, nil, ""); response.Code != http.StatusUnauthorized {
			t.Fatalf("failed login %d: %d", i, response.Code)
		}
	}
	if response := accessRequest(router, http.MethodPost, "/login", `{"username":"known","password":"wrong"}`, nil, ""); response.Code != http.StatusTooManyRequests {
		t.Fatalf("throttled login: %d", response.Code)
	}
	access.recordLoginAttempt("known-user:192.0.2.1", true)
	for i := 0; i < maxLoginAttemptEntries+1; i++ {
		access.recordLoginAttempt(fmt.Sprintf("known:%d", i), false)
	}
	if len(access.loginAttempts) != maxLoginAttemptEntries || access.loginAllowed("new-account:peer") {
		t.Fatalf("throttle map exceeded its bound: %d", len(access.loginAttempts))
	}
	access.loginAttempts["known:0"] = loginAttempt{Failures: 5, Until: time.Now().Add(-time.Second)}
	if !access.loginAllowed("new-account:peer") {
		t.Fatal("expired throttle entries were not cleared")
	}
}

// TestConcurrentNamespaceCreation allows only the first HTTP writer to create a namespace.
func TestConcurrentNamespaceCreation(t *testing.T) {
	gin.SetMode(gin.TestMode)
	access, err := newAccessManager(&config.WebConfig{Auth: config.AuthConfig{AdminToken: "bootstrap-secret"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/bootstrap", access.bootstrapAccess)
	router.POST("/users", access.requireAccessAdmin(), access.createAccessUser)
	router.POST("/login", access.loginAccess)
	entered := make(chan struct{}, 2)
	release := make(chan struct{})
	var releaseOnce sync.Once
	defer releaseOnce.Do(func() { close(release) })
	router.POST("/notes", access.requireNoteWriter(nil), func(c *gin.Context) {
		entered <- struct{}{}
		<-release
		c.Status(http.StatusCreated)
	})
	admin := accessRequest(router, http.MethodPost, "/bootstrap", `{"token":"bootstrap-secret","username":"root","password":"correct horse battery staple"}`, nil, "")
	adminCookie := admin.Result().Cookies()[1]
	for _, username := range []string{"alice", "bob"} {
		created := accessRequest(router, http.MethodPost, "/users", fmt.Sprintf(`{"username":%q,"password":"another good password"}`, username), adminCookie, "")
		if created.Code != http.StatusCreated {
			t.Fatalf("create %s: %d", username, created.Code)
		}
	}
	alice := accessRequest(router, http.MethodPost, "/login", `{"username":"alice","password":"another good password"}`, nil, "").Result().Cookies()[0]
	bob := accessRequest(router, http.MethodPost, "/login", `{"username":"bob","password":"another good password"}`, nil, "").Result().Cookies()[0]
	first := make(chan *httptest.ResponseRecorder, 1)
	second := make(chan *httptest.ResponseRecorder, 1)
	go func() { first <- accessRequest(router, http.MethodPost, "/notes", `{"namespace":"shared"}`, alice, "") }()
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first writer did not reach note handler")
	}
	started := make(chan struct{})
	go func() {
		close(started)
		second <- accessRequest(router, http.MethodPost, "/notes", `{"namespace":"shared"}`, bob, "")
	}()
	<-started
	select {
	case <-entered:
		t.Fatal("second writer entered the new namespace before the first write committed")
	case <-time.After(100 * time.Millisecond):
	}
	releaseOnce.Do(func() { close(release) })
	if response := <-first; response.Code != http.StatusCreated {
		t.Fatalf("first writer: %d", response.Code)
	}
	if response := <-second; response.Code != http.StatusForbidden {
		t.Fatalf("second writer: %d", response.Code)
	}
}

type testAccessArchive struct{ db *bolt.DB }

// AccessDB supplies the test database to the HTTP router.
func (a testAccessArchive) AccessDB() *bolt.DB { return a.db }

// Export satisfies the archive service contract for access tests.
func (a testAccessArchive) Export(io.Writer) error { return nil }

// Import satisfies the archive service contract for access tests.
func (a testAccessArchive) Import(io.Reader, string) (*backend.ImportResult, error) { return nil, nil }

// accessRequest sends a JSON request with an optional browser cookie or bearer key.
func accessRequest(router *gin.Engine, method, path, payload string, cookie *http.Cookie, bearer string) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(payload))
	if cookie != nil {
		request.AddCookie(cookie)
		request.Header.Set(accessRequestHeader, "1")
	}
	if bearer != "" {
		request.Header.Set("Authorization", "Bearer "+bearer)
	}
	if payload != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

// TestAccessLifecycle covers bootstrap, grants, key revocation, and persisted account state.
func TestAccessLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	path := filepath.Join(t.TempDir(), "cartographer.db")
	db, err := bolt.Open(path, 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	webConfig := &config.WebConfig{Auth: config.AuthConfig{AdminToken: "bootstrap-secret"}}
	router := NewGinServer(nil, webConfig, testAccessArchive{db})
	bootstrap := accessRequest(router, http.MethodPost, "/v1/access/bootstrap", `{"token":"bootstrap-secret","username":"root","name":"Root","password":"correct horse battery staple"}`, nil, "")
	if bootstrap.Code != http.StatusCreated {
		t.Fatalf("bootstrap: %d %s", bootstrap.Code, bootstrap.Body.String())
	}
	adminCookie := bootstrap.Result().Cookies()[1]
	if adminCookie.Name != accessSessionCookie {
		t.Fatalf("unexpected bootstrap cookie: %v", bootstrap.Result().Cookies())
	}
	if response := accessRequest(router, http.MethodPost, "/v1/notes", `{"namespace":"bad-link","id":"malformed","url":"http://%"}`, adminCookie, ""); response.Code != http.StatusBadRequest {
		t.Fatalf("malformed URL response: %d %s", response.Code, response.Body.String())
	}
	if response := accessRequest(router, http.MethodPost, "/v1/admin/session", `{"token":"bootstrap-secret"}`, nil, ""); response.Code != http.StatusForbidden {
		t.Fatalf("bootstrap token still works: %d", response.Code)
	}
	createUser := accessRequest(router, http.MethodPost, "/v1/access/users", `{"username":"alice","name":"Alice","password":"another good password"}`, adminCookie, "")
	if createUser.Code != http.StatusCreated {
		t.Fatalf("create user: %d %s", createUser.Code, createUser.Body.String())
	}
	var user accessUser
	if err := json.Unmarshal(createUser.Body.Bytes(), &user); err != nil {
		t.Fatal(err)
	}
	login := accessRequest(router, http.MethodPost, "/v1/access/session", `{"username":"alice","password":"another good password"}`, nil, "")
	if login.Code != http.StatusOK {
		t.Fatalf("login: %d %s", login.Code, login.Body.String())
	}
	userCookie := login.Result().Cookies()[0]
	if response := accessRequest(router, http.MethodGet, "/v1/admin/export", "", userCookie, ""); response.Code != http.StatusForbidden {
		t.Fatalf("writer accessed export: %d", response.Code)
	}
	grant := accessRequest(router, http.MethodPost, "/v1/access/grants", `{"ownerType":"user","ownerId":"`+user.ID+`","namespace":"team"}`, adminCookie, "")
	if grant.Code != http.StatusCreated {
		t.Fatalf("grant: %d %s", grant.Code, grant.Body.String())
	}
	session := accessRequest(router, http.MethodGet, "/v1/access/session", "", userCookie, "")
	if !strings.Contains(session.Body.String(), `"writerNamespaces":["team"]`) {
		t.Fatalf("missing writer grant: %s", session.Body.String())
	}
	keyResponse := accessRequest(router, http.MethodPost, "/v1/access/keys", `{"name":"alice-cli"}`, userCookie, "")
	if keyResponse.Code != http.StatusCreated {
		t.Fatalf("key issue: %d %s", keyResponse.Code, keyResponse.Body.String())
	}
	var issued struct {
		Key    accessKey `json:"key"`
		Secret string    `json:"secret"`
	}
	if err := json.Unmarshal(keyResponse.Body.Bytes(), &issued); err != nil {
		t.Fatal(err)
	}
	if issued.Secret == "" || issued.Key.Hash != "" {
		t.Fatal("key response exposed no secret or included verifier")
	}
	if response := accessRequest(router, http.MethodGet, "/v1/access/session", "", nil, issued.Secret); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"username":"alice"`) {
		t.Fatalf("key authentication failed: %d %s", response.Code, response.Body.String())
	}
	reset := accessRequest(router, http.MethodPost, "/v1/access/users/"+user.ID+"/password", `{"password":"new stronger password"}`, adminCookie, "")
	if reset.Code != http.StatusOK {
		t.Fatalf("reset: %d %s", reset.Code, reset.Body.String())
	}
	if response := accessRequest(router, http.MethodGet, "/v1/access/state", "", nil, issued.Secret); response.Code != http.StatusUnauthorized {
		t.Fatalf("old key survived reset: %d", response.Code)
	}
	if response := accessRequest(router, http.MethodGet, "/v1/access/session", "", userCookie, ""); !strings.Contains(response.Body.String(), `"admin":false`) || strings.Contains(response.Body.String(), `"username":"alice"`) {
		t.Fatalf("old session survived reset: %s", response.Body.String())
	}
	if response := accessRequest(router, http.MethodDelete, "/v1/access/users/"+bootstrapUserID(t, router, adminCookie), "", adminCookie, ""); response.Code != http.StatusForbidden {
		t.Fatalf("last admin deleted: %d %s", response.Code, response.Body.String())
	}
	expires := time.Now().Add(time.Hour).UTC().Format(time.RFC3339)
	if response := accessRequest(router, http.MethodPost, "/v1/access/users/"+bootstrapUserID(t, router, adminCookie)+"/password", `{"password":"another good password","passwordExpiresAt":"`+expires+`"}`, adminCookie, ""); response.Code != http.StatusForbidden {
		t.Fatalf("last durable admin made temporary: %d %s", response.Code, response.Body.String())
	}
	reopened := NewGinServer(nil, webConfig, testAccessArchive{db})
	if response := accessRequest(reopened, http.MethodPost, "/v1/access/session", `{"username":"alice","password":"new stronger password"}`, nil, ""); response.Code != http.StatusOK {
		t.Fatalf("persisted login: %d %s", response.Code, response.Body.String())
	}
}

// bootstrapUserID finds the persisted initial admin for the last-admin invariant check.
func bootstrapUserID(t *testing.T, router *gin.Engine, cookie *http.Cookie) string {
	t.Helper()
	response := accessRequest(router, http.MethodGet, "/v1/access/state", "", cookie, "")
	var state struct {
		Users []accessUser `json:"users"`
	}
	if err := json.Unmarshal(response.Body.Bytes(), &state); err != nil {
		t.Fatal(err)
	}
	for _, user := range state.Users {
		if user.Admin {
			return user.ID
		}
	}
	t.Fatal("admin not found")
	return ""
}

// TestNamespaceAccess enforces writer grants and creator deletion at the HTTP boundary.
func TestNamespaceAccess(t *testing.T) {
	gin.SetMode(gin.TestMode)
	access, err := newAccessManager(&config.WebConfig{Auth: config.AuthConfig{AdminToken: "bootstrap-secret"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/bootstrap", access.bootstrapAccess)
	router.POST("/users", access.requireAccessAdmin(), access.createAccessUser)
	router.POST("/grants", access.requireAccessAdmin(), access.addAccessGrant)
	router.GET("/can-write", access.getNamespaceWritePermission)
	router.POST("/keys", access.requireSignedIn(), access.issueAccessKey)
	router.POST("/login", access.loginAccess)
	router.POST("/notes", access.requireNoteWriter(nil), func(c *gin.Context) { c.Status(http.StatusCreated) })
	router.DELETE("/namespaces/:namespace", access.requireNamespaceDelete(), func(c *gin.Context) { c.Status(http.StatusNoContent) })
	admin := accessRequest(router, http.MethodPost, "/bootstrap", `{"token":"bootstrap-secret","username":"root","password":"correct horse battery staple"}`, nil, "")
	adminCookie := admin.Result().Cookies()[1]
	for _, username := range []string{"alice", "bob"} {
		response := accessRequest(router, http.MethodPost, "/users", `{"username":"`+username+`","password":"another good password"}`, adminCookie, "")
		if response.Code != http.StatusCreated {
			t.Fatalf("create %s: %d %s", username, response.Code, response.Body.String())
		}
	}
	alice := accessRequest(router, http.MethodPost, "/login", `{"username":"alice","password":"another good password"}`, nil, "").Result().Cookies()[0]
	bob := accessRequest(router, http.MethodPost, "/login", `{"username":"bob","password":"another good password"}`, nil, "").Result().Cookies()[0]
	if response := accessRequest(router, http.MethodPost, "/notes", `{"namespace":"team"}`, nil, ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous write: %d", response.Code)
	}
	request := httptest.NewRequest(http.MethodPost, "/notes", strings.NewReader(`{"namespace":"team"}`))
	request.AddCookie(alice)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	if response.Code != http.StatusForbidden {
		t.Fatalf("missing request verification: %d", response.Code)
	}
	if response := accessRequest(router, http.MethodPost, "/notes", `{"namespace":"team"}`, alice, ""); response.Code != http.StatusCreated {
		t.Fatalf("creator write: %d %s", response.Code, response.Body.String())
	}
	if response := accessRequest(router, http.MethodPost, "/notes", `{"namespace":"team"}`, bob, ""); response.Code != http.StatusForbidden {
		t.Fatalf("ungranted writer: %d", response.Code)
	}
	var bobID string
	for _, user := range access.store.state.Users {
		if user.Username == "bob" {
			bobID = user.ID
		}
	}
	if response := accessRequest(router, http.MethodPost, "/grants", `{"ownerType":"user","ownerId":"`+bobID+`","namespace":"[","regex":true}`, adminCookie, ""); response.Code != http.StatusBadRequest {
		t.Fatalf("invalid regex grant: %d", response.Code)
	}
	if response := accessRequest(router, http.MethodPost, "/grants", `{"ownerType":"user","ownerId":"`+bobID+`","namespace":"team|other-.*","regex":true}`, adminCookie, ""); response.Code != http.StatusCreated {
		t.Fatalf("regex grant: %d %s", response.Code, response.Body.String())
	}
	if response := accessRequest(router, http.MethodPost, "/grants", `{"ownerType":"user","ownerId":"`+bobID+`","namespace":"(?i)team-.*","regex":true}`, adminCookie, ""); response.Code != http.StatusCreated {
		t.Fatalf("Go regex grant: %d %s", response.Code, response.Body.String())
	}
	if response := accessRequest(router, http.MethodPost, "/notes", `{"namespace":"team"}`, bob, ""); response.Code != http.StatusCreated {
		t.Fatalf("regex writer denied: %d", response.Code)
	}
	if response := accessRequest(router, http.MethodGet, "/can-write?namespace=TEAM-OPS", "", bob, ""); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"canWrite":true`) {
		t.Fatalf("server permission check denied Go regex: %d %s", response.Code, response.Body.String())
	}
	if response := accessRequest(router, http.MethodGet, "/can-write?namespace=other-team", "", bob, ""); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"canWrite":true`) {
		t.Fatalf("server permission check denied full regex: %d %s", response.Code, response.Body.String())
	}
	if response := accessRequest(router, http.MethodGet, "/can-write?namespace=team-extra", "", bob, ""); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"canWrite":true`) {
		t.Fatalf("server permission check denied namespace grant: %d %s", response.Code, response.Body.String())
	}
	if response := accessRequest(router, http.MethodGet, "/can-write?namespace=xother-team", "", bob, ""); response.Code != http.StatusOK || !strings.Contains(response.Body.String(), `"canWrite":false`) {
		t.Fatalf("server permission check matched a partial namespace: %d %s", response.Code, response.Body.String())
	}
	if response := accessRequest(router, http.MethodDelete, "/namespaces/team", "", bob, ""); response.Code != http.StatusForbidden {
		t.Fatalf("ungranted namespace delete: %d", response.Code)
	}
	if response := accessRequest(router, http.MethodDelete, "/namespaces/team", "", alice, ""); response.Code != http.StatusNoContent {
		t.Fatalf("creator namespace delete: %d", response.Code)
	}
}

// TestPasswordLifecycle checks self-change, admin reset, and temporary expiry.
func TestPasswordLifecycle(t *testing.T) {
	gin.SetMode(gin.TestMode)
	access, err := newAccessManager(&config.WebConfig{Auth: config.AuthConfig{AdminToken: "bootstrap-secret"}}, nil)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/bootstrap", access.bootstrapAccess)
	router.POST("/users", access.requireAccessAdmin(), access.createAccessUser)
	router.POST("/users/:id/password", access.requireAccessAdmin(), access.resetAccessPassword)
	router.POST("/login", access.loginAccess)
	router.GET("/session", access.getAccessSession)
	router.GET("/state", access.getAccessState)
	router.POST("/password", access.requireSignedIn(), access.changeAccessPassword)
	router.POST("/keys", access.requireSignedIn(), access.issueAccessKey)
	admin := accessRequest(router, http.MethodPost, "/bootstrap", `{"token":"bootstrap-secret","username":"root","password":"correct horse battery staple"}`, nil, "").Result().Cookies()[1]
	created := accessRequest(router, http.MethodPost, "/users", `{"username":"alice","password":"another good password"}`, admin, "")
	var user accessUser
	if err := json.Unmarshal(created.Body.Bytes(), &user); err != nil {
		t.Fatal(err)
	}
	first := accessRequest(router, http.MethodPost, "/login", `{"username":"alice","password":"another good password"}`, nil, "").Result().Cookies()[0]
	second := accessRequest(router, http.MethodPost, "/login", `{"username":"alice","password":"another good password"}`, nil, "").Result().Cookies()[0]
	issued := accessRequest(router, http.MethodPost, "/keys", `{"name":"cli"}`, first, "")
	var key struct {
		Secret string `json:"secret"`
	}
	if err := json.Unmarshal(issued.Body.Bytes(), &key); err != nil {
		t.Fatal(err)
	}
	changed := accessRequest(router, http.MethodPost, "/password", `{"currentPassword":"another good password","password":"my fresh password"}`, first, "")
	if changed.Code != http.StatusOK {
		t.Fatalf("self change: %d %s", changed.Code, changed.Body.String())
	}
	if response := accessRequest(router, http.MethodGet, "/state", "", second, ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("other session survived: %d", response.Code)
	}
	if response := accessRequest(router, http.MethodGet, "/state", "", first, ""); response.Code != http.StatusOK {
		t.Fatalf("current session lost: %d", response.Code)
	}
	if response := accessRequest(router, http.MethodGet, "/state", "", nil, key.Secret); response.Code != http.StatusOK {
		t.Fatalf("personal key lost: %d", response.Code)
	}
	reset := accessRequest(router, http.MethodPost, "/users/"+user.ID+"/password", `{"password":"temporary access password"}`, admin, "")
	if reset.Code != http.StatusOK {
		t.Fatalf("admin reset: %d %s", reset.Code, reset.Body.String())
	}
	if response := accessRequest(router, http.MethodGet, "/state", "", first, ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("session survived reset: %d", response.Code)
	}
	if response := accessRequest(router, http.MethodGet, "/state", "", nil, key.Secret); response.Code != http.StatusUnauthorized {
		t.Fatalf("key survived reset: %d", response.Code)
	}
	temporary := accessRequest(router, http.MethodPost, "/login", `{"username":"alice","password":"temporary access password"}`, nil, "").Result().Cookies()[0]
	err = access.store.mutateAccessState(func(state *accessState) error {
		entry := state.Users[user.ID]
		expiry := time.Now().Add(-time.Minute)
		entry.PasswordExpiresAt = &expiry
		state.Users[user.ID] = entry
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if response := accessRequest(router, http.MethodGet, "/state", "", temporary, ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("expired password left session active: %d", response.Code)
	}
}
