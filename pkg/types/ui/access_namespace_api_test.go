package ui

import (
	"net/http"
	"path/filepath"
	"slices"
	"testing"

	"github.com/gin-gonic/gin"
	"github.com/rjbrown57/cartographer/pkg/types/config"
	bolt "go.etcd.io/bbolt"
)

func TestNamespacePermissionCheckboxes(t *testing.T) {
	gin.SetMode(gin.TestMode)
	manager, err := newAccessManager(&config.WebConfig{}, nil)
	if err != nil {
		t.Fatal(err)
	}
	state := &manager.store.state
	state.Users["admin"] = storedUser{accessUser: accessUser{ID: "admin", Admin: true}}
	state.Users["reader"] = storedUser{accessUser: accessUser{ID: "reader"}}
	state.Services["explorer"] = storedService{accessService: accessService{ID: "explorer"}}
	state.Keys["key"] = storedKey{accessKey: accessKey{ID: "key", OwnerType: "user", OwnerID: "admin"}, Hash: credentialHash("administrator-key")}
	router := gin.New()
	router.POST("/namespaces", manager.requireAccessAdmin(), manager.createAccessNamespace)
	router.PUT("/grants", manager.requireAccessAdmin(), manager.updateNamespaceGrants)
	do := func(method, path, payload string, want int) {
		t.Helper()
		response := accessRequest(router, method, path, payload, nil, "administrator-key")
		if response.Code != want {
			t.Fatalf("%s %s = %d %s; want %d", method, path, response.Code, response.Body.String(), want)
		}
	}
	for _, name := range []string{"empty", "production"} {
		do(http.MethodPost, "/namespaces", `{"namespace":"`+name+`"}`, http.StatusCreated)
	}
	do(http.MethodPost, "/namespaces", `{"namespace":"empty"}`, http.StatusConflict)
	do(http.MethodPost, "/namespaces", `{"namespace":"cartographer-admin"}`, http.StatusBadRequest)
	do(http.MethodPut, "/grants", `{"ownerType":"user","ownerId":"reader","permissions":{"empty":"reader","production":"writer"}}`, http.StatusOK)
	actor := &accessPrincipal{Type: "user", ID: "reader"}
	if manager.canWrite(actor, "empty") || !manager.canWrite(actor, "production") || !manager.canRead(*actor, "empty") {
		t.Fatal("checkbox roles incorrect")
	}
	do(http.MethodPut, "/grants", `{"ownerType":"user","ownerId":"reader","permissions":{"production":"none","missing":"writer"}}`, http.StatusNotFound)
	if !manager.canWrite(actor, "production") {
		t.Fatal("invalid batch partially applied")
	}
	do(http.MethodPut, "/grants", `{"ownerType":"service","ownerId":"explorer","permissions":{"empty":"writer"}}`, http.StatusOK)
	do(http.MethodPut, "/grants", `{"ownerType":"anonymous","ownerId":"anonymous","permissions":{"empty":"reader","production":"writer"}}`, http.StatusForbidden)
	if manager.canRead(accessPrincipal{Type: anonymousOwner, ID: anonymousOwner}, "empty") {
		t.Fatal("invalid anonymous batch partially applied")
	}
	do(http.MethodPut, "/grants", `{"ownerType":"anonymous","ownerId":"anonymous","permissions":{"empty":"reader"}}`, http.StatusOK)
	do(http.MethodPut, "/grants", `{"ownerType":"user","ownerId":"reader","permissions":{"production":"reader"}}`, http.StatusOK)
	if manager.canWrite(actor, "production") || !manager.canRead(*actor, "production") {
		t.Fatal("writer downgrade incorrect")
	}
	do(http.MethodPut, "/grants", `{"ownerType":"user","ownerId":"reader","permissions":{"production":"none"}}`, http.StatusOK)
	if manager.canRead(*actor, "production") {
		t.Fatal("reader revocation failed")
	}
	auth := newGRPCAuthorizerWithStore(manager.store, "")
	if !auth.CanWrite(&GRPCPrincipal{Type: "service", ID: "explorer"}, "empty") || !manager.canRead(accessPrincipal{Type: anonymousOwner, ID: anonymousOwner}, "empty") {
		t.Fatal("other principals modified")
	}
	if len(auth.KnownNamespaces()) != 2 {
		t.Fatal("namespace registry lost entries")
	}
}

func TestExistingAndEmptyNamespacesPersist(t *testing.T) {
	db, err := bolt.Open(filepath.Join(t.TempDir(), "namespaces.db"), 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// A v2 database has data collections but no access registry.
	if err := db.Update(func(tx *bolt.Tx) error {
		data, err := tx.CreateBucket([]byte("data_store"))
		if err != nil {
			return err
		}
		for _, name := range []string{"team-a", "public-docs", adminNamespace} {
			if _, err := data.CreateBucket([]byte(name)); err != nil {
				return err
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	store, err := openAccessStore(db)
	if err != nil {
		t.Fatal(err)
	}
	auth := newGRPCAuthorizerWithStore(store, "")
	if !slices.Contains(auth.KnownNamespaces(), "team-a") || !slices.Contains(auth.KnownNamespaces(), "public-docs") || slices.Contains(auth.KnownNamespaces(), adminNamespace) {
		t.Fatal("existing namespace discovery failed")
	}
	if err := auth.RegisterNamespace("empty"); err != nil {
		t.Fatal(err)
	}
	if err := store.mutateAccessState(func(state *accessState) error {
		state.Grants = append(state.Grants, accessGrant{OwnerType: "service", OwnerID: "explorer", Namespace: "team-a"})
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		data := tx.Bucket([]byte("data_store"))
		if err := data.DeleteBucket([]byte("team-a")); err != nil {
			return err
		}
		_, err := data.CreateBucket([]byte("team-future"))
		return err
	}); err != nil {
		t.Fatal(err)
	}
	reopened, err := openAccessStore(db)
	if err != nil {
		t.Fatal(err)
	}
	auth = newGRPCAuthorizerWithStore(reopened, "")
	explorer := &GRPCPrincipal{Type: "service", ID: "explorer"}
	if !slices.Contains(auth.KnownNamespaces(), "team-a") || !slices.Contains(auth.KnownNamespaces(), "team-future") || !slices.Contains(auth.KnownNamespaces(), "empty") || !auth.CanWrite(explorer, "team-a") || auth.CanWrite(explorer, "team-future") {
		t.Fatal("empty namespace or explicit grant lost on restart")
	}
}
