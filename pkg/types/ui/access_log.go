package ui

import (
	"strings"

	"github.com/rjbrown57/cartographer/pkg/log"
)

// accessLogRecorder collects events for a single access state mutation.
// Events are emitted only after the transaction commits and are never persisted.
type accessLogRecorder func(actor accessPrincipal, operation, namespace, target string)

type accessLogEventData struct {
	actor     accessPrincipal
	operation string
	namespace string
	target    string
}

func (s *accessStore) mutateAccessStateLogged(change func(*accessState, accessLogRecorder) error) error {
	var events []accessLogEventData
	err := s.mutateAccessState(func(state *accessState) error {
		return change(state, func(actor accessPrincipal, operation, namespace, target string) {
			events = append(events, accessLogEventData{actor, operation, namespace, target})
		})
	})
	if err != nil {
		return err
	}
	for _, event := range events {
		logAccessEvent(event.actor, event.operation, event.namespace, event.target)
	}
	return nil
}

// Bound user-controlled log fields so a large note identifier or display name
// cannot create an arbitrarily large log entry.
func accessLogField(value string) string {
	const maxBytes = 512
	if len(value) > maxBytes {
		return strings.ToValidUTF8(value[:maxBytes], "") + "…"
	}
	return value
}

// logAccessEvent sends only actor metadata and operation identifiers to the
// normal application logger. Never include credentials, session IDs or note bodies.
func logAccessEvent(actor accessPrincipal, operation, namespace, target string) {
	log.InfoFields("access", map[string]any{
		"operation":  accessLogField(operation),
		"actor_type": accessLogField(actor.Type),
		"actor_id":   accessLogField(actor.ID),
		"actor_name": accessLogField(actor.Name),
		"namespace":  accessLogField(namespace),
		"target":     accessLogField(target),
	})
}
