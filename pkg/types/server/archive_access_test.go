package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"reflect"
	"strings"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rjbrown57/cartographer/pkg/types/backend"
	"github.com/rjbrown57/cartographer/pkg/types/config"
	"github.com/rjbrown57/cartographer/pkg/types/ui"
	bolt "go.etcd.io/bbolt"
)

// archiveAccessRequest exercises the real HTTP access routes with a browser session cookie.
func archiveAccessRequest(router *gin.Engine, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
	request := httptest.NewRequest(method, path, strings.NewReader(body))
	if body != "" {
		request.Header.Set("Content-Type", "application/json")
	}
	if cookie != nil {
		request.AddCookie(cookie)
		request.Header.Set("X-Cartographer-Request", "1")
	}
	response := httptest.NewRecorder()
	router.ServeHTTP(response, request)
	return response
}

// archiveAccessBootstrap initializes a real persisted user and returns their session.
func archiveAccessBootstrap(t *testing.T, c *CartographerServer, username string) (*gin.Engine, *http.Cookie) {
	t.Helper()
	router := ui.NewGinServer(nil, &config.WebConfig{Auth: config.AuthConfig{AdminToken: "archive-bootstrap"}}, c)
	response := archiveAccessRequest(router, http.MethodPost, "/v1/access/bootstrap", `{"token":"archive-bootstrap","username":"`+username+`","password":"a secure archive password"}`, nil)
	if response.Code != http.StatusCreated {
		t.Fatalf("bootstrap: %d %s", response.Code, response.Body.String())
	}
	for _, cookie := range response.Result().Cookies() {
		if cookie.Name == "cartographer_session" {
			return router, cookie
		}
	}
	t.Fatal("bootstrap did not issue a session")
	return nil, nil
}

// archiveAccessSession checks whether a browser session can still access protected state.
func archiveAccessSession(router *gin.Engine, cookie *http.Cookie) bool {
	response := archiveAccessRequest(router, http.MethodGet, "/v1/access/state", "", cookie)
	return response.Code == http.StatusOK
}

// archiveAccessImport uploads an archive through the real HTTP import route with request verification.
func archiveAccessImport(t *testing.T, router *gin.Engine, mode string, archive []byte, cookie *http.Cookie) *httptest.ResponseRecorder {
	t.Helper()
	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	file, err := writer.CreateFormFile("file", "cartographer.tar")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := io.Copy(file, bytes.NewReader(archive)); err != nil {
		t.Fatal(err)
	}
	if err := writer.Close(); err != nil {
		t.Fatal(err)
	}
	req := httptest.NewRequest(http.MethodPost, "/v1/admin/import?mode="+mode, &body)
	req.Header.Set("Content-Type", writer.FormDataContentType())
	req.Header.Set("X-Cartographer-Request", "1")
	req.AddCookie(cookie)
	response := httptest.NewRecorder()
	router.ServeHTTP(response, req)
	return response
}

// TestArchiveBrowserSessions proves exports omit session hashes and old archives cannot revive them.
func TestArchiveBrowserSessions(t *testing.T) {
	t.Setenv("CARTOGRAPHER_ADMIN_TOKEN", "")
	source := newArchiveServer(t)
	sourceRouter, sourceCookie := archiveAccessBootstrap(t, source, "source-admin")
	// Capture the unsanitized database as an archive produced by an older version.
	raw, err := source.Backend.(backend.ArchiveBackend).Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	// Older development snapshots included both browser sessions and access history.
	for i := range raw.Buckets {
		if string(raw.Buckets[i].Name) != "http_access" {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(raw.Buckets[i].Values[0].Value, &fields); err != nil {
			t.Fatal(err)
		}
		fields["audit"] = json.RawMessage(`[{"operation":"access.login","actorId":"legacy"}]`)
		raw.Buckets[i].Values[0].Value, err = json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
	}
	var legacy bytes.Buffer
	if err := backend.WriteArchive(&legacy, raw); err != nil {
		t.Fatal(err)
	}
	export := archiveAccessRequest(sourceRouter, http.MethodGet, "/v1/admin/export", "", sourceCookie)
	if export.Code != http.StatusOK {
		t.Fatalf("export: %d %s", export.Code, export.Body.String())
	}
	snapshot, err := backend.ReadArchive(bytes.NewReader(export.Body.Bytes()))
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, bucket := range snapshot.Buckets {
		if string(bucket.Name) != "http_access" {
			continue
		}
		var state struct {
			Users    map[string]json.RawMessage
			Sessions map[string]json.RawMessage
		}
		if err := json.Unmarshal(bucket.Values[0].Value, &state); err != nil {
			t.Fatal(err)
		}
		if len(state.Users) != 1 || state.Sessions == nil || len(state.Sessions) != 0 {
			t.Fatalf("exported access configuration has incorrect users or sessions: %+v", state)
		}
		found = true
	}
	if !found || !archiveAccessSession(sourceRouter, sourceCookie) {
		t.Fatal("export omitted durable access configuration or signed out the live user")
	}
	logout := archiveAccessRequest(sourceRouter, http.MethodDelete, "/v1/access/session", "", sourceCookie)
	if logout.Code != http.StatusOK || archiveAccessSession(sourceRouter, sourceCookie) {
		t.Fatal("source session was not revoked after creating the legacy archive")
	}

	for _, mode := range []string{"replace", "merge"} {
		t.Run(mode, func(t *testing.T) {
			target := newArchiveServer(t)
			targetRouter, targetCookie := archiveAccessBootstrap(t, target, "target-admin")
			response := archiveAccessImport(t, targetRouter, mode, legacy.Bytes(), targetCookie)
			if response.Code != http.StatusOK {
				t.Fatalf("import: %d %s", response.Code, response.Body.String())
			}
			if archiveAccessSession(targetRouter, sourceCookie) {
				t.Fatal("import restored an archived session")
			}
			assertNoArchivedAudit(t, target)
			if got := archiveAccessSession(targetRouter, targetCookie); got != (mode == "merge") {
				t.Fatalf("existing session active=%t after %s", got, mode)
			}
			if mode == "replace" {
				login := archiveAccessRequest(targetRouter, http.MethodPost, "/v1/access/session", `{"username":"source-admin","password":"a secure archive password"}`, nil)
				if login.Code != http.StatusOK {
					t.Fatalf("restored user could not sign in again: %d %s", login.Code, login.Body.String())
				}
			}
		})
	}
	// Merge into a database with no access record must also discard archived sessions.
	target := newArchiveServer(t)
	if _, err := target.Import(bytes.NewReader(legacy.Bytes()), "merge"); err != nil {
		t.Fatal(err)
	}
	assertNoArchivedAudit(t, target)
	targetRouter := ui.NewGinServer(nil, &config.WebConfig{}, target)
	if archiveAccessSession(targetRouter, sourceCookie) {
		t.Fatal("merge imported an archived session into an empty access store")
	}
}

// assertNoArchivedAudit checks raw persisted access data after importing a legacy archive.
func assertNoArchivedAudit(t *testing.T, c *CartographerServer) {
	t.Helper()
	snapshot, err := c.Backend.(backend.ArchiveBackend).Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, bucket := range snapshot.Buckets {
		if string(bucket.Name) != "http_access" {
			continue
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(bucket.Values[0].Value, &fields); err != nil {
			t.Fatal(err)
		}
		if _, ok := fields["audit"]; ok {
			t.Fatal("legacy audit history was imported")
		}
		return
	}
	t.Fatal("access configuration missing")
}

// TestImportRejectsMalformedAccessState verifies malformed incoming or staged access data rolls back.
func TestImportRejectsMalformedAccessState(t *testing.T) {
	t.Setenv("CARTOGRAPHER_ADMIN_TOKEN", "")
	source, target := newArchiveServer(t), newArchiveServer(t)
	_, _ = archiveAccessBootstrap(t, source, "source-admin")
	targetRouter, targetCookie := archiveAccessBootstrap(t, target, "target-admin")
	archiveAdd(t, source, "default", "incoming", "incoming")
	archiveAdd(t, target, "default", "existing", "existing")

	before, err := target.Backend.(backend.ArchiveBackend).Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	for _, malformed := range []string{"not json", `{"users":{},"keys":{},"namespaces":{}}`} {
		snapshot, err := source.Backend.(backend.ArchiveBackend).Snapshot()
		if err != nil {
			t.Fatal(err)
		}
		for i := range snapshot.Buckets {
			if string(snapshot.Buckets[i].Name) == "http_access" {
				snapshot.Buckets[i].Values[0].Value = []byte(malformed)
			}
		}
		var archive bytes.Buffer
		if err := backend.WriteArchive(&archive, snapshot); err != nil {
			t.Fatal(err)
		}
		for _, mode := range []string{"replace", "merge"} {
			response := archiveAccessImport(t, targetRouter, mode, archive.Bytes(), targetCookie)
			if response.Code != http.StatusBadRequest {
				t.Fatalf("malformed %s: %d %s", mode, response.Code, response.Body.String())
			}
			after, err := target.Backend.(backend.ArchiveBackend).Snapshot()
			if err != nil || !reflect.DeepEqual(before, after) {
				t.Fatal("failed import changed storage")
			}
			if !archiveAccessSession(targetRouter, targetCookie) || len(target.nsCache.GetNotesByKey("default", []string{"existing"})) != 1 {
				t.Fatal("failed import changed live state")
			}
		}
	}

	// A malformed existing access record that merge keeps should fail in the
	// transactional prepare callback, before notes or derived state are changed.
	if err := target.AccessDB().Update(func(tx *bolt.Tx) error {
		return tx.Bucket([]byte("http_access")).Put([]byte("state"), []byte("broken"))
	}); err != nil {
		t.Fatal(err)
	}
	var archive bytes.Buffer
	if err := source.Export(&archive); err != nil {
		t.Fatal(err)
	}
	before, err = target.Backend.(backend.ArchiveBackend).Snapshot()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := target.Import(&archive, "merge"); !errors.Is(err, backend.ErrInvalidArchive) {
		t.Fatalf("expected invalid staged access data, got %v", err)
	}
	after, err := target.Backend.(backend.ArchiveBackend).Snapshot()
	if err != nil || !reflect.DeepEqual(before, after) || len(target.nsCache.GetNotesByKey("default", []string{"existing"})) != 1 {
		t.Fatal("failed staged validation modified live state")
	}
}
