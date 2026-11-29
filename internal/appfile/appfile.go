//go:build !js

package appfile

import (
	"crypto/rand"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"syscall"
	"time"
)

// RandomText returns 26 random base32 characters (128 bits).
func RandomText() string { return rand.Text() }

// Replace renames from over to, its sibling, retrying while Windows reports
// it in use: a read by Read does not block it, only another program holding
// to open without sharing deletion.
func Replace(from, to string) error {
	return retryInUse(func() error { return renameOver(from, to) })
}

// Read reads a file of the app, retrying while Windows reports it in use, or
// reports it missing while it is being replaced.
func Read(path string) (data []byte, err error) {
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

// beingReplaced reports whether path is being replaced: Write's temporary
// sibling stays in place until its rename completes.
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
			!errors.Is(err, syscall.Errno(32)) && !errors.Is(err, syscall.Errno(5)) {
			return err
		}
		inUseWait(i)
	}
}

var inUseWait = func(i int) { time.Sleep(time.Duration(i) * 100 * time.Millisecond) }

// Write writes a file of the app's own atomically via a temporary sibling
// renamed over path.
func Write(path string, write func(io.Writer) error) error {
	f, err := createSibling(path)
	if err != nil {
		return err
	}
	err = writeAndSync(f, write)
	if cerr := f.Close(); err == nil {
		err = cerr
	}
	if err == nil {
		err = Replace(f.Name(), path)
	}
	if err != nil {
		os.Remove(f.Name())
	}
	return err
}

func createSibling(path string) (*os.File, error) {
	dir, base := filepath.Split(path)
	for range 10 {
		f, err := os.OpenFile(filepath.Join(dir, "."+base+"."+RandomText()[:8]+".tmp"), os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o666)
		if !errors.Is(err, fs.ErrExist) {
			return f, err
		}
	}
	return nil, errors.New("etch: cannot create a temporary file next to " + path)
}

func writeAndSync(f *os.File, write func(io.Writer) error) error {
	if err := write(f); err != nil {
		return err
	}
	return f.Sync()
}
