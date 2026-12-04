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

// SetOpenAtLogin creates or removes an XDG autostart .desktop entry for the app.
func SetOpenAtLogin(open bool, id, name, arg string) error {
	p := autostartPath(id)
	if !open {
		if err := os.Remove(p); err != nil && !os.IsNotExist(err) {
			return err
		}
		return nil
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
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
	_, err := os.Stat(autostartPath(id))
	return err == nil
}

func autostartPath(id string) string {
	if id == "" {
		id = strings.TrimSuffix(DesktopEntryID(), ".desktop")
	}
	return filepath.Join(xdgDir("XDG_CONFIG_HOME", ".config"), "autostart", desktopName(id)+".desktop")
}

// RegisterURLScheme registers the current application as the user's default
// handler for URL scheme in ~/.local/share/applications and ~/.config/mimeapps.list.
func RegisterURLScheme(scheme, id, name string) error {
	dir, file := handlerEntry(id)
	path := filepath.Join(dir, file)
	schemes := handlerSchemes(path)
	if !slices.Contains(schemes, scheme) {
		schemes = append(schemes, scheme)
	}
	exe, err := executable()
	if err != nil {
		return err
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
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
	path := filepath.Join(dir, file)
	if schemes := handlerSchemes(path); slices.Contains(schemes, scheme) {
		schemes = slices.DeleteFunc(schemes, func(s string) bool { return s == scheme })
		var err error
		if len(schemes) == 0 {
			err = os.Remove(path)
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
	return slices.Contains(handlerSchemes(filepath.Join(dir, file)), scheme) &&
		mimeDefault("x-scheme-handler/"+scheme) == file
}

func handlerEntry(id string) (dir, file string) {
	return filepath.Join(xdgDir("XDG_DATA_HOME", ".local/share"), "applications"), desktopName(id) + ".url-handler.desktop"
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
	for _, line := range strings.Split(string(data), "\n") {
		if v, ok := strings.CutPrefix(strings.TrimSpace(line), "MimeType="); ok {
			for _, m := range strings.Split(v, ";") {
				if s, ok := strings.CutPrefix(m, "x-scheme-handler/"); ok && s != "" {
					schemes = append(schemes, s)
				}
			}
		}
	}
	return schemes
}

const defaultAppsSection = "[Default Applications]"

func mimeappsListPath() string {
	return filepath.Join(xdgDir("XDG_CONFIG_HOME", ".config"), "mimeapps.list")
}

func mimeDefault(mime string) string {
	data, _ := os.ReadFile(mimeappsListPath())
	section := ""
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if strings.HasPrefix(line, "[") {
			section = line
			continue
		}
		if k, v, ok := strings.Cut(line, "="); ok && section == defaultAppsSection && strings.TrimSpace(k) == mime {
			first, _, _ := strings.Cut(strings.TrimSpace(v), ";")
			return first
		}
	}
	return ""
}

func setMimeDefault(mime, file, owner string) error {
	path := mimeappsListPath()
	data, err := os.ReadFile(path)
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return err
	}
	norm := strings.ReplaceAll(string(data), "\r\n", "\n")
	lines := strings.Split(strings.TrimRight(norm, "\n"), "\n")
	if len(data) == 0 {
		lines = nil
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
	entry := mime + "=" + file
	found := -1
	if start >= 0 {
		for i := start + 1; i < end; i++ {
			if k, _, ok := strings.Cut(lines[i], "="); ok && strings.TrimSpace(k) == mime {
				found = i
			}
		}
	}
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
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return writeFileAtomic(path, []byte(strings.Join(lines, "\n")+"\n"))
}

func writeFileAtomic(path string, data []byte) error {
	f, err := os.CreateTemp(filepath.Dir(path), ".etch-*")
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
