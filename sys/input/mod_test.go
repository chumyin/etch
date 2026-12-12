package input

import (
	"runtime"
	"testing"
)

func TestModPrimaryPlatform(t *testing.T) {
	want := ModCtrl
	if runtime.GOOS == "darwin" || runtime.GOOS == "ios" {
		want = ModSuper
	}
	if ModPrimary != want {
		t.Fatalf("ModPrimary on %s = %v, want %v", runtime.GOOS, ModPrimary, want)
	}
}
