package proto

import (
	"bufio"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"runtime"
	"strings"
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
)

const (
	// ProtocolVersion identifies the compatible host/client IPC wire version.
	ProtocolVersion uint32 = 1

	// DefaultSHMSlotBytes is the size of each half of the double-buffered SHM ring.
	DefaultSHMSlotBytes = 8 * 1024 * 1024

	// DefaultMaxVaultValueBytes and DefaultMaxVaultTotalBytes cap Session State Vault entries.
	DefaultMaxVaultValueBytes = 16 * 1024 * 1024
	DefaultMaxVaultTotalBytes = 64 * 1024 * 1024

	frameMagic      uint32 = 0x45544448 // "ETDH"
	maxPayloadBytes        = 64 * 1024 * 1024
)

var (
	ErrBadFrame     = errors.New("devhost/proto: bad frame header")
	ErrTooLarge     = errors.New("devhost/proto: frame payload too large")
	ErrBadPayload   = errors.New("devhost/proto: truncated or invalid payload")
	ErrUnsupported  = errors.New("devhost/proto: operation unsupported")
	ErrIncompatible = errors.New("devhost/proto: protocol version mismatch")
)

type MsgKind uint32

const (
	MsgHello MsgKind = iota + 1
	MsgHelloAck
	MsgCreateWindow
	MsgWindowCreated
	MsgWindowOp
	MsgSurfaceOp
	MsgFrameReady
	MsgFrameAck
	MsgWindowEvent
	MsgSurfaceEvent
	MsgSyncReply
	MsgDragDone
	MsgQuit
	MsgStatePut
	MsgStateGet
	MsgStateReply
	MsgStateClear
)

// Listen opens a local IPC listener for addr (Unix socket path on Unix, TCP on Windows or tcp://).
func Listen(addr string) (net.Listener, string, error) {
	network, target := parseAddr(addr)
	if network == "unix" {
		_ = os.Remove(target)
	}
	ln, err := net.Listen(network, target)
	if err != nil {
		return nil, "", err
	}
	resolved := ln.Addr().String()
	if network == "unix" {
		return ln, resolved, nil
	}
	return noDelayListener{ln}, "tcp://" + resolved, nil
}

type noDelayListener struct {
	net.Listener
}

func (l noDelayListener) Accept() (net.Conn, error) {
	c, err := l.Listener.Accept()
	if err == nil {
		if tc, ok := c.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
	}
	return c, err
}

// Dial connects to an IPC listener opened by Listen.
func Dial(addr string) (net.Conn, error) {
	network, target := parseAddr(addr)
	conn, err := net.DialTimeout(network, target, 3*time.Second)
	if err == nil {
		if tc, ok := conn.(*net.TCPConn); ok {
			_ = tc.SetNoDelay(true)
		}
	}
	return conn, err
}

func parseAddr(addr string) (network, target string) {
	a := strings.TrimSpace(addr)
	if strings.HasPrefix(a, "unix://") {
		return "unix", strings.TrimPrefix(a, "unix://")
	}
	if strings.HasPrefix(a, "tcp://") {
		return "tcp", strings.TrimPrefix(a, "tcp://")
	}
	if runtime.GOOS != "windows" && (strings.HasPrefix(a, "/") || strings.Contains(a, ".sock")) {
		return "unix", a
	}
	if a == "" {
		return "tcp", "127.0.0.1:0"
	}
	return "tcp", a
}

// WriteMsg writes a single framed packet to w.
// Small payloads (up to 500 bytes, covering all hot-path FrameReady SHM headers,
// FrameAck, SyncReply, and typical input events) are coalesced onto the stack
// so header + body go out in a single Write syscall with 0 heap allocations.
func WriteMsg(w io.Writer, kind MsgKind, payload []byte) error {
	if len(payload) > maxPayloadBytes {
		return ErrTooLarge
	}
	if len(payload) <= 500 {
		var buf [512]byte
		binary.LittleEndian.PutUint32(buf[0:4], frameMagic)
		binary.LittleEndian.PutUint32(buf[4:8], uint32(kind))
		binary.LittleEndian.PutUint32(buf[8:12], uint32(len(payload)))
		copy(buf[12:], payload)
		return writeFull(w, buf[:12+len(payload)])
	}
	var hdr [12]byte
	binary.LittleEndian.PutUint32(hdr[0:4], frameMagic)
	binary.LittleEndian.PutUint32(hdr[4:8], uint32(kind))
	binary.LittleEndian.PutUint32(hdr[8:12], uint32(len(payload)))
	if err := writeFull(w, hdr[:]); err != nil {
		return err
	}
	return writeFull(w, payload)
}

// WriteJSON encodes v as JSON and writes it as a MsgKind frame.
func WriteJSON(w io.Writer, kind MsgKind, v any) error {
	b, err := json.Marshal(v)
	if err != nil {
		return err
	}
	return WriteMsg(w, kind, b)
}

func writeFull(w io.Writer, b []byte) error {
	for len(b) > 0 {
		n, err := w.Write(b)
		if n > 0 {
			b = b[n:]
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// ReadMsg reads a single framed packet from r.
func ReadMsg(r io.Reader) (MsgKind, []byte, error) {
	var hdr [12]byte
	if _, err := io.ReadFull(r, hdr[:]); err != nil {
		return 0, nil, err
	}
	if binary.LittleEndian.Uint32(hdr[0:4]) != frameMagic {
		return 0, nil, ErrBadFrame
	}
	kind := MsgKind(binary.LittleEndian.Uint32(hdr[4:8]))
	n := binary.LittleEndian.Uint32(hdr[8:12])
	if n > maxPayloadBytes {
		return 0, nil, ErrTooLarge
	}
	if n == 0 {
		return kind, nil, nil
	}
	payload := make([]byte, n)
	if _, err := io.ReadFull(r, payload); err != nil {
		return 0, nil, err
	}
	return kind, payload, nil
}

const (
	frameReaderBufBytes        = 16 * 1024
	frameReaderMaxRetainBytes  = 256 * 1024
)

// FrameReader reads length-prefixed IPC packets using a reusable scratch buffer
// and buffered I/O to eliminate per-message Read syscalls and heap allocations on
// steady-state hot paths. The returned payload slice is valid until the next
// ReadFrame call.
type FrameReader struct {
	br      *bufio.Reader
	hdr     [12]byte
	scratch []byte
}

// NewFrameReader constructs a buffered FrameReader over r.
func NewFrameReader(r io.Reader) *FrameReader {
	br, ok := r.(*bufio.Reader)
	if !ok {
		br = bufio.NewReaderSize(r, frameReaderBufBytes)
	}
	return &FrameReader{br: br}
}

// ReadFrame reads the next packet from the underlying stream.
// For payloads up to 256 KiB the returned slice aliases internal scratch storage
// and is invalidated by the subsequent ReadFrame call.
func (fr *FrameReader) ReadFrame() (MsgKind, []byte, error) {
	if _, err := io.ReadFull(fr.br, fr.hdr[:]); err != nil {
		return 0, nil, err
	}
	if binary.LittleEndian.Uint32(fr.hdr[0:4]) != frameMagic {
		return 0, nil, ErrBadFrame
	}
	kind := MsgKind(binary.LittleEndian.Uint32(fr.hdr[4:8]))
	n := int(binary.LittleEndian.Uint32(fr.hdr[8:12]))
	if n > maxPayloadBytes {
		return 0, nil, ErrTooLarge
	}
	if n == 0 {
		return kind, nil, nil
	}
	var payload []byte
	if n <= frameReaderMaxRetainBytes {
		if cap(fr.scratch) < n {
			fr.scratch = make([]byte, n)
		}
		payload = fr.scratch[:n]
	} else {
		payload = make([]byte, n)
	}
	if _, err := io.ReadFull(fr.br, payload); err != nil {
		return 0, nil, err
	}
	return kind, payload, nil
}

// FrameWriter writes length-prefixed IPC packets using a fixed header+small-body
// scratch buffer inside the struct so hot-path writes coalesce into 1 syscall
// with 0 heap allocations. Callers must serialize concurrent writes externally.
type FrameWriter struct {
	w   io.Writer
	buf [512]byte
}

// NewFrameWriter constructs a FrameWriter writing to w.
func NewFrameWriter(w io.Writer) *FrameWriter {
	return &FrameWriter{w: w}
}

// WriteFrame writes kind and payload to the underlying writer.
func (fw *FrameWriter) WriteFrame(kind MsgKind, payload []byte) error {
	if len(payload) > maxPayloadBytes {
		return ErrTooLarge
	}
	if len(payload) <= len(fw.buf)-12 {
		binary.LittleEndian.PutUint32(fw.buf[0:4], frameMagic)
		binary.LittleEndian.PutUint32(fw.buf[4:8], uint32(kind))
		binary.LittleEndian.PutUint32(fw.buf[8:12], uint32(len(payload)))
		copy(fw.buf[12:], payload)
		return writeFull(fw.w, fw.buf[:12+len(payload)])
	}
	binary.LittleEndian.PutUint32(fw.buf[0:4], frameMagic)
	binary.LittleEndian.PutUint32(fw.buf[4:8], uint32(kind))
	binary.LittleEndian.PutUint32(fw.buf[8:12], uint32(len(payload)))
	if err := writeFull(fw.w, fw.buf[:12]); err != nil {
		return err
	}
	return writeFull(fw.w, payload)
}

type Hello struct {
	Version uint32 `json:"version"`
	PID     int    `json:"pid"`
	AppName string `json:"app_name"`
}

type HelloAck struct {
	Version     uint32             `json:"version"`
	Dark        bool               `json:"dark"`
	RefreshRate float64            `json:"refresh_rate"`
	WideGamut   bool               `json:"wide_gamut"`
	Scale       float64            `json:"scale"`
	Displays    []driver.Display   `json:"displays,omitempty"`
	Prefs       driver.Preferences `json:"prefs"`
	SHMPath     string             `json:"shm_path,omitempty"`
	SHMSlotSize int                `json:"shm_slot_size,omitempty"`
	HostMonoNS  int64              `json:"host_mono_ns,omitempty"`
}

type CreateWindow struct {
	Title                  string         `json:"title"`
	X                      int            `json:"x"`
	Y                      int            `json:"y"`
	Width                  int            `json:"width"`
	Height                 int            `json:"height"`
	Center                 bool           `json:"center"`
	UseContentSize         bool           `json:"use_content_size"`
	MinSize                driver.Size    `json:"min_size"`
	MaxSize                driver.Size    `json:"max_size"`
	StateBounds            *driver.Rect   `json:"state_bounds,omitempty"`
	Resizable              bool           `json:"resizable"`
	Movable                bool           `json:"movable"`
	Minimizable            bool           `json:"minimizable"`
	Maximizable            bool           `json:"maximizable"`
	Closable               bool           `json:"closable"`
	Focusable              bool           `json:"focusable"`
	Fullscreenable         bool           `json:"fullscreenable"`
	AlwaysOnTop            bool           `json:"always_on_top"`
	FullScreen             bool           `json:"fullscreen"`
	Maximized              bool           `json:"maximized"`
	SkipTaskbar            bool           `json:"skip_taskbar"`
	AutoHideMenu           bool           `json:"auto_hide_menu"`
	HasShadow              bool           `json:"has_shadow"`
	Frameless              bool           `json:"frameless"`
	Transparent            bool           `json:"transparent"`
	ConsumeActivationClick bool           `json:"consume_activation_click"`
	BackgroundColor        *driver.Color  `json:"bg,omitempty"`
	TitleBarStyle          string         `json:"titlebar_style"`
	TitleBarHeight         int            `json:"titlebar_height"`
	HideWindowButtons      bool           `json:"hide_window_buttons"`
	TrafficLightPosition   *driver.Point  `json:"traffic_light_pos,omitempty"`
	Vibrancy               string         `json:"vibrancy"`
	VibrancyTint           *driver.Color  `json:"vibrancy_tint,omitempty"`
	CornerRadius           int            `json:"corner_radius"`
	Opacity                float64        `json:"opacity"`
	Panel                  bool           `json:"panel"`
	Surface                bool           `json:"surface"`
}

func CreateWindowFromOptions(opts *driver.WindowOptions) CreateWindow {
	if opts == nil {
		return CreateWindow{Width: 960, Height: 640, Surface: true, Opacity: 1}
	}
	return CreateWindow{
		Title:                  opts.Title,
		X:                      opts.X,
		Y:                      opts.Y,
		Width:                  opts.Width,
		Height:                 opts.Height,
		Center:                 opts.Center,
		UseContentSize:         opts.UseContentSize,
		MinSize:                opts.MinSize,
		MaxSize:                opts.MaxSize,
		StateBounds:            opts.StateBounds,
		Resizable:              opts.Resizable,
		Movable:                opts.Movable,
		Minimizable:            opts.Minimizable,
		Maximizable:            opts.Maximizable,
		Closable:               opts.Closable,
		Focusable:              opts.Focusable,
		Fullscreenable:         opts.Fullscreenable,
		AlwaysOnTop:            opts.AlwaysOnTop,
		FullScreen:             opts.FullScreen,
		Maximized:              opts.Maximized,
		SkipTaskbar:            opts.SkipTaskbar,
		AutoHideMenu:           opts.AutoHideMenu,
		HasShadow:              opts.HasShadow,
		Frameless:              opts.Frameless,
		Transparent:            opts.Transparent,
		ConsumeActivationClick: opts.ConsumeActivationClick,
		BackgroundColor:        opts.BackgroundColor,
		TitleBarStyle:          opts.TitleBarStyle,
		TitleBarHeight:         opts.TitleBarHeight,
		HideWindowButtons:      opts.HideWindowButtons,
		TrafficLightPosition:   opts.TrafficLightPosition,
		Vibrancy:               opts.Vibrancy,
		VibrancyTint:           opts.VibrancyTint,
		CornerRadius:           opts.CornerRadius,
		Opacity:                opts.Opacity,
		Panel:                  opts.Panel,
		Surface:                opts.Surface,
	}
}

func (c CreateWindow) ToDriverOptions() *driver.WindowOptions {
	return &driver.WindowOptions{
		Title:                  c.Title,
		X:                      c.X,
		Y:                      c.Y,
		Width:                  c.Width,
		Height:                 c.Height,
		Center:                 c.Center,
		UseContentSize:         c.UseContentSize,
		MinSize:                c.MinSize,
		MaxSize:                c.MaxSize,
		StateBounds:            c.StateBounds,
		Resizable:              c.Resizable,
		Movable:                c.Movable,
		Minimizable:            c.Minimizable,
		Maximizable:            c.Maximizable,
		Closable:               c.Closable,
		Focusable:              c.Focusable,
		Fullscreenable:         c.Fullscreenable,
		AlwaysOnTop:            c.AlwaysOnTop,
		FullScreen:             c.FullScreen,
		Maximized:              c.Maximized,
		SkipTaskbar:            c.SkipTaskbar,
		AutoHideMenu:           c.AutoHideMenu,
		HasShadow:              c.HasShadow,
		Frameless:              c.Frameless,
		Transparent:            c.Transparent,
		ConsumeActivationClick: c.ConsumeActivationClick,
		BackgroundColor:        c.BackgroundColor,
		TitleBarStyle:          c.TitleBarStyle,
		TitleBarHeight:         c.TitleBarHeight,
		HideWindowButtons:      c.HideWindowButtons,
		TrafficLightPosition:   c.TrafficLightPosition,
		Vibrancy:               c.Vibrancy,
		VibrancyTint:           c.VibrancyTint,
		CornerRadius:           c.CornerRadius,
		Opacity:                c.Opacity,
		Panel:                  c.Panel,
		Surface:                c.Surface,
	}
}

type WindowMetrics struct {
	Bounds        driver.Rect     `json:"bounds"`
	ContentBounds driver.Rect     `json:"content_bounds"`
	TitleBar      driver.TitleBar `json:"title_bar"`
	CornerRadius  float64         `json:"corner_radius"`
	SurfWidth     float64         `json:"surf_w"`
	SurfHeight    float64         `json:"surf_h"`
	Scale         float64         `json:"scale"`
	RefreshRate   float64         `json:"refresh_rate"`
	Caps          driver.HostCaps `json:"caps"`
	Visible       bool            `json:"visible"`
	Focused       bool            `json:"focused"`
	Minimized     bool            `json:"minimized"`
	Maximized     bool            `json:"maximized"`
	FullScreen    bool            `json:"fullscreen"`
	Occluded      bool            `json:"occluded"`
	WideGamut     bool            `json:"wide_gamut"`
	ShowsMaterial bool            `json:"shows_material"`
}

type WindowCreated struct {
	WinID   uint32        `json:"win_id"`
	Reused  bool          `json:"reused"`
	Metrics WindowMetrics `json:"metrics"`
	Error   string        `json:"error,omitempty"`
}

type WindowOpKind string

const (
	WinOpShow            WindowOpKind = "show"
	WinOpShowInactive    WindowOpKind = "show_inactive"
	WinOpHide            WindowOpKind = "hide"
	WinOpFocus           WindowOpKind = "focus"
	WinOpBlur            WindowOpKind = "blur"
	WinOpClose           WindowOpKind = "close"
	WinOpCenter          WindowOpKind = "center"
	WinOpMinimize        WindowOpKind = "minimize"
	WinOpMaximize        WindowOpKind = "maximize"
	WinOpUnmaximize      WindowOpKind = "unmaximize"
	WinOpRestore         WindowOpKind = "restore"
	WinOpSetFullScreen   WindowOpKind = "set_fullscreen"
	WinOpSetTitle        WindowOpKind = "set_title"
	WinOpSetBounds       WindowOpKind = "set_bounds"
	WinOpSetContentBound WindowOpKind = "set_content_bounds"
	WinOpSetMinSize      WindowOpKind = "set_min_size"
	WinOpSetMaxSize      WindowOpKind = "set_max_size"
	WinOpSetResizable    WindowOpKind = "set_resizable"
	WinOpSetMovable      WindowOpKind = "set_movable"
	WinOpSetAlwaysOnTop  WindowOpKind = "set_always_on_top"
	WinOpSetOpacity      WindowOpKind = "set_opacity"
	WinOpSetHasShadow    WindowOpKind = "set_has_shadow"
	WinOpSetIgnoreMouse  WindowOpKind = "set_ignore_mouse"
	WinOpSetBG           WindowOpKind = "set_bg"
	WinOpSetVibrancy     WindowOpKind = "set_vibrancy"
	WinOpSetVibrancyTint WindowOpKind = "set_vibrancy_tint"
	WinOpStartDrag       WindowOpKind = "start_drag"
	WinOpTitleDouble     WindowOpKind = "title_double"
)

type WindowOp struct {
	WinID  uint32        `json:"win_id"`
	Kind   WindowOpKind  `json:"kind"`
	Bool   bool          `json:"bool,omitempty"`
	Text   string        `json:"text,omitempty"`
	Rect   driver.Rect   `json:"rect,omitempty"`
	Size   driver.Size   `json:"size,omitempty"`
	Float  float64       `json:"float,omitempty"`
	Color  *driver.Color `json:"color,omitempty"`
}

type SurfaceOpKind string

const (
	SurfOpRequestFrame   SurfaceOpKind = "req_frame"
	SurfOpFrameNow       SurfaceOpKind = "frame_now"
	SurfOpSetFrameRate   SurfaceOpKind = "set_fps"
	SurfOpSetResidency   SurfaceOpKind = "set_residency"
	SurfOpSetBackground  SurfaceOpKind = "set_bg"
	SurfOpSetOpaque      SurfaceOpKind = "set_opaque"
	SurfOpFirstFrame     SurfaceOpKind = "first_frame"
	SurfOpSetCursor      SurfaceOpKind = "set_cursor"
	SurfOpSetTextInput   SurfaceOpKind = "set_text_input"
	SurfOpSetDropFormats SurfaceOpKind = "set_drop_formats"
	SurfOpStartDataDrag  SurfaceOpKind = "start_data_drag"
	SurfOpCancelDataDrag SurfaceOpKind = "cancel_data_drag"
)

type DragStartWire struct {
	Session    string             `json:"session"`
	Operations transfer.Operation `json:"ops"`
	X          float64            `json:"x"`
	Y          float64            `json:"y"`
	Width      int                `json:"w"`
	Height     int                `json:"h"`
	HotX       int                `json:"hot_x"`
	HotY       int                `json:"hot_y"`
	Preview    []byte             `json:"preview,omitempty"`
	Items      []DragItemWire     `json:"items,omitempty"`
}

type DragItemWire struct {
	Formats map[transfer.Format][]byte `json:"formats"`
}

type TextInputWire struct {
	Active        bool                    `json:"active"`
	Purpose       driver.TextInputPurpose `json:"purpose"`
	Caret         geom.RectF              `json:"caret"`
	Text          string                  `json:"text"`
	Start         int                     `json:"start"`
	End           int                     `json:"end"`
	NoInputMethod bool                    `json:"no_ime"`
}

type SurfaceOp struct {
	WinID       uint32             `json:"win_id"`
	Kind        SurfaceOpKind      `json:"kind"`
	Urgency     driver.FrameUrgency `json:"urgency,omitempty"`
	FPS         float64            `json:"fps,omitempty"`
	Residency   driver.ResidencyTier `json:"residency,omitempty"`
	Color       driver.Color       `json:"color,omitempty"`
	Bool        bool               `json:"bool,omitempty"`
	Cursor      driver.Cursor      `json:"cursor,omitempty"`
	TextInput   *TextInputWire     `json:"text_input,omitempty"`
	DropFormats []transfer.Format  `json:"drop_formats,omitempty"`
	Drag        *DragStartWire     `json:"drag,omitempty"`
}

type WindowEventKind string

const (
	WinEvShouldClose WindowEventKind = "should_close"
	WinEvClosed      WindowEventKind = "closed"
	WinEvFocused     WindowEventKind = "focused"
	WinEvBlurred     WindowEventKind = "blurred"
	WinEvResized     WindowEventKind = "resized"
	WinEvMoved       WindowEventKind = "moved"
	WinEvMinimized   WindowEventKind = "minimized"
	WinEvRestored    WindowEventKind = "restored"
	WinEvMaximized   WindowEventKind = "maximized"
	WinEvUnmaximized WindowEventKind = "unmaximized"
	WinEvEnteredFS   WindowEventKind = "entered_fs"
	WinEvLeftFS      WindowEventKind = "left_fs"
	WinEvTitleBar    WindowEventKind = "titlebar"
)

type WindowEvent struct {
	WinID   uint32          `json:"win_id"`
	ReqID   uint64          `json:"req_id,omitempty"`
	Kind    WindowEventKind `json:"kind"`
	Metrics WindowMetrics   `json:"metrics"`
}

type DragDone struct {
	WinID     uint32             `json:"win_id"`
	Operation transfer.Operation `json:"op"`
	Canceled  bool               `json:"canceled"`
	Escaped   bool               `json:"escaped"`
	PointX    int                `json:"px"`
	PointY    int                `json:"py"`
	Err       string             `json:"err,omitempty"`
}

// FrameReady is binary-encoded on hot paths.
type FrameReady struct {
	WinID    uint32
	FrameSeq uint64
	Slot     int32 // >=0 indicates SHM slot index; -1 means inline Payload follows
	ByteLen  uint32
	Width    int32
	Height   int32
	Scale    float32
	Full     bool
	Payload  []byte
}

func AppendFrameReady(dst []byte, f FrameReady) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, f.WinID)
	dst = binary.LittleEndian.AppendUint64(dst, f.FrameSeq)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(f.Slot))
	dst = binary.LittleEndian.AppendUint32(dst, f.ByteLen)
	dst = binary.LittleEndian.AppendUint32(dst, uint32(f.Width))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(f.Height))
	dst = binary.LittleEndian.AppendUint32(dst, math.Float32bits(f.Scale))
	dst = append(dst, boolToByte(f.Full))
	if f.Slot < 0 && len(f.Payload) > 0 {
		dst = append(dst, f.Payload...)
	}
	return dst
}

func EncodeFrameReady(f FrameReady) []byte {
	n := 33
	if f.Slot < 0 {
		n += len(f.Payload)
	}
	return AppendFrameReady(make([]byte, 0, n), f)
}

func DecodeFrameReady(src []byte) (FrameReady, error) {
	if len(src) < 33 {
		return FrameReady{}, ErrBadPayload
	}
	f := FrameReady{
		WinID:    binary.LittleEndian.Uint32(src[0:4]),
		FrameSeq: binary.LittleEndian.Uint64(src[4:12]),
		Slot:     int32(binary.LittleEndian.Uint32(src[12:16])),
		ByteLen:  binary.LittleEndian.Uint32(src[16:20]),
		Width:    int32(binary.LittleEndian.Uint32(src[20:24])),
		Height:   int32(binary.LittleEndian.Uint32(src[24:28])),
		Scale:    math.Float32frombits(binary.LittleEndian.Uint32(src[28:32])),
		Full:     src[32] != 0,
	}
	if f.ByteLen > maxPayloadBytes {
		return FrameReady{}, ErrTooLarge
	}
	if f.Slot < 0 {
		if int(f.ByteLen) != len(src)-33 {
			return FrameReady{}, ErrBadPayload
		}
		f.Payload = src[33:]
	}
	return f, nil
}

type FrameAck struct {
	WinID     uint32
	FrameSeq  uint64
	BufferAge int32
	PresentNS int64
}

func AppendFrameAck(dst []byte, a FrameAck) []byte {
	var b [24]byte
	binary.LittleEndian.PutUint32(b[0:4], a.WinID)
	binary.LittleEndian.PutUint64(b[4:12], a.FrameSeq)
	binary.LittleEndian.PutUint32(b[12:16], uint32(a.BufferAge))
	binary.LittleEndian.PutUint64(b[16:24], uint64(a.PresentNS))
	return append(dst, b[:]...)
}

func EncodeFrameAck(a FrameAck) []byte {
	var b [24]byte
	binary.LittleEndian.PutUint32(b[0:4], a.WinID)
	binary.LittleEndian.PutUint64(b[4:12], a.FrameSeq)
	binary.LittleEndian.PutUint32(b[12:16], uint32(a.BufferAge))
	binary.LittleEndian.PutUint64(b[16:24], uint64(a.PresentNS))
	return b[:]
}

func DecodeFrameAck(src []byte) (FrameAck, error) {
	if len(src) < 24 {
		return FrameAck{}, ErrBadPayload
	}
	return FrameAck{
		WinID:     binary.LittleEndian.Uint32(src[0:4]),
		FrameSeq:  binary.LittleEndian.Uint64(src[4:12]),
		BufferAge: int32(binary.LittleEndian.Uint32(src[12:16])),
		PresentNS: int64(binary.LittleEndian.Uint64(src[16:24])),
	}, nil
}

type SurfaceEventMsg struct {
	WinID     uint32
	ReqID     uint64 // nonzero when Process A waits for SyncReply
	Event     driver.SurfaceEvent
	DragItems []DragItemWire // resolved data on DataDrop
}

func AppendSurfaceEvent(dst []byte, m SurfaceEventMsg) []byte {
	e := m.Event
	b := binary.LittleEndian.AppendUint32(dst, m.WinID)
	b = binary.LittleEndian.AppendUint64(b, m.ReqID)
	b = append(b,
		byte(e.Kind),
		byte(e.ScrollPhase),
		byte(e.Pointer),
		byte(e.Mods),
		boolToByte(e.Precise),
		boolToByte(e.Momentum),
		boolToByte(e.Swipe),
		boolToByte(e.Repeat),
		boolToByte(e.Replace),
		boolToByte(e.Canceled),
		boolToByte(e.Paced),
		0,
	)
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.Button)))
	b = append(b, e.Buttons)
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.Clicks)))
	b = binary.LittleEndian.AppendUint32(b, uint32(e.Key))
	b = binary.LittleEndian.AppendUint32(b, uint32(e.PhysicalKey))
	b = binary.LittleEndian.AppendUint32(b, uint32(e.Code))
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.Caret)))
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.CompositionSelStart)))
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.CompositionSelEnd)))
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.From)))
	b = binary.LittleEndian.AppendUint32(b, uint32(int32(e.To)))
	b = binary.LittleEndian.AppendUint64(b, e.ID)
	b = append(b, byte(e.Action))
	b = binary.LittleEndian.AppendUint64(b, uint64(e.Timestamp))
	b = binary.LittleEndian.AppendUint64(b, uint64(e.TargetPresent))
	b = binary.LittleEndian.AppendUint64(b, uint64(e.RefreshPeriod))

	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.X))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.Y))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.DX))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.DY))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.Scale))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.Rotation))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.Pressure))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.Width))
	b = binary.LittleEndian.AppendUint64(b, math.Float64bits(e.Height))

	b = appendStr(b, e.Text)
	b = binary.LittleEndian.AppendUint32(b, uint32(len(e.CompositionClauses)))
	for _, cl := range e.CompositionClauses {
		b = binary.LittleEndian.AppendUint32(b, uint32(int32(cl.Start)))
		b = binary.LittleEndian.AppendUint32(b, uint32(int32(cl.End)))
		b = append(b, boolToByte(cl.Selected))
	}
	b = binary.LittleEndian.AppendUint32(b, uint32(len(e.Files)))
	for _, fn := range e.Files {
		b = appendStr(b, fn)
	}
	if e.Drag != nil {
		b = append(b, 1)
		b = appendStr(b, e.Drag.Session)
		b = binary.LittleEndian.AppendUint32(b, uint32(e.Drag.Operation))
		b = append(b, boolToByte(e.Drag.HasFiles), boolToByte(e.Drag.Resolved))
		b = binary.LittleEndian.AppendUint32(b, uint32(len(e.Drag.Formats)))
		for _, fmtID := range e.Drag.Formats {
			b = appendStr(b, string(fmtID))
		}
		b = binary.LittleEndian.AppendUint32(b, uint32(len(m.DragItems)))
		for _, item := range m.DragItems {
			b = binary.LittleEndian.AppendUint32(b, uint32(len(item.Formats)))
			for fmtID, data := range item.Formats {
				b = appendStr(b, string(fmtID))
				b = binary.LittleEndian.AppendUint32(b, uint32(len(data)))
				b = append(b, data...)
			}
		}
	} else {
		b = append(b, 0)
	}
	return b
}

func EncodeSurfaceEvent(m SurfaceEventMsg) []byte {
	return AppendSurfaceEvent(make([]byte, 0, 192), m)
}

func DecodeSurfaceEvent(src []byte) (SurfaceEventMsg, error) {
	if len(src) < 157 {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	var m SurfaceEventMsg
	m.WinID = binary.LittleEndian.Uint32(src[0:4])
	m.ReqID = binary.LittleEndian.Uint64(src[4:12])
	e := &m.Event
	e.Kind = driver.SurfaceEventKind(src[12])
	e.ScrollPhase = driver.ScrollPhase(src[13])
	e.Pointer = driver.PointerKind(src[14])
	e.Mods = driver.Modifiers(src[15])
	e.Precise = src[16] != 0
	e.Momentum = src[17] != 0
	e.Swipe = src[18] != 0
	e.Repeat = src[19] != 0
	e.Replace = src[20] != 0
	e.Canceled = src[21] != 0
	e.Paced = src[22] != 0
	off := 24
	e.Button = int(int32(binary.LittleEndian.Uint32(src[off : off+4])))
	e.Buttons = src[off+4]
	off += 5
	e.Clicks = int(int32(binary.LittleEndian.Uint32(src[off : off+4])))
	e.Key = driver.Key(binary.LittleEndian.Uint32(src[off+4 : off+8]))
	e.PhysicalKey = driver.Key(binary.LittleEndian.Uint32(src[off+8 : off+12]))
	e.Code = input.KeyCode(binary.LittleEndian.Uint32(src[off+12 : off+16]))
	e.Caret = int(int32(binary.LittleEndian.Uint32(src[off+16 : off+20])))
	e.CompositionSelStart = int(int32(binary.LittleEndian.Uint32(src[off+20 : off+24])))
	e.CompositionSelEnd = int(int32(binary.LittleEndian.Uint32(src[off+24 : off+28])))
	e.From = int(int32(binary.LittleEndian.Uint32(src[off+28 : off+32])))
	e.To = int(int32(binary.LittleEndian.Uint32(src[off+32 : off+36])))
	e.ID = binary.LittleEndian.Uint64(src[off+36 : off+44])
	e.Action = input.AccessActionKind(src[off+44])
	e.Timestamp = time.Duration(binary.LittleEndian.Uint64(src[off+45 : off+53]))
	e.TargetPresent = time.Duration(binary.LittleEndian.Uint64(src[off+53 : off+61]))
	e.RefreshPeriod = time.Duration(binary.LittleEndian.Uint64(src[off+61 : off+69]))
	off += 69

	if off+72 > len(src) {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	e.X = math.Float64frombits(binary.LittleEndian.Uint64(src[off : off+8]))
	e.Y = math.Float64frombits(binary.LittleEndian.Uint64(src[off+8 : off+16]))
	e.DX = math.Float64frombits(binary.LittleEndian.Uint64(src[off+16 : off+24]))
	e.DY = math.Float64frombits(binary.LittleEndian.Uint64(src[off+24 : off+32]))
	e.Scale = math.Float64frombits(binary.LittleEndian.Uint64(src[off+32 : off+40]))
	e.Rotation = math.Float64frombits(binary.LittleEndian.Uint64(src[off+40 : off+48]))
	e.Pressure = math.Float64frombits(binary.LittleEndian.Uint64(src[off+48 : off+56]))
	e.Width = math.Float64frombits(binary.LittleEndian.Uint64(src[off+56 : off+64]))
	e.Height = math.Float64frombits(binary.LittleEndian.Uint64(src[off+64 : off+72]))
	off += 72

	var ok bool
	if e.Text, ok = readStr(src, &off); !ok || off+4 > len(src) {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	ccnt := int(binary.LittleEndian.Uint32(src[off : off+4]))
	off += 4
	if ccnt < 0 || off+ccnt*9 > len(src) {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	if ccnt > 0 {
		e.CompositionClauses = make([]driver.CompositionClause, ccnt)
		for i := range e.CompositionClauses {
			e.CompositionClauses[i] = driver.CompositionClause{
				Start:    int(int32(binary.LittleEndian.Uint32(src[off : off+4]))),
				End:      int(int32(binary.LittleEndian.Uint32(src[off+4 : off+8]))),
				Selected: src[off+8] != 0,
			}
			off += 9
		}
	}
	if off+4 > len(src) {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	fcnt := int(binary.LittleEndian.Uint32(src[off : off+4]))
	off += 4
	if fcnt < 0 {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	if fcnt > 0 {
		e.Files = make([]string, fcnt)
		for i := range e.Files {
			if e.Files[i], ok = readStr(src, &off); !ok {
				return SurfaceEventMsg{}, ErrBadPayload
			}
		}
	}
	if off >= len(src) {
		return SurfaceEventMsg{}, ErrBadPayload
	}
	if src[off] != 0 {
		off++
		sess, ok := readStr(src, &off)
		if !ok || off+10 > len(src) {
			return SurfaceEventMsg{}, ErrBadPayload
		}
		op := transfer.Operation(binary.LittleEndian.Uint32(src[off : off+4]))
		hasFiles := src[off+4] != 0
		resolved := src[off+5] != 0
		fmtCnt := int(binary.LittleEndian.Uint32(src[off+6 : off+10]))
		off += 10
		if fmtCnt < 0 {
			return SurfaceEventMsg{}, ErrBadPayload
		}
		var fmts []transfer.Format
		if fmtCnt > 0 {
			fmts = make([]transfer.Format, fmtCnt)
			for i := range fmts {
				s, ok := readStr(src, &off)
				if !ok {
					return SurfaceEventMsg{}, ErrBadPayload
				}
				fmts[i] = transfer.Format(s)
			}
		}
		if off+4 > len(src) {
			return SurfaceEventMsg{}, ErrBadPayload
		}
		icnt := int(binary.LittleEndian.Uint32(src[off : off+4]))
		off += 4
		if icnt < 0 {
			return SurfaceEventMsg{}, ErrBadPayload
		}
		var items []transfer.Item
		if icnt > 0 {
			m.DragItems = make([]DragItemWire, icnt)
			items = make([]transfer.Item, icnt)
			for i := range m.DragItems {
				if off+4 > len(src) {
					return SurfaceEventMsg{}, ErrBadPayload
				}
				fc := int(binary.LittleEndian.Uint32(src[off : off+4]))
				off += 4
				if fc < 0 {
					return SurfaceEventMsg{}, ErrBadPayload
				}
				fmap := make(map[transfer.Format][]byte, fc)
				for range fc {
					fk, ok := readStr(src, &off)
					if !ok || off+4 > len(src) {
						return SurfaceEventMsg{}, ErrBadPayload
					}
					dlen := int(binary.LittleEndian.Uint32(src[off : off+4]))
					off += 4
					if dlen < 0 || off+dlen > len(src) {
						return SurfaceEventMsg{}, ErrBadPayload
					}
					cp := append([]byte(nil), src[off:off+dlen]...)
					off += dlen
					fmap[transfer.Format(fk)] = cp
				}
				m.DragItems[i].Formats = fmap
				var reps []transfer.Representation
				for fk, val := range fmap {
					reps = append(reps, transfer.Bytes(fk, val))
				}
				items[i] = transfer.NewItem(reps...)
			}
		}
		e.Drag = &driver.DataDragEvent{
			Session:   sess,
			Operation: op,
			Formats:   fmts,
			HasFiles:  hasFiles,
			Resolved:  resolved,
			Data:      transfer.New(items...),
		}
	}
	return m, nil
}

type SyncReply struct {
	ReqID   uint64
	Outcome driver.EventOutcome
	DragOp  transfer.Operation
	Bool    bool
}

func AppendSyncReply(dst []byte, r SyncReply) []byte {
	var b [14]byte
	binary.LittleEndian.PutUint64(b[0:8], r.ReqID)
	b[8] = byte(r.Outcome)
	binary.LittleEndian.PutUint32(b[9:13], uint32(r.DragOp))
	b[13] = boolToByte(r.Bool)
	return append(dst, b[:]...)
}

func EncodeSyncReply(r SyncReply) []byte {
	var b [14]byte
	binary.LittleEndian.PutUint64(b[0:8], r.ReqID)
	b[8] = byte(r.Outcome)
	binary.LittleEndian.PutUint32(b[9:13], uint32(r.DragOp))
	b[13] = boolToByte(r.Bool)
	return b[:]
}

func DecodeSyncReply(src []byte) (SyncReply, error) {
	if len(src) < 14 {
		return SyncReply{}, ErrBadPayload
	}
	return SyncReply{
		ReqID:   binary.LittleEndian.Uint64(src[0:8]),
		Outcome: driver.EventOutcome(src[8]),
		DragOp:  transfer.Operation(binary.LittleEndian.Uint32(src[9:13])),
		Bool:    src[13] != 0,
	}, nil
}

// StateEntry is a single key/value record stored in the host Session State Vault.
type StateEntry struct {
	Key   string
	Value []byte
}

// StatePut upserts or deletes a Session State Vault key from Process B -> Process A.
type StatePut struct {
	Key    string
	Value  []byte
	Delete bool
}

// StateGet queries one key or all keys (All == true) from the Session State Vault.
type StateGet struct {
	ReqID uint64
	All   bool
	Key   string
}

// StateReply returns matching entries from the host Session State Vault.
type StateReply struct {
	ReqID   uint64
	Found   bool
	Entries []StateEntry
}

func AppendStatePut(dst []byte, p StatePut) []byte {
	dst = append(dst, boolToByte(p.Delete))
	dst = appendStr(dst, p.Key)
	return appendBytes(dst, p.Value)
}

func EncodeStatePut(p StatePut) []byte {
	return AppendStatePut(make([]byte, 0, 9+len(p.Key)+len(p.Value)), p)
}

func DecodeStatePut(src []byte) (StatePut, error) {
	if len(src) < 9 {
		return StatePut{}, ErrBadPayload
	}
	del := src[0] != 0
	off := 1
	key, ok := readStr(src, &off)
	if !ok {
		return StatePut{}, ErrBadPayload
	}
	val, ok := readBytesCopy(src, &off)
	if !ok || off != len(src) {
		return StatePut{}, ErrBadPayload
	}
	return StatePut{Key: key, Value: val, Delete: del}, nil
}

func AppendStateGet(dst []byte, g StateGet) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, g.ReqID)
	dst = append(dst, boolToByte(g.All))
	return appendStr(dst, g.Key)
}

func EncodeStateGet(g StateGet) []byte {
	return AppendStateGet(make([]byte, 0, 13+len(g.Key)), g)
}

func DecodeStateGet(src []byte) (StateGet, error) {
	if len(src) < 13 {
		return StateGet{}, ErrBadPayload
	}
	reqID := binary.LittleEndian.Uint64(src[0:8])
	all := src[8] != 0
	off := 9
	key, ok := readStr(src, &off)
	if !ok || off != len(src) {
		return StateGet{}, ErrBadPayload
	}
	return StateGet{ReqID: reqID, All: all, Key: key}, nil
}

func AppendStateReply(dst []byte, r StateReply) []byte {
	dst = binary.LittleEndian.AppendUint64(dst, r.ReqID)
	dst = append(dst, boolToByte(r.Found))
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(r.Entries)))
	for i := range r.Entries {
		dst = appendStr(dst, r.Entries[i].Key)
		dst = appendBytes(dst, r.Entries[i].Value)
	}
	return dst
}

func EncodeStateReply(r StateReply) []byte {
	n := 13
	for i := range r.Entries {
		n += 8 + len(r.Entries[i].Key) + len(r.Entries[i].Value)
	}
	return AppendStateReply(make([]byte, 0, n), r)
}

func DecodeStateReply(src []byte) (StateReply, error) {
	if len(src) < 13 {
		return StateReply{}, ErrBadPayload
	}
	reqID := binary.LittleEndian.Uint64(src[0:8])
	found := src[8] != 0
	cnt := int(binary.LittleEndian.Uint32(src[9:13]))
	off := 13
	if cnt < 0 || off+cnt*8 > len(src) {
		return StateReply{}, ErrBadPayload
	}
	var entries []StateEntry
	if cnt > 0 {
		entries = make([]StateEntry, cnt)
		for i := range entries {
			k, ok := readStr(src, &off)
			if !ok {
				return StateReply{}, ErrBadPayload
			}
			v, ok := readBytesCopy(src, &off)
			if !ok {
				return StateReply{}, ErrBadPayload
			}
			entries[i] = StateEntry{Key: k, Value: v}
		}
	}
	if off != len(src) {
		return StateReply{}, ErrBadPayload
	}
	return StateReply{ReqID: reqID, Found: found, Entries: entries}, nil
}

func appendBytes(dst, b []byte) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(b)))
	return append(dst, b...)
}

func readBytesCopy(src []byte, off *int) ([]byte, bool) {
	if *off+4 > len(src) {
		return nil, false
	}
	n := int(binary.LittleEndian.Uint32(src[*off : *off+4]))
	*off += 4
	if n < 0 || n > maxPayloadBytes || *off+n > len(src) {
		return nil, false
	}
	if n == 0 {
		return nil, true
	}
	cp := make([]byte, n)
	copy(cp, src[*off:*off+n])
	*off += n
	return cp, true
}

func appendStr(dst []byte, s string) []byte {
	dst = binary.LittleEndian.AppendUint32(dst, uint32(len(s)))
	return append(dst, s...)
}

func readStr(src []byte, off *int) (string, bool) {
	if *off+4 > len(src) {
		return "", false
	}
	n := int(binary.LittleEndian.Uint32(src[*off : *off+4]))
	*off += 4
	if n < 0 || *off+n > len(src) {
		return "", false
	}
	if n == 0 {
		return "", true
	}
	s := string(src[*off : *off+n])
	*off += n
	return s, true
}

func boolToByte(v bool) byte {
	if v {
		return 1
	}
	return 0
}

func DecodeJSON[T any](src []byte) (T, error) {
	var v T
	if err := json.Unmarshal(src, &v); err != nil {
		return v, fmt.Errorf("devhost/proto: json decode: %w", err)
	}
	return v, nil
}
