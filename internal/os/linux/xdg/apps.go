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

func (e desktopEntry) toDriverApp() driver.Application {
	return driver.Application{Name: e.Name, ID: e.ID, Path: e.Path}
}

func parseDesktopEntry(id, path string, data []byte) desktopEntry {
	e := desktopEntry{ID: id, Path: path}
	langs := preferredLangPrefixes()
	bestNameRank := len(langs) + 1

	scanINI(data, func(section, k, v string) bool {
		if section != "[Desktop Entry]" {
			return true
		}
		switch {
		case k == "Type":
			e.Type = v
		case k == "Name":
			if e.Name == "" {
				e.Name = v
			}
		case strings.HasPrefix(k, "Name[") && strings.HasSuffix(k, "]"):
			loc := k[len("Name[") : len(k)-1]
			if rank := slices.Index(langs, loc); rank >= 0 && rank < bestNameRank {
				bestNameRank = rank
				e.Name = v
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
		return true
	})
	return e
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
	for part := range strings.SplitSeq(raw, ":") {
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
	for p := range strings.SplitSeq(v, ":") {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func hasDesktopOverlap(desktops, list []string) bool {
	for _, d := range desktops {
		for _, item := range list {
			if strings.EqualFold(d, item) {
				return true
			}
		}
	}
	return false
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
	if len(e.OnlyShowIn) > 0 && !hasDesktopOverlap(desktops, e.OnlyShowIn) {
		return false
	}
	return !hasDesktopOverlap(desktops, e.NotShowIn)
}

func xdgDataDirs() []string {
	return xdgSearchDirs("XDG_DATA_HOME", ".local/share", "XDG_DATA_DIRS", "/usr/local/share:/usr/share")
}

func xdgConfigDirs() []string {
	return xdgSearchDirs("XDG_CONFIG_HOME", ".config", "XDG_CONFIG_DIRS", "/etc/xdg")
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
			if data, err := os.ReadFile(path); err == nil {
				entries = append(entries, parseDesktopEntry(id, path, data))
			}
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
			out = append(out, e.toDriverApp())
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
		switch {
		case c == '\\':
			escaped = true
		case c == '"':
			inQuote = !inQuote
		case !inQuote && (c == ' ' || c == '\t'):
			flush()
		default:
			cur.WriteByte(c)
		}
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

var terminalCandidates = [...]struct {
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

func wrapTerminalCommand(args []string) (string, []string, bool) {
	for _, c := range terminalCandidates {
		if p, err := exec.LookPath(c.bin); err == nil {
			return p, slices.Concat(c.flags, args), true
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
			if conn.Object(PortalDest, PortalPath).Call(
				OpenURIPortalIface+".OpenURI", 0, "", rawURL, openURIOptions(activationToken),
			).Store(&handle) == nil {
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
	openedViaPortal := false
	if bus != nil {
		if conn, cerr := bus.Session(); cerr == nil {
			// OpenURI.OpenFile opens both files and directories (OpenDirectory
			// opens the parent folder and highlights the item instead).
			var handle dbus.ObjectPath
			openedViaPortal = conn.Object(PortalDest, PortalPath).Call(
				OpenURIPortalIface+".OpenFile", 0, "", dbus.UnixFD(f.Fd()), openURIOptions(activationToken),
			).Store(&handle) == nil
		}
	}
	_ = f.Close()
	if openedViaPortal {
		return nil
	}
	return startDetached("xdg-open", []string{path}, "", activationToken)
}

func fileURI(path string) string {
	if abs, err := filepath.Abs(path); err == nil {
		path = abs
	}
	return (&url.URL{Scheme: "file", Path: path}).String()
}

// ShowItemInFolder reveals path in the user's file manager via
// org.freedesktop.FileManager1, falling back to opening its parent directory.
func ShowItemInFolder(bus *Bus, path, activationToken string) {
	if bus != nil {
		if conn, err := bus.Session(); err == nil {
			if conn.Object("org.freedesktop.FileManager1", "/org/freedesktop/FileManager1").Call(
				"org.freedesktop.FileManager1.ShowItems", 0, []string{fileURI(path)}, activationToken,
			).Err == nil {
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
	for _, id := range slices.Concat(defaults, added) {
		if e, ok := byID[id]; ok && !e.Hidden {
			return e.toDriverApp(), nil
		}
	}
	for _, e := range entries {
		if e.Hidden || removed[e.ID] {
			continue
		}
		for _, mt := range e.MimeTypes {
			if strings.EqualFold(mt, mimeType) {
				return e.toDriverApp(), nil
			}
		}
	}
	return driver.Application{}, fmt.Errorf("etch: no application found for %q", rawURL)
}

func mimeAppsPaths() []string {
	desktops := currentDesktops()
	var paths []string
	addDir := func(dir string) {
		for _, d := range desktops {
			paths = append(paths, filepath.Join(dir, strings.ToLower(d)+"-mimeapps.list"))
		}
		paths = append(paths, filepath.Join(dir, "mimeapps.list"))
	}
	for _, cfg := range xdgConfigDirs() {
		addDir(cfg)
	}
	for _, dir := range xdgDataDirs() {
		addDir(filepath.Join(dir, "applications"))
	}
	return paths
}

func lookupMimeApps(mimeType string) (defaults, added []string, removed map[string]bool) {
	seenDef := map[string]bool{}
	seenAdd := map[string]bool{}
	removed = map[string]bool{}
	addUnique := func(dst *[]string, seen, skip map[string]bool, ids []string) {
		for _, id := range ids {
			if !skip[id] && !seen[id] {
				seen[id] = true
				*dst = append(*dst, id)
			}
		}
	}
	for _, p := range mimeAppsPaths() {
		data, err := os.ReadFile(p)
		if err != nil {
			continue
		}
		scanINI(data, func(section, k, v string) bool {
			if !strings.EqualFold(k, mimeType) {
				return true
			}
			ids := splitSemicolon(v)
			switch section {
			case defaultAppsSection:
				addUnique(&defaults, seenDef, nil, ids)
			case "[Added Associations]":
				addUnique(&added, seenAdd, removed, ids)
			case "[Removed Associations]":
				for _, id := range ids {
					removed[id] = true
				}
			}
			return true
		})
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
			if line == "" || line[0] == '#' {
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
			mt, pat := parts[1], parts[2]
			target, matchPat := lowerBase, strings.ToLower(pat)
			if len(parts) >= 4 && strings.Contains(parts[3], "cs") {
				target, matchPat = base, pat
			}
			if matched, err := filepath.Match(matchPat, target); err != nil || !matched {
				continue
			}
			if weight > bestWeight || (weight == bestWeight && len(pat) > bestLen) {
				bestMIME, bestWeight, bestLen = mt, weight, len(pat)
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
			if e := parseDesktopEntry(filepath.Base(path), path, data); e.Icon != "" {
				names = append(names, e.Icon)
			}
		}
	}
	names = append(names, mimeIconNames(guessMIMEType(path))...)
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
	out := []string{strings.ReplaceAll(mt, "/", "-")}
	if major, _, _ := strings.Cut(mt, "/"); major != "" {
		out = append(out, major+"-x-generic")
	}
	return append(out, "text-x-generic", "application-octet-stream")
}

var (
	iconThemes     = [...]string{"hicolor", "Adwaita", "breeze", "Papirus"}
	iconCategories = [...]string{"apps", "mimetypes", "places", "actions", "devices", "status"}
)

func lookupIconPNG(names []string, size int) ([]byte, bool) {
	if size <= 0 {
		size = 32
	}
	var iconDirs []string
	for _, base := range xdgDataDirs() {
		iconDirs = append(iconDirs, filepath.Join(base, "icons"))
	}
	iconDirs = append(iconDirs, "/usr/share/pixmaps")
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
			for _, cand := range [2]string{filepath.Join(root, name+".png"), filepath.Join(root, name)} {
				if b, ok := loadAndScalePNG(cand, size); ok {
					return b, true
				}
			}
			for _, theme := range iconThemes {
				themeDir := filepath.Join(root, theme)
				if _, err := os.Stat(themeDir); err != nil {
					continue
				}
				for _, sz := range sizeDirs {
					for _, cat := range iconCategories {
						if b, ok := loadAndScalePNG(filepath.Join(themeDir, sz, cat, name+".png"), size); ok {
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
