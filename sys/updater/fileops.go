package updater

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// renameFile renames from to to, retrying while Windows reports the file in use.
func renameFile(from, to string) error {
	return retryInUse(func() error { return os.Rename(from, to) })
}

// replaceFile atomically replaces to with its sibling from, retrying on Windows
// sharing violations.
func replaceFile(from, to string) error {
	return retryInUse(func() error { return renameOver(from, to) })
}

// readAppFile reads path, retrying while Windows reports it in use or briefly
// missing during an atomic replacement.
func readAppFile(path string) (data []byte, err error) {
	read := func() error {
		data, err = readShared(path)
		return err
	}
	for i := 1; ; i++ {
		err = retryInUse(read)
		if i == 5 || runtime.GOOS != "windows" || !errors.Is(err, fs.ErrNotExist) {
			return data, err
		}
		if !beingReplaced(path) {
			err = retryInUse(read)
			return data, err
		}
		time.Sleep(time.Duration(i) * 10 * time.Millisecond)
	}
}

func beingReplaced(path string) bool {
	dir, base := filepath.Split(path)
	entries, _ := os.ReadDir(dir)
	for _, e := range entries {
		if name := e.Name(); strings.HasPrefix(name, "."+base+".") && strings.HasSuffix(name, ".tmp") {
			return true
		}
	}
	return false
}

func retryInUse(f func() error) error {
	for i := 1; ; i++ {
		err := f()
		if err == nil || i == 16 || runtime.GOOS != "windows" ||
			// ERROR_SHARING_VIOLATION (32) or ERROR_ACCESS_DENIED (5) while a
			// file is being replaced or scanned by antivirus/indexer.
			!errors.Is(err, syscall.Errno(32)) && !errors.Is(err, syscall.Errno(5)) {
			return err
		}
		inUseWait(i)
	}
}

var inUseWait = func(i int) { time.Sleep(time.Duration(i) * 100 * time.Millisecond) }
