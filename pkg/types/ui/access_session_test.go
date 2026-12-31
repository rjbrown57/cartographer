package ui

import (
	"net/http"
	"path/filepath"
	"testing"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/rjbrown57/cartographer/pkg/types/config"
	bolt "go.etcd.io/bbolt"
)

// TestAccessSessionDeadline verifies fixed expiry, including the legacy zero value.
func TestAccessSessionDeadline(t *testing.T) {
	now := time.Now().UTC()
	for _, tc := range []struct {
		created time.Time
		want    bool
	}{
		{now, true},
		{now.Add(-accessSessionTTL + time.Second), true},
		{now.Add(-accessSessionTTL), false},
		{now.Add(-accessSessionTTL - time.Second), false},
		{time.Time{}, false},
	} {
		if got := sessionActive(accessSession{CreatedAt: tc.created}, now); got != tc.want {
			t.Fatalf("created %v: active = %v, want %v", tc.created, got, tc.want)
		}
	}
}

// TestExpiredAccessSessionsRemainExpired verifies persisted session expiry
// survives reopening the store and successful login prunes expired rows.
func TestExpiredAccessSessionsRemainExpired(t *testing.T) {
	gin.SetMode(gin.TestMode)
	db, err := bolt.Open(filepath.Join(t.TempDir(), "cartographer.db"), 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	webConfig := &config.WebConfig{Auth: config.AuthConfig{AdminToken: "bootstrap-secret"}}
	manager, err := newAccessManager(webConfig, db)
	if err != nil {
		t.Fatal(err)
	}
	router := gin.New()
	router.POST("/bootstrap", manager.bootstrapAccess)
	router.POST("/session", manager.loginAccess)
	router.DELETE("/session", manager.logoutAccess)
	router.GET("/state", manager.getAccessState)

	bootstrap := accessRequest(router, http.MethodPost, "/bootstrap", `{"token":"bootstrap-secret","username":"root","password":"correct horse battery staple"}`, nil, "")
	if bootstrap.Code != http.StatusCreated {
		t.Fatalf("bootstrap failed: %d %s", bootstrap.Code, bootstrap.Body.String())
	}
	admin := bootstrap.Result().Cookies()[1]
	expiredHash := credentialHash(admin.Value)
	legacyCookie := &http.Cookie{Name: accessSessionCookie, Value: "legacy-zero-date"}
	legacyHash := credentialHash(legacyCookie.Value)
	if err := manager.store.mutateAccessState(func(state *accessState) error {
		session := state.Sessions[expiredHash]
		// Simulate a session issued before upgrade.
		session.CreatedAt = time.Now().Add(-accessSessionTTL - time.Hour)
		state.Sessions[expiredHash] = session
		state.Sessions[legacyHash] = accessSession{UserID: session.UserID, Hash: legacyHash}
		return nil
	}); err != nil {
		t.Fatal(err)
	}

	reopened, err := newAccessManager(webConfig, db)
	if err != nil {
		t.Fatal(err)
	}
	router = gin.New()
	router.POST("/session", reopened.loginAccess)
	router.DELETE("/session", reopened.logoutAccess)
	router.GET("/state", reopened.getAccessState)
	for _, cookie := range []*http.Cookie{admin, legacyCookie} {
		if response := accessRequest(router, http.MethodGet, "/state", "", cookie, ""); response.Code != http.StatusUnauthorized {
			t.Fatalf("expired persisted session accepted: %d", response.Code)
		}
	}
	login := accessRequest(router, http.MethodPost, "/session", `{"username":"root","password":"correct horse battery staple"}`, nil, "")
	if login.Code != http.StatusOK {
		t.Fatalf("login failed: %d %s", login.Code, login.Body.String())
	}
	fresh := login.Result().Cookies()[0]
	if response := accessRequest(router, http.MethodGet, "/state", "", fresh, ""); response.Code != http.StatusOK {
		t.Fatalf("fresh session rejected: %d", response.Code)
	}
	checkStore, err := openAccessStore(db)
	if err != nil {
		t.Fatal(err)
	}
	if len(checkStore.state.Sessions) != 1 {
		t.Fatalf("expected exactly one active persisted session, got %d", len(checkStore.state.Sessions))
	}
	if _, ok := checkStore.state.Sessions[credentialHash(fresh.Value)]; !ok {
		t.Fatal("fresh session missing from persisted state")
	}
	if response := accessRequest(router, http.MethodDelete, "/session", "", fresh, ""); response.Code != http.StatusOK {
		t.Fatalf("logout failed: %d", response.Code)
	}
	if response := accessRequest(router, http.MethodGet, "/state", "", fresh, ""); response.Code != http.StatusUnauthorized {
		t.Fatalf("logged-out session accepted: %d", response.Code)
	}
}
