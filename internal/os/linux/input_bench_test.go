//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"testing"

	"github.com/ekesti/wlx"
	wldata "github.com/ekesti/wlx/data"
	wlime "github.com/ekesti/wlx/ime"
	"github.com/ekesti/wlx/proto/core"
	"github.com/ekesti/wlx/proto/zwp"
	wlseat "github.com/ekesti/wlx/seat"
	wlxkb "github.com/ekesti/wlx/xkb"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/transfer"
)

const benchXKBKeymapFixed = `xkb_keymap {
	xkb_keycodes "evdev" {
		minimum = 8;
		maximum = 255;
		<AE01> = 10;
		<AC01> = 38;
		<LFSH> = 50;
		<LCTL> = 37;
	};
	xkb_types "basic" {
		type "ONE_LEVEL" {
			modifiers = none;
			level_name[Level1] = "Any";
		};
		type "TWO_LEVEL" {
			modifiers = Shift;
			map[Shift] = Level2;
			level_name[Level1] = "Base";
			level_name[Level2] = "Shift";
		};
		type "ALPHABETIC" {
			modifiers = Shift;
			map[Shift] = Level2;
			level_name[Level1] = "Base";
			level_name[Level2] = "Shift";
		};
	};
	xkb_compatibility "basic" {
		interpret Any+AnyOf(all) { action= SetMods(modifiers=modMapMods); };
	};
	xkb_symbols "basic" {
		key <AE01> { type="TWO_LEVEL", [ 1, exclam ] };
		key <AC01> { type="ALPHABETIC", [ a, A ] };
		key <LFSH> { type="ONE_LEVEL", [ Shift_L ] };
		key <LCTL> { type="ONE_LEVEL", [ Control_L ] };
		modifier_map Shift { <LFSH> };
		modifier_map Control { <LCTL> };
	};
};`

// ioBenchTransport is a zero-I/O in-memory wlx.Transport for measuring protocol
// marshaling and flush overhead in input/IME/DnD benchmarks.
type ioBenchTransport struct {
	nextID   uint32
	handlers map[uint32]wlx.EventHandler
	marshals int64
	flushes  int64
}

func newIOBenchTransport() *ioBenchTransport {
	return &ioBenchTransport{
		nextID:   10,
		handlers: map[uint32]wlx.EventHandler{},
	}
}

func (*ioBenchTransport) BackendName() string { return "bench" }
func (t *ioBenchTransport) Display() wlx.Object {
	return wlx.NewObject(t, &core.DisplayInterface, 1, 1, 0, 1)
}
func (*ioBenchTransport) DisplayFD() int                       { return -1 }
func (*ioBenchTransport) MaxVersion(*wlx.InterfaceDesc) uint32 { return 10 }
func (t *ioBenchTransport) Marshal(_ wlx.Object, _ uint16, newIface *wlx.InterfaceDesc, newVersion uint32, _ []wlx.Arg) (wlx.Object, error) {
	t.marshals++
	if newIface != nil {
		t.nextID++
		return wlx.NewObject(t, newIface, t.nextID, newVersion, 0, 1), nil
	}
	return wlx.Object{}, nil
}
func (t *ioBenchTransport) SetHandler(obj wlx.Object, fn wlx.EventHandler) {
	if fn == nil {
		delete(t.handlers, obj.ID())
	} else {
		t.handlers[obj.ID()] = fn
	}
}
func (t *ioBenchTransport) DestroyProxy(obj wlx.Object) { delete(t.handlers, obj.ID()) }
func (t *ioBenchTransport) Flush() error                { t.flushes++; return nil }
func (t *ioBenchTransport) TryFlush() error             { t.flushes++; return nil }
func (*ioBenchTransport) Roundtrip() error              { return nil }
func (*ioBenchTransport) PrepareRead() (bool, error)    { return false, nil }
func (*ioBenchTransport) ReadEvents() error             { return nil }
func (*ioBenchTransport) CancelRead()                   {}
func (*ioBenchTransport) DispatchPending() error        { return nil }
func (*ioBenchTransport) Err() error                    { return nil }
func (*ioBenchTransport) Close() error                  { return nil }

func (t *ioBenchTransport) emit(id uint32, op uint16, args ...wlx.Arg) {
	if fn := t.handlers[id]; fn != nil {
		fn(op, args)
	}
}

type ioNoopWindowHandler struct {
	testWindowHandler
	outcome driver.EventOutcome
}

func (h *ioNoopWindowHandler) SurfaceEvent(driver.SurfaceEvent) driver.EventOutcome {
	return h.outcome
}

func newBenchXKB(b *testing.B) *wlxkb.State {
	b.Helper()
	st, err := wlxkb.New()
	if err != nil {
		b.Skipf("libxkbcommon unavailable: %v", err)
	}
	st.SetKeymap([]byte(benchXKBKeymapFixed))
	if !st.Ready() {
		st.Close()
		b.Fatal("xkb keymap failed to load")
	}
	b.Cleanup(st.Close)
	return st
}

func setupBenchDnD(b *testing.B, mimes []string, outcome driver.EventOutcome) (*Backend, *window, *ioBenchTransport) {
	b.Helper()
	tr := newIOBenchTransport()
	be := New().(*Backend)
	be.conn = tr
	be.clip = newClipboard(be)
	be.dataDev = wldata.New(tr, wldata.Handler{
		OnSelection: be.clip.onSelectionChanged,
		DnDEnter:    be.clip.onDnDEnter,
		DnDMotion:   be.clip.onDnDMotion,
		DnDLeave:    be.clip.onDnDLeave,
		DnDDrop:     be.clip.onDnDDrop,
	})
	reg := core.RegistryFromObject(wlx.NewObject(tr, &core.RegistryInterface, 2, 1, 0, 1))
	be.dataDev.HandleGlobal(reg, 1, core.DataDeviceManagerInterface.Name, 3)
	seat := core.SeatFromObject(wlx.NewObject(tr, &core.SeatInterface, 3, 5, 0, 1))
	be.dataDev.BindSeat(seat)

	w := &window{
		b:       be,
		h:       &ioNoopWindowHandler{outcome: outcome},
		surface: core.SurfaceFromObject(wlx.NewObject(tr, &core.SurfaceInterface, 4, 4, 0, 1)),
		width:   800,
		height:  600,
		scale:   1,
	}
	be.windows[w.surface.ID()] = w

	// Find wl_data_device object ID (created after manager bind).
	var ddID uint32
	for id := range tr.handlers {
		if id > 10 {
			ddID = id
		}
	}
	// Server creates wl_data_offer (0xff000001), advertises MIMEs, then enters.
	offerObj := wlx.NewObject(tr, &core.DataOfferInterface, 0xff000001, 3, 0, 1)
	tr.emit(ddID, 0, wlx.ObjectArg(offerObj)) // wl_data_device.data_offer
	for _, m := range mimes {
		tr.emit(offerObj.ID(), 0, wlx.StringArg(m)) // wl_data_offer.offer
	}
	tr.emit(ddID, 1, // wl_data_device.enter
		wlx.UintArg(1),
		wlx.ObjectArg(w.surface.Object),
		wlx.FixedArg(wlx.FixedFromFloat64(100)),
		wlx.FixedArg(wlx.FixedFromFloat64(100)),
		wlx.ObjectArg(offerObj),
	)
	return be, w, tr
}

func setupBenchIME(b *testing.B) (*Backend, *window, *ioBenchTransport) {
	b.Helper()
	tr := newIOBenchTransport()
	be := New().(*Backend)
	be.conn = tr
	be.ime = wlime.New(tr, wlime.Handler{
		Enter: be.onTextInputEnter,
		Leave: be.onTextInputLeave,
		Done:  be.onTextInputDone,
	})
	reg := core.RegistryFromObject(wlx.NewObject(tr, &core.RegistryInterface, 2, 1, 0, 1))
	be.ime.HandleGlobal(reg, 1, zwp.TextInputManagerV3Interface.Name, 1)
	seat := core.SeatFromObject(wlx.NewObject(tr, &core.SeatInterface, 3, 5, 0, 1))
	be.ime.BindSeat(seat)

	w := &window{
		b:       be,
		h:       &ioNoopWindowHandler{},
		surface: core.SurfaceFromObject(wlx.NewObject(tr, &core.SurfaceInterface, 4, 4, 0, 1)),
		width:   800,
		height:  600,
		scale:   1,
	}
	be.windows[w.surface.ID()] = w
	be.onTextInputEnter(w.surface)
	return be, w, tr
}

func BenchmarkPointerMotionFrameless(b *testing.B) {
	be := New().(*Backend)
	w := &window{
		b:           be,
		h:           &ioNoopWindowHandler{},
		opts:        &driver.WindowOptions{Frameless: true},
		xdgToplevel: fakeToplevel(1),
		resizable:   true,
		width:       1280,
		height:      720,
		scale:       1,
	}
	be.pointerFocus = w
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		be.onPointerMotion(uint32(i), 200+float64(i&255), 300+float64(i&127))
	}
}

func BenchmarkPointerMotionSSD(b *testing.B) {
	be := New().(*Backend)
	w := &window{
		b:           be,
		h:           &ioNoopWindowHandler{},
		xdgToplevel: fakeToplevel(1),
		resizable:   true,
		width:       1280,
		height:      720,
		scale:       1,
	}
	be.pointerFocus = w
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		be.onPointerMotion(uint32(i), 200+float64(i&255), 300+float64(i&127))
	}
}

func BenchmarkPointerAxisPrecise(b *testing.B) {
	be := New().(*Backend)
	w := &window{b: be, h: &ioNoopWindowHandler{}, width: 1280, height: 720, scale: 1}
	be.pointerFocus = w
	af := wlseat.AxisFrame{HasAxis: true, DY: 4.5, HasSource: true, Source: core.PointerAxisSourceFinger}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		be.onPointerAxis(af)
	}
}

func BenchmarkPointerAxisWheel(b *testing.B) {
	be := New().(*Backend)
	w := &window{b: be, h: &ioNoopWindowHandler{}, width: 1280, height: 720, scale: 1}
	be.pointerFocus = w
	af := wlseat.AxisFrame{HasAxis: true, Value120Y: 120, HasSource: true, Source: core.PointerAxisSourceWheel}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		be.onPointerAxis(af)
	}
}

func BenchmarkKeysymToKeyASCII(b *testing.B) {
	xkb := newBenchXKB(b)
	syms := []uint32{'a', 'z', '0', '9', '-', '/', xkbKeyReturn, xkbKeyLeft}
	var sink driver.Key
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		sink = keysymToKey(syms[i&7], xkb)
	}
	_ = sink
}

func BenchmarkKeyboardKeyPressRelease(b *testing.B) {
	xkb := newBenchXKB(b)
	be := New().(*Backend)
	be.xkb = xkb
	w := &window{b: be, h: &ioNoopWindowHandler{outcome: driver.OutcomeHandled}, width: 800, height: 600, scale: 1}
	be.keyboardFocus = w
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		be.onKeyboardKey(uint32(i*2), uint32(i*2), 30, true)
		be.onKeyboardKey(uint32(i*2+1), uint32(i*2+1), 30, false)
	}
}

func BenchmarkKeyboardKeyReleaseOnly(b *testing.B) {
	xkb := newBenchXKB(b)
	be := New().(*Backend)
	be.xkb = xkb
	w := &window{b: be, h: &ioNoopWindowHandler{outcome: driver.OutcomeHandled}, width: 800, height: 600, scale: 1}
	be.keyboardFocus = w
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		be.onKeyboardKey(uint32(i), uint32(i), 30, false)
	}
}

func BenchmarkTouchMotion(b *testing.B) {
	be := New().(*Backend)
	w := &window{b: be, h: &ioNoopWindowHandler{}, width: 800, height: 600, scale: 1}
	be.touchPts.begin(0, w, 100, 100)
	be.touchPts.begin(1, w, 200, 200)
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		be.onTouchMotion(uint32(i), int32(i&1), 100+float64(i&63), 150+float64(i&63))
	}
}

func BenchmarkIMESyncUnchanged(b *testing.B) {
	be, w, tr := setupBenchIME(b)
	w.textInputState = driver.TextInputState{
		Active: true,
		Text:   "你好世界，这是一段测试文本 Hello World!",
		Start:  8,
		End:    8,
		Caret:  geom.RectF{X: 120, Y: 40, W: 2, H: 20},
	}
	be.syncTextInput(w, true)
	tr.marshals, tr.flushes = 0, 0
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		be.syncTextInput(w, false)
	}
	b.ReportMetric(float64(tr.marshals)/float64(b.N), "marshals/op")
	b.ReportMetric(float64(tr.flushes)/float64(b.N), "flushes/op")
}

func BenchmarkIMETextInputDonePreedit(b *testing.B) {
	be := New().(*Backend)
	w := &window{b: be, h: &ioNoopWindowHandler{}, width: 800, height: 600, scale: 1}
	client := &fakeTextClient{}
	w.textInputState = driver.TextInputState{Active: true, Client: client}
	be.textInputFocus = w
	ev := wlime.Event{HasPreedit: true, Preedit: "你好世界测试", PreeditBeg: 6, PreeditEnd: 12}
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		be.onTextInputDone(ev)
	}
}

func BenchmarkDnDMotion(b *testing.B) {
	be, _, tr := setupBenchDnD(b, []string{"text/plain;charset=utf-8", "text/html", "UTF8_STRING", "text/plain"}, driver.OutcomeHandled)
	tr.marshals, tr.flushes = 0, 0
	b.ReportAllocs()
	b.ResetTimer()
	for i := range b.N {
		be.clip.onDnDMotion(uint32(i), 100+float64(i&255), 100+float64(i&127))
	}
	b.ReportMetric(float64(tr.marshals)/float64(b.N), "marshals/op")
	b.ReportMetric(float64(tr.flushes)/float64(b.N), "flushes/op")
}

func BenchmarkClipboardFormats(b *testing.B) {
	mimes := []string{"text/plain;charset=utf-8", "UTF8_STRING", "text/plain", "text/html", "image/png", "text/uri-list"}
	var sink []transfer.Format
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sink = formatsFromMIMEs(mimes)
	}
	_ = sink
}

func BenchmarkClipboardCollectMIMEs(b *testing.B) {
	data := transfer.New(transfer.NewItem(
		transfer.Bytes(transfer.Text, []byte("hello world clipboard payload")),
		transfer.Bytes(transfer.HTML, []byte("<p>hello world clipboard payload</p>")),
	))
	var sink map[string][]byte
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sink, _ = collectTransferMIMEs(data)
	}
	_ = sink
}

func BenchmarkParseURIList(b *testing.B) {
	raw := "# comment\r\nfile:///home/user/Documents/report.pdf\r\nfile:///home/user/Pictures/photo%201.png\r\nfile:///tmp/notes.txt\r\n"
	var sink []string
	b.ReportAllocs()
	b.ResetTimer()
	for range b.N {
		sink = parseURIList(raw)
	}
	_ = sink
}

func TestKeysymToKeyMatchesLibXKB(t *testing.T) {
	st, err := wlxkb.New()
	if err != nil {
		t.Skipf("libxkbcommon unavailable: %v", err)
	}
	defer st.Close()

	// Reference mapping using libxkbcommon's xkb_keysym_to_utf32 for every
	// non-special keysym.
	ref := func(sym uint32) driver.Key {
		switch sym {
		case xkbKeyReturn, xkbKeyKPEnter:
			return driver.KeyEnter
		case xkbKeyEscape:
			return driver.KeyEscape
		case xkbKeyBackSpace:
			return driver.KeyBackspace
		case xkbKeyTab, xkbKeyISOLeftTab:
			return driver.KeyTab
		case xkbKeySpace:
			return driver.KeySpace
		case xkbKeyDelete, xkbKeyKPDelete:
			return driver.KeyDelete
		case xkbKeyInsert, xkbKeyKPInsert:
			return driver.KeyInsert
		case xkbKeyHome, xkbKeyKPHome:
			return driver.KeyHome
		case xkbKeyEnd, xkbKeyKPEnd:
			return driver.KeyEnd
		case xkbKeyPageUp, xkbKeyKPPageUp:
			return driver.KeyPageUp
		case xkbKeyPageDown, xkbKeyKPPageDown:
			return driver.KeyPageDown
		case xkbKeyLeft, xkbKeyKPLeft:
			return driver.KeyLeft
		case xkbKeyRight, xkbKeyKPRight:
			return driver.KeyRight
		case xkbKeyUp, xkbKeyKPUp:
			return driver.KeyUp
		case xkbKeyDown, xkbKeyKPDown:
			return driver.KeyDown
		case xkbKeyMenu:
			return driver.KeyContextMenu
		case xkbKeyXF86Back:
			return driver.KeyBack
		case xkbKeyXF86Fwd:
			return driver.KeyForward
		}
		if sym >= xkbKeyF1 && sym <= xkbKeyF12 {
			return driver.KeyF1 + driver.Key(sym-xkbKeyF1)
		}
		if sym >= xkbKeyKP0 && sym <= xkbKeyKP9 {
			return driver.Key0 + driver.Key(sym-xkbKeyKP0)
		}
		if r := st.KeySymToUTF32(sym); r != 0 {
			return driver.KeyForRune(r)
		}
		return driver.KeyUnknown
	}

	// Verify all 16-bit XKB keysyms plus representative Unicode and XF86 ranges.
	for sym := uint32(0); sym <= 0xffff; sym++ {
		if got, want := keysymToKey(sym, st), ref(sym); got != want {
			t.Fatalf("keysymToKey(%#04x) = %v, want %v", sym, got, want)
		}
	}
	for _, sym := range []uint32{0x01000100, 0x01004e2d, 0x0101f600, 0x1008ff11, 0x1008ff26, 0x1008ff27, 0xffffff} {
		if got, want := keysymToKey(sym, st), ref(sym); got != want {
			t.Fatalf("keysymToKey(%#x) = %v, want %v", sym, got, want)
		}
	}
}

func TestXKBKeyTranslationWithModifiers(t *testing.T) {
	st, err := wlxkb.New()
	if err != nil {
		t.Skipf("libxkbcommon unavailable: %v", err)
	}
	defer st.Close()

	be := New().(*Backend)
	be.xkb = st
	be.xkb.SetKeymap([]byte(benchXKBKeymapFixed))
	sink := &keySink{}
	w := &window{b: be, h: sink, scale: 1}
	be.keyboardFocus = w

	// Unshifted 'a' -> "a".
	be.onKeyboardKey(1, 1, 30, true)
	be.onKeyboardKey(2, 2, 30, false)
	if len(sink.got) < 1 || sink.got[0].Text != "a" {
		t.Fatalf("unshifted events = %+v, want Text=a", sink.got)
	}

	// Shift depressed via onKeyboardModifiers -> "A".
	sink.got = nil
	be.onKeyboardModifiers(3, 1, 0, 0, 0)
	be.onKeyboardKey(4, 4, 30, true)
	var sawUpper bool
	for _, ev := range sink.got {
		if ev.Kind == driver.KeyPressed && ev.Text == "A" {
			sawUpper = true
		}
	}
	if !sawUpper {
		t.Fatalf("shifted events = %+v, want Text=A", sink.got)
	}

	// Keymap reload -> 'a' back to unshifted.
	sink.got = nil
	be.xkb.SetKeymap([]byte(benchXKBKeymapFixed))
	be.mods = 0
	be.onKeyboardKey(5, 5, 30, true)
	if len(sink.got) < 1 || sink.got[0].Text != "a" {
		t.Fatalf("post-keymap-reload events = %+v, want Text=a", sink.got)
	}
}

func TestIMESyncCacheDedupAndInvalidation(t *testing.T) {
	tr := newIOBenchTransport()
	be := New().(*Backend)
	be.conn = tr
	be.ime = wlime.New(tr, wlime.Handler{
		Enter: be.onTextInputEnter,
		Leave: be.onTextInputLeave,
		Done:  be.onTextInputDone,
	})
	reg := core.RegistryFromObject(wlx.NewObject(tr, &core.RegistryInterface, 2, 1, 0, 1))
	be.ime.HandleGlobal(reg, 1, zwp.TextInputManagerV3Interface.Name, 1)
	seat := core.SeatFromObject(wlx.NewObject(tr, &core.SeatInterface, 3, 5, 0, 1))
	be.ime.BindSeat(seat)

	w := &window{
		b:       be,
		h:       &ioNoopWindowHandler{},
		surface: core.SurfaceFromObject(wlx.NewObject(tr, &core.SurfaceInterface, 4, 4, 0, 1)),
		width:   800,
		height:  600,
		scale:   1,
	}
	be.windows[w.surface.ID()] = w
	be.onTextInputEnter(w.surface)

	w.SetTextInput(driver.TextInputState{
		Active: true,
		Text:   "hello",
		Start:  5,
		End:    5,
		Caret:  geom.RectF{X: 10, Y: 20, W: 2, H: 18},
	})
	if tr.marshals == 0 || tr.flushes == 0 {
		t.Fatalf("initial SetTextInput did not commit: marshals=%d flushes=%d", tr.marshals, tr.flushes)
	}

	// Identical SetTextInput must be deduplicated with 0 wire calls.
	tr.marshals, tr.flushes = 0, 0
	w.SetTextInput(driver.TextInputState{
		Active: true,
		Text:   "hello",
		Start:  5,
		End:    5,
		Caret:  geom.RectF{X: 10, Y: 20, W: 2, H: 18},
	})
	if tr.marshals != 0 || tr.flushes != 0 {
		t.Fatalf("unchanged SetTextInput sent wire traffic: marshals=%d flushes=%d", tr.marshals, tr.flushes)
	}

	// Caret move must immediately trigger a fresh commit.
	w.SetTextInput(driver.TextInputState{
		Active: true,
		Text:   "hello",
		Start:  5,
		End:    5,
		Caret:  geom.RectF{X: 25, Y: 20, W: 2, H: 18},
	})
	if tr.marshals == 0 || tr.flushes == 0 {
		t.Fatal("changed Caret did not trigger IME sync")
	}

	// Leave + re-enter must invalidate cache and re-commit.
	be.onTextInputLeave(w.surface)
	tr.marshals, tr.flushes = 0, 0
	be.onTextInputEnter(w.surface)
	if tr.marshals == 0 || tr.flushes == 0 {
		t.Fatal("re-enter did not re-sync IME state")
	}
}

func TestDnDMotionWireDedupAndTransitions(t *testing.T) {
	tr := newIOBenchTransport()
	be := New().(*Backend)
	be.conn = tr
	be.clip = newClipboard(be)
	be.dataDev = wldata.New(tr, wldata.Handler{
		OnSelection: be.clip.onSelectionChanged,
		DnDEnter:    be.clip.onDnDEnter,
		DnDMotion:   be.clip.onDnDMotion,
		DnDLeave:    be.clip.onDnDLeave,
		DnDDrop:     be.clip.onDnDDrop,
	})
	reg := core.RegistryFromObject(wlx.NewObject(tr, &core.RegistryInterface, 2, 1, 0, 1))
	be.dataDev.HandleGlobal(reg, 1, core.DataDeviceManagerInterface.Name, 3)
	seat := core.SeatFromObject(wlx.NewObject(tr, &core.SeatInterface, 3, 5, 0, 1))
	be.dataDev.BindSeat(seat)

	accept := true
	op := transfer.Copy
	wh := &keySink{taken: func(ev driver.SurfaceEvent) bool {
		if ev.Kind == driver.DataDragOver && ev.Drag != nil {
			ev.Drag.Operation = op
			return accept
		}
		return false
	}}
	w := &window{
		b:       be,
		h:       wh,
		surface: core.SurfaceFromObject(wlx.NewObject(tr, &core.SurfaceInterface, 4, 4, 0, 1)),
		width:   800,
		height:  600,
		scale:   1,
	}
	be.windows[w.surface.ID()] = w

	var ddID uint32
	for id := range tr.handlers {
		if id > 10 {
			ddID = id
		}
	}
	offerObj := wlx.NewObject(tr, &core.DataOfferInterface, 0xff000001, 3, 0, 1)
	tr.emit(ddID, 0, wlx.ObjectArg(offerObj))
	tr.emit(offerObj.ID(), 0, wlx.StringArg("text/plain"))
	tr.emit(ddID, 1, wlx.UintArg(1), wlx.ObjectArg(w.surface.Object), wlx.FixedArg(0), wlx.FixedArg(0), wlx.ObjectArg(offerObj))
	if tr.marshals == 0 {
		t.Fatal("expected initial Accept+SetActions on DnDEnter")
	}

	// Steady motion with same MIME & Copy op -> 0 wire calls.
	tr.marshals, tr.flushes = 0, 0
	be.clip.onDnDMotion(1, 50, 50)
	if tr.marshals != 0 || tr.flushes != 0 {
		t.Fatalf("steady DnDMotion sent redundant wire calls: marshals=%d flushes=%d", tr.marshals, tr.flushes)
	}

	// Operation change Copy -> Move must immediately send Accept+SetActions.
	op = transfer.Move
	be.clip.onDnDMotion(2, 60, 60)
	if tr.marshals != 2 || tr.flushes != 1 {
		t.Fatalf("Copy->Move transition wire calls = (%d, %d), want (2, 1)", tr.marshals, tr.flushes)
	}

	// Transition to rejected target must immediately send Accept("")+SetActions(0,0).
	tr.marshals, tr.flushes = 0, 0
	accept = false
	be.clip.onDnDMotion(3, 70, 70)
	if tr.marshals != 2 || tr.flushes != 1 {
		t.Fatalf("accepted->rejected transition wire calls = (%d, %d), want (2, 1)", tr.marshals, tr.flushes)
	}
}

func TestParseURIListFastPathParity(t *testing.T) {
	raw := "# comment\r\n" +
		"file:///home/user/plain.txt\r\n" +
		"file://localhost/tmp/hello%20world.txt\n" +
		"file:///tmp/100%2520.txt\n" +
		"file:///tmp/null%00byte.txt\n" +
		"file:///tmp/bad%ZZescape.txt\n" +
		"file:///tmp/ctrl\x07byte.txt\n" +
		"file:///tmp/with?query=1\n" +
		"file:///tmp/with#frag\n" +
		"FILE:///tmp/upper.txt\n" +
		"file://remote.host/etc/passwd\n" +
		"https://example.com/x\n"
	got := parseURIList(raw)
	want := []string{
		"/home/user/plain.txt",
		"/tmp/hello world.txt",
		"/tmp/100%20.txt",
		"/tmp/with",
		"/tmp/with",
		"/tmp/upper.txt",
	}
	if len(got) != len(want) {
		t.Fatalf("parseURIList = %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Errorf("parseURIList[%d] = %q, want %q", i, got[i], want[i])
		}
	}
}
