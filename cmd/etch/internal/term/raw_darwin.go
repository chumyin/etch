//go:build darwin

package term

import (
	"sync"

	"golang.org/x/sys/unix"
)

func EnterRawMode(fd int) (func(), bool) {
	orig, err := unix.IoctlGetTermios(fd, unix.TIOCGETA)
	if err != nil {
		return func() {}, false
	}
	raw := *orig
	// Cbreak-like mode: disable canonical line buffering and echo while preserving
	// ISIG so Ctrl+C / Ctrl+Z signals continue to behave naturally in the terminal.
	raw.Lflag &^= unix.ECHO | unix.ICANON
	raw.Iflag &^= unix.IXON | unix.ICRNL
	raw.Cc[unix.VMIN] = 1
	raw.Cc[unix.VTIME] = 0
	if err := unix.IoctlSetTermios(fd, unix.TIOCSETA, &raw); err != nil {
		return func() {}, false
	}
	var once sync.Once
	restoreCopy := *orig
	return func() {
		once.Do(func() {
			_ = unix.IoctlSetTermios(fd, unix.TIOCSETA, &restoreCopy)
		})
	}, true
}

func Size(fd int) (width, height int) {
	ws, err := unix.IoctlGetWinsize(fd, unix.TIOCGWINSZ)
	if err != nil || ws == nil || ws.Col == 0 || ws.Row == 0 {
		return 100, 30
	}
	return int(ws.Col), int(ws.Row)
}
