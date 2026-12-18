//go:build !windows

package updater

import (
	"errors"
	"os"
	"syscall"
)

func readShared(path string) ([]byte, error) { return os.ReadFile(path) }

func renameOver(from, to string) error { return os.Rename(from, to) }

func pidAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	err := syscall.Kill(pid, 0)
	return err == nil || errors.Is(err, syscall.EPERM)
}
