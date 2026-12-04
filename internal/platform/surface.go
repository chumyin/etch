package platform

import (
	"log"
	"os"
	"strings"
	"time"

	"github.com/ekesti/etch/gfx/geom"
)

var frameEpoch = time.Now()

// MonotonicNow returns a monotonic duration since process startup for frame
// pacing and SurfaceFrame timestamps.
func MonotonicNow() time.Duration { return time.Since(frameEpoch) }

// PacingUncapped reports whether ETCH_UNCAPPED enabled uncapped frame presentation
// at process startup.
var PacingUncapped = ParsePacingSetting(os.Getenv("ETCH_UNCAPPED"))

// ParsePacingSetting reports whether v asks for uncapped frames:
// 1 (or true, on, yes) enables it; "", 0 (false, off, no) disables it.
// Unknown values log a warning and keep frames paced.
func ParsePacingSetting(v string) bool {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "", "0", "false", "off", "no":
		return false
	case "1", "true", "on", "yes":
		return true
	}
	log.Printf("etch: ETCH_UNCAPPED=%q is neither 1 nor 0: frames stay paced by the display", v)
	return false
}

// Surface is the drawing area of a window created with WindowOptions.Surface.
type Surface interface {
	RenderHost
	SurfaceInput
}

// DeltaAccessSurface is an optional Surface extension supporting incremental
// accessibility updates keyed by stable node ID.
type DeltaAccessSurface interface {
	ApplyAccessibilityDelta(delta *AccessDelta)
}

// ViewSurface is a Surface that hosts embedded native views under it.
type ViewSurface interface {
	EmbedView(view uintptr) (EmbeddedView, error)
	PlaceViews(views []ViewPlacement)
}

// DefinitionSurface is a Surface that shows what a word or a phrase means.
type DefinitionSurface interface {
	ShowDefinition(text string, x, y float64, font DefinitionFont) bool
}

// DefinitionFont is the font text to be looked up is drawn in.
type DefinitionFont struct {
	Family string
	Size   float64
	Weight int
	Italic bool
}

// MaximizeButtonSurface is a Surface whose window makes the maximize button
// its content draws the system's for the pointer.
type MaximizeButtonSurface interface {
	SetMaximizeButton(r RectF)
}

// SurfaceNative holds the native objects of a Surface.
type SurfaceNative struct {
	HWND                                   uintptr
	Composed                               bool
	View, Layer, MetalLayer                uintptr
	Widget, WaylandDisplay, WaylandSurface uintptr
	X11Display, X11Window                  uintptr
}

type (
	TextInputPurpose  = geom.TextInputPurpose
	TextInputState    = geom.TextInputState
	RectF             = geom.RectF
	SurfaceEventKind  = geom.SurfaceEventKind
	EventOutcome      = geom.EventOutcome
	ScrollPhase       = geom.ScrollPhase
	CompositionClause = geom.CompositionClause
	SurfaceEvent      = geom.SurfaceEvent
	PointerKind       = geom.PointerKind
	Modifiers         = geom.Modifiers
	Key               = geom.Key
	Cursor            = geom.Cursor
)

var (
	EditCommands = geom.EditCommands
	scancodeKeys = geom.ScancodeKeys
)

const (
	TextPurposeNormal    = geom.TextPurposeNormal
	TextPurposePassword  = geom.TextPurposePassword
	TextPurposeEmail     = geom.TextPurposeEmail
	TextPurposeURL       = geom.TextPurposeURL
	TextPurposeNumber    = geom.TextPurposeNumber
	TextPurposeSearch    = geom.TextPurposeSearch
	TextPurposeMultiline = geom.TextPurposeMultiline

	SurfaceFrame          = geom.SurfaceFrame
	SurfaceResize         = geom.SurfaceResize
	PointerMove           = geom.PointerMove
	PointerDown           = geom.PointerDown
	PointerUp             = geom.PointerUp
	PointerCancel         = geom.PointerCancel
	PointerLeave          = geom.PointerLeave
	PointerScroll         = geom.PointerScroll
	PointerZoom           = geom.PointerZoom
	KeyPressed            = geom.KeyPressed
	KeyReleased           = geom.KeyReleased
	ModifiersChanged      = geom.ModifiersChanged
	RawKeyPressed         = geom.RawKeyPressed
	RawKeyReleased        = geom.RawKeyReleased
	TextInput             = geom.TextInput
	TextComposition       = geom.TextComposition
	SurfaceFocus          = geom.SurfaceFocus
	SurfaceBlur           = geom.SurfaceBlur
	SurfaceCommand        = geom.SurfaceCommand
	SurfaceCommandEnabled = geom.SurfaceCommandEnabled
	FileDragOver          = geom.FileDragOver
	FileDragLeave         = geom.FileDragLeave
	FileDrop              = geom.FileDrop
	AccessibilityOn       = geom.AccessibilityOn
	AccessibilityOff      = geom.AccessibilityOff
	AccessAction          = geom.AccessAction
	SurfaceShown          = geom.SurfaceShown
	SurfaceHidden         = geom.SurfaceHidden
	DataDragOver          = geom.DataDragOver
	DataDragLeave         = geom.DataDragLeave
	DataDrop              = geom.DataDrop
	SurfaceRenew          = geom.SurfaceRenew
	ViewPress             = geom.ViewPress
	ViewTabOut            = geom.ViewTabOut
	SurfaceLowMemory      = geom.SurfaceLowMemory
	ViewKey               = geom.ViewKey
	TouchDown             = geom.TouchDown
	TouchMove             = geom.TouchMove
	TouchUp               = geom.TouchUp
	TouchCancel           = geom.TouchCancel
	DragRegionAt          = geom.DragRegionAt
	PointerLookUp         = geom.PointerLookUp

	OutcomeIgnored   = geom.OutcomeIgnored
	OutcomeHandled   = geom.OutcomeHandled
	OutcomeTextInput = geom.OutcomeTextInput
	OutcomeDeferred  = geom.OutcomeDeferred

	ScrollPhaseNone      = geom.ScrollPhaseNone
	ScrollPhaseMayBegin  = geom.ScrollPhaseMayBegin
	ScrollPhaseBegan     = geom.ScrollPhaseBegan
	ScrollPhaseChanged   = geom.ScrollPhaseChanged
	ScrollPhaseEnded     = geom.ScrollPhaseEnded
	ScrollPhaseCancelled = geom.ScrollPhaseCancelled

	PointerMouse = geom.PointerMouse
	PointerPen   = geom.PointerPen
	PointerTouch = geom.PointerTouch

	ModShift = geom.ModShift
	ModCtrl  = geom.ModCtrl
	ModAlt   = geom.ModAlt
	ModSuper = geom.ModSuper

	KeyUnknown      = geom.KeyUnknown
	KeyEnter        = geom.KeyEnter
	KeyEscape       = geom.KeyEscape
	KeyBackspace    = geom.KeyBackspace
	KeyTab          = geom.KeyTab
	KeySpace        = geom.KeySpace
	KeyDelete       = geom.KeyDelete
	KeyInsert       = geom.KeyInsert
	KeyHome         = geom.KeyHome
	KeyEnd          = geom.KeyEnd
	KeyPageUp       = geom.KeyPageUp
	KeyPageDown     = geom.KeyPageDown
	KeyLeft         = geom.KeyLeft
	KeyRight        = geom.KeyRight
	KeyUp           = geom.KeyUp
	KeyDown         = geom.KeyDown
	KeyF1           = geom.KeyF1
	KeyF2           = geom.KeyF2
	KeyF3           = geom.KeyF3
	KeyF4           = geom.KeyF4
	KeyF5           = geom.KeyF5
	KeyF6           = geom.KeyF6
	KeyF7           = geom.KeyF7
	KeyF8           = geom.KeyF8
	KeyF9           = geom.KeyF9
	KeyF10          = geom.KeyF10
	KeyF11          = geom.KeyF11
	KeyF12          = geom.KeyF12
	KeyMinus        = geom.KeyMinus
	KeyEqual        = geom.KeyEqual
	KeyComma        = geom.KeyComma
	KeyPeriod       = geom.KeyPeriod
	KeySlash        = geom.KeySlash
	KeySemicolon    = geom.KeySemicolon
	KeyQuote        = geom.KeyQuote
	KeyBracketLeft  = geom.KeyBracketLeft
	KeyBracketRight = geom.KeyBracketRight
	KeyBackslash    = geom.KeyBackslash
	KeyBackquote    = geom.KeyBackquote
	KeyContextMenu  = geom.KeyContextMenu
	Key0            = geom.Key0
	Key1            = geom.Key1
	Key2            = geom.Key2
	Key3            = geom.Key3
	Key4            = geom.Key4
	Key5            = geom.Key5
	Key6            = geom.Key6
	Key7            = geom.Key7
	Key8            = geom.Key8
	Key9            = geom.Key9
	KeyA            = geom.KeyA
	KeyB            = geom.KeyB
	KeyC            = geom.KeyC
	KeyD            = geom.KeyD
	KeyE            = geom.KeyE
	KeyF            = geom.KeyF
	KeyG            = geom.KeyG
	KeyH            = geom.KeyH
	KeyI            = geom.KeyI
	KeyJ            = geom.KeyJ
	KeyK            = geom.KeyK
	KeyL            = geom.KeyL
	KeyM            = geom.KeyM
	KeyN            = geom.KeyN
	KeyO            = geom.KeyO
	KeyP            = geom.KeyP
	KeyQ            = geom.KeyQ
	KeyR            = geom.KeyR
	KeyS            = geom.KeyS
	KeyT            = geom.KeyT
	KeyU            = geom.KeyU
	KeyV            = geom.KeyV
	KeyW            = geom.KeyW
	KeyX            = geom.KeyX
	KeyY            = geom.KeyY
	KeyZ            = geom.KeyZ
	KeyBack         = geom.KeyBack
	KeyForward      = geom.KeyForward

	CursorDefault      = geom.CursorDefault
	CursorPointer      = geom.CursorPointer
	CursorText         = geom.CursorText
	CursorMove         = geom.CursorMove
	CursorResizeEW     = geom.CursorResizeEW
	CursorResizeNS     = geom.CursorResizeNS
	CursorResizeNWSE   = geom.CursorResizeNWSE
	CursorResizeNESW   = geom.CursorResizeNESW
	CursorNotAllowed   = geom.CursorNotAllowed
	CursorCrosshair    = geom.CursorCrosshair
	CursorGrab         = geom.CursorGrab
	CursorGrabbing     = geom.CursorGrabbing
	CursorResizeN      = geom.CursorResizeN
	CursorResizeE      = geom.CursorResizeE
	CursorResizeS      = geom.CursorResizeS
	CursorResizeW      = geom.CursorResizeW
	CursorResizeColumn = geom.CursorResizeColumn
	CursorResizeRow    = geom.CursorResizeRow
	CursorVerticalText = geom.CursorVerticalText
	CursorCopy         = geom.CursorCopy
	CursorAlias        = geom.CursorAlias
	CursorContextMenu  = geom.CursorContextMenu
	CursorNone         = geom.CursorNone
	CursorProgress     = geom.CursorProgress
	CursorWait         = geom.CursorWait
	CursorHelp         = geom.CursorHelp
	CursorCell         = geom.CursorCell
	CursorZoomIn       = geom.CursorZoomIn
	CursorZoomOut      = geom.CursorZoomOut
	CursorAllScroll    = geom.CursorAllScroll
	CursorNoDrop       = geom.CursorNoDrop
)

func KeyForRune(r rune) Key                             { return geom.KeyForRune(r) }
func KeyForScancode(code uint16) Key                    { return geom.KeyForScancode(code) }
func KeyByPosition(key, physical Key, m Modifiers) bool { return geom.KeyByPosition(key, physical, m) }
