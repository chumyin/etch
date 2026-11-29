//go:build !js

package appfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestBeingReplaced(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "state.json")
	if err := os.WriteFile(path, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if beingReplaced(path) {
		t.Error("a file that is not being replaced is being replaced")
	}
	sibling := filepath.Join(dir, ".state.json.abcdefgh.tmp")
	if err := os.WriteFile(sibling, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if !beingReplaced(path) {
		t.Error("a file with a temporary sibling is not being replaced")
	}
	if err := os.Remove(sibling); err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(dir, ".other.json.abcdefgh.tmp")
	if err := os.WriteFile(other, []byte("{}"), 0o644); err != nil {
		t.Fatal(err)
	}
	if beingReplaced(path) {
		t.Error("a file with another file's temporary sibling is being replaced")
	}
	if beingReplaced(filepath.Join(dir, "missing.json")) {
		t.Error("a file that is not there is being replaced")
	}
}
