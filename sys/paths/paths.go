// Package paths resolves well-known user and application directories.
package paths

import (
	"bufio"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync"

	"github.com/ekesti/etch/internal/os/bootstrap"
	"github.com/ekesti/etch/internal/os/host"
)

// Name identifies a well-known directory for Get and Set.
type Name string

// Well-known directories.
const (
	Home Name = "home"
	// AppData is the per-user application data directory:
	// ~/Library/Application Support, $XDG_CONFIG_HOME or %AppData%.
	AppData Name = "appData"
	// UserData is AppData joined with the application name. It is
	// created on first use.
	UserData Name = "userData"
	// Data is the per-user persistent application data directory:
	// ~/Library/Application Support/<app> on macOS, $XDG_DATA_HOME/<app>
	// (or ~/.local/share/<app>) on Linux, and %LocalAppData%\<app> (or
	// %AppData%\<app>) on Windows. It is created on first use.
	Data Name = "data"
	// Cache is the per-user cache directory of this application. It is
	// created on first use.
	Cache Name = "cache"
	// Logs is where the application should write logs. It is created on
	// first use.
	Logs Name = "logs"
	// Resources is the directory of the bundled resource files shipped
	// with the app: Contents/Resources in a macOS app bundle and the
	// executable's directory elsewhere. Under `go run` and `go test`, whose
	// executables are temporary, it is the resources directory in the
	// working directory.
	Resources Name = "resources"
	Temp      Name = "temp"
	Exe       Name = "exe"
	Desktop   Name = "desktop"
	Documents Name = "documents"
	Downloads Name = "downloads"
	Music     Name = "music"
	Pictures  Name = "pictures"
	Videos    Name = "videos"
)

var (
	mu        sync.Mutex
	overrides map[Name]string
)

func init() {
	host.AppPath = func(name string) (string, error) { return Get(Name(name)) }
}

func appName() string {
	if host.AppName != nil {
		if name := host.AppName(); name != "" {
			return name
		}
	}
	if len(os.Args) > 0 && os.Args[0] != "" {
		return filepath.Base(os.Args[0])
	}
	return "etch"
}

// Get returns a well-known directory, for example where to store user data:
//
//	dir, err := paths.Get(paths.UserData)
func Get(name Name) (string, error) {
	mu.Lock()
	override := overrides[name]
	mu.Unlock()
	if override != "" {
		if createsDirOnGet(name) {
			if err := os.MkdirAll(override, 0o755); err != nil {
				return "", err
			}
		}
		return override, nil
	}
	p, create, err := defaultPath(name)
	if err != nil {
		return "", err
	}
	if create {
		if err := os.MkdirAll(p, 0o755); err != nil {
			return "", err
		}
	}
	return p, nil
}

func createsDirOnGet(name Name) bool {
	switch name {
	case UserData, Data, Cache, Logs:
		return true
	}
	return false
}

// Set overrides a directory returned by Get. An empty path clears the override.
func Set(name Name, path string) {
	mu.Lock()
	if path == "" {
		delete(overrides, name)
	} else {
		if overrides == nil {
			overrides = map[Name]string{}
		}
		overrides[name] = path
	}
	mu.Unlock()
}

func defaultPath(name Name) (path string, create bool, err error) {
	home, _ := os.UserHomeDir()
	switch name {
	case Home:
		return home, false, nil
	case AppData:
		dir, err := os.UserConfigDir()
		return dir, false, err
	case UserData:
		dir, err := os.UserConfigDir()
		return filepath.Join(dir, appName()), true, err
	case Data:
		dir, err := userDataBaseDir(home)
		return filepath.Join(dir, appName()), true, err
	case Cache:
		dir, err := os.UserCacheDir()
		return filepath.Join(dir, appName()), true, err
	case Logs:
		if runtime.GOOS == "darwin" {
			return filepath.Join(home, "Library", "Logs", appName()), true, nil
		}
		dir, err := os.UserConfigDir()
		return filepath.Join(dir, appName(), "logs"), true, err
	case Temp:
		return os.TempDir(), false, nil
	case Resources:
		if runtime.GOOS == "android" {
			// The APK's assets, which are no files, copied by the host.
			return os.Getenv("ETCH_RESOURCES"), false, nil
		}
		exe, err := os.Executable()
		if err != nil {
			return "", false, err
		}
		wd, err := os.Getwd()
		return resourcesDir(exe, wd), false, err
	case Exe:
		exe, err := os.Executable()
		return exe, false, err
	case Desktop, Documents, Downloads, Music, Pictures, Videos:
		return userDir(home, name), false, nil
	}
	return "", false, fmt.Errorf("etch: unknown path %q", name)
}

func userDataBaseDir(home string) (string, error) {
	switch runtime.GOOS {
	case "linux", "freebsd", "openbsd", "netbsd", "dragonfly", "solaris", "illumos":
		if dir := os.Getenv("XDG_DATA_HOME"); dir != "" {
			return dir, nil
		}
		if home == "" {
			return "", fmt.Errorf("etch: neither $XDG_DATA_HOME nor $HOME is defined")
		}
		return filepath.Join(home, ".local", "share"), nil
	case "windows":
		if dir := os.Getenv("LOCALAPPDATA"); dir != "" {
			return dir, nil
		}
		return os.UserConfigDir()
	default:
		return os.UserConfigDir()
	}
}

// resourcesDir returns the resource directory of the executable exe, given
// the working directory wd.
func resourcesDir(exe, wd string) string {
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	dir := filepath.Dir(exe)
	if filepath.Base(dir) == "MacOS" && filepath.Base(filepath.Dir(dir)) == "Contents" {
		return filepath.Join(filepath.Dir(dir), "Resources")
	}
	if goBuildTemp(dir) {
		return filepath.Join(wd, "resources")
	}
	return dir
}

// goBuildTemp reports whether dir, an executable's, is where go run and go
// test build: $WORK/b001/exe and $WORK/b001, where $WORK is a temporary
// go-build directory.
func goBuildTemp(dir string) bool {
	for d, i := dir, 0; i < 3; d, i = filepath.Dir(d), i+1 {
		if strings.HasPrefix(filepath.Base(d), "go-build") {
			return true
		}
	}
	return false
}

// userDir resolves the user's standard folders: the known folders of
// Windows, wherever the user or their administrator moved them (OneDrive
// among them), and on Linux the XDG user dirs, from the environment or
// their configuration.
func userDir(home string, name Name) string {
	if dir := bootstrap.KnownFolder(string(name)); dir != "" {
		return dir
	}
	folder := userFolderName(name)
	if runtime.GOOS == "linux" {
		key := xdgUserDirKey(name)
		if v := os.Getenv(key); v != "" {
			return strings.Replace(v, "$HOME", home, 1)
		}
		config, err := os.UserConfigDir()
		if err == nil {
			if f, err := os.Open(filepath.Join(config, "user-dirs.dirs")); err == nil {
				defer f.Close()
				s := bufio.NewScanner(f)
				for s.Scan() {
					k, v, ok := strings.Cut(strings.TrimSpace(s.Text()), "=")
					if ok && k == key {
						v = strings.Trim(v, `"`)
						return strings.Replace(v, "$HOME", home, 1)
					}
				}
			}
		}
	}
	return filepath.Join(home, folder)
}

func userFolderName(name Name) string {
	switch name {
	case Desktop:
		return "Desktop"
	case Documents:
		return "Documents"
	case Downloads:
		return "Downloads"
	case Music:
		return "Music"
	case Pictures:
		return "Pictures"
	case Videos:
		if runtime.GOOS == "darwin" {
			return "Movies"
		}
		return "Videos"
	default:
		return ""
	}
}

func xdgUserDirKey(name Name) string {
	switch name {
	case Desktop:
		return "XDG_DESKTOP_DIR"
	case Documents:
		return "XDG_DOCUMENTS_DIR"
	case Downloads:
		return "XDG_DOWNLOAD_DIR"
	case Music:
		return "XDG_MUSIC_DIR"
	case Pictures:
		return "XDG_PICTURES_DIR"
	case Videos:
		return "XDG_VIDEOS_DIR"
	default:
		return ""
	}
}
