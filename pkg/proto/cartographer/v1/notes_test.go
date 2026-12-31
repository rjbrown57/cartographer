package proto

import (
	"strings"
	"testing"
)

// TestNoteBuilderRejectsMalformedURL ensures a writer cannot terminate the process with a bad URL.
func TestNoteBuilderRejectsMalformedURL(t *testing.T) {
	_, err := NewNoteBuilder().WithId("bad-link").WithURL("http://%").Build()
	if err == nil || !strings.Contains(err.Error(), "invalid note URL") {
		t.Fatalf("expected a URL validation error, got %v", err)
	}
}
