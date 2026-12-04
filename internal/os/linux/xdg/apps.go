//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"bufio"
	"bytes"
	"fmt"
	"hash/fnv"
	"image"
	"image/png"
	"mime"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"

	"github.com/godbus/dbus/v5"
	xdraw "golang.org/x/image/draw"

	"github.com/ekesti/etch/internal/os/driver"
)

// DesktopEntry holds parsed fields from a FreeDesktop .desktop file's
// [Desktop Entry] section.
type DesktopEntry struct {
	ID         string
	Path       string
	Type       string
	Name       string
	Exec       string
	Icon       string
	TryExec    string
	NoDisplay  bool
	Hidden     bool
	OnlyShowIn []string
	NotShowIn  []string
	MimeTypes  []string
}

// ParseDesktopEntry parses a FreeDesktop .desktop file.
func ParseDesktopEntry(id, path string, data []byte) DesktopEntry {
	e := DesktopEntry{ID: id, Path: path}
	langs := preferredLangPrefixes()
	bestNameRank := len(langs) + 1

	inEntry := false
	sc := bufio.NewScanner(bytes.NewReader(data))
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
			inEntry = line == "[Desktop Entry]"
			continue
		}
		if !inEntry {
			continue
		}
		k, v, ok := strings.Cut(line, "=")
		if !ok {
			continue
		}
		k = strings.TrimSpace(k)
		v = strings.TrimSpace(v)
		switch {
		case k == "Type":
			e.Type = v
		case k == "Name":
			if e.Name == "" {
				e.Name = v
			}
		case strings.HasPrefix(k, "Name[") && strings.HasSuffix(k, "]"):
			loc := k[len("Name[") : len(k)-1]
			for rank, want := range langs {
				if rank < bestNameRank && loc == want {
					bestNameRank = rank
					e.Name = v
					break
				}
			}
		case k == "Exec":
			e.Exec = v
		case k == "Icon":
			e.Icon = v
		case k == "TryExec":
			e.TryExec = v
		case k == "NoDisplay":
			e.NoDisplay = strings.EqualFold(v, "true")
		case k == "Hidden":
			e.Hidden = strings.EqualFold(v, "true")
		case k == "OnlyShowIn":
			e.OnlyShowIn = splitSemicolon(v)
		case k == "NotShowIn":
			e.NotShowIn = splitSemicolon(v)
		case k == "MimeType":
			e.MimeTypes = splitSemicolon(v)
		}
	}
	return e
}

func splitSemicolon(v string) []string {
	var out []string
	for _, p := range strings.Split(v, ";") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func preferredLangPrefixes() []string {
	var raw string
	for _, env := range []string{"LANGUAGE", "LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(env); v != "" {
			raw = v
			break
		}
	}
	if raw == "" {
		return nil
	}
	var out []string
	seen := map[string]bool{}
	add := func(s string) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	for _, part := range strings.Split(raw, ":") {
		part, _, _ = strings.Cut(part, ".")
		part, _, _ = strings.Cut(part, "@")
		add(part)
		if lang, _, ok := strings.Cut(part, "_"); ok {
			add(lang)
		}
	}
	return out
}

func currentDesktops() []string {
	v := os.Getenv("XDG_CURRENT_DESKTOP")
	if v == "" {
		return nil
	}
	var out []string
	for _, p := range strings.Split(v, ":") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

// ShouldShow reports whether e should appear in application menus on the
// current desktop.
func (e DesktopEntry) ShouldShow() bool {
	if e.Type != "Application" || e.NoDisplay || e.Hidden || e.Exec == "" || e.Name == "" {
		return false
	}
	if e.TryExec != "" {
		if filepath.IsAbs(e.TryExec) {
			if _, err := os.Stat(e.TryExec); err != nil {
				return false
			}
		} else if _, err := exec.LookPath(e.TryExec); err != nil {
			return false
		}
	}
	desktops := currentDesktops()
	if len(e.OnlyShowIn) > 0 {
		matched := false
		for _, d := range desktops {
			for _, allowed := range e.OnlyShowIn {
				if strings.EqualFold(d, allowed) {
					matched = true
					break
				}
			}
		}
		if !matched {
			return false
		}
	}
	for _, d := range desktops {
		for _, blocked := range e.NotShowIn {
			if strings.EqualFold(d, blocked) {
				return false
			}
		}
	}
	return true
}

func xdgDataDirs() []string {
	var dirs []string
	if home := XDGDir("XDG_DATA_HOME", ".local/share"); home != "" {
		dirs = append(dirs, home)
	}
	env := os.Getenv("XDG_DATA_DIRS")
	if env == "" {
		env = "/usr/local/share:/usr/share"
	}
	for _, d := range strings.Split(env, ":") {
		if d != "" && filepath.IsAbs(d) {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

func allDesktopEntries() []DesktopEntry {
	seen := map[string]bool{}
	var entries []DesktopEntry
	for _, base := range xdgDataDirs() {
		appDir := filepath.Join(base, "applications")
		_ = filepath.WalkDir(appDir, func(path string, d os.DirEntry, err error) error {
			if err != nil || d.IsDir() || !strings.HasSuffix(d.Name(), ".desktop") {
				return nil
			}
			rel, err := filepath.Rel(appDir, path)
			if err != nil {
				return nil
			}
			id := strings.ReplaceAll(filepath.ToSlash(rel), "/", "-")
			if seen[id] {
				return nil
			}
			seen[id] = true
			data, err := os.ReadFile(path)
			if err != nil {
				return nil
			}
			entries = append(entries, ParseDesktopEntry(id, path, data))
			return nil
		})
	}
	return entries
}

// Applications returns installed desktop applications visible on this desktop.
func Applications() ([]driver.Application, error) {
	entries := allDesktopEntries()
	out := make([]driver.Application, 0, len(entries))
	for _, e := range entries {
		if e.ShouldShow() {
			out = append(out, driver.Application{
				Name: e.Name,
				ID:   e.ID,
				Path: e.Path,
			})
		}
	}
	return out, nil
}

// ParseDesktopExec parses a Desktop Entry Exec= command line, stripping field
// codes (%f, %F, %u, %U, etc.) and handling quotes/escapes.
func ParseDesktopExec(execLine string) []string {
	var args []string
	var cur strings.Builder
	inQuote := false
	escaped := false
	flush := func() {
		if cur.Len() > 0 {
			s := cur.String()
			cur.Reset()
			// Strip standalone field codes.
			if len(s) == 2 && s[0] == '%' {
				if s == "%%" {
					args = append(args, "%")
				}
				return
			}
			s = strings.ReplaceAll(s, "%%", "%")
			args = append(args, s)
		}
	}
	for i := 0; i < len(execLine); i++ {
		c := execLine[i]
		if escaped {
			cur.WriteByte(c)
			escaped = false
			continue
		}
		if c == '\\' {
			escaped = true
			continue
		}
		if c == '"' {
			inQuote = !inQuote
			continue
		}
		if !inQuote && (c == ' ' || c == '\t') {
			flush()
			continue
		}
		cur.WriteByte(c)
	}
	flush()
	return args
}

// OpenApplication launches the application described by the .desktop file at path.
func OpenApplication(path, activationToken string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("etch: %q is not a desktop entry of an application: %w", path, err)
	}
	e := ParseDesktopEntry(filepath.Base(path), path, data)
	if e.Type != "Application" || e.Exec == "" {
		return fmt.Errorf("etch: %q is not a desktop entry of an application", path)
	}
	args := ParseDesktopExec(e.Exec)
	if len(args) == 0 {
		return fmt.Errorf("etch: empty Exec in %q", path)
	}
	cmd := exec.Command(args[0], args[1:]...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if activationToken != "" {
		cmd.Env = append(os.Environ(), "XDG_ACTIVATION_TOKEN="+activationToken)
	}
	return cmd.Start()
}

// OpenExternal opens a URL via the OpenURI portal, falling back to xdg-open.
func OpenExternal(bus *Bus, rawURL string) error {
	if conn, err := bus.Session(); err == nil {
		var handle dbus.ObjectPath
		err = conn.Object(PortalDest, PortalPath).Call(
			OpenURIPortalIface+".OpenURI", 0, "", rawURL, map[string]dbus.Variant{},
		).Store(&handle)
		if err == nil {
			return nil
		}
	}
	cmd := exec.Command("xdg-open", rawURL)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// OpenPath opens a local file or directory via the OpenURI portal (FD passing),
// falling back to xdg-open.
func OpenPath(bus *Bus, path string) error {
	if f, err := os.Open(path); err == nil {
		defer f.Close()
		if conn, err := bus.Session(); err == nil {
			var handle dbus.ObjectPath
			err = conn.Object(PortalDest, PortalPath).Call(
				OpenURIPortalIface+".OpenFile", 0, "", dbus.UnixFD(f.Fd()), map[string]dbus.Variant{},
			).Store(&handle)
			if err == nil {
				return nil
			}
		}
	}
	cmd := exec.Command("xdg-open", path)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	return cmd.Start()
}

// FileURI converts a local path into a file:// URI.
func FileURI(path string) string {
	abs, err := filepath.Abs(path)
	if err == nil {
		path = abs
	}
	u := url.URL{Scheme: "file", Path: path}
	return u.String()
}

// ShowItemInFolder reveals path in the user's file manager via
// org.freedesktop.FileManager1, falling back to opening its parent directory.
func ShowItemInFolder(bus *Bus, path, activationToken string) {
	uri := FileURI(path)
	if conn, err := bus.Session(); err == nil {
		err = conn.Object("org.freedesktop.FileManager1", "/org/freedesktop/FileManager1").Call(
			"org.freedesktop.FileManager1.ShowItems", 0, []string{uri}, activationToken,
		).Err
		if err == nil {
			return
		}
	}
	_ = OpenPath(bus, filepath.Dir(path))
}

// DefaultApp resolves the default desktop application for a URL or local path
// by inspecting mimeapps.list and installed .desktop entries.
func DefaultApp(rawURL string) (driver.Application, error) {
	var mimeType string
	if u, err := url.Parse(rawURL); err == nil && u.Scheme != "" && u.Scheme != "file" {
		mimeType = "x-scheme-handler/" + strings.ToLower(u.Scheme)
	} else {
		path := rawURL
		if u != nil && u.Scheme == "file" {
			if p, err := url.PathUnescape(u.Path); err == nil {
				path = p
			} else {
				path = u.Path
			}
		}
		if path == "" {
			return driver.Application{}, fmt.Errorf("etch: invalid URL %q", rawURL)
		}
		mimeType = GuessMIMEType(path)
	}
	if mimeType == "" {
		return driver.Application{}, fmt.Errorf("etch: no application found for %q", rawURL)
	}

	entries := allDesktopEntries()
	byID := make(map[string]DesktopEntry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}

	for _, id := range lookupMimeAppsDefault(mimeType) {
		if e, ok := byID[id]; ok && !e.Hidden {
			return driver.Application{Name: e.Name, ID: e.ID, Path: e.Path}, nil
		}
	}
	for _, e := range entries {
		if e.Hidden {
			continue
		}
		for _, mt := range e.MimeTypes {
			if strings.EqualFold(mt, mimeType) {
				return driver.Application{Name: e.Name, ID: e.ID, Path: e.Path}, nil
			}
		}
	}
	return driver.Application{}, fmt.Errorf("etch: no application found for %q", rawURL)
}

func mimeAppsPaths() []string {
	var paths []string
	desktops := currentDesktops()
	if cfg := XDGDir("XDG_CONFIG_HOME", ".config"); cfg != "" {
		for _, d := range desktops {
			paths = append(paths, filepath.Join(cfg, strings.ToLower(d)+"-mimeapps.list"))
		}
		paths = append(paths, filepath.Join(cfg, "mimeapps.list"))
	}
	for _, dir := range xdgDataDirs() {
		appDir := filepath.Join(dir, "applications")
		for _, d := range desktops {
			paths = append(paths, filepath.Join(appDir, strings.ToLower(d)+"-mimeapps.list"))
		}
		paths = append(paths, filepath.Join(appDir, "mimeapps.list"))
	}
	return paths
}

func lookupMimeAppsDefault(mimeType string) []string {
	var ids []string
	seen := map[string]bool{}
	for _, p := range mimeAppsPaths() {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		inSection := false
		sc := bufio.NewScanner(bytes.NewReader(data))
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				inSection = line == "[Default Applications]" || line == "[Added Associations]"
				continue
			}
			if !inSection {
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(k), mimeType) {
				continue
			}
			for _, id := range splitSemicolon(v) {
				if !seen[id] {
					seen[id] = true
					ids = append(ids, id)
				}
			}
		}
	}
	return ids
}

// GuessMIMEType guesses the MIME type of path using filesystem metadata,
// stdlib mime, and XDG globs2.
func GuessMIMEType(path string) string {
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		return "inode/directory"
	}
	ext := strings.ToLower(filepath.Ext(path))
	if ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			mt, _, _ = strings.Cut(mt, ";")
			return strings.TrimSpace(mt)
		}
		// Check /usr/share/mime/globs2 for additional Linux types.
		pattern := "*" + ext
		for _, dir := range xdgDataDirs() {
			f, err := os.Open(filepath.Join(dir, "mime", "globs2"))
			if err != nil {
				continue
			}
			sc := bufio.NewScanner(f)
			for sc.Scan() {
				line := sc.Text()
				if strings.HasPrefix(line, "#") {
					continue
				}
				parts := strings.Split(line, ":")
				if len(parts) >= 3 && strings.EqualFold(parts[2], pattern) {
					_ = f.Close()
					return parts[1]
				}
			}
			_ = f.Close()
		}
	}
	return "application/octet-stream"
}

// FileIcon returns a PNG icon of size x size pixels for a file, folder, or
// .desktop entry from XDG icon themes.
func FileIcon(path string, size int) ([]byte, error) {
	if _, err := os.Stat(path); err != nil {
		return nil, err
	}
	var names []string
	if strings.HasSuffix(path, ".desktop") {
		if data, err := os.ReadFile(path); err == nil {
			e := ParseDesktopEntry(filepath.Base(path), path, data)
			if e.Icon != "" {
				names = append(names, e.Icon)
			}
		}
	}
	mt := GuessMIMEType(path)
	names = append(names, mimeIconNames(mt)...)
	if pngBytes, ok := LookupIconPNG(names, size); ok {
		return pngBytes, nil
	}
	return nil, fmt.Errorf("etch: the icon theme has no icon for %q", path)
}

// TypeIcon returns a PNG icon of size x size pixels for files with extension ext.
func TypeIcon(ext string, size int) ([]byte, error) {
	ext = strings.TrimPrefix(ext, ".")
	mt := GuessMIMEType("file." + ext)
	if pngBytes, ok := LookupIconPNG(mimeIconNames(mt), size); ok {
		return pngBytes, nil
	}
	return nil, fmt.Errorf("etch: the icon theme has no icon for files of type %q", ext)
}

func mimeIconNames(mt string) []string {
	if mt == "inode/directory" {
		return []string{"folder", "inode-directory"}
	}
	dashed := strings.ReplaceAll(mt, "/", "-")
	major, _, _ := strings.Cut(mt, "/")
	out := []string{dashed}
	if major != "" {
		out = append(out, major+"-x-generic")
	}
	out = append(out, "text-x-generic", "application-octet-stream")
	return out
}

// LookupIconPNG searches XDG icon themes for the first matching icon name
// among names, returning a PNG scaled to size x size pixels.
func LookupIconPNG(names []string, size int) ([]byte, bool) {
	if size <= 0 {
		size = 32
	}
	var iconDirs []string
	for _, base := range xdgDataDirs() {
		iconDirs = append(iconDirs, filepath.Join(base, "icons"))
	}
	iconDirs = append(iconDirs, "/usr/share/pixmaps")

	themes := []string{"hicolor", "Adwaita", "breeze", "Papirus"}
	sizeDirs := preferredIconSizeDirs(size)

	for _, name := range names {
		if name == "" {
			continue
		}
		if filepath.IsAbs(name) {
			if b, ok := loadAndScalePNG(name, size); ok {
				return b, true
			}
			continue
		}
		for _, root := range iconDirs {
			// Direct pixmaps lookup.
			for _, cand := range []string{filepath.Join(root, name+".png"), filepath.Join(root, name)} {
				if b, ok := loadAndScalePNG(cand, size); ok {
					return b, true
				}
			}
			for _, theme := range themes {
				for _, sz := range sizeDirs {
					for _, cat := range []string{"apps", "mimetypes", "places", "actions", "devices", "status"} {
						p := filepath.Join(root, theme, sz, cat, name+".png")
						if b, ok := loadAndScalePNG(p, size); ok {
							return b, true
						}
					}
				}
			}
		}
	}
	return nil, false
}

func preferredIconSizeDirs(want int) []string {
	sizes := []int{16, 22, 24, 32, 48, 64, 96, 128, 256, 512}
	// Sort by distance from want, preferring larger over smaller on tie.
	for i := 1; i < len(sizes); i++ {
		for j := i; j > 0; j-- {
			da := sizes[j] - want
			if da < 0 {
				da = -da
			}
			db := sizes[j-1] - want
			if db < 0 {
				db = -db
			}
			if da < db || (da == db && sizes[j] > sizes[j-1]) {
				sizes[j], sizes[j-1] = sizes[j-1], sizes[j]
			}
		}
	}
	out := make([]string, len(sizes))
	for i, s := range sizes {
		out[i] = fmt.Sprintf("%dx%d", s, s)
	}
	return out
}

func loadAndScalePNG(path string, size int) ([]byte, bool) {
	raw, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil {
		return nil, false
	}
	b := img.Bounds()
	if b.Dx() == size && b.Dy() == size {
		return raw, true
	}
	dst := image.NewNRGBA(image.Rect(0, 0, size, size))
	xdraw.CatmullRom.Scale(dst, dst.Bounds(), img, b, xdraw.Src, nil)
	var out bytes.Buffer
	if err := png.Encode(&out, dst); err != nil {
		return nil, false
	}
	return out.Bytes(), true
}

// UpdateLauncherEntry emits the com.canonical.Unity.LauncherEntry.Update
// signal for progress bars and badge counts on Plasma/Ubuntu docks.
func UpdateLauncherEntry(bus *Bus, progress float64, showing bool, badge string) {
	conn, err := bus.Session()
	if err != nil {
		return
	}
	count, _ := strconv.Atoi(badge)
	props := map[string]dbus.Variant{
		"progress":         dbus.MakeVariant(progress),
		"progress-visible": dbus.MakeVariant(showing),
		"count":            dbus.MakeVariant(int64(count)),
		"count-visible":    dbus.MakeVariant(count > 0),
	}
	id := DesktopEntryID()
	h := fnv.New32a()
	_, _ = h.Write([]byte(id))
	path := dbus.ObjectPath(fmt.Sprintf("/com/canonical/unity/launcherentry/%d", h.Sum32()))
	_ = conn.Emit(path, "com.canonical.Unity.LauncherEntry.Update", "application://"+id, props)
}
