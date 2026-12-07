//go:build darwin && !ios

package darwin

import "testing"

func TestSessionEndingQuitReasons(t *testing.T) {
	load()
	for _, code := range []uint32{
		kAELogOut,
		kAEReallyLogOut,
		kAEShowRestartDialog,
		kAERestart,
		kAEShowShutdownDialog,
		kAEShutDown,
	} {
		if !isSessionEndingQuitReason(code) {
			t.Errorf("isSessionEndingQuitReason(0x%08x) = false, want true", code)
		}
	}
	for _, code := range []uint32{0, kAEQuitApplication, 0x6e6f6e65} {
		if isSessionEndingQuitReason(code) {
			t.Errorf("isSessionEndingQuitReason(0x%08x) = true, want false", code)
		}
	}
}

func TestSessionEndingQuitAppleEventDescriptor(t *testing.T) {
	load()
	withPool(func() {
		aeClass := class("NSAppleEventDescriptor")
		makeQuitEvent := func() id {
			return send(aeClass, "appleEventWithEventClass:eventID:targetDescriptor:returnID:transactionID:",
				kCoreEventClass, kAEQuitApplication, 0, 0, 0)
		}

		// Plain user quit Apple Event without 'why?' attribute must NOT look like session ending.
		plain := makeQuitEvent()
		if isSessionEndingQuitEvent(plain) {
			t.Fatal("plain quit Apple Event without reason reported SessionEnding = true")
		}

		// Enumerated quit reasons attached by loginwindow must return true.
		for _, code := range []uint32{kAELogOut, kAEReallyLogOut, kAERestart, kAEShutDown} {
			ev := makeQuitEvent()
			attr := send(aeClass, "descriptorWithEnumCode:", uintptr(code))
			send(ev, "setAttributeDescriptor:forKeyword:", uintptr(attr), kAEQuitReason)
			if !isSessionEndingQuitEvent(ev) {
				t.Fatalf("enum quit reason 0x%08x reported SessionEnding = false", code)
			}
		}

		// TypeCode quit reason variant must also return true.
		evType := makeQuitEvent()
		attrType := send(aeClass, "descriptorWithTypeCode:", kAELogOut)
		send(evType, "setAttributeDescriptor:forKeyword:", uintptr(attrType), kAEQuitReason)
		if !isSessionEndingQuitEvent(evType) {
			t.Fatal("typeCode kAELogOut reported SessionEnding = false")
		}

		// Arbitrary non-shutdown enum reason must return false.
		evOther := makeQuitEvent()
		attrOther := send(aeClass, "descriptorWithEnumCode:", 0x75736572) // 'user'
		send(evOther, "setAttributeDescriptor:forKeyword:", uintptr(attrOther), kAEQuitReason)
		if isSessionEndingQuitEvent(evOther) {
			t.Fatal("non-shutdown enum reason reported SessionEnding = true")
		}
	})
}
