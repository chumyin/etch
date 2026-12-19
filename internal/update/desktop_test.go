package update

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"syscall"
	"testing"
)

func TestDesktopEntry(t *testing.T) {
	dir := t.TempDir()
	packaged := "[Desktop Entry]\nName=My App\nExec=my-app %U\nIcon=my-app\nX-Other=Exec=my-app\nTryExec=my-app-helper\nKeywords=a;b;"
	want := "[Desktop Entry]\nName=My App\nExec=\"" + escapeDesktopQuoted(dir+"/my-app") + "\" %U\nIcon=my-app\nX-Other=Exec=my-app\nTryExec=my-app-helper\nKeywords=a;b;\n"
	if got := desktopEntry(packaged, dir, "my-app"); got != want {
		t.Errorf("without an icon:\n%s\nwant:\n%s", got, want)
	}
	if err := os.WriteFile(filepath.Join(dir, "my-app.png"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	want = "[Desktop Entry]\nName=My App\nExec=\"" + escapeDesktopQuoted(dir+"/my-app") + "\"\nIcon=" + dir + "/my-app.png\n"
	if got := desktopEntry("[Desktop Entry]\nName=My App\nExec=my-app\nIcon=my-app\n", dir, "my-app"); got != want {
		t.Errorf("with an icon:\n%s\nwant:\n%s", got, want)
	}
	if got := desktopEntry("[Desktop Entry]\nExec=my-app-helper\n", dir, "my-app"); got != "[Desktop Entry]\nExec=my-app-helper\n" {
		t.Errorf("another executable: %q", got)
	}
	if err := os.WriteFile(filepath.Join(dir, "my-app.svg"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	want = "[Desktop Entry]\nName=My App\nExec=\"" + escapeDesktopQuoted(dir+"/my-app") + "\"\nIcon=" + dir + "/my-app.svg\n"
	if got := desktopEntry("[Desktop Entry]\nName=My App\nExec=my-app\nIcon=my-app\n", dir, "my-app"); got != want {
		t.Errorf("with svg icon:\n%s\nwant:\n%s", got, want)
	}
	if runtime.GOOS != "windows" {
		specialDir := `/opt/my "quoted" $app\` + "`" + `dir`
		entry := desktopEntry("[Desktop Entry]\nExec=my-app %U\n", specialDir, "my-app")
		wantExec := `Exec="/opt/my \"quoted\" \$app\\` + "\\`" + `dir/my-app" %U`
		if entry != "[Desktop Entry]\n"+wantExec+"\n" {
			t.Errorf("escaped Exec:\n%s\nwant:\n%s", entry, wantExec)
		}
		if got := registeredExec(entry); got != specialDir+"/my-app" {
			t.Errorf("registeredExec round-trip = %q, want %q", got, specialDir+"/my-app")
		}
	}
}

func TestRefreshDesktopEntry(t *testing.T) {
	data := t.TempDir()
	t.Setenv("XDG_DATA_HOME", data)
	root := t.TempDir()
	dir := filepath.Join(root, "my-app.app")
	link := filepath.Join(t.TempDir(), "home")
	if err := os.Symlink(root, link); err != nil {
		if errors.Is(err, syscall.Errno(1314)) {
			t.Skip("creating a link needs a privilege:", err)
		}
		t.Fatal(err)
	}
	linked := filepath.Join(link, "my-app.app")
	entry := func(mime string) string {
		return "[Desktop Entry]\nType=Application\nName=My App\nExec=my-app %U\nIcon=my-app\nMimeType=" + mime + "\n"
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	for name, content := range map[string]string{"my-app": "", "my-app.png": "", "my-app.desktop": entry("application/x-note;"), "my-app.xml": "<note/>"} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	entryPath := filepath.Join(data, "applications", "my-app.desktop")
	mimePath := filepath.Join(data, "mime", "packages", "my-app.xml")
	read := func(p string) string {
		t.Helper()
		b, err := os.ReadFile(p)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}

	// Not registered yet: nothing is created.
	if err := RefreshDesktopEntry(dir, "my-app"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(data, "applications")); err == nil {
		t.Error("registered an app that was not")
	}
	if err := os.MkdirAll(filepath.Dir(entryPath), 0o755); err != nil {
		t.Fatal(err)
	}
	other := "[Desktop Entry]\nExec=/opt/my-app/my-app %U\n"
	if err := os.WriteFile(entryPath, []byte(other), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RefreshDesktopEntry(dir, "my-app"); err != nil {
		t.Fatal(err)
	}
	if got := read(entryPath); got != other {
		t.Errorf("replaced the entry of another install:\n%s", got)
	}

	// Registered install: update adds a MIME type.
	if err := os.WriteFile(entryPath, []byte(desktopEntry(entry("application/x-note;"), linked, "my-app")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "my-app.desktop"), []byte(entry("application/x-note;application/x-todo;")), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "my-app.xml"), []byte("<note/><todo/>"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := RefreshDesktopEntry(dir, "my-app"); err != nil {
		t.Fatal(err)
	}
	want := "[Desktop Entry]\nType=Application\nName=My App\nExec=\"" + escapeDesktopQuoted(linked+"/my-app") + "\" %U\nIcon=" + linked + "/my-app.png\nMimeType=application/x-note;application/x-todo;\n"
	if got := read(entryPath); got != want {
		t.Errorf("entry:\n%s\nwant:\n%s", got, want)
	}
	if got := read(mimePath); got != "<note/><todo/>" {
		t.Errorf("MIME package %q", got)
	}
	if runtime.GOOS != "windows" {
		for _, p := range []string{entryPath, mimePath} {
			info, err := os.Stat(p)
			if err != nil {
				t.Fatal(err)
			}
			if got := info.Mode().Perm(); got != 0o644 {
				t.Errorf("%s mode = %04o, want 0644", p, got)
			}
		}
	}

	// Update drops MIME types.
	if err := os.Remove(filepath.Join(dir, "my-app.xml")); err != nil {
		t.Fatal(err)
	}
	if err := RefreshDesktopEntry(dir, "my-app"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(mimePath); err == nil {
		t.Error("the MIME package of a version without file types stayed")
	}
}
