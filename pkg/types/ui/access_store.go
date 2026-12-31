package ui

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"errors"
	"hash/fnv"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	bolt "go.etcd.io/bbolt"
	"golang.org/x/crypto/bcrypt"
)

type accessUser struct {
	ID                string     `json:"id"`
	Username          string     `json:"username"`
	Name              string     `json:"name"`
	Email             string     `json:"email,omitempty"`
	PasswordHash      string     `json:"-"`
	PasswordExpiresAt *time.Time `json:"passwordExpiresAt,omitempty"`
	Admin             bool       `json:"admin"`
}

type storedUser struct {
	accessUser
	PasswordHash string `json:"passwordHash"`
}

type accessGrant struct {
	OwnerType string `json:"ownerType"`
	OwnerID   string `json:"ownerId"`
	Namespace string `json:"namespace"`
	Role      string `json:"role,omitempty"` // empty is a legacy writer grant
}

type accessKey struct {
	ID        string     `json:"id"`
	OwnerType string     `json:"ownerType"`
	OwnerID   string     `json:"ownerId"`
	Name      string     `json:"name"`
	Hash      string     `json:"-"`
	ExpiresAt *time.Time `json:"expiresAt,omitempty"`
	CreatedAt time.Time  `json:"createdAt"`
}

type accessService struct {
	ID        string    `json:"id"`
	Name      string    `json:"name"`
	CreatedAt time.Time `json:"createdAt"`
	Disabled  bool      `json:"disabled,omitempty"`
}

type storedService struct {
	accessService
}

type storedKey struct {
	accessKey
	Hash string `json:"hash"`
}

type accessSession struct {
	Hash      string    `json:"hash"`
	UserID    string    `json:"userId"`
	CreatedAt time.Time `json:"createdAt"`
}

type accessNamespace struct {
	Name      string `json:"name"`
	CreatorID string `json:"creatorId"`
}

type accessAuditEvent struct {
	ID        string    `json:"id"`
	Time      time.Time `json:"time"`
	ActorID   string    `json:"actorId"`
	ActorName string    `json:"actorName"`
	Operation string    `json:"operation"`
	Namespace string    `json:"namespace,omitempty"`
	Target    string    `json:"target,omitempty"`
}

type accessState struct {
	Users      map[string]storedUser      `json:"users"`
	Services   map[string]storedService   `json:"services"`
	Keys       map[string]storedKey       `json:"keys"`
	Sessions   map[string]accessSession   `json:"sessions"`
	Grants     []accessGrant              `json:"grants"`
	Namespaces map[string]accessNamespace `json:"namespaces"`
	Audit      []accessAuditEvent         `json:"audit"`
}

type accessStore struct {
	mu             sync.RWMutex
	db             *bolt.DB
	state          accessState
	namespaceLocks [64]sync.Mutex
}

// lockNamespaceWrite serializes per-namespace writes across both transports.
func (s *accessStore) lockNamespaceWrite(namespace string) func() {
	hash := fnv.New32a()
	_, _ = hash.Write([]byte(namespace))
	lock := &s.namespaceLocks[hash.Sum32()%uint32(len(s.namespaceLocks))]
	lock.Lock()
	return lock.Unlock
}

var accessBucket = []byte("http_access")
var accessStateKey = []byte("state")

// newAccessState initializes all maps so mutations can use them without nil checks.
func newAccessState() accessState {
	return accessState{Users: map[string]storedUser{}, Services: map[string]storedService{}, Keys: map[string]storedKey{}, Sessions: map[string]accessSession{}, Grants: []accessGrant{}, Namespaces: map[string]accessNamespace{}, Audit: []accessAuditEvent{}}
}

// openAccessStore loads HTTP auth state from the existing BoltDB handle.
func openAccessStore(db *bolt.DB) (*accessStore, error) {
	store := &accessStore{db: db, state: newAccessState()}
	if db == nil {
		return store, nil
	}
	if err := store.reload(); err != nil {
		return nil, err
	}
	return store, nil
}

// reload refreshes the access snapshot after an archive import changes the database.
func (s *accessStore) reload() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.reloadLocked()
}

// reloadLocked reads access state while the caller holds the store mutex.
func (s *accessStore) reloadLocked() error {
	if s.db == nil {
		return nil
	}
	var data []byte
	var namespaces []string
	err := s.db.View(func(tx *bolt.Tx) error {
		if bucket := tx.Bucket(accessBucket); bucket != nil {
			data = append([]byte(nil), bucket.Get(accessStateKey)...)
		}
		if bucket := tx.Bucket([]byte("data_store")); bucket != nil {
			if err := bucket.ForEach(func(key, value []byte) error {
				if value == nil {
					namespaces = append(namespaces, string(key))
				}
				return nil
			}); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		return err
	}
	next := newAccessState()
	if len(data) > 0 {
		next = accessState{}
		if err := json.Unmarshal(data, &next); err != nil {
			return err
		}
	}
	if next.Users == nil || next.Keys == nil || next.Sessions == nil || next.Namespaces == nil {
		return errors.New("access state has missing maps")
	}
	if next.Services == nil {
		next.Services = map[string]storedService{}
	}
	if next.Grants == nil {
		next.Grants = []accessGrant{}
	}
	if next.Audit == nil {
		next.Audit = []accessAuditEvent{}
	}
	if registerDataNamespaces(&next, namespaces) {
		if err := s.persist(next); err != nil {
			return err
		}
	}
	s.state = next
	return nil
}

// persist commits a snapshot while the caller holds the store mutex.
func (s *accessStore) persist(next accessState) error {
	if s.db == nil {
		return nil
	}
	data, err := json.Marshal(next)
	if err != nil {
		return err
	}
	return s.db.Update(func(tx *bolt.Tx) error {
		bucket, err := tx.CreateBucketIfNotExists(accessBucket)
		if err != nil {
			return err
		}
		return bucket.Put(accessStateKey, data)
	})
}

// mutateAccessState commits one complete snapshot before exposing a change to readers.
func (s *accessStore) mutateAccessState(change func(*accessState) error) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	data, err := json.Marshal(s.state)
	if err != nil {
		return err
	}
	var next accessState
	if err := json.Unmarshal(data, &next); err != nil {
		return err
	}
	if err := change(&next); err != nil {
		return err
	}
	if err := s.persist(next); err != nil {
		return err
	}
	s.state = next
	return nil
}

// randomCredential creates an unguessable bearer value for sessions and keys.
func randomCredential(prefix string) (string, error) {
	value := make([]byte, 32)
	if _, err := rand.Read(value); err != nil {
		return "", err
	}
	return prefix + base64.RawURLEncoding.EncodeToString(value), nil
}

// credentialHash produces a fixed-length lookup value without storing bearer secrets.
func credentialHash(value string) string {
	sum := sha256.Sum256([]byte(value))
	return hex.EncodeToString(sum[:])
}

// hashPassword validates and hashes a local password for durable storage.
func hashPassword(password string) (string, error) {
	if len(password) < 12 || len(password) > 72 {
		return "", errors.New("password must contain 12 to 72 bytes")
	}
	hash, err := bcrypt.GenerateFromPassword([]byte(password), bcrypt.DefaultCost)
	return string(hash), err
}

// validPassword reports whether a password matches and has not expired.
func validPassword(user storedUser, password string, now time.Time) bool {
	return (user.PasswordExpiresAt == nil || now.Before(*user.PasswordExpiresAt)) && bcrypt.CompareHashAndPassword([]byte(user.PasswordHash), []byte(password)) == nil
}

// activeUser reports whether a user still exists and their current password is valid.
func activeUser(state accessState, id string, now time.Time) (storedUser, bool) {
	user, ok := state.Users[id]
	return user, ok && (user.PasswordExpiresAt == nil || now.Before(*user.PasswordExpiresAt))
}

// usernameExists prevents ambiguous local sign-in identifiers.
func usernameExists(state accessState, username string) bool {
	for _, user := range state.Users {
		if strings.EqualFold(user.Username, username) {
			return true
		}
	}
	return false
}

// sortedUsers returns public account fields in a stable order.
func sortedUsers(state accessState) []accessUser {
	users := make([]accessUser, 0, len(state.Users))
	for _, user := range state.Users {
		users = append(users, user.accessUser)
	}
	slices.SortFunc(users, func(a, b accessUser) int { return strings.Compare(a.Username, b.Username) })
	return users
}

// appendAudit records the verified actor separately from editable note metadata.
func appendAudit(state *accessState, actor accessPrincipal, operation, namespace, target string) {
	state.Audit = append(state.Audit, accessAuditEvent{ID: uuid.NewString(), Time: time.Now().UTC(), ActorID: actor.ID, ActorName: actor.Name, Operation: operation, Namespace: namespace, Target: target})
}
