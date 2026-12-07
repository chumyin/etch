package input

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/transfer"
	"time"
)

const (
	TouchSlop = 8   // DIPs
	LongPress = 500 // milliseconds
)

// EmbeddedView is an embedded native view placed under a surface.
type EmbeddedView interface {
	// Focus gives the embedded view the keyboard.
	Focus()
	// TabInto gives the embedded view the keyboard as Tab does.
	TabInto(back bool)
	// Close destroys or detaches the embedded view.
	Close()
}

// DragSessionFormat carries an unguessable, process-local registry key.
const DragSessionFormat transfer.Format = "application/x-etch-drag-session"

// DragRequest starts a native drag on the main thread during a pointer gesture.
type DragRequest struct {
	Data                      transfer.Data
	Operations                transfer.Operation
	Session                   string
	X, Y                      float64
	Preview                   []byte // premultiplied BGRA, one pixel per DIP
	Width, Height, HotX, HotY int
	Done                      func(transfer.Result)
}

// DataDragEvent is a synchronous destination query.
type DataDragEvent struct {
	Offer     transfer.Offer
	Session   string
	Local     any
	Data      transfer.Data
	Operation transfer.Operation
	Formats   []transfer.Format
	HasFiles  bool
	Resolved  bool
}

// TextInputPurpose hints the semantic purpose of an active text input.
type TextInputPurpose uint8

const (
	TextPurposeNormal TextInputPurpose = iota
	TextPurposePassword
	TextPurposeEmail
	TextPurposeURL
	TextPurposeNumber
	TextPurposeSearch
	TextPurposeMultiline
)

// TextInputState is the state of the text input that has the keyboard, for input methods.
type TextInputState struct {
	Active        bool
	Purpose       TextInputPurpose
	Caret         geom.RectF
	Text          string
	Start, End    int
	Client        TextInputClient
	NoInputMethod bool
}

// SurfaceEventKind is the kind of a SurfaceEvent.
type SurfaceEventKind uint8

const (
	SurfaceFrame SurfaceEventKind = iota
	SurfaceResize
	PointerMove
	PointerDown
	PointerUp
	PointerCancel
	PointerLeave
	PointerScroll
	PointerZoom
	KeyPressed
	KeyReleased
	ModifiersChanged
	RawKeyPressed
	RawKeyReleased
	TextInput
	TextComposition
	SurfaceFocus
	SurfaceBlur
	SurfaceCommand
	SurfaceCommandEnabled
	FileDragOver
	FileDragLeave
	FileDrop
	AccessibilityOn
	AccessibilityOff
	AccessAction
	SurfaceShown
	SurfaceHidden
	DataDragOver
	DataDragLeave
	DataDrop
	SurfaceRenew
	ViewPress
	ViewTabOut
	SurfaceLowMemory
	ViewKey
	TouchDown
	TouchMove
	TouchUp
	TouchCancel
	DragRegionAt
	PointerLookUp
)

// Canonical mouse button indices reported in SurfaceEvent.Button, matching all
// OS backends (0=primary/left, 1=secondary/right, 2=middle).
const (
	ButtonPrimary   = 0
	ButtonSecondary = 1
	ButtonMiddle    = 2
)

// EditCommands are the menu roles of edit commands sent as SurfaceCommand.
var EditCommands = map[string]bool{
	"copy": true, "cut": true, "paste": true, "pasteAndMatchStyle": true,
	"undo": true, "redo": true, "delete": true, "selectAll": true,
}

// EventOutcome reports how a surface handler processed a SurfaceEvent.
type EventOutcome uint8

const (
	OutcomeIgnored EventOutcome = iota
	OutcomeHandled
	OutcomeTextInput
	OutcomeDeferred
)

// Consumed reports whether o handled or deferred the event rather than ignoring it.
func (o EventOutcome) Consumed() bool { return o != OutcomeIgnored }

// ScrollPhase identifies the gesture phase of a scroll event.
type ScrollPhase uint8

const (
	ScrollPhaseNone ScrollPhase = iota
	ScrollPhaseMayBegin
	ScrollPhaseBegan
	ScrollPhaseChanged
	ScrollPhaseEnded
	ScrollPhaseCancelled
)

// CompositionClause marks a sub-range within an IME composition string (rune offsets).
type CompositionClause struct {
	Start, End int
	Selected   bool
}

// SurfaceEvent is input on a Surface, or a change of it.
type SurfaceEvent struct {
	Kind                SurfaceEventKind
	X, Y                float64
	Button              int
	Buttons             uint8
	Clicks              int
	DX, DY              float64
	Precise             bool
	Momentum            bool
	Swipe               bool
	ScrollPhase         ScrollPhase
	Scale, Rotation     float64
	Pointer             PointerKind
	Pressure            float64
	Width, Height       float64
	Key                 Key
	PhysicalKey         Key
	Code                KeyCode
	Mods                Modifiers
	Repeat              bool
	Text                string
	Caret               int
	CompositionSelStart int
	CompositionSelEnd   int
	CompositionClauses  []CompositionClause
	Replace             bool
	From, To            int
	Files               []string
	Drag                *DataDragEvent
	ID                  uint64
	Action              AccessActionKind
	View                EmbeddedView
	Canceled            bool
	Paced               bool
	Timestamp           time.Duration
	TargetPresent       time.Duration
	RefreshPeriod       time.Duration
}

// PointerKind is the kind of device of a pointer event.
type PointerKind uint8

const (
	PointerMouse PointerKind = iota
	PointerPen
	PointerTouch
)

// Modifiers are the modifier keys held during an event.
type Modifiers uint8

const (
	ModShift Modifiers = 1 << iota
	ModCtrl
	ModAlt
	ModSuper
)

// Key identifies a key following the active keyboard layout.
type Key uint16

const (
	KeyUnknown Key = iota
	KeyEnter
	KeyEscape
	KeyBackspace
	KeyTab
	KeySpace
	KeyDelete
	KeyInsert
	KeyHome
	KeyEnd
	KeyPageUp
	KeyPageDown
	KeyLeft
	KeyRight
	KeyUp
	KeyDown
	KeyF1
	KeyF2
	KeyF3
	KeyF4
	KeyF5
	KeyF6
	KeyF7
	KeyF8
	KeyF9
	KeyF10
	KeyF11
	KeyF12
	KeyMinus
	KeyEqual
	KeyComma
	KeyPeriod
	KeySlash
	KeySemicolon
	KeyQuote
	KeyBracketLeft
	KeyBracketRight
	KeyBackslash
	KeyBackquote
	KeyContextMenu
	Key0
	Key1
	Key2
	Key3
	Key4
	Key5
	Key6
	Key7
	Key8
	Key9
	KeyA
	KeyB
	KeyC
	KeyD
	KeyE
	KeyF
	KeyG
	KeyH
	KeyI
	KeyJ
	KeyK
	KeyL
	KeyM
	KeyN
	KeyO
	KeyP
	KeyQ
	KeyR
	KeyS
	KeyT
	KeyU
	KeyV
	KeyW
	KeyX
	KeyY
	KeyZ
	KeyBack
	KeyForward
)

// KeyForRune returns the key typing r unshifted, KeyUnknown for others.
func KeyForRune(r rune) Key {
	switch {
	case r >= 'a' && r <= 'z':
		return KeyA + Key(r-'a')
	case r >= 'A' && r <= 'Z':
		return KeyA + Key(r-'A')
	case r >= '0' && r <= '9':
		return Key0 + Key(r-'0')
	}
	switch r {
	case '-':
		return KeyMinus
	case '=':
		return KeyEqual
	case ',':
		return KeyComma
	case '.':
		return KeyPeriod
	case '/':
		return KeySlash
	case ';':
		return KeySemicolon
	case '\'':
		return KeyQuote
	case '[':
		return KeyBracketLeft
	case ']':
		return KeyBracketRight
	case '\\':
		return KeyBackslash
	case '`':
		return KeyBackquote
	case ' ':
		return KeySpace
	}
	return KeyUnknown
}

// ScancodeKeys maps ANSI US main-block scancodes (evdev keycode-8 / Windows XT set 1)
// to their positional Key.
var ScancodeKeys = map[uint16]Key{
	2: Key1, 3: Key2, 4: Key3, 5: Key4, 6: Key5, 7: Key6, 8: Key7, 9: Key8, 10: Key9, 11: Key0,
	12: KeyMinus, 13: KeyEqual,
	16: KeyQ, 17: KeyW, 18: KeyE, 19: KeyR, 20: KeyT, 21: KeyY, 22: KeyU, 23: KeyI, 24: KeyO, 25: KeyP,
	26: KeyBracketLeft, 27: KeyBracketRight,
	30: KeyA, 31: KeyS, 32: KeyD, 33: KeyF, 34: KeyG, 35: KeyH, 36: KeyJ, 37: KeyK, 38: KeyL,
	39: KeySemicolon, 40: KeyQuote, 41: KeyBackquote, 43: KeyBackslash,
	44: KeyZ, 45: KeyX, 46: KeyC, 47: KeyV, 48: KeyB, 49: KeyN, 50: KeyM,
	51: KeyComma, 52: KeyPeriod, 53: KeySlash,
}

// KeyForScancode returns the key at a scancode's position on an ANSI US keyboard.
func KeyForScancode(code uint16) Key { return ScancodeKeys[code] }

// KeyByPosition reports whether a key press may stand for its physical key.
func KeyByPosition(key, physical Key, mods Modifiers) bool {
	return key == KeyUnknown && physical != KeyUnknown && mods&(ModCtrl|ModAlt|ModSuper) != 0
}

// Cursor is a pointer shape.
type Cursor uint8

const (
	CursorDefault Cursor = iota
	CursorPointer
	CursorText
	CursorMove
	CursorResizeEW
	CursorResizeNS
	CursorResizeNWSE
	CursorResizeNESW
	CursorNotAllowed
	CursorCrosshair
	CursorGrab
	CursorGrabbing
	CursorResizeN
	CursorResizeE
	CursorResizeS
	CursorResizeW
	CursorResizeColumn
	CursorResizeRow
	CursorVerticalText
	CursorCopy
	CursorAlias
	CursorContextMenu
	CursorNone
	CursorProgress
	CursorWait
	CursorHelp
	CursorCell
	CursorZoomIn
	CursorZoomOut
	CursorAllScroll
	CursorNoDrop
)
