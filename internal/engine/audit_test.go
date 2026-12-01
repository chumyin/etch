package engine

import (
	"testing"

	"github.com/ekesti/etch/internal/scene"
)

// AssertAuditParity compares the Harness's live incremental frame against a fresh
// clean full scene built via rebuildFull and rendered with the same backend.
func (h *Harness) AssertAuditParity(t testing.TB, rebuildFull func(*scene.Scene), maxDelta int) {
	t.Helper()
	if err := h.CompareAuditParity(rebuildFull, maxDelta); err != nil {
		t.Fatal(err)
	}
}
