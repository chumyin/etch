//go:build !windows

package devcmd

import (
	"crypto/sha256"
	"encoding/hex"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

func configureChildCmd(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
}

func attachChildProcess(_ *exec.Cmd) func() {
	return func() {}
}

func terminateProcess(cmd *exec.Cmd, waitExit func(time.Duration) bool, grace time.Duration) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	pid := cmd.Process.Pid
	if pid <= 0 {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGTERM)
	if waitExit(grace) {
		return
	}
	_ = syscall.Kill(-pid, syscall.SIGKILL)
	_ = waitExit(grace)
}

func defaultControlAddr(workDir string) string {
	sum := sha256.Sum256([]byte(workDir))
	tag := hex.EncodeToString(sum[:4])
	// Keep path short under /tmp so Darwin's 104-byte sun_path limit is never exceeded.
	return filepath.Join("/tmp", "etch-dev-"+tag+".sock")
}
