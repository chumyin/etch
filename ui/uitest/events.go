package uitest

import (
	"time"

	"github.com/ekesti/etch/gfx/geom"
	osinput "github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/sys/input"
)

// EventKind identifies the kind of synthetic event dispatched through uitest.
type EventKind uint8

const (
	SurfaceFrame EventKind = iota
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

// EventOutcome reports how a test surface processed a synthetic Event.
type EventOutcome uint8

const (
	OutcomeIgnored EventOutcome = iota
	OutcomeHandled
	OutcomeTextInput
	OutcomeDeferred
)

// Consumed reports whether o handled or deferred the event rather than ignoring it.
func (o EventOutcome) Consumed() bool { return o != OutcomeIgnored }

// Event is a synthetic input or lifecycle event delivered via TestView.SendEvent.
type Event struct {
	Kind                EventKind
	X, Y                float64
	Button              int
	Buttons             uint8
	Clicks              int
	DX, DY              float64
	Precise             bool
	Momentum            bool
	Swipe               bool
	ScrollPhase         input.ScrollPhase
	Scale, Rotation     float64
	Pointer             input.PointerKind
	Pressure            float64
	Width, Height       float64
	Key                 input.Key
	PhysicalKey         input.Key
	Code                input.KeyCode
	Mods                input.Modifiers
	Repeat              bool
	Text                string
	Caret               int
	CompositionSelStart int
	CompositionSelEnd   int
	CompositionClauses  []input.CompositionClause
	Replace             bool
	From, To            int
	Files               []string
	ID                  uint64
	Action              input.AccessActionKind
	Canceled            bool
	Paced               bool
	Timestamp           time.Duration
	TargetPresent       time.Duration
	RefreshPeriod       time.Duration
}

var osEventKindMap = [...]osinput.SurfaceEventKind{
	SurfaceFrame: osinput.SurfaceFrame, SurfaceResize: osinput.SurfaceResize,
	PointerMove: osinput.PointerMove, PointerDown: osinput.PointerDown, PointerUp: osinput.PointerUp,
	PointerCancel: osinput.PointerCancel, PointerLeave: osinput.PointerLeave, PointerScroll: osinput.PointerScroll, PointerZoom: osinput.PointerZoom,
	KeyPressed: osinput.KeyPressed, KeyReleased: osinput.KeyReleased, ModifiersChanged: osinput.ModifiersChanged,
	RawKeyPressed: osinput.RawKeyPressed, RawKeyReleased: osinput.RawKeyReleased, TextInput: osinput.TextInput, TextComposition: osinput.TextComposition,
	SurfaceFocus: osinput.SurfaceFocus, SurfaceBlur: osinput.SurfaceBlur,
	SurfaceCommand: osinput.SurfaceCommand, SurfaceCommandEnabled: osinput.SurfaceCommandEnabled,
	FileDragOver: osinput.FileDragOver, FileDragLeave: osinput.FileDragLeave, FileDrop: osinput.FileDrop,
	AccessibilityOn: osinput.AccessibilityOn, AccessibilityOff: osinput.AccessibilityOff, AccessAction: osinput.AccessAction,
	SurfaceShown: osinput.SurfaceShown, SurfaceHidden: osinput.SurfaceHidden,
	DataDragOver: osinput.DataDragOver, DataDragLeave: osinput.DataDragLeave, DataDrop: osinput.DataDrop,
	SurfaceRenew: osinput.SurfaceRenew, ViewPress: osinput.ViewPress, ViewTabOut: osinput.ViewTabOut,
	SurfaceLowMemory: osinput.SurfaceLowMemory, ViewKey: osinput.ViewKey,
	TouchDown: osinput.TouchDown, TouchMove: osinput.TouchMove, TouchUp: osinput.TouchUp, TouchCancel: osinput.TouchCancel,
	DragRegionAt: osinput.DragRegionAt, PointerLookUp: osinput.PointerLookUp,
}

func toOSSurfaceEventKind(k EventKind) osinput.SurfaceEventKind {
	if int(k) < len(osEventKindMap) {
		return osEventKindMap[k]
	}
	return osinput.SurfaceEventKind(k)
}

func toOSSurfaceEvent(ev Event) osinput.SurfaceEvent {
	return osinput.SurfaceEvent{
		Kind:                toOSSurfaceEventKind(ev.Kind),
		X:                   ev.X,
		Y:                   ev.Y,
		Button:              ev.Button,
		Buttons:             ev.Buttons,
		Clicks:              ev.Clicks,
		DX:                  ev.DX,
		DY:                  ev.DY,
		Precise:             ev.Precise,
		Momentum:            ev.Momentum,
		Swipe:               ev.Swipe,
		ScrollPhase:         ev.ScrollPhase,
		Scale:               ev.Scale,
		Rotation:            ev.Rotation,
		Pointer:             ev.Pointer,
		Pressure:            ev.Pressure,
		Width:               ev.Width,
		Height:              ev.Height,
		Key:                 ev.Key,
		PhysicalKey:         ev.PhysicalKey,
		Code:                ev.Code,
		Mods:                ev.Mods,
		Repeat:              ev.Repeat,
		Text:                ev.Text,
		Caret:               ev.Caret,
		CompositionSelStart: ev.CompositionSelStart,
		CompositionSelEnd:   ev.CompositionSelEnd,
		CompositionClauses:  ev.CompositionClauses,
		Replace:             ev.Replace,
		From:                ev.From,
		To:                  ev.To,
		Files:               ev.Files,
		ID:                  ev.ID,
		Action:              ev.Action,
		Canceled:            ev.Canceled,
		Paced:               ev.Paced,
		Timestamp:           ev.Timestamp,
		TargetPresent:       ev.TargetPresent,
		RefreshPeriod:       ev.RefreshPeriod,
	}
}

// AccessNode is a snapshot of one node in a TestView's accessibility tree.
type AccessNode struct {
	ID              uint64
	Parent          int
	ParentID        uint64
	Role            input.AccessRole
	Label           string
	Value           string
	Placeholder     string
	Description     string
	TestID          string
	KeyShortcuts    string
	RoleDescription string
	Bounds          geom.RectF
	States          input.AccessStates
	Actions         input.AccessActions
	Min, Max        float64
	Now, Step       float64
	SelStart        int
	SelEnd          int
	TextRuns        []input.AccessTextRun
	LineBoxes       []input.AccessLineBox
	Level           int
	PosInSet        int
	SetSize         int
	RowCount        int
	ColCount        int
	RowIndex        int
	ColIndex        int
	RowSpan         int
	ColSpan         int
	Controls        []uint64
	DescribedBy     []uint64
	ErrorMessage    []uint64
	Current         input.AccessCurrent
	AutoComplete    input.AccessAutoComplete
	HasPopup        input.AccessPopup
}

// AccessTree is a snapshot of a TestView's accessibility tree for assertions.
type AccessTree struct {
	Nodes         []AccessNode
	Focus         uint64
	Announcements []string
	Alerts        []string
}

func fromOSAccessTree(t *osinput.AccessTree) *AccessTree {
	if t == nil {
		return nil
	}
	nodes := make([]AccessNode, len(t.Nodes))
	for i, n := range t.Nodes {
		nodes[i] = AccessNode{
			ID:              n.ID,
			Parent:          n.Parent,
			ParentID:        n.ParentID,
			Role:            n.Role,
			Label:           n.Label,
			Value:           n.Value,
			Placeholder:     n.Placeholder,
			Description:     n.Description,
			TestID:          n.TestID,
			KeyShortcuts:    n.KeyShortcuts,
			RoleDescription: n.RoleDescription,
			Bounds:          n.Bounds,
			States:          n.States,
			Actions:         n.Actions,
			Min:             n.Min,
			Max:             n.Max,
			Now:             n.Now,
			Step:            n.Step,
			SelStart:        n.SelStart,
			SelEnd:          n.SelEnd,
			TextRuns:        n.TextRuns,
			LineBoxes:       n.LineBoxes,
			Level:           n.Level,
			PosInSet:        n.PosInSet,
			SetSize:         n.SetSize,
			RowCount:        n.RowCount,
			ColCount:        n.ColCount,
			RowIndex:        n.RowIndex,
			ColIndex:        n.ColIndex,
			RowSpan:         n.RowSpan,
			ColSpan:         n.ColSpan,
			Controls:        n.Controls,
			DescribedBy:     n.DescribedBy,
			ErrorMessage:    n.ErrorMessage,
			Current:         n.Current,
			AutoComplete:    n.AutoComplete,
			HasPopup:        n.HasPopup,
		}
	}
	return &AccessTree{
		Nodes:         nodes,
		Focus:         t.Focus,
		Announcements: append([]string(nil), t.Announcements...),
		Alerts:        append([]string(nil), t.Alerts...),
	}
}
