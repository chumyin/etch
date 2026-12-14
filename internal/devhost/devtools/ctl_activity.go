package devtools

import (
	"time"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/devhost/icon"
	"github.com/ekesti/etch/ui"
)

const maxCtlActivityHistory = 64

// CtlActivityCategory groups live-mode `etch ctl` commands by semantic intent
// for consistent DevTools Ctl-tab and on-canvas overlay styling.
type CtlActivityCategory uint8

const (
	CtlCatControl CtlActivityCategory = iota // motion, env, vault, mount, devparam, token, rule, probe...
	CtlCatInput                              // input click/rclick/dblclick/hover/scroll/drag/key/type
	CtlCatInspect                            // pixel, pick, node, highlight, tree, audit, l1, jank, frames...
	CtlCatCapture                            // screenshot, capture, xray
)

// CtlHintKind selects the temporary visual cue rendered on the live overlay canvas.
type CtlHintKind uint8

const (
	CtlHintBanner   CtlHintKind = iota // floating HUD toast pill only
	CtlHintPoint                       // expanding radar ripple + crosshair reticle at (X, Y)
	CtlHintDrag                        // start ring -> dotted trail -> target reticle from (X, Y) to (X2, Y2)
	CtlHintRect                        // animated bounding frame around Rect
	CtlHintViewport                    // animated viewport viewfinder brackets + subtle capture flash
)

// CtlActivityEvent captures one external `etch ctl` command and its optional
// spatial target so DevTools can animate a history feed and flash temporary
// on-canvas hints showing where the agent is looking or acting.
type CtlActivityEvent struct {
	Seq        uint64
	Timestamp  time.Time
	Command    string
	Subcommand string
	RawLine    string
	Summary    string
	Category   CtlActivityCategory
	OK         bool
	Error      string
	Duration   time.Duration

	HintKind  CtlHintKind
	HasPoint  bool
	X, Y      float32
	HasPoint2 bool
	X2, Y2    float32
	HasRect   bool
	Rect      geom.RectF
	NodeID    uint64
	NodeLabel string
}

// Accent returns the Starfield semantic accent color for an activity event.
func (e CtlActivityEvent) Accent() ui.Color {
	if !e.OK {
		return ColCoral
	}
	switch e.Category {
	case CtlCatInput:
		return ColIce
	case CtlCatCapture:
		return ColAmber
	case CtlCatInspect:
		return ColViolet
	default:
		return ColEmerald
	}
}

// FillColor returns the translucent Starfield surface fill matching the event category.
func (e CtlActivityEvent) FillColor() ui.Color {
	if !e.OK {
		return ColCoralFill
	}
	switch e.Category {
	case CtlCatInput:
		return ColIceFill
	case CtlCatCapture:
		return ColAmberFill
	case CtlCatInspect:
		return ColVioletFill
	default:
		return ColEmeraldFill
	}
}

// IconDef returns the vector icon representing this activity category.
func (e CtlActivityEvent) IconDef() icon.Def {
	if !e.OK {
		return icon.AlertTriangle
	}
	switch e.Category {
	case CtlCatInput:
		return icon.Crosshair
	case CtlCatCapture:
		return icon.Camera
	case CtlCatInspect:
		return icon.Eye
	default:
		return icon.Radio
	}
}

// VerbLabel returns a concise verb label (e.g. "input click", "screenshot", "pixel").
func (e CtlActivityEvent) VerbLabel() string {
	if e.Subcommand != "" {
		return e.Command + " " + e.Subcommand
	}
	return e.Command
}

// RecordCtlActivity appends ev to the bounded Ctl activity history (newest first).
// Thread-safe; callers on non-UI goroutines should schedule Store.Bump() on the UI thread.
func (s *Store) RecordCtlActivity(ev CtlActivityEvent) CtlActivityEvent {
	if s == nil {
		return ev
	}
	s.mu.Lock()
	s.ctlActivitySeq++
	ev.Seq = s.ctlActivitySeq
	if ev.Timestamp.IsZero() {
		ev.Timestamp = time.Now()
	}
	next := make([]CtlActivityEvent, 0, min(len(s.CtlHistory)+1, maxCtlActivityHistory))
	next = append(next, ev)
	limit := maxCtlActivityHistory - 1
	if len(s.CtlHistory) < limit {
		limit = len(s.CtlHistory)
	}
	next = append(next, s.CtlHistory[:limit]...)
	s.CtlHistory = next
	s.mu.Unlock()
	return ev
}

// CtlActivitySnapshot returns a copy of the Ctl activity history (newest first)
// and the total count of commands recorded since startup or last clear.
func (s *Store) CtlActivitySnapshot() ([]CtlActivityEvent, uint64) {
	if s == nil {
		return nil, 0
	}
	s.mu.RLock()
	out := append([]CtlActivityEvent(nil), s.CtlHistory...)
	total := s.ctlActivityTotal()
	s.mu.RUnlock()
	return out, total
}

func (s *Store) ctlActivityTotal() uint64 {
	return uint64(len(s.CtlHistory))
}

// CtlActivityCount returns the number of stored Ctl activity messages.
func (s *Store) CtlActivityCount() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	n := len(s.CtlHistory)
	s.mu.RUnlock()
	return n
}

// ClearCtlHistory empties the recorded Ctl activity history. Safe to call on UI thread.
func (s *Store) ClearCtlHistory() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.CtlHistory = nil
	s.mu.Unlock()
	s.bump()
}

// FlashCtlHint triggers a temporary replay of ev's spatial overlay hint on the live canvas.
func (s *Store) FlashCtlHint(ev CtlActivityEvent) {
	if s == nil {
		return
	}
	if s.OnFlashCtlHint != nil {
		s.OnFlashCtlHint(ev)
	}
}

// LookupNodeRect returns the cached screen/layout rect of nodeID if known in Store.
// Thread-safe for use by ctl hint extraction without extra IPC.
func (s *Store) LookupNodeRect(nodeID uint64) (geom.RectF, string, bool) {
	if s == nil || nodeID == 0 {
		return geom.RectF{}, "", false
	}
	s.mu.RLock()
	n, ok := s.NodeByID[nodeID]
	s.mu.RUnlock()
	if !ok {
		return geom.RectF{}, "", false
	}
	r := n.ScreenBounds
	if r.W <= 0 || r.H <= 0 {
		r = n.Bounds
	}
	lbl := n.TestID
	if lbl == "" {
		lbl = n.Label
	}
	return r, lbl, r.W > 0 && r.H > 0
}
