package appfile

import (
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
)

func openShared(path string) (*os.File, error) {
	p, err := syscall.UTF16PtrFromString(path)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	h, err := syscall.CreateFile(p, syscall.GENERIC_READ, syscall.FILE_SHARE_READ|syscall.FILE_SHARE_WRITE|syscall.FILE_SHARE_DELETE, nil, syscall.OPEN_EXISTING, syscall.FILE_ATTRIBUTE_NORMAL, 0)
	if err != nil {
		return nil, &os.PathError{Op: "open", Path: path, Err: err}
	}
	return os.NewFile(uintptr(h), path), nil
}

func readShared(path string) ([]byte, error) {
	f, err := openShared(path)
	if err != nil {
		return nil, err
	}
	defer f.Close()
	return io.ReadAll(f)
}

func renameOver(from, to string) error {
	dir := filepath.Dir(to)
	if filepath.Dir(from) != dir {
		return os.Rename(from, to)
	}
	root, err := openRootShared(dir)
	if err != nil {
		return err
	}
	defer root.Close()
	err = root.Rename(filepath.Base(from), filepath.Base(to))
	if le := (*os.LinkError)(nil); errors.As(err, &le) {
		err = &os.LinkError{Op: "rename", Old: from, New: to, Err: le.Err}
	}
	return err
}

func openRootShared(path string) (*os.Root, error) {
	if filepath.Dir(path) == path {
		return os.OpenRoot(path)
	}
	parent, err := os.OpenRoot(filepath.Dir(path))
	if err != nil {
		return nil, err
	}
	defer parent.Close()
	return parent.OpenRoot(filepath.Base(path))
}
