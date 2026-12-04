package bootstrap

import (
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/os/stub"
)

func TestBackendOverride(t *testing.T) {
	t.Cleanup(func() { RegisterBackendOverride(nil) })

	if got := resolveBackendOverride(); got != nil {
		t.Fatalf("resolveBackendOverride() = %v, want nil initially", got)
	}

	RegisterBackendOverride(func() driver.Backend { return nil })
	if got := resolveBackendOverride(); got != nil {
		t.Fatalf("resolveBackendOverride() = %v, want nil when factory returns nil", got)
	}

	custom := stub.New()
	RegisterBackendOverride(func() driver.Backend { return custom })
	if got := NewBackend(); got != custom {
		t.Fatalf("NewBackend() = %T (%v), want custom override", got, got)
	}

	RegisterBackendOverride(nil)
	if got := resolveBackendOverride(); got != nil {
		t.Fatalf("resolveBackendOverride() after reset = %v, want nil", got)
	}
	if got := NewBackend(); got == custom {
		t.Fatal("NewBackend() still returned cleared override")
	}
}
