//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strings"
)

const defaultAppsSection = "[Default Applications]"

// SetOpenAtLogin creates or removes an XDG autostart .desktop entry for the app.
func SetOpenAtLogin(open bool, id, name, arg string) error {
	p := autostartPath(id)
	if p == "" {
		return fmt.Errorf("etch: cannot determine XDG config directory")
	}
	if !open {
		if err := os.Remove(p); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return err
		}
		return nil
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	execLine := execArg(exe)
	if arg != "" {
		execLine += " " + execArg(arg)
	}
	if name == "" {
		name = filepath.Base(exe)
	}
	body := fmt.Sprintf("[Desktop Entry]\nType=Application\nName=%s\nExec=%s\nX-GNOME-Autostart-enabled=true\n", entryString(name), execLine)
	return writeFileAtomic(p, []byte(body))
}

// OpenAtLogin reports whether an XDG autostart .desktop entry exists for id.
func OpenAtLogin(id string) bool {
	p := autostartPath(id)
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

func autostartPath(id string) string {
	cfg := xdgDir("XDG_CONFIG_HOME", ".config")
	if cfg == "" {
		return ""
	}
	if id == "" {
		id = desktopAppID()
	}
	return filepath.Join(cfg, "autostart", desktopName(id)+".desktop")
}

// RegisterURLScheme registers the current application as the user's default
// handler for URL scheme in ~/.local/share/applications and ~/.config/mimeapps.list.
func RegisterURLScheme(scheme, id, name string) error {
	dir, file := handlerEntry(id)
	if dir == "" {
		return fmt.Errorf("etch: cannot determine XDG data directory")
	}
	path := filepath.Join(dir, file)
	schemes := handlerSchemes(path)
	if !slices.Contains(schemes, scheme) {
		schemes = append(schemes, scheme)
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	if err := writeFileAtomic(path, []byte(handlerDesktopEntry(name, exe, schemes))); err != nil {
		return err
	}
	return setMimeDefault("x-scheme-handler/"+scheme, file, "")
}

// UnregisterURLScheme removes scheme from the app's handler desktop entry and
// mimeapps.list.
func UnregisterURLScheme(scheme, id, name string) error {
	dir, file := handlerEntry(id)
	if dir == "" {
		return fmt.Errorf("etch: cannot determine XDG data directory")
	}
	path := filepath.Join(dir, file)
	if schemes := handlerSchemes(path); slices.Contains(schemes, scheme) {
		schemes = slices.DeleteFunc(schemes, func(s string) bool { return s == scheme })
		var err error
		if len(schemes) == 0 {
			if err = os.Remove(path); errors.Is(err, fs.ErrNotExist) {
				err = nil
			}
		} else if exe, e := executable(); e != nil {
			err = e
		} else {
			err = writeFileAtomic(path, []byte(handlerDesktopEntry(name, exe, schemes)))
		}
		if err != nil {
			return err
		}
	}
	return setMimeDefault("x-scheme-handler/"+scheme, "", file)
}

// IsURLSchemeRegistered reports whether the app is registered as the default
// handler for scheme.
func IsURLSchemeRegistered(scheme, id string) bool {
	dir, file := handlerEntry(id)
	if dir == "" {
		return false
	}
	return slices.Contains(handlerSchemes(filepath.Join(dir, file)), scheme) &&
		mimeDefault("x-scheme-handler/"+scheme) == file
}

func handlerEntry(id string) (dir, file string) {
	dataHome := xdgDir("XDG_DATA_HOME", ".local/share")
	if dataHome == "" {
		return "", ""
	}
	return filepath.Join(dataHome, "applications"), desktopName(id) + ".url-handler.desktop"
}

func desktopName(id string) string {
	return strings.Map(func(r rune) rune {
		if r < 0x80 && (r == '.' || r == '-' || r == '_' || r >= '0' && r <= '9' || r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z') {
			return r
		}
		return '-'
	}, id)
}

// executable returns the executable path to register in .desktop entries,
// returning the outer AppImage file when running from inside an AppImage.
func executable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if real, err := filepath.EvalSymlinks(exe); err == nil {
		exe = real
	}
	if img := appImageOf(os.Getenv("APPIMAGE"), os.Getenv("APPDIR"), exe); img != "" {
		return img, nil
	}
	return exe, nil
}

func appImageOf(img, appDir, exe string) string {
	if !filepath.IsAbs(img) || !filepath.IsAbs(appDir) {
		return ""
	}
	if st, err := os.Stat(img); err != nil || !st.Mode().IsRegular() {
		return ""
	}
	dir, err := filepath.EvalSymlinks(appDir)
	if err != nil {
		return ""
	}
	rel, err := filepath.Rel(dir, exe)
	if err != nil || rel == "." || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
		return ""
	}
	return img
}

func handlerDesktopEntry(name, exe string, schemes []string) string {
	var mime strings.Builder
	for _, s := range schemes {
		mime.WriteString("x-scheme-handler/" + s + ";")
	}
	return "[Desktop Entry]\nType=Application\nName=" + entryString(name) + "\nExec=" + execArg(exe) +
		" %u\nTerminal=false\nNoDisplay=true\nMimeType=" + mime.String() + "\n"
}

func entryString(s string) string {
	return strings.Map(func(r rune) rune {
		if r < ' ' {
			return -1
		}
		return r
	}, s)
}

func execArg(arg string) string {
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range arg {
		switch r {
		case '"', '`', '$':
			b.WriteString(`\\`)
			b.WriteRune(r)
		case '\\':
			b.WriteString(`\\\\`)
		case '%':
			b.WriteString("%%")
		default:
			b.WriteRune(r)
		}
	}
	b.WriteByte('"')
	return b.String()
}

func handlerSchemes(path string) []string {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil
	}
	var schemes []string
	scanINI(data, func(section, key, val string) bool {
		if section == "[Desktop Entry]" && key == "MimeType" {
			for _, m := range splitSemicolon(val) {
				if s, ok := strings.CutPrefix(m, "x-scheme-handler/"); ok && s != "" {
					schemes = append(schemes, s)
				}
			}
		}
		return true
	})
	return schemes
}

func mimeappsListPath() string {
	cfg := xdgDir("XDG_CONFIG_HOME", ".config")
	if cfg == "" {
		return ""
	}
	return filepath.Join(cfg, "mimeapps.list")
}

func mimeDefault(mime string) string {
	path := mimeappsListPath()
	if path == "" {
		return ""
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return ""
	}
	var def string
	scanINI(data, func(section, key, val string) bool {
		if section == defaultAppsSection && key == mime {
			def, _, _ = strings.Cut(val, ";")
			return false
		}
		return true
	})
	return def
}

func setMimeDefault(mime, file, owner string) error {
	path := mimeappsListPath()
	if path == "" {
		return fmt.Errorf("etch: cannot determine XDG config directory")
	}
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	var lines []string
	norm := strings.ReplaceAll(string(data), "\r\n", "\n")
	if trimmed := strings.TrimRight(norm, "\n"); trimmed != "" {
		lines = strings.Split(trimmed, "\n")
	}

	start, end := -1, len(lines)
	for i, line := range lines {
		t := strings.TrimSpace(line)
		if start >= 0 && strings.HasPrefix(t, "[") {
			end = i
			break
		}
		if t == defaultAppsSection {
			start = i
		}
	}
	found := -1
	if start >= 0 {
		for i := start + 1; i < end; i++ {
			if k, _, ok := strings.Cut(lines[i], "="); ok && strings.TrimSpace(k) == mime {
				found = i
			}
		}
	}
	entry := mime + "=" + file
	switch {
	case file == "":
		if found < 0 {
			return nil
		}
		_, v, _ := strings.Cut(lines[found], "=")
		handlers := splitSemicolon(v)
		if !slices.Contains(handlers, owner) {
			return nil
		}
		handlers = slices.DeleteFunc(handlers, func(h string) bool { return h == owner })
		if len(handlers) == 0 {
			lines = slices.Delete(lines, found, found+1)
		} else {
			lines[found] = mime + "=" + strings.Join(handlers, ";") + ";"
		}
	case found >= 0:
		lines[found] = entry
	case start >= 0:
		lines = slices.Insert(lines, start+1, entry)
	default:
		if len(lines) > 0 {
			lines = append(lines, "")
		}
		lines = append(lines, defaultAppsSection, entry)
	}
	return writeFileAtomic(path, []byte(strings.Join(lines, "\n")+"\n"))
}

func writeFileAtomic(path string, data []byte) error {
	dir := filepath.Dir(path)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.CreateTemp(dir, ".etch-*")
	if err != nil {
		return err
	}
	tmp := f.Name()
	ok := false
	defer func() {
		if !ok {
			_ = os.Remove(tmp)
		}
	}()
	if _, err := f.Write(data); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Chmod(0o644); err != nil {
		_ = f.Close()
		return err
	}
	if err := f.Close(); err != nil {
		return err
	}
	if err := os.Rename(tmp, path); err != nil {
		return err
	}
	ok = true
	return nil
}
