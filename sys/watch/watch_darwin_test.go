//go:build darwin && !ios

package watch

import (
	"context"
	"testing"
)

func TestDarwinFlagsToOp(t *testing.T) {
	op, ov := darwinFlagsToOp(kFSEventStreamEventFlagItemCreated | kFSEventStreamEventFlagItemModified)
	if ov || op != OpCreate|OpWrite {
		t.Fatalf("got (%v, %v), want (create|write, false)", op, ov)
	}

	op, ov = darwinFlagsToOp(kFSEventStreamEventFlagItemRemoved | kFSEventStreamEventFlagItemRenamed | kFSEventStreamEventFlagItemInodeMetaMod)
	if ov || op != OpRemove|OpRename|OpChmod {
		t.Fatalf("got (%v, %v), want (remove|rename|chmod, false)", op, ov)
	}

	for _, flag := range []uint32{
		kFSEventStreamEventFlagMustScanSubDirs,
		kFSEventStreamEventFlagUserDropped,
		kFSEventStreamEventFlagKernelDropped,
		kFSEventStreamEventFlagRootChanged,
		kFSEventStreamEventFlagMount,
		kFSEventStreamEventFlagUnmount,
	} {
		op, ov := darwinFlagsToOp(flag)
		if !ov || !op.Has(OpOverflow) {
			t.Fatalf("flag 0x%x: got (%v, %v), want overflow", flag, op, ov)
		}
	}
}

func TestDarwinRegistryZeroLeak(t *testing.T) {
	root := t.TempDir()
	w, err := Open(context.Background(), []string{root})
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	darwinRegistry.mu.Lock()
	active := len(darwinRegistry.watchers)
	darwinRegistry.mu.Unlock()
	if active == 0 {
		t.Fatal("expected active darwinRegistry entry while watcher is open")
	}

	if err := w.Close(); err != nil {
		t.Fatalf("Close: %v", err)
	}

	darwinRegistry.mu.Lock()
	after := len(darwinRegistry.watchers)
	darwinRegistry.mu.Unlock()
	if after != 0 {
		t.Fatalf("darwinRegistry.watchers still has %d entries after Close", after)
	}
}
