package engine

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/hit"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/sys/input"
)

const inputDiagCap = 32

type inputDiagRing struct {
	buf   [inputDiagCap]ctl.InputEventRecord
	seq   uint64
	head  int
	count int
}

func isDiagInputEvent(k driver.SurfaceEventKind) bool {
	switch k {
	case driver.PointerMove, driver.PointerDown, driver.PointerUp,
		driver.PointerCancel, driver.PointerLeave, driver.PointerScroll,
		driver.PointerZoom, driver.PointerLookUp,
		driver.TouchDown, driver.TouchMove, driver.TouchUp, driver.TouchCancel,
		driver.KeyPressed, driver.KeyReleased, driver.RawKeyPressed, driver.RawKeyReleased,
		driver.ModifiersChanged, driver.TextInput, driver.TextComposition, driver.ViewKey:
		return true
	default:
		return false
	}
}

func isDiagPointerEvent(k driver.SurfaceEventKind) bool {
	switch k {
	case driver.PointerMove, driver.PointerDown, driver.PointerUp,
		driver.PointerCancel, driver.PointerLeave, driver.PointerScroll,
		driver.PointerZoom, driver.PointerLookUp,
		driver.TouchDown, driver.TouchMove, driver.TouchUp, driver.TouchCancel:
		return true
	default:
		return false
	}
}

func (d *surfaceDevState) recordDiagInput(s *Surface, ev driver.SurfaceEvent, now time.Duration, out driver.EventOutcome, preCap uint64) {
	if d == nil || d.inputRing == nil || !isDiagInputEvent(ev.Kind) {
		return
	}
	d.mu.Lock()
	defer d.mu.Unlock()

	ring := d.inputRing
	ring.seq++
	slot := &ring.buf[ring.head]
	hitStack := slot.HitStack[:0]

	rec := ctl.InputEventRecord{
		Seq:         ring.seq,
		TimestampNS: now.Nanoseconds(),
		Kind:        diagEventKindName(ev.Kind),
		Outcome:     diagOutcomeName(out),
	}

	if isDiagPointerEvent(ev.Kind) {
		rec.X = float32(ev.X)
		rec.Y = float32(ev.Y)

		var capturedBy uint64
		if ev.Kind == driver.PointerDown {
			if s.router != nil {
				capturedBy = s.router.Captured()
			}
		} else if preCap != 0 {
			capturedBy = preCap
		}
		rec.CapturedBy = capturedBy

		if s.lastHit.HasHit {
			rec.TargetNodeID = s.lastHit.Hit.NodeID
		} else if s.lastHit.ClickedNode != 0 {
			rec.TargetNodeID = s.lastHit.ClickedNode
		} else if s.lastHit.ScrollTarget != 0 {
			rec.TargetNodeID = s.lastHit.ScrollTarget
		} else if capturedBy != 0 {
			rec.TargetNodeID = capturedBy
		}

		if s.hitIndex != nil && s.hitIndex.Len() > 0 && ev.Kind != driver.PointerLeave && ev.Kind != driver.PointerCancel {
			var planPtr *scene.FramePlan
			if s.sc != nil {
				planPtr = s.sc.LastPlan()
			}
			vp := s.DIPViewport()
			var hits []hit.Region
			if ev.Kind == driver.PointerScroll {
				hits = s.hitIndex.HitTestScroll(d.diagHitScratch[:0], planPtr, vp, float32(ev.X), float32(ev.Y))
			} else {
				hits = s.hitIndex.HitTestAll(d.diagHitScratch[:0], planPtr, vp, float32(ev.X), float32(ev.Y))
			}
			if s.router != nil && s.router.ModalDepth() > 0 {
				for i := range hits {
					hitStack = append(hitStack, hits[i].NodeID)
				}
				allowed := s.router.FilterHits(hits, planPtr)
				if len(allowed) == 0 && !s.lastHit.HasHit {
					if m, ok := s.router.ActiveModal(); ok && m.ID != 0 {
						rec.BlockedBy = fmt.Sprintf("modal:%d", m.ID)
					} else {
						rec.BlockedBy = "modal"
					}
				} else if len(allowed) > 0 {
					hitStack = hitStack[:0]
					for i := range allowed {
						hitStack = append(hitStack, allowed[i].NodeID)
					}
				}
				hits = allowed
			} else {
				for i := range hits {
					hitStack = append(hitStack, hits[i].NodeID)
				}
			}
			d.diagHitScratch = hits[:0]
		}
		if rec.BlockedBy == "" && s.router != nil && s.router.ModalDepth() > 0 && !s.lastHit.HasHit && capturedBy == 0 &&
			ev.Kind != driver.PointerLeave && ev.Kind != driver.PointerCancel {
			if m, ok := s.router.ActiveModal(); ok && m.ID != 0 {
				rec.BlockedBy = fmt.Sprintf("modal:%d", m.ID)
			} else {
				rec.BlockedBy = "modal"
			}
		}
	} else {
		rec.Key = diagKeyName(ev)
		if s.router != nil && s.router.Focused() != 0 {
			rec.TargetNodeID = s.router.Focused()
		}
	}

	rec.HitStack = hitStack
	*slot = rec
	ring.head = (ring.head + 1) % inputDiagCap
	if ring.count < inputDiagCap {
		ring.count++
	}
}

// DevExplainInput returns up to limit recent pointer/key dispatch records (all buffered when limit <= 0).
func (s *Surface) DevExplainInput(limit int) ctl.ExplainInputResult {
	if s == nil || s.dev == nil || s.dev.inputRing == nil {
		return ctl.ExplainInputResult{Events: []ctl.InputEventRecord{}}
	}
	d := s.dev
	d.mu.Lock()
	defer d.mu.Unlock()

	ring := d.inputRing
	n := ring.count
	if limit > 0 && limit < n {
		n = limit
	}
	out := make([]ctl.InputEventRecord, 0, n)
	if n == 0 {
		return ctl.ExplainInputResult{Events: out}
	}
	start := (ring.head - n + inputDiagCap) % inputDiagCap
	for i := range n {
		idx := (start + i) % inputDiagCap
		rec := ring.buf[idx]
		if len(rec.HitStack) > 0 {
			rec.HitStack = append([]uint64(nil), rec.HitStack...)
		} else {
			rec.HitStack = nil
		}
		out = append(out, rec)
	}
	return ctl.ExplainInputResult{Events: out}
}

// ClearDevExplainInput clears the dev input diagnostics ring without deallocating it.
func (s *Surface) ClearDevExplainInput() {
	if s == nil || s.dev == nil || s.dev.inputRing == nil {
		return
	}
	s.dev.mu.Lock()
	ring := s.dev.inputRing
	for i := range ring.buf {
		hs := ring.buf[i].HitStack[:0]
		ring.buf[i] = ctl.InputEventRecord{HitStack: hs}
	}
	ring.head = 0
	ring.count = 0
	s.dev.mu.Unlock()
}

func (s *Surface) handleCtlInput(args []string) (any, error) {
	if len(args) > 0 && strings.EqualFold(args[0], "log") {
		args = args[1:]
	}
	limit := 0
	for i := 0; i < len(args); i++ {
		a := args[i]
		if strings.EqualFold(a, "clear") {
			s.ClearDevExplainInput()
			return ctl.ExplainInputResult{Events: []ctl.InputEventRecord{}}, nil
		}
		if val, ok := strings.CutPrefix(a, "--limit="); ok {
			v, err := strconv.Atoi(val)
			if err != nil || v < 0 {
				return nil, fmt.Errorf("invalid --limit %q", val)
			}
			limit = v
			continue
		}
		if a == "--limit" {
			if i+1 >= len(args) {
				return nil, errors.New("--limit requires a value")
			}
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil || v < 0 {
				return nil, fmt.Errorf("invalid --limit %q", args[i])
			}
			limit = v
			continue
		}
		v, err := strconv.Atoi(a)
		if err != nil || v < 0 {
			return nil, errors.New("usage: input [log [--limit N|clear]|clear]")
		}
		limit = v
	}
	return s.DevExplainInput(limit), nil
}

func diagEventKindName(k driver.SurfaceEventKind) string {
	switch k {
	case driver.PointerMove:
		return "PointerMove"
	case driver.PointerDown:
		return "PointerDown"
	case driver.PointerUp:
		return "PointerUp"
	case driver.PointerCancel:
		return "PointerCancel"
	case driver.PointerLeave:
		return "PointerLeave"
	case driver.PointerScroll:
		return "PointerScroll"
	case driver.PointerZoom:
		return "PointerZoom"
	case driver.PointerLookUp:
		return "PointerLookUp"
	case driver.KeyPressed:
		return "KeyPressed"
	case driver.KeyReleased:
		return "KeyReleased"
	case driver.ModifiersChanged:
		return "ModifiersChanged"
	case driver.RawKeyPressed:
		return "RawKeyPressed"
	case driver.RawKeyReleased:
		return "RawKeyReleased"
	case driver.TextInput:
		return "TextInput"
	case driver.TextComposition:
		return "TextComposition"
	case driver.ViewKey:
		return "ViewKey"
	case driver.TouchDown:
		return "TouchDown"
	case driver.TouchMove:
		return "TouchMove"
	case driver.TouchUp:
		return "TouchUp"
	case driver.TouchCancel:
		return "TouchCancel"
	default:
		return fmt.Sprintf("Event(%d)", k)
	}
}

func diagOutcomeName(o driver.EventOutcome) string {
	switch o {
	case driver.OutcomeIgnored:
		return "Ignored"
	case driver.OutcomeHandled:
		return "Handled"
	case driver.OutcomeTextInput:
		return "TextInput"
	case driver.OutcomeDeferred:
		return "Deferred"
	default:
		return fmt.Sprintf("Outcome(%d)", o)
	}
}

func diagKeyName(ev driver.SurfaceEvent) string {
	k := ev.Key
	if k == input.KeyUnknown {
		if ev.Text != "" {
			return ev.Text
		}
		return ""
	}
	switch k {
	case input.KeyEnter:
		return "Enter"
	case input.KeyEscape:
		return "Escape"
	case input.KeyBackspace:
		return "Backspace"
	case input.KeyTab:
		return "Tab"
	case input.KeySpace:
		return "Space"
	case input.KeyDelete:
		return "Delete"
	case input.KeyInsert:
		return "Insert"
	case input.KeyHome:
		return "Home"
	case input.KeyEnd:
		return "End"
	case input.KeyPageUp:
		return "PageUp"
	case input.KeyPageDown:
		return "PageDown"
	case input.KeyLeft:
		return "Left"
	case input.KeyRight:
		return "Right"
	case input.KeyUp:
		return "Up"
	case input.KeyDown:
		return "Down"
	case input.KeyMinus:
		return "-"
	case input.KeyEqual:
		return "="
	case input.KeyComma:
		return ","
	case input.KeyPeriod:
		return "."
	case input.KeySlash:
		return "/"
	case input.KeySemicolon:
		return ";"
	case input.KeyQuote:
		return "'"
	case input.KeyBracketLeft:
		return "["
	case input.KeyBracketRight:
		return "]"
	case input.KeyBackslash:
		return `\`
	case input.KeyBackquote:
		return "`"
	case input.KeyContextMenu:
		return "ContextMenu"
	case input.KeyBack:
		return "Back"
	case input.KeyForward:
		return "Forward"
	}
	if k >= input.KeyF1 && k <= input.KeyF12 {
		return fmt.Sprintf("F%d", int(k-input.KeyF1)+1)
	}
	if k >= input.Key0 && k <= input.Key9 {
		return string(rune('0' + int(k-input.Key0)))
	}
	if k >= input.KeyA && k <= input.KeyZ {
		return string(rune('A' + int(k-input.KeyA)))
	}
	return fmt.Sprintf("Key(%d)", k)
}
