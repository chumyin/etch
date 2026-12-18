package paths

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"

	"github.com/ekesti/etch/internal/os/host"
)

func TestSetAndGetOverride(t *testing.T) {
	custom := filepath.Join(t.TempDir(), "custom-data")
	Set(UserData, custom)
	t.Cleanup(func() { Set(UserData, "") })

	got, err := Get(UserData)
	if err != nil {
		t.Fatalf("Get(UserData): %v", err)
	}
	if got != custom {
		t.Errorf("Get(UserData) = %q, want %q", got, custom)
	}

	gotHook, err := host.AppPath(host.PathUserData)
	if err != nil {
		t.Fatalf("host.AppPath(userData): %v", err)
	}
	if gotHook != custom {
		t.Errorf("host.AppPath(userData) = %q, want %q", gotHook, custom)
	}

	Set(UserData, "")
	if after, err := Get(UserData); err != nil || after == custom {
		t.Errorf("Get(UserData) after clear = (%q, %v), want non-override", after, err)
	}
}

func TestUnknownPath(t *testing.T) {
	t.Parallel()
	if p, err := Get(Name("bogus")); err == nil || p != "" {
		t.Errorf("Get(bogus) = (%q, %v), want error", p, err)
	}
}

func TestStandardPaths(t *testing.T) {
	origAppName := host.AppName
	host.AppName = func() string { return "EtchPathTest" }
	t.Cleanup(func() { host.AppName = origAppName })

	for _, name := range []Name{Home, AppData, Temp, Exe, Resources, Desktop, Documents, Downloads, Music, Pictures, Videos} {
		p, err := Get(name)
		if err != nil {
			t.Errorf("Get(%q): %v", name, err)
		}
		if p == "" {
			t.Errorf("Get(%q) returned empty path", name)
		}
	}

	if runtime.GOOS == "linux" || runtime.GOOS == "darwin" {
		base := t.TempDir()
		if runtime.GOOS == "linux" {
			t.Setenv("XDG_CONFIG_HOME", base)
			t.Setenv("XDG_CACHE_HOME", base)
		} else {
			t.Setenv("HOME", base)
		}
		for _, name := range []Name{UserData, Cache, Logs} {
			p, err := Get(name)
			if err != nil {
				t.Fatalf("Get(%q): %v", name, err)
			}
			info, err := os.Stat(p)
			if err != nil || !info.IsDir() {
				t.Errorf("Get(%q) = %q did not create directory: %v", name, p, err)
			}
		}
	}
}

func TestResourcesDir(t *testing.T) {
	t.Parallel()
	wd := filepath.Join("/work", "app")
	if got := resourcesDir(filepath.Join("/Applications", "MyApp.app", "Contents", "MacOS", "MyApp"), wd); got != filepath.Join("/Applications", "MyApp.app", "Contents", "Resources") {
		t.Errorf("macOS bundle resourcesDir = %q", got)
	}
	if got := resourcesDir(filepath.Join("/tmp", "go-build12345", "b001", "exe", "main"), wd); got != filepath.Join(wd, "resources") {
		t.Errorf("go-build resourcesDir = %q, want %q", got, filepath.Join(wd, "resources"))
	}
	if got := resourcesDir(filepath.Join("/usr", "local", "bin", "myapp"), wd); got != filepath.Join("/usr", "local", "bin") {
		t.Errorf("plain binary resourcesDir = %q", got)
	}
}

func TestHomeDirErrorPropagated(t *testing.T) {
	if runtime.GOOS != "darwin" && runtime.GOOS != "linux" {
		t.Skip("unix HOME env behavior")
	}
	origHome, hadHome := os.LookupEnv("HOME")
	if err := os.Unsetenv("HOME"); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if hadHome {
			_ = os.Setenv("HOME", origHome)
		}
	})
	if runtime.GOOS == "linux" {
		t.Setenv("XDG_DESKTOP_DIR", "")
		t.Setenv("XDG_CONFIG_HOME", t.TempDir())
	}
	names := []Name{Home, Desktop}
	if runtime.GOOS == "darwin" {
		names = append(names, Logs)
	}
	for _, name := range names {
		if p, err := Get(name); err == nil {
			t.Errorf("Get(%q) with unset HOME = %q, want error", name, p)
		}
	}
}
