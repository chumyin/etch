//go:build darwin && !ios

package watch

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"sync/atomic"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	kCFStringEncodingUTF8 = 0x08000100

	kFSEventStreamEventIdSinceNow = ^uint64(0)

	kFSEventStreamCreateFlagNoDefer    = 0x00000002
	kFSEventStreamCreateFlagWatchRoot  = 0x00000004
	kFSEventStreamCreateFlagFileEvents = 0x00000010

	kFSEventStreamEventFlagMustScanSubDirs = 0x00000001
	kFSEventStreamEventFlagUserDropped     = 0x00000002
	kFSEventStreamEventFlagKernelDropped   = 0x00000004
	kFSEventStreamEventFlagRootChanged     = 0x00000020
	kFSEventStreamEventFlagMount           = 0x00000040
	kFSEventStreamEventFlagUnmount         = 0x00000080

	kFSEventStreamEventFlagItemCreated       = 0x00000100
	kFSEventStreamEventFlagItemRemoved       = 0x00000200
	kFSEventStreamEventFlagItemInodeMetaMod  = 0x00000400
	kFSEventStreamEventFlagItemRenamed       = 0x00000800
	kFSEventStreamEventFlagItemModified      = 0x00001000
	kFSEventStreamEventFlagItemFinderInfoMod = 0x00002000
	kFSEventStreamEventFlagItemChangeOwner   = 0x00004000
	kFSEventStreamEventFlagItemXattrMod      = 0x00008000
	kFSEventStreamEventFlagItemIsDir         = 0x00020000
	kFSEventStreamEventFlagItemCloned        = 0x00400000
)

type fsEventStreamContext struct {
	version         int
	info            uintptr
	retain          uintptr
	release         uintptr
	copyDescription uintptr
}

var darwinAPI struct {
	once sync.Once
	err  error

	cfStringCreateWithCString func(alloc uintptr, cStr *byte, encoding uint32) uintptr
	cfArrayCreate             func(alloc uintptr, values *uintptr, numValues int, callBacks uintptr) uintptr
	cfRelease                 func(cf uintptr)
	cfTypeArrayCallBacks      uintptr

	fsEventStreamCreate           func(alloc, callback uintptr, ctx *fsEventStreamContext, paths uintptr, sinceWhen uint64, latency float64, flags uint32) uintptr
	fsEventStreamSetDispatchQueue func(stream, queue uintptr)
	fsEventStreamStart            func(stream uintptr) bool
	fsEventStreamStop             func(stream uintptr)
	fsEventStreamInvalidate       func(stream uintptr)
	fsEventStreamRelease          func(stream uintptr)

	dispatchQueueCreate func(label *byte, attr uintptr) uintptr
	dispatchSyncF       func(queue, ctx, work uintptr)
	dispatchRelease     func(obj uintptr)

	streamCallback uintptr
	noopBarrier    uintptr
}

var darwinRegistry struct {
	mu       sync.Mutex
	nextID   uintptr
	watchers map[uintptr]*darwinBackend
}

func initDarwinAPI() error {
	darwinAPI.once.Do(func() {
		libCF, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			darwinAPI.err = fmt.Errorf("watch: load CoreFoundation: %w", err)
			return
		}
		libCS, err := purego.Dlopen("/System/Library/Frameworks/CoreServices.framework/CoreServices", purego.RTLD_GLOBAL|purego.RTLD_NOW)
		if err != nil {
			darwinAPI.err = fmt.Errorf("watch: load CoreServices: %w", err)
			return
		}
		arrayCB, err := purego.Dlsym(libCF, "kCFTypeArrayCallBacks")
		if err != nil || arrayCB == 0 {
			darwinAPI.err = fmt.Errorf("watch: resolve kCFTypeArrayCallBacks: %w", err)
			return
		}
		darwinAPI.cfTypeArrayCallBacks = arrayCB

		purego.RegisterLibFunc(&darwinAPI.cfStringCreateWithCString, libCF, "CFStringCreateWithCString")
		purego.RegisterLibFunc(&darwinAPI.cfArrayCreate, libCF, "CFArrayCreate")
		purego.RegisterLibFunc(&darwinAPI.cfRelease, libCF, "CFRelease")

		purego.RegisterLibFunc(&darwinAPI.fsEventStreamCreate, libCS, "FSEventStreamCreate")
		purego.RegisterLibFunc(&darwinAPI.fsEventStreamSetDispatchQueue, libCS, "FSEventStreamSetDispatchQueue")
		purego.RegisterLibFunc(&darwinAPI.fsEventStreamStart, libCS, "FSEventStreamStart")
		purego.RegisterLibFunc(&darwinAPI.fsEventStreamStop, libCS, "FSEventStreamStop")
		purego.RegisterLibFunc(&darwinAPI.fsEventStreamInvalidate, libCS, "FSEventStreamInvalidate")
		purego.RegisterLibFunc(&darwinAPI.fsEventStreamRelease, libCS, "FSEventStreamRelease")

		purego.RegisterLibFunc(&darwinAPI.dispatchQueueCreate, purego.RTLD_DEFAULT, "dispatch_queue_create")
		purego.RegisterLibFunc(&darwinAPI.dispatchSyncF, purego.RTLD_DEFAULT, "dispatch_sync_f")
		purego.RegisterLibFunc(&darwinAPI.dispatchRelease, purego.RTLD_DEFAULT, "dispatch_release")

		darwinAPI.streamCallback = purego.NewCallback(darwinFSEventCallback)
		darwinAPI.noopBarrier = purego.NewCallback(func(uintptr) {})
	})
	return darwinAPI.err
}

func darwinFSEventCallback(_, clientInfo, numEvents, eventPaths, eventFlags, _ uintptr) {
	n := int(numEvents)
	if n <= 0 || eventPaths == 0 || eventFlags == 0 {
		return
	}

	darwinRegistry.mu.Lock()
	be := darwinRegistry.watchers[clientInfo]
	darwinRegistry.mu.Unlock()
	if be == nil || be.closed.Load() {
		return
	}

	pathPtrs := unsafe.Slice(*(**uintptr)(unsafe.Pointer(&eventPaths)), n)
	flags := unsafe.Slice(*(**uint32)(unsafe.Pointer(&eventFlags)), n)

	for i := range n {
		if be.closed.Load() {
			return
		}
		rawPath := goCString(pathPtrs[i])
		if rawPath == "" {
			continue
		}
		mapped := be.w.remapPath(rawPath)
		f := flags[i]
		isDir := f&kFSEventStreamEventFlagItemIsDir != 0
		op, overflow := darwinFlagsToOp(f)
		if op == 0 && !overflow {
			continue
		}
		if overflow {
			isDir = true
		} else if be.w.isIgnored(mapped, isDir) {
			continue
		}
		be.w.push(Event{
			Path:     mapped,
			Op:       op,
			IsDir:    isDir,
			Overflow: overflow,
		})
	}
}

func darwinFlagsToOp(f uint32) (Op, bool) {
	var op Op
	overflow := f&(kFSEventStreamEventFlagMustScanSubDirs|
		kFSEventStreamEventFlagUserDropped|
		kFSEventStreamEventFlagKernelDropped|
		kFSEventStreamEventFlagRootChanged|
		kFSEventStreamEventFlagMount|
		kFSEventStreamEventFlagUnmount) != 0
	if overflow {
		op |= OpOverflow
	}
	if f&(kFSEventStreamEventFlagItemCreated|kFSEventStreamEventFlagItemCloned) != 0 {
		op |= OpCreate
	}
	if f&kFSEventStreamEventFlagItemModified != 0 {
		op |= OpWrite
	}
	if f&kFSEventStreamEventFlagItemRemoved != 0 {
		op |= OpRemove
	}
	if f&kFSEventStreamEventFlagItemRenamed != 0 {
		op |= OpRename
	}
	if f&(kFSEventStreamEventFlagItemInodeMetaMod|
		kFSEventStreamEventFlagItemFinderInfoMod|
		kFSEventStreamEventFlagItemChangeOwner|
		kFSEventStreamEventFlagItemXattrMod) != 0 {
		op |= OpChmod
	}
	return op, overflow
}

func goCString(p uintptr) string {
	if p == 0 {
		return ""
	}
	base := *(**byte)(unsafe.Pointer(&p))
	var n int
	for *(*byte)(unsafe.Add(unsafe.Pointer(base), n)) != 0 {
		n++
	}
	return string(unsafe.Slice(base, n))
}

type darwinBackend struct {
	w      *Watcher
	id     uintptr
	stream uintptr
	queue  uintptr
	closed atomic.Bool
}

func backendSupported() bool      { return true }
func backendNativeCoalesce() bool { return true }

func startBackend(w *Watcher, cfg config) (backend, error) {
	if err := initDarwinAPI(); err != nil {
		return nil, err
	}

	cfPaths := make([]uintptr, 0, len(w.roots))
	releaseCFPaths := func() {
		for _, p := range cfPaths {
			if p != 0 {
				darwinAPI.cfRelease(p)
			}
		}
	}
	for _, r := range w.roots {
		cstr := make([]byte, len(r.real)+1)
		copy(cstr, r.real)
		s := darwinAPI.cfStringCreateWithCString(0, &cstr[0], kCFStringEncodingUTF8)
		runtime.KeepAlive(cstr)
		if s == 0 {
			releaseCFPaths()
			return nil, errors.New("watch: CFStringCreateWithCString failed")
		}
		cfPaths = append(cfPaths, s)
	}

	pathsArray := darwinAPI.cfArrayCreate(0, &cfPaths[0], len(cfPaths), darwinAPI.cfTypeArrayCallBacks)
	runtime.KeepAlive(cfPaths)
	// CFArrayCreate with kCFTypeArrayCallBacks retains each string.
	releaseCFPaths()
	if pathsArray == 0 {
		return nil, errors.New("watch: CFArrayCreate failed")
	}
	defer darwinAPI.cfRelease(pathsArray)

	label := []byte("ekesti.etch.watch\x00")
	queue := darwinAPI.dispatchQueueCreate(&label[0], 0)
	runtime.KeepAlive(label)
	if queue == 0 {
		return nil, errors.New("watch: dispatch_queue_create failed")
	}

	be := &darwinBackend{
		w:     w,
		queue: queue,
	}

	darwinRegistry.mu.Lock()
	darwinRegistry.nextID++
	be.id = darwinRegistry.nextID
	if darwinRegistry.watchers == nil {
		darwinRegistry.watchers = make(map[uintptr]*darwinBackend)
	}
	darwinRegistry.watchers[be.id] = be
	darwinRegistry.mu.Unlock()

	unregister := func() {
		darwinRegistry.mu.Lock()
		delete(darwinRegistry.watchers, be.id)
		darwinRegistry.mu.Unlock()
	}

	latency := cfg.latency
	if latency <= 0 {
		latency = defaultDarwinLatency
	}

	ctx := fsEventStreamContext{
		version: 0,
		info:    be.id,
	}
	const streamFlags = kFSEventStreamCreateFlagNoDefer |
		kFSEventStreamCreateFlagWatchRoot |
		kFSEventStreamCreateFlagFileEvents

	stream := darwinAPI.fsEventStreamCreate(
		0,
		darwinAPI.streamCallback,
		&ctx,
		pathsArray,
		kFSEventStreamEventIdSinceNow,
		latency.Seconds(),
		streamFlags,
	)
	runtime.KeepAlive(&ctx)
	if stream == 0 {
		unregister()
		darwinAPI.dispatchRelease(queue)
		return nil, errors.New("watch: FSEventStreamCreate failed")
	}
	be.stream = stream

	darwinAPI.fsEventStreamSetDispatchQueue(stream, queue)
	if !darwinAPI.fsEventStreamStart(stream) {
		darwinAPI.fsEventStreamInvalidate(stream)
		darwinAPI.dispatchSyncF(queue, 0, darwinAPI.noopBarrier)
		unregister()
		darwinAPI.fsEventStreamRelease(stream)
		darwinAPI.dispatchRelease(queue)
		return nil, errors.New("watch: FSEventStreamStart failed")
	}

	return be, nil
}

func (b *darwinBackend) close() error {
	b.closed.Store(true)
	if b.stream != 0 {
		darwinAPI.fsEventStreamStop(b.stream)
		darwinAPI.fsEventStreamInvalidate(b.stream)
	}
	if b.queue != 0 {
		// Drain any callback already running on the serial dispatch queue
		// before unregistering and releasing native objects.
		darwinAPI.dispatchSyncF(b.queue, 0, darwinAPI.noopBarrier)
	}
	darwinRegistry.mu.Lock()
	delete(darwinRegistry.watchers, b.id)
	darwinRegistry.mu.Unlock()

	if b.stream != 0 {
		darwinAPI.fsEventStreamRelease(b.stream)
		b.stream = 0
	}
	if b.queue != 0 {
		darwinAPI.dispatchRelease(b.queue)
		b.queue = 0
	}
	return nil
}
