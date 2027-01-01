package ui

import (
	"bytes"
	"encoding/json"
	"path/filepath"
	"reflect"
	"testing"

	bolt "go.etcd.io/bbolt"
)

func TestLegacyAuditRemovedOnLoad(t *testing.T) {
	db, err := bolt.Open(filepath.Join(t.TempDir(), "access.db"), 0600, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	original := newAccessState()
	original.Users["admin"] = storedUser{accessUser: accessUser{ID: "admin", Admin: true}, PasswordHash: "password-hash"}
	original.Keys["key"] = storedKey{accessKey: accessKey{ID: "key", OwnerType: "user", OwnerID: "admin"}, Hash: "key-hash"}
	original.Namespaces["default"] = accessNamespace{Name: "default", CreatorID: "admin"}
	original.Grants = append(original.Grants, accessGrant{OwnerType: "user", OwnerID: "admin", Namespace: "default", Role: "writer"})
	data, err := json.Marshal(struct {
		accessState
		Audit json.RawMessage `json:"audit"`
	}{original, json.RawMessage(`[{"operation":"access.login","actorId":"legacy-audit-marker"}]`)})
	if err != nil {
		t.Fatal(err)
	}
	if err := db.Update(func(tx *bolt.Tx) error {
		b, err := tx.CreateBucket(accessBucket)
		if err != nil {
			return err
		}
		return b.Put(accessStateKey, data)
	}); err != nil {
		t.Fatal(err)
	}
	store, err := openAccessStore(db)
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(original, store.state) {
		t.Fatal("loading legacy audit data altered durable access settings")
	}
	read := func() []byte {
		t.Helper()
		var snapshot []byte
		if err := db.View(func(tx *bolt.Tx) error {
			snapshot = append([]byte(nil), tx.Bucket(accessBucket).Get(accessStateKey)...)
			return nil
		}); err != nil {
			t.Fatal(err)
		}
		var fields map[string]json.RawMessage
		if err := json.Unmarshal(snapshot, &fields); err != nil {
			t.Fatal(err)
		}
		if _, exists := fields["audit"]; exists || bytes.Contains(snapshot, []byte("legacy-audit-marker")) {
			t.Fatal("legacy audit history remained in the access snapshot")
		}
		return snapshot
	}
	before := read()
	// Emitting repeated access events must not write a BoltDB transaction.
	actor := accessPrincipal{Type: "user", ID: "admin", Name: "Admin", CredentialID: "secret-session-reference"}
	var oldTxID int
	if err := db.View(func(tx *bolt.Tx) error { oldTxID = tx.ID(); return nil }); err != nil {
		t.Fatal(err)
	}
	for range 10 {
		logAccessEvent(actor, "note.post", "default", "note-id")
	}
	var newTxID int
	if err := db.View(func(tx *bolt.Tx) error { newTxID = tx.ID(); return nil }); err != nil {
		t.Fatal(err)
	}
	if newTxID != oldTxID || !bytes.Equal(before, read()) {
		t.Fatal("logging changed the database")
	}
	if err := store.mutateAccessStateLogged(func(state *accessState, record accessLogRecorder) error {
		state.Namespaces["new"] = accessNamespace{Name: "new"}
		record(actor, "namespace.create", "new", "new")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(read(), []byte("namespace.create")) {
		t.Fatal("access mutation persisted an event")
	}
}
