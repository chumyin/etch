// Package input defines pure user-facing keyboard, pointer, cursor, scroll,
// text-input, and accessibility vocabulary types.
package input

import "github.com/ekesti/etch/gfx/geom"

// Canonical mouse button indices (0=primary/left, 1=secondary/right, 2=middle).
const (
	ButtonPrimary   = 0
	ButtonSecondary = 1
	ButtonMiddle    = 2
)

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
