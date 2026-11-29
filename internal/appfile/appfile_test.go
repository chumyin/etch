package appfile

import (
	"io"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestAppFileReadDoesNotBlockReplace(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "index.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := openShared(path)
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	tmp := filepath.Join(dir, ".index.json.tmp")
	if err := os.WriteFile(tmp, []byte("new"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := renameOver(tmp, path); err != nil {
		t.Fatalf("replacing a file the app reads: %v", err)
	}
	if b, err := io.ReadAll(f); err != nil || string(b) != "old" {
		t.Errorf("read %q, %v from the file opened before the replace", b, err)
	}
	if b, err := Read(path); err != nil || string(b) != "new" {
		t.Errorf("read %q, %v after the replace", b, err)
	}
}

func TestAppFileInUse(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("only Windows keeps open files from being replaced")
	}
	path := filepath.Join(t.TempDir(), "index.json")
	if err := os.WriteFile(path, []byte("old"), 0o644); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { f.Close() })
	wait := inUseWait
	defer func() { inUseWait = wait }()
	waits := 0
	inUseWait = func(int) { waits++; f.Close() }
	if err := Write(path, func(w io.Writer) error { _, err := io.WriteString(w, "new"); return err }); err != nil {
		t.Fatal(err)
	}
	if waits == 0 {
		t.Error("the file another program had open was replaced at once")
	}
	if b, err := Read(path); err != nil || string(b) != "new" {
		t.Errorf("read %q, %v after the replace", b, err)
	}
	inUseWait = wait
	done := make(chan struct{})
	go func() {
		defer close(done)
		for range 200 {
			if err := Write(path, func(w io.Writer) error { _, err := io.WriteString(w, "x"); return err }); err != nil {
				t.Errorf("write: %v", err)
				return
			}
		}
	}()
	for {
		select {
		case <-done:
			return
		default:
		}
		if _, err := Read(path); err != nil {
			t.Errorf("read while replaced: %v", err)
			<-done
			return
		}
	}
}
