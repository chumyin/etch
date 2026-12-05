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
	wakeMu   sync.Mutex
	wakefd   int
	repeatfd int
	framefd  int
	wlfd     int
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
	l := &eventLoop{
		epfd:     -1,
		wakefd:   -1,
		repeatfd: -1,
		framefd:  -1,
		wlfd:     wlfd,
		onSignal: onSignal,
		onRepeat: onRepeat,
		onFrame:  onFrame,
		mainTID:  unix.Gettid(),
	}
	ok := false
	defer func() {
		if !ok {
			l.close()
		}
	}()

	var err error
	if l.epfd, err = unix.EpollCreate1(unix.EPOLL_CLOEXEC); err != nil {
		return nil, fmt.Errorf("wayland: epoll_create1: %w", err)
	}
	if l.wakefd, err = unix.Eventfd(0, unix.EFD_NONBLOCK|unix.EFD_CLOEXEC); err != nil {
		return nil, fmt.Errorf("wayland: eventfd: %w", err)
	}
	if l.repeatfd, err = unix.TimerfdCreate(unix.CLOCK_MONOTONIC, unix.TFD_NONBLOCK|unix.TFD_CLOEXEC); err != nil {
		return nil, fmt.Errorf("wayland: timerfd repeat: %w", err)
	}
	if l.framefd, err = unix.TimerfdCreate(unix.CLOCK_MONOTONIC, unix.TFD_NONBLOCK|unix.TFD_CLOEXEC); err != nil {
		return nil, fmt.Errorf("wayland: timerfd frame: %w", err)
	}

	for _, reg := range []struct {
		fd   int
		tag  int32
		name string
	}{
		{wlfd, epollTagWayland, "wlfd"},
		{l.wakefd, epollTagWake, "wakefd"},
		{l.repeatfd, epollTagRepeat, "repeatfd"},
		{l.framefd, epollTagFrame, "framefd"},
	} {
		err := unix.EpollCtl(l.epfd, unix.EPOLL_CTL_ADD, reg.fd, &unix.EpollEvent{
			Events: unix.EPOLLIN,
			Fd:     reg.tag,
		})
		if err != nil {
			return nil, fmt.Errorf("wayland: epoll_ctl %s: %w", reg.name, err)
		}
	}

	ok = true
	return l, nil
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
	l.wakeMu.Lock()
	if l.wakefd >= 0 {
		_ = unix.Close(l.wakefd)
		l.wakefd = -1
	}
	l.wakeMu.Unlock()
	if l.epfd >= 0 {
		_ = unix.Close(l.epfd)
		l.epfd = -1
	}
}

func (l *eventLoop) wake() {
	if l == nil {
		return
	}
	l.wakeMu.Lock()
	if l.wakefd >= 0 {
		var one uint64 = 1
		_, _ = unix.Write(l.wakefd, unsafe.Slice((*byte)(unsafe.Pointer(&one)), 8))
	}
	l.wakeMu.Unlock()
}

func (l *eventLoop) drainWake() {
	l.wakeMu.Lock()
	if l.wakefd >= 0 {
		var buf [8]byte
		_, _ = unix.Read(l.wakefd, buf[:])
	}
	l.wakeMu.Unlock()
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

func (l *eventLoop) hasPendingTasks() bool {
	if l.signaled.Load() {
		return true
	}
	l.mu.Lock()
	n := len(l.tasks)
	l.mu.Unlock()
	return n > 0
}

func (l *eventLoop) drainTasks() bool {
	didWork := false
	if l.signaled.Swap(false) && l.onSignal != nil {
		l.onSignal()
		didWork = true
	}
	l.mu.Lock()
	batch := l.tasks
	l.tasks = nil
	l.mu.Unlock()
	for _, fn := range batch {
		fn()
		didWork = true
	}
	if l.signaled.Swap(false) && l.onSignal != nil {
		l.onSignal()
		didWork = true
	}
	return didWork
}

func (l *eventLoop) armRepeat(delay, interval time.Duration) {
	if l == nil || l.repeatfd < 0 {
		return
	}
	// timerfd_settime treats a zero Value as disarming the timer; clamp both
	// delay and interval so rate > 0 with delay <= 0 still fires.
	if delay < time.Millisecond {
		delay = time.Millisecond
	}
	if interval < time.Millisecond {
		interval = time.Millisecond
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
	// Dispatch one snapshot of queued Go tasks first, then still poll Wayland
	// non-blockingly so sustained Go work cannot starve compositor events.
	didTasks := l.drainTasks()
	if wl.displayPrepareRead(display) != 0 {
		if wl.displayDispatchPending(display) < 0 {
			return fmt.Errorf("wayland: display error %d", wl.displayGetError(display))
		}
		l.drainTasks()
		wl.displayFlush(display)
		return nil
	}

	wantWrite := false
	if wl.displayFlush(display) < 0 {
		if errCode := wl.displayGetError(display); errCode != 0 {
			wl.displayCancelRead(display)
			return fmt.Errorf("wayland: display flush error %d", errCode)
		}
		// EAGAIN: socket send buffer is full; wait for EPOLLOUT alongside EPOLLIN.
		wantWrite = true
		_ = unix.EpollCtl(l.epfd, unix.EPOLL_CTL_MOD, l.wlfd, &unix.EpollEvent{
			Events: unix.EPOLLIN | unix.EPOLLOUT,
			Fd:     epollTagWayland,
		})
	}

	timeout := -1
	if didTasks || l.hasPendingTasks() {
		timeout = 0
	}
	var events [16]unix.EpollEvent
	n, err := unix.EpollWait(l.epfd, events[:], timeout)
	if wantWrite {
		_ = unix.EpollCtl(l.epfd, unix.EPOLL_CTL_MOD, l.wlfd, &unix.EpollEvent{
			Events: unix.EPOLLIN,
			Fd:     epollTagWayland,
		})
	}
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
			if events[i].Events&^unix.EPOLLOUT != 0 {
				wlReadable = true
			}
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
