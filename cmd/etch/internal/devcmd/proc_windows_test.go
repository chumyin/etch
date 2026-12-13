//go:build windows

package devcmd

import (
	"bufio"
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
	"testing"
	"time"

	"golang.org/x/sys/windows"
)

func TestProcWindowsHelper(t *testing.T) {
	switch os.Getenv("ETCH_DEVCMD_WIN_HELPER") {
	case "grandchild":
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "parent":
		exe, err := os.Executable()
		if err != nil {
			os.Exit(2)
		}
		gc := exec.Command(exe, "-test.run=^TestProcWindowsHelper$")
		gc.Env = append(os.Environ(), "ETCH_DEVCMD_WIN_HELPER=grandchild")
		if err := gc.Start(); err != nil {
			os.Exit(3)
		}
		fmt.Printf("%d\n", gc.Process.Pid)
		time.Sleep(30 * time.Second)
		os.Exit(0)
	case "exit":
		os.Exit(0)
	}
}

func winPIDAlive(pid int) bool {
	if pid <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(pid))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	return code == 259
}

func TestWindowsJobObjectTerminateKillsProcessTree(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^TestProcWindowsHelper$")
	cmd.Env = append(os.Environ(), "ETCH_DEVCMD_WIN_HELPER=parent")
	configureChildCmd(cmd)
	if cmd.SysProcAttr == nil || cmd.SysProcAttr.CreationFlags&windows.CREATE_NEW_PROCESS_GROUP == 0 {
		t.Fatal("expected CREATE_NEW_PROCESS_GROUP to be set")
	}

	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("StdoutPipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	detach := attachChildProcess(cmd)
	defer detach()

	doneCh := make(chan error, 1)
	go func() {
		werr := cmd.Wait()
		detach()
		doneCh <- werr
	}()

	line, err := bufio.NewReader(stdout).ReadString('\n')
	if err != nil {
		t.Fatalf("read grandchild pid: %v", err)
	}
	gcPID, err := strconv.Atoi(strings.TrimSpace(line))
	if err != nil || gcPID <= 0 {
		t.Fatalf("invalid grandchild pid %q: %v", line, err)
	}

	waitExit := func(d time.Duration) bool {
		select {
		case <-doneCh:
			return true
		case <-time.After(d):
			return false
		}
	}

	terminateProcess(cmd, waitExit, 2*time.Second)

	childJobsMu.Lock()
	remaining := len(childJobs)
	childJobsMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected childJobs to be empty after terminateProcess, got %d", remaining)
	}
	if winPIDAlive(cmd.Process.Pid) {
		t.Fatalf("expected parent pid %d to be terminated", cmd.Process.Pid)
	}
	if winPIDAlive(gcPID) {
		t.Fatalf("expected grandchild pid %d to be terminated by Job Object", gcPID)
	}
}

func TestWindowsJobObjectDetachCleansUp(t *testing.T) {
	exe, err := os.Executable()
	if err != nil {
		t.Fatalf("os.Executable: %v", err)
	}
	cmd := exec.Command(exe, "-test.run=^TestProcWindowsHelper$")
	cmd.Env = append(os.Environ(), "ETCH_DEVCMD_WIN_HELPER=exit")
	configureChildCmd(cmd)
	if err := cmd.Start(); err != nil {
		t.Fatalf("Start: %v", err)
	}
	detach := attachChildProcess(cmd)
	if err := cmd.Wait(); err != nil {
		t.Fatalf("Wait: %v", err)
	}
	detach()
	detach()

	childJobsMu.Lock()
	remaining := len(childJobs)
	childJobsMu.Unlock()
	if remaining != 0 {
		t.Fatalf("expected childJobs to be empty after detach, got %d", remaining)
	}
}
