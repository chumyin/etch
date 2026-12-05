//go:build windows

package devcmd

import (
	"net"
	"os/exec"
	"time"
)

func configureChildCmd(_ *exec.Cmd) {}

func terminateProcess(cmd *exec.Cmd, waitExit func(time.Duration) bool, grace time.Duration) {
	if cmd == nil || cmd.Process == nil {
		return
	}
	_ = cmd.Process.Kill()
	_ = waitExit(grace)
}

func defaultControlAddr(_ string) string {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return "127.0.0.1:49321"
	}
	addr := ln.Addr().String()
	_ = ln.Close()
	return addr
}
