//go:build !windows

package appfile

import "os"

func readShared(path string) ([]byte, error) { return os.ReadFile(path) }

func openShared(path string) (*os.File, error) { return os.Open(path) }

func renameOver(from, to string) error { return os.Rename(from, to) }
