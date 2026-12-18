package update

import (
	"bytes"
	"errors"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
)

// Linux apps installed via the packaged install script have their desktop
// entry and MIME package registered for the user in $XDG_DATA_HOME: the files
// <name>.desktop and <name>.xml of the app, with the entry referencing the
// executable and icon by absolute path. RefreshDesktopEntry registers them
// again after an update, which may change them.

// RefreshDesktopEntry re-registers the desktop entry and MIME package of the
// Linux app in dir, whose executable is name, when the user's registered entry
// already runs the app in dir.
func RefreshDesktopEntry(dir, name string) error {
	data := os.Getenv("XDG_DATA_HOME")
	if !filepath.IsAbs(data) {
		home, err := os.UserHomeDir()
		if err != nil {
			return err
		}
		data = filepath.Join(home, ".local", "share")
	}
	entryPath := filepath.Join(data, "applications", name+".desktop")
	registered, err := os.ReadFile(entryPath)
	if err != nil {
		return nil
	}
	// Preserve the directory path recorded in the entry, which may go through
	// a symlink such as /home -> /var/home.
	exe := registeredExec(string(registered))
	if exe == "" || filepath.Base(exe) != name || !sameFile(exe, filepath.Join(dir, name)) {
		return nil
	}
	dir = filepath.Dir(exe)
	packaged, err := os.ReadFile(filepath.Join(dir, name+".desktop"))
	if err != nil {
		return err
	}
	if entry := desktopEntry(string(packaged), dir, name); entry != string(registered) {
		if err := writeFileAtomic(entryPath, []byte(entry), 0o644); err != nil {
			return err
		}
		runTool("update-desktop-database", filepath.Join(data, "applications"))
	}

	mimePath := filepath.Join(data, "mime", "packages", name+".xml")
	mime, err := os.ReadFile(filepath.Join(dir, name+".xml"))
	old, oldErr := os.ReadFile(mimePath)
	switch {
	case err == nil && (oldErr != nil || !bytes.Equal(mime, old)):
		if err := os.MkdirAll(filepath.Dir(mimePath), 0o755); err != nil {
			return err
		}
		if err := writeFileAtomic(mimePath, mime, 0o644); err != nil {
			return err
		}
	case errors.Is(err, fs.ErrNotExist) && oldErr == nil:
		// The updated version defines no custom MIME types.
		if err := os.Remove(mimePath); err != nil {
			return err
		}
	case err != nil && !errors.Is(err, fs.ErrNotExist):
		return err
	default:
		return nil
	}
	runTool("update-mime-database", filepath.Join(data, "mime"))
	return nil
}

// desktopEntry returns packaged, the desktop entry of the app in dir whose
// executable is name, with Exec and Icon rewritten to absolute paths.
func desktopEntry(packaged, dir, name string) string {
	icon := findDesktopIcon(dir, name)
	var b strings.Builder
	for line := range strings.Lines(packaged) {
		line = strings.TrimSuffix(line, "\n")
		if rest, ok := cutDesktopExec(line, name); ok {
			line = `Exec="` + escapeDesktopQuoted(dir+"/"+name) + `"` + rest
		} else if line == "Icon="+name && icon != "" {
			line = "Icon=" + icon
		}
		b.WriteString(line + "\n")
	}
	return b.String()
}

func findDesktopIcon(dir, name string) string {
	for _, ext := range []string{".svg", ".png"} {
		icon := dir + "/" + name + ext
		if _, err := os.Stat(icon); err == nil {
			return icon
		}
	}
	return ""
}

func cutDesktopExec(line, name string) (string, bool) {
	if rest, ok := strings.CutPrefix(line, "Exec="+name); ok && (rest == "" || rest[0] == ' ') {
		return rest, true
	}
	if quoted := escapeDesktopQuoted(name); quoted != name {
		if rest, ok := strings.CutPrefix(line, `Exec="`+quoted+`"`); ok && (rest == "" || rest[0] == ' ') {
			return rest, true
		}
	}
	return "", false
}

// escapeDesktopQuoted escapes characters that are special inside a
// double-quoted argument of a Desktop Entry Exec key.
func escapeDesktopQuoted(s string) string {
	var b strings.Builder
	b.Grow(len(s))
	for i := 0; i < len(s); i++ {
		switch c := s[i]; c {
		case '"', '\\', '$', '`':
			b.WriteByte('\\')
			b.WriteByte(c)
		default:
			b.WriteByte(c)
		}
	}
	return b.String()
}

// registeredExec returns the executable recorded by an installed desktop entry:
// the quoted absolute path of its Exec key.
func registeredExec(entry string) string {
	for line := range strings.SplitSeq(entry, "\n") {
		rest, ok := strings.CutPrefix(line, `Exec="`)
		if !ok {
			continue
		}
		var b strings.Builder
		closed := false
		for i := 0; i < len(rest); i++ {
			c := rest[i]
			if c == '\\' && i+1 < len(rest) {
				i++
				b.WriteByte(rest[i])
				continue
			}
			if c == '"' {
				closed = true
				break
			}
			b.WriteByte(c)
		}
		if exe := b.String(); closed && filepath.IsAbs(exe) {
			return exe
		}
	}
	return ""
}

func writeFileAtomic(path string, data []byte, perm fs.FileMode) error {
	dir := filepath.Dir(path)
	f, err := os.CreateTemp(dir, "."+filepath.Base(path)+".*.tmp")
	if err != nil {
		return err
	}
	tmp := f.Name()
	_, err = f.Write(data)
	if err == nil {
		err = f.Chmod(perm)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = os.Rename(tmp, path)
	}
	if err != nil {
		_ = os.Remove(tmp)
	}
	return err
}

func sameFile(a, b string) bool {
	x, err := os.Stat(a)
	if err != nil {
		return false
	}
	y, err := os.Stat(b)
	return err == nil && os.SameFile(x, y)
}

// runTool runs a desktop cache update utility when installed; desktops also
// watch the directories directly.
func runTool(name string, args ...string) {
	if p, err := exec.LookPath(name); err == nil {
		_ = exec.Command(p, args...).Run()
	}
}
