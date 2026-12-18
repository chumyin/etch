package update

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"syscall"
	"time"
)

// FileList is the file in an app directory on Linux and Windows that names the
// top-level entries installed by that version, one per line: the build packager
// writes it into the app, and the updater rewrites it with the entries of each
// update it installs. An update removes entries named in the replaced version's
// list that the new version lacks, leaving entries outside the list (such as
// portable data or an installer's uninstaller) untouched. macOS app bundles do
// not use FileList because updates replace the whole bundle.
const FileList = ".app-files"

// WriteFileList writes the FileList of dir, naming entries (FileList and
// anything that is not a direct entry name of dir left out), through a
// temporary file renamed into place so that the list is never half written.
func WriteFileList(dir string, entries []string) error {
	var names []string
	for _, e := range entries {
		if fileListName(e) {
			names = append(names, e)
		}
	}
	slices.Sort(names)
	names = slices.Compact(names)
	var b strings.Builder
	for _, n := range names {
		b.WriteString(n)
		b.WriteByte('\n')
	}
	f, err := os.CreateTemp(dir, FileList+".*.tmp")
	if err != nil {
		return err
	}
	_, err = f.WriteString(b.String())
	if err == nil && runtime.GOOS != "windows" {
		err = f.Chmod(0o644)
	}
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		for i := 1; ; i++ {
			err = os.Rename(f.Name(), filepath.Join(dir, FileList))
			if err == nil || i >= 10 || runtime.GOOS != "windows" ||
				(!errors.Is(err, syscall.Errno(32)) && !errors.Is(err, syscall.Errno(5))) {
				break
			}
			time.Sleep(time.Duration(i) * 100 * time.Millisecond)
		}
	}
	if err != nil {
		_ = os.Remove(f.Name())
	}
	return err
}

// ParseFileList returns the entries that the content of a FileList names,
// leaving out FileList and lines that are not the name of an entry of the
// directory itself, which an update must never remove.
func ParseFileList(b []byte) []string {
	var names []string
	for line := range strings.Lines(string(b)) {
		if n := strings.TrimRight(line, "\r\n"); fileListName(n) {
			names = append(names, n)
		}
	}
	return names
}

// fileListName reports whether name can be in a FileList: the name of an
// entry of the directory, other than FileList.
func fileListName(name string) bool {
	return name != "" && name != "." && name != ".." && name != FileList &&
		!strings.ContainsAny(name, "/\\\x00\r\n")
}
