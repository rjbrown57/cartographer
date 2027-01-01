package ui

import (
	"bytes"
	"encoding/json"
	"fmt"

	"github.com/rjbrown57/cartographer/pkg/types/backend"
)

// ValidateArchiveAccess verifies the access snapshot can be reloaded before a restore commits.
func ValidateArchiveAccess(snapshot *backend.Snapshot) error {
	return visitArchiveAccess(snapshot, false)
}

// SanitizeArchiveAccess strips browser sessions and legacy audit history from an exported or incoming access snapshot.
// This also protects imports of archives produced before sessions were excluded.
func SanitizeArchiveAccess(snapshot *backend.Snapshot) error {
	return visitArchiveAccess(snapshot, true)
}

// visitArchiveAccess validates the reserved access bucket and optionally clears browser sessions.
// Other database buckets remain untouched, and merge imports preserve any existing live access record.
func visitArchiveAccess(snapshot *backend.Snapshot, clearSessions bool) error {
	found := false
	for i := range snapshot.Buckets {
		bucket := &snapshot.Buckets[i]
		if !bytes.Equal(bucket.Name, accessBucket) {
			continue
		}
		if found || len(bucket.Buckets) != 0 || len(bucket.Values) != 1 || !bytes.Equal(bucket.Values[0].Key, accessStateKey) {
			return fmt.Errorf("%w: invalid access bucket", backend.ErrInvalidArchive)
		}
		found = true

		var state accessState
		if err := json.Unmarshal(bucket.Values[0].Value, &state); err != nil {
			return fmt.Errorf("%w: invalid access state JSON", backend.ErrInvalidArchive)
		}
		// Match the live access loader's required maps. Older snapshots may omit
		// services and grants, which reloadLocked initializes on load. Legacy audit data is ignored.
		if state.Users == nil || state.Keys == nil || state.Sessions == nil || state.Namespaces == nil {
			return fmt.Errorf("%w: access state has missing maps", backend.ErrInvalidArchive)
		}
		if clearSessions {
			state.Sessions = map[string]accessSession{}
			data, err := json.Marshal(state)
			if err != nil {
				return fmt.Errorf("%w: invalid access state", backend.ErrInvalidArchive)
			}
			bucket.Values[0].Value = data
		}
	}
	return nil
}
