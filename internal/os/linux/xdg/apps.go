//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"bufio"
	"bytes"
	"cmp"
	"fmt"
	"hash/fnv"
	"image"
	"image/png"
	"mime"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"syscall"

	"github.com/godbus/dbus/v5"
	xdraw "golang.org/x/image/draw"

	"github.com/ekesti/etch/internal/os/driver"
)

type desktopEntry struct {
	ID         string
	Path       string
	Type       string
	Name       string
	Exec       string
	WorkingDir string
	Icon       string
	TryExec    string
	Terminal   bool
	NoDisplay  bool
	Hidden     bool
	OnlyShowIn []string
	NotShowIn  []string
	MimeTypes  []string
}

func parseDesktopEntry(id, path string, data []byte) desktopEntry {
	e := desktopEntry{ID: id, Path: path}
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
		case k == "Path":
			e.WorkingDir = v
		case k == "Icon":
			e.Icon = v
		case k == "TryExec":
			e.TryExec = v
		case k == "Terminal":
			e.Terminal = strings.EqualFold(v, "true")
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
	// Per GNU gettext, LANGUAGE is ignored when the effective locale is C/POSIX.
	locale := ""
	for _, env := range []string{"LC_ALL", "LC_MESSAGES", "LANG"} {
		if v := os.Getenv(env); v != "" {
			if v == "C" || v == "POSIX" || strings.HasPrefix(v, "C.") {
				return nil
			}
			locale = v
			break
		}
	}
	raw := os.Getenv("LANGUAGE")
	if raw == "" {
		raw = locale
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

func (e desktopEntry) shouldShow() bool {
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
	if home := xdgDir("XDG_DATA_HOME", ".local/share"); home != "" {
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

func allDesktopEntries() []desktopEntry {
	seen := map[string]bool{}
	var entries []desktopEntry
	for _, base := range xdgDataDirs() {
		appDir := filepath.Join(base, "applications")
		// Resolve top-level symlinks (common on NixOS/Flatpak) so WalkDir descends.
		if resolved, err := filepath.EvalSymlinks(appDir); err == nil {
			appDir = resolved
		}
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
			entries = append(entries, parseDesktopEntry(id, path, data))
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
		if e.shouldShow() {
			out = append(out, driver.Application{
				Name: e.Name,
				ID:   e.ID,
				Path: e.Path,
			})
		}
	}
	return out, nil
}

func stripDesktopFieldCodes(s string) string {
	if !strings.ContainsRune(s, '%') {
		return s
	}
	var out strings.Builder
	out.Grow(len(s))
	for i := 0; i < len(s); i++ {
		if s[i] == '%' && i+1 < len(s) {
			next := s[i+1]
			if next == '%' {
				out.WriteByte('%')
				i++
				continue
			}
			// Drop standard/deprecated Desktop Entry Exec field codes.
			if strings.IndexByte("fFuUdDnNickvm", next) >= 0 {
				i++
				continue
			}
		}
		out.WriteByte(s[i])
	}
	return out.String()
}

func parseDesktopExec(execLine string) []string {
	var args []string
	var cur strings.Builder
	inQuote := false
	escaped := false
	flush := func() {
		if cur.Len() == 0 {
			return
		}
		s := stripDesktopFieldCodes(cur.String())
		cur.Reset()
		if s != "" {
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

func startDetached(name string, args []string, dir, activationToken string) error {
	cmd := exec.Command(name, args...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setsid: true}
	if dir != "" {
		cmd.Dir = dir
	}
	if activationToken != "" {
		cmd.Env = append(os.Environ(), "XDG_ACTIVATION_TOKEN="+activationToken)
	}
	if err := cmd.Start(); err != nil {
		return err
	}
	go func() { _ = cmd.Wait() }()
	return nil
}

func wrapTerminalCommand(args []string) (string, []string, bool) {
	candidates := []struct {
		bin   string
		flags []string
	}{
		{"xdg-terminal-exec", nil},
		{"x-terminal-emulator", []string{"-e"}},
		{"kitty", []string{"-e"}},
		{"alacritty", []string{"-e"}},
		{"foot", []string{"-e"}},
		{"wezterm", []string{"start", "--"}},
		{"ghostty", []string{"-e"}},
		{"konsole", []string{"-e"}},
		{"gnome-terminal", []string{"--"}},
		{"xfce4-terminal", []string{"-x"}},
		{"xterm", []string{"-e"}},
	}
	for _, c := range candidates {
		if p, err := exec.LookPath(c.bin); err == nil {
			out := make([]string, 0, len(c.flags)+len(args))
			out = append(out, c.flags...)
			out = append(out, args...)
			return p, out, true
		}
	}
	return "", nil, false
}

// OpenApplication launches the application described by the .desktop file at path.
func OpenApplication(path, activationToken string) error {
	data, err := os.ReadFile(path)
	if err != nil {
		return fmt.Errorf("etch: %q is not a desktop entry of an application: %w", path, err)
	}
	e := parseDesktopEntry(filepath.Base(path), path, data)
	if e.Type != "Application" || e.Exec == "" {
		return fmt.Errorf("etch: %q is not a desktop entry of an application", path)
	}
	args := parseDesktopExec(e.Exec)
	if len(args) == 0 {
		return fmt.Errorf("etch: empty Exec in %q", path)
	}
	if e.Terminal {
		if termBin, termArgs, ok := wrapTerminalCommand(args); ok {
			return startDetached(termBin, termArgs, e.WorkingDir, activationToken)
		}
	}
	return startDetached(args[0], args[1:], e.WorkingDir, activationToken)
}

func openURIOptions(activationToken string) map[string]dbus.Variant {
	opts := map[string]dbus.Variant{}
	if activationToken != "" {
		opts["activation_token"] = dbus.MakeVariant(activationToken)
	}
	return opts
}

// OpenExternal opens a URL via the OpenURI portal, falling back to xdg-open.
func OpenExternal(bus *Bus, rawURL, activationToken string) error {
	if bus != nil {
		if conn, err := bus.Session(); err == nil {
			var handle dbus.ObjectPath
			err = conn.Object(PortalDest, PortalPath).Call(
				OpenURIPortalIface+".OpenURI", 0, "", rawURL, openURIOptions(activationToken),
			).Store(&handle)
			if err == nil {
				return nil
			}
		}
	}
	return startDetached("xdg-open", []string{rawURL}, "", activationToken)
}

// OpenPath opens a local file or directory via the OpenURI portal (FD passing),
// falling back to xdg-open.
func OpenPath(bus *Bus, path, activationToken string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	if bus != nil {
		if conn, cerr := bus.Session(); cerr == nil {
			// OpenURI.OpenFile opens both files and directories (OpenDirectory
			// opens the parent folder and highlights the item instead).
			var handle dbus.ObjectPath
			perr := conn.Object(PortalDest, PortalPath).Call(
				OpenURIPortalIface+".OpenFile", 0, "", dbus.UnixFD(f.Fd()), openURIOptions(activationToken),
			).Store(&handle)
			_ = f.Close()
			if perr == nil {
				return nil
			}
			return startDetached("xdg-open", []string{path}, "", activationToken)
		}
	}
	_ = f.Close()
	return startDetached("xdg-open", []string{path}, "", activationToken)
}

func fileURI(path string) string {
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
	uri := fileURI(path)
	if bus != nil {
		if conn, err := bus.Session(); err == nil {
			err = conn.Object("org.freedesktop.FileManager1", "/org/freedesktop/FileManager1").Call(
				"org.freedesktop.FileManager1.ShowItems", 0, []string{uri}, activationToken,
			).Err
			if err == nil {
				return
			}
		}
	}
	_ = OpenPath(bus, filepath.Dir(path), activationToken)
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
			path = u.Path
		}
		if path == "" {
			return driver.Application{}, fmt.Errorf("etch: invalid URL %q", rawURL)
		}
		mimeType = guessMIMEType(path)
	}
	if mimeType == "" {
		return driver.Application{}, fmt.Errorf("etch: no application found for %q", rawURL)
	}

	entries := allDesktopEntries()
	byID := make(map[string]desktopEntry, len(entries))
	for _, e := range entries {
		byID[e.ID] = e
	}

	defaults, added, removed := lookupMimeApps(mimeType)
	for _, id := range defaults {
		if e, ok := byID[id]; ok && !e.Hidden {
			return driver.Application{Name: e.Name, ID: e.ID, Path: e.Path}, nil
		}
	}
	for _, id := range added {
		if e, ok := byID[id]; ok && !e.Hidden {
			return driver.Application{Name: e.Name, ID: e.ID, Path: e.Path}, nil
		}
	}
	for _, e := range entries {
		if e.Hidden || removed[e.ID] {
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

func xdgConfigDirs() []string {
	var dirs []string
	if home := xdgDir("XDG_CONFIG_HOME", ".config"); home != "" {
		dirs = append(dirs, home)
	}
	env := os.Getenv("XDG_CONFIG_DIRS")
	if env == "" {
		env = "/etc/xdg"
	}
	for _, d := range strings.Split(env, ":") {
		if d != "" && filepath.IsAbs(d) {
			dirs = append(dirs, d)
		}
	}
	return dirs
}

func mimeAppsPaths() []string {
	var paths []string
	desktops := currentDesktops()
	for _, cfg := range xdgConfigDirs() {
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

func lookupMimeApps(mimeType string) (defaults, added []string, removed map[string]bool) {
	seenDef := map[string]bool{}
	seenAdd := map[string]bool{}
	removed = map[string]bool{}
	for _, p := range mimeAppsPaths() {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		section := ""
		sc := bufio.NewScanner(bytes.NewReader(data))
		for sc.Scan() {
			line := strings.TrimSpace(sc.Text())
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			if strings.HasPrefix(line, "[") && strings.HasSuffix(line, "]") {
				section = line
				continue
			}
			k, v, ok := strings.Cut(line, "=")
			if !ok || !strings.EqualFold(strings.TrimSpace(k), mimeType) {
				continue
			}
			switch section {
			case "[Default Applications]":
				for _, id := range splitSemicolon(v) {
					if !seenDef[id] {
						seenDef[id] = true
						defaults = append(defaults, id)
					}
				}
			case "[Added Associations]":
				for _, id := range splitSemicolon(v) {
					if !removed[id] && !seenAdd[id] {
						seenAdd[id] = true
						added = append(added, id)
					}
				}
			case "[Removed Associations]":
				for _, id := range splitSemicolon(v) {
					removed[id] = true
				}
			}
		}
	}
	return defaults, added, removed
}

func matchSharedMimeGlob(base string) string {
	lowerBase := strings.ToLower(base)
	bestMIME := ""
	bestWeight := -1
	bestLen := -1
	for _, dir := range xdgDataDirs() {
		f, err := os.Open(filepath.Join(dir, "mime", "globs2"))
		if err != nil {
			continue
		}
		sc := bufio.NewScanner(f)
		for sc.Scan() {
			line := sc.Text()
			if line == "" || strings.HasPrefix(line, "#") {
				continue
			}
			parts := strings.Split(line, ":")
			if len(parts) < 3 {
				continue
			}
			weight, err := strconv.Atoi(parts[0])
			if err != nil {
				continue
			}
			mt := parts[1]
			pat := parts[2]
			caseSensitive := len(parts) >= 4 && strings.Contains(parts[3], "cs")
			target := lowerBase
			matchPat := strings.ToLower(pat)
			if caseSensitive {
				target = base
				matchPat = pat
			}
			matched, err := filepath.Match(matchPat, target)
			if err != nil || !matched {
				continue
			}
			if weight > bestWeight || (weight == bestWeight && len(pat) > bestLen) {
				bestMIME = mt
				bestWeight = weight
				bestLen = len(pat)
			}
		}
		_ = f.Close()
	}
	return bestMIME
}

func guessMIMEType(path string) string {
	if st, err := os.Stat(path); err == nil && st.IsDir() {
		return "inode/directory"
	}
	// Check FreeDesktop shared-mime-info globs2 first so compound extensions
	// (e.g. *.tar.gz) and Linux-specific MIME globs take precedence over single-suffix stdlib guesses.
	if base := filepath.Base(path); base != "" && base != "." && base != "/" {
		if mt := matchSharedMimeGlob(base); mt != "" {
			return mt
		}
	}
	if ext := strings.ToLower(filepath.Ext(path)); ext != "" {
		if mt := mime.TypeByExtension(ext); mt != "" {
			mt, _, _ = strings.Cut(mt, ";")
			return strings.TrimSpace(mt)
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
			e := parseDesktopEntry(filepath.Base(path), path, data)
			if e.Icon != "" {
				names = append(names, e.Icon)
			}
		}
	}
	mt := guessMIMEType(path)
	names = append(names, mimeIconNames(mt)...)
	if pngBytes, ok := lookupIconPNG(names, size); ok {
		return pngBytes, nil
	}
	return nil, fmt.Errorf("etch: the icon theme has no icon for %q", path)
}

// TypeIcon returns a PNG icon of size x size pixels for files with extension ext.
func TypeIcon(ext string, size int) ([]byte, error) {
	ext = strings.TrimPrefix(ext, ".")
	mt := guessMIMEType("file." + ext)
	if pngBytes, ok := lookupIconPNG(mimeIconNames(mt), size); ok {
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

func lookupIconPNG(names []string, size int) ([]byte, bool) {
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
	abs := func(n int) int {
		if n < 0 {
			return -n
		}
		return n
	}
	slices.SortFunc(sizes, func(a, b int) int {
		return cmp.Or(cmp.Compare(abs(a-want), abs(b-want)), cmp.Compare(b, a))
	})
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
	if bus == nil {
		return
	}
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
