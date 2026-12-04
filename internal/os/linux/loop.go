//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"fmt"
	"sync"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/unix"
)

const (
	epollTagWayland = 1
	epollTagWake    = 2
	epollTagRepeat  = 3
	epollTagFrame   = 4
)

type eventLoop struct {
	epfd     int
	wakefd   int
	repeatfd int
	framefd  int
	wlfd     int
	waking   atomic.Bool
	signaled atomic.Bool
	quit     atomic.Bool
	mu       sync.Mutex
	tasks    []func()
	onSignal func()
	onRepeat func()
	onFrame  func()
	mainTID  int
}

func newEventLoop(wlfd int, onSignal, onRepeat, onFrame func()) (*eventLoop, error) {
	epfd, err := unix.EpollCreate1(unix.EPOLL_CLOEXEC)
	if err != nil {
		return nil, fmt.Errorf("wayland: epoll_create1: %w", err)
	}
	wakefd, err := unix.Eventfd(0, unix.EFD_NONBLOCK|unix.EFD_CLOEXEC)
	if err != nil {
		_ = unix.Close(epfd)
		return nil, fmt.Errorf("wayland: eventfd: %w", err)
	}
	repeatfd, err := unix.TimerfdCreate(unix.CLOCK_MONOTONIC, unix.TFD_NONBLOCK|unix.TFD_CLOEXEC)
	if err != nil {
		_ = unix.Close(wakefd)
		_ = unix.Close(epfd)
		return nil, fmt.Errorf("wayland: timerfd repeat: %w", err)
	}
	framefd, err := unix.TimerfdCreate(unix.CLOCK_MONOTONIC, unix.TFD_NONBLOCK|unix.TFD_CLOEXEC)
	if err != nil {
		_ = unix.Close(repeatfd)
		_ = unix.Close(wakefd)
		_ = unix.Close(epfd)
		return nil, fmt.Errorf("wayland: timerfd frame: %w", err)
	}

	add := func(fd int, tag uint64) error {
		return unix.EpollCtl(epfd, unix.EPOLL_CTL_ADD, fd, &unix.EpollEvent{
			Events: unix.EPOLLIN,
			Fd:     int32(tag),
		})
	}
	if err := add(wlfd, epollTagWayland); err != nil {
		_ = unix.Close(framefd)
		_ = unix.Close(repeatfd)
		_ = unix.Close(wakefd)
		_ = unix.Close(epfd)
		return nil, fmt.Errorf("wayland: epoll_ctl wlfd: %w", err)
	}
	if err := add(wakefd, epollTagWake); err != nil {
		_ = unix.Close(framefd)
		_ = unix.Close(repeatfd)
		_ = unix.Close(wakefd)
		_ = unix.Close(epfd)
		return nil, fmt.Errorf("wayland: epoll_ctl wakefd: %w", err)
	}
	if err := add(repeatfd, epollTagRepeat); err != nil {
		_ = unix.Close(framefd)
		_ = unix.Close(repeatfd)
		_ = unix.Close(wakefd)
		_ = unix.Close(epfd)
		return nil, fmt.Errorf("wayland: epoll_ctl repeatfd: %w", err)
	}
	if err := add(framefd, epollTagFrame); err != nil {
		_ = unix.Close(framefd)
		_ = unix.Close(repeatfd)
		_ = unix.Close(wakefd)
		_ = unix.Close(epfd)
		return nil, fmt.Errorf("wayland: epoll_ctl framefd: %w", err)
	}

	return &eventLoop{
		epfd:     epfd,
		wakefd:   wakefd,
		repeatfd: repeatfd,
		framefd:  framefd,
		wlfd:     wlfd,
		onSignal: onSignal,
		onRepeat: onRepeat,
		onFrame:  onFrame,
		mainTID:  unix.Gettid(),
	}, nil
}

func (l *eventLoop) close() {
	if l == nil {
		return
	}
	if l.framefd >= 0 {
		_ = unix.Close(l.framefd)
		l.framefd = -1
	}
	if l.repeatfd >= 0 {
		_ = unix.Close(l.repeatfd)
		l.repeatfd = -1
	}
	if l.wakefd >= 0 {
		_ = unix.Close(l.wakefd)
		l.wakefd = -1
	}
	if l.epfd >= 0 {
		_ = unix.Close(l.epfd)
		l.epfd = -1
	}
}

func (l *eventLoop) wake() {
	if l == nil || l.wakefd < 0 {
		return
	}
	if l.waking.Swap(true) {
		return
	}
	var one uint64 = 1
	_, _ = unix.Write(l.wakefd, unsafe.Slice((*byte)(unsafe.Pointer(&one)), 8))
}

func (l *eventLoop) drainWake() {
	l.waking.Store(false)
	var buf [8]byte
	_, _ = unix.Read(l.wakefd, buf[:])
}

func (l *eventLoop) post(fn func()) {
	if fn == nil {
		return
	}
	l.mu.Lock()
	l.tasks = append(l.tasks, fn)
	l.mu.Unlock()
	l.wake()
}

func (l *eventLoop) signal() {
	l.signaled.Store(true)
	l.wake()
}

func (l *eventLoop) drainTasks() bool {
	didWork := false
	if l.signaled.Swap(false) && l.onSignal != nil {
		l.onSignal()
		didWork = true
	}
	for {
		l.mu.Lock()
		if len(l.tasks) == 0 {
			l.mu.Unlock()
			return didWork
		}
		batch := l.tasks
		l.tasks = nil
		l.mu.Unlock()
		for _, fn := range batch {
			fn()
			didWork = true
		}
		if l.signaled.Swap(false) && l.onSignal != nil {
			l.onSignal()
		}
	}
}

func (l *eventLoop) armRepeat(delay, interval time.Duration) {
	if l == nil || l.repeatfd < 0 {
		return
	}
	spec := unix.ItimerSpec{
		Value:    unix.NsecToTimespec(delay.Nanoseconds()),
		Interval: unix.NsecToTimespec(interval.Nanoseconds()),
	}
	_ = unix.TimerfdSettime(l.repeatfd, 0, &spec, nil)
}

func (l *eventLoop) disarmRepeat() {
	if l == nil || l.repeatfd < 0 {
		return
	}
	var zero unix.ItimerSpec
	_ = unix.TimerfdSettime(l.repeatfd, 0, &zero, nil)
}

func (l *eventLoop) armFrameTimer(d time.Duration) {
	if l == nil || l.framefd < 0 {
		return
	}
	if d < time.Microsecond {
		d = time.Microsecond
	}
	spec := unix.ItimerSpec{
		Value: unix.NsecToTimespec(d.Nanoseconds()),
	}
	_ = unix.TimerfdSettime(l.framefd, 0, &spec, nil)
}

func (l *eventLoop) step(wl *wlLib, display uintptr) error {
	// Dispatch any already-queued Go tasks or pending Wayland events first.
	if l.drainTasks() {
		wl.displayFlush(display)
		return nil
	}
	for wl.displayPrepareRead(display) != 0 {
		if wl.displayDispatchPending(display) < 0 {
			return fmt.Errorf("wayland: display error %d", wl.displayGetError(display))
		}
		l.drainTasks()
		wl.displayFlush(display)
		return nil
	}

	if wl.displayFlush(display) < 0 {
		wl.displayCancelRead(display)
		if errCode := wl.displayGetError(display); errCode != 0 {
			return fmt.Errorf("wayland: display flush error %d", errCode)
		}
		return nil
	}

	var events [16]unix.EpollEvent
	n, err := unix.EpollWait(l.epfd, events[:], -1)
	if err != nil {
		wl.displayCancelRead(display)
		if err == unix.EINTR {
			return nil
		}
		return fmt.Errorf("wayland: epoll_wait: %w", err)
	}

	wlReadable := false
	repeatFired := false
	frameFired := false
	for i := range n {
		switch events[i].Fd {
		case epollTagWayland:
			wlReadable = true
		case epollTagWake:
			l.drainWake()
		case epollTagRepeat:
			var buf [8]byte
			_, _ = unix.Read(l.repeatfd, buf[:])
			repeatFired = true
		case epollTagFrame:
			var buf [8]byte
			_, _ = unix.Read(l.framefd, buf[:])
			frameFired = true
		}
	}

	if wlReadable {
		if wl.displayReadEvents(display) < 0 {
			return fmt.Errorf("wayland: read_events error %d", wl.displayGetError(display))
		}
		if wl.displayDispatchPending(display) < 0 {
			return fmt.Errorf("wayland: dispatch_pending error %d", wl.displayGetError(display))
		}
	} else {
		wl.displayCancelRead(display)
	}

	if repeatFired && l.onRepeat != nil {
		l.onRepeat()
	}
	if frameFired && l.onFrame != nil {
		l.onFrame()
	}
	l.drainTasks()
	wl.displayFlush(display)
	return nil
}
