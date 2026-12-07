package ui

import (
	"math"
	"time"

	"github.com/ekesti/etch/sys/input"
)

// PanPhase identifies the lifecycle phase of a continuous pointer-capture pan gesture.
type PanPhase uint8

const (
	PanStart PanPhase = iota + 1
	PanMove
	PanEnd
	PanCancel
)

// PanEvent delivers position deltas and smoothed velocity (DIP/s) during Handle.OnPan.
type PanEvent struct {
	Phase     PanPhase
	WindowX   float32
	WindowY   float32
	StartX    float32
	StartY    float32
	DX        float32
	DY        float32
	StepX     float32
	StepY     float32
	VelX      float32
	VelY      float32
	Button    int
	Mods      input.Modifiers
	Timestamp time.Duration
}

// PanOpts configures a pointer-capture drag/pan gesture attached via Handle.OnPan.
type PanOpts struct {
	Button     int
	Slop       float32 // Default 4 DIPs; < 0 disables drag slop and starts immediately on PointerMove.
	Disabled   bool
	Cursor     input.Cursor // Default input.CursorGrab when unset and !Disabled.
	DragCursor input.Cursor // Default input.CursorGrabbing when unset.
	OnPan      func(*PanEvent)
	OnClick    func(*InputEvent)
	OnHover    func(bool)
}

type panGestureState struct {
	opts     PanOpts
	down     bool
	dragging bool
	startX   float32
	startY   float32
	lastX    float32
	lastY    float32
	lastTS   time.Duration
	velX     float32
	velY     float32
	idleCur  input.Cursor
	dragCur  input.Cursor
}

// OnPan attaches a continuous pointer-capture pan/drag gesture to h with slop threshold,
// incremental & total deltas, smoothed release velocity, and tap fallback OnClick without
// clobbering existing keyboard/wheel handlers on h or rebuilding UI scopes when dragging starts.
func (h Handle) OnPan(opts PanOpts) Handle {
	if h.id == 0 || h.c == nil || h.c.v == nil {
		return h
	}
	if !opts.Disabled && h.c.hasEnvDisabled() && h.c.effectiveEnvDisabled(true) {
		opts.Disabled = true
	}
	var st *panGestureState
	Key(h.c, h.Key(), func() {
		st = Use(h.c, func() *panGestureState {
			return &panGestureState{}
		})
	})
	st.opts = opts

	idleCur := opts.Cursor
	if idleCur == 0 {
		idleCur = input.CursorGrab
	}
	dragCur := opts.DragCursor
	if dragCur == 0 {
		dragCur = input.CursorGrabbing
	}
	st.idleCur = idleCur
	st.dragCur = dragCur

	v := h.c.v
	if opts.Disabled {
		if st.down || st.dragging {
			st.down = false
			st.dragging = false
		}
	} else {
		cur := idleCur
		if st.dragging {
			cur = dragCur
		}
		h = h.Cursor(cur)
	}

	in := v.allocNodeInteract(h.id)
	in.opaque = true
	in.hasInput = true
	in.input.Opaque = true
	in.input.OnPointerHover = func(entered bool, _ *InputEvent) {
		if !st.opts.Disabled && st.opts.OnHover != nil {
			st.opts.OnHover(entered)
		}
	}
	in.input.OnPointerDown = func(ev *InputEvent) {
			o := st.opts
			if o.Disabled || ev == nil || ev.Button != o.Button {
				return
			}
			ev.SetCapture()
			st.down = true
			st.dragging = false
			st.startX = ev.WindowX
			st.startY = ev.WindowY
			st.lastX = ev.WindowX
			st.lastY = ev.WindowY
			st.lastTS = ev.Timestamp
			st.velX = 0
			st.velY = 0
			ev.StopPropagation()
	}
	in.input.OnPointerMove = func(ev *InputEvent) {
			o := st.opts
			if !st.down || ev == nil {
				return
			}
			if o.Disabled {
				st.down = false
				if st.dragging {
					st.dragging = false
					if ev.v != nil {
						ev.v.setNodeCursor(ev.currentID, st.idleCur)
						if ev.v.surf != nil {
							ev.v.surf.SetCursor(st.idleCur)
						}
					}
					if o.OnPan != nil {
						o.OnPan(&PanEvent{
							Phase:     PanCancel,
							WindowX:   ev.WindowX,
							WindowY:   ev.WindowY,
							StartX:    st.startX,
							StartY:    st.startY,
							DX:        ev.WindowX - st.startX,
							DY:        ev.WindowY - st.startY,
							Button:    ev.Button,
							Mods:      ev.Mods,
							Timestamp: ev.Timestamp,
						})
					}
				}
				ev.ReleaseCapture()
				return
			}

			dx := ev.WindowX - st.startX
			dy := ev.WindowY - st.startY
			stepX := ev.WindowX - st.lastX
			stepY := ev.WindowY - st.lastY
			if dt := ev.Timestamp - st.lastTS; dt > 0 && dt < 250*time.Millisecond {
				dtSec := float32(dt.Seconds())
				if dtSec > 0.0005 {
					instVX := stepX / dtSec
					instVY := stepY / dtSec
					if st.velX == 0 && st.velY == 0 {
						st.velX = instVX
						st.velY = instVY
					} else {
						st.velX = st.velX*0.55 + instVX*0.45
						st.velY = st.velY*0.55 + instVY*0.45
					}
				}
			}
			st.lastX = ev.WindowX
			st.lastY = ev.WindowY
			st.lastTS = ev.Timestamp

			if !st.dragging {
				slop := o.Slop
				if slop == 0 {
					slop = 4
				}
				if slop >= 0 && float32(math.Hypot(float64(dx), float64(dy))) < slop {
					ev.StopPropagation()
					return
				}
				st.dragging = true
				if ev.v != nil && !st.opts.Disabled {
					ev.v.setNodeCursor(ev.currentID, st.dragCur)
					if ev.v.surf != nil {
						ev.v.surf.SetCursor(st.dragCur)
					}
				}
				if o.OnPan != nil {
					o.OnPan(&PanEvent{
						Phase:     PanStart,
						WindowX:   ev.WindowX,
						WindowY:   ev.WindowY,
						StartX:    st.startX,
						StartY:    st.startY,
						DX:        dx,
						DY:        dy,
						StepX:     dx,
						StepY:     dy,
						VelX:      st.velX,
						VelY:      st.velY,
						Button:    ev.Button,
						Mods:      ev.Mods,
						Timestamp: ev.Timestamp,
					})
				}
			}
			if o.OnPan != nil {
				o.OnPan(&PanEvent{
					Phase:     PanMove,
					WindowX:   ev.WindowX,
					WindowY:   ev.WindowY,
					StartX:    st.startX,
					StartY:    st.startY,
					DX:        dx,
					DY:        dy,
					StepX:     stepX,
					StepY:     stepY,
					VelX:      st.velX,
					VelY:      st.velY,
					Button:    ev.Button,
					Mods:      ev.Mods,
					Timestamp: ev.Timestamp,
				})
			}
			ev.StopPropagation()
	}
	in.input.OnPointerUp = func(ev *InputEvent) {
		o := st.opts
		if !st.down || ev == nil || ev.Button != o.Button {
			return
		}
		ev.ReleaseCapture()
		wasDragging := st.dragging
		st.down = false
		st.dragging = false
		if ev.v != nil && !o.Disabled {
			ev.v.setNodeCursor(ev.currentID, st.idleCur)
			if ev.v.surf != nil {
				ev.v.surf.SetCursor(st.idleCur)
			}
		}
		if wasDragging {
			if o.OnPan != nil {
				o.OnPan(&PanEvent{
					Phase:     PanEnd,
					WindowX:   ev.WindowX,
					WindowY:   ev.WindowY,
					StartX:    st.startX,
					StartY:    st.startY,
					DX:        ev.WindowX - st.startX,
					DY:        ev.WindowY - st.startY,
					StepX:     ev.WindowX - st.lastX,
					StepY:     ev.WindowY - st.lastY,
					VelX:      st.velX,
					VelY:      st.velY,
					Button:    ev.Button,
					Mods:      ev.Mods,
					Timestamp: ev.Timestamp,
				})
			}
		} else if !o.Disabled && o.OnClick != nil {
			o.OnClick(ev)
		}
		ev.StopPropagation()
	}
	in.input.OnPointerCancel = func(ev *InputEvent) {
		o := st.opts
		if !st.down {
			return
		}
		if ev != nil {
			ev.ReleaseCapture()
		}
		wasDragging := st.dragging
		st.down = false
		st.dragging = false
		if ev != nil && ev.v != nil && !o.Disabled {
			ev.v.setNodeCursor(ev.currentID, st.idleCur)
			if ev.v.surf != nil {
				ev.v.surf.SetCursor(st.idleCur)
			}
		}
		if wasDragging && o.OnPan != nil {
			var wx, wy float32
			var mods input.Modifiers
			var ts time.Duration
			var btn int
			if ev != nil {
				wx, wy, mods, ts, btn = ev.WindowX, ev.WindowY, ev.Mods, ev.Timestamp, ev.Button
			}
			o.OnPan(&PanEvent{
				Phase:     PanCancel,
				WindowX:   wx,
				WindowY:   wy,
				StartX:    st.startX,
				StartY:    st.startY,
				DX:        wx - st.startX,
				DY:        wy - st.startY,
				VelX:      st.velX,
				VelY:      st.velY,
				Button:    btn,
				Mods:      mods,
				Timestamp: ts,
			})
		}
	}
	in.syncDerivedFlags(v)
	return h
}
