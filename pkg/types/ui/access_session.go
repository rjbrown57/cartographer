package ui

import "time"

// Browser sessions have a fixed server-side lifetime, including sessions created
// before session expiry was enforced. They are never extended by requests.
const accessSessionTTL = 24 * time.Hour

// sessionActive rejects missing or expired creation timestamps.
func sessionActive(session accessSession, now time.Time) bool {
	return !session.CreatedAt.IsZero() && now.Before(session.CreatedAt.Add(accessSessionTTL))
}

// pruneExpiredAccessSessions removes sessions that cannot authenticate, preventing
// expired rows from accumulating across successful logins.
func pruneExpiredAccessSessions(state *accessState, now time.Time) {
	for hash, session := range state.Sessions {
		if !sessionActive(session, now) {
			delete(state.Sessions, hash)
		}
	}
}
