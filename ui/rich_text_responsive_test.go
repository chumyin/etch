package ui

import (
	"reflect"
	"testing"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/text"
)

func typeHasPointers(t reflect.Type) bool {
	switch t.Kind() {
	case reflect.Pointer, reflect.UnsafePointer, reflect.Slice, reflect.Map, reflect.Chan, reflect.Func, reflect.Interface, reflect.String:
		return true
	case reflect.Array:
		return typeHasPointers(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			if typeHasPointers(t.Field(i).Type) {
				return true
			}
		}
		return false
	default:
		return false
	}
}



func TestResponsive(t *testing.T) {
	t.Parallel()
	parentBuilds := 0
	respBuilds := 0
	var lastRespW float32

	tv, err := NewTestView(func(c *Ctx) {
		parentBuilds++
		Col(c).Fill().Body(func() {
			Responsive(c, func(c *Ctx, w, h float32) {
				respBuilds++
				lastRespW = w
				col := Hex(0xEF4444)
				if w >= 880 {
					col = Hex(0x22C55E)
				} else if w >= 520 {
					col = Hex(0x3B82F6)
				}
				Box(c).Fill().Bg(col)
			}).H(Px(50))
		})
	}, TestViewOptions{Width: 340, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	if parentBuilds != 1 {
		t.Fatalf("parentBuilds on frame 0 = %d, want 1", parentBuilds)
	}
	if lastRespW != 340 {
		t.Fatalf("lastRespW at 340 = %v, want 340", lastRespW)
	}

	// Sub-breakpoint resize: 340 -> 400.
	// Responsive rebuilds; parent MUST NOT rebuild.
	respBefore := respBuilds
	tv.Resize(400, 120, 1)
	tv.StepFrame(16 * time.Millisecond)

	if parentBuilds != 1 {
		t.Fatalf("parentBuilds after 340->400 = %d, want 1", parentBuilds)
	}
	if respBuilds != respBefore+1 || lastRespW != 400 {
		t.Fatalf("Responsive after 340->400: builds=%d->%d w=%v", respBefore, respBuilds, lastRespW)
	}

	// Cross 520 breakpoint: 400 -> 640.
	respBefore = respBuilds
	tv.Resize(640, 120, 1)
	tv.StepFrame(16 * time.Millisecond)

	if parentBuilds != 1 {
		t.Fatalf("parentBuilds after 400->640 = %d, want 1", parentBuilds)
	}
	if respBuilds != respBefore+1 || lastRespW != 640 {
		t.Fatalf("Responsive after 400->640: builds=%d->%d w=%v", respBefore, respBuilds, lastRespW)
	}

	// Cross 880 breakpoint: 640 -> 1000.
	respBefore = respBuilds
	tv.Resize(1000, 120, 1)
	tv.StepFrame(16 * time.Millisecond)

	if parentBuilds != 1 {
		t.Fatalf("parentBuilds after 640->1000 = %d, want 1", parentBuilds)
	}
	if respBuilds != respBefore+1 || lastRespW != 1000 {
		t.Fatalf("Responsive after 640->1000: builds=%d->%d w=%v", respBefore, respBuilds, lastRespW)
	}

	// Sub-threshold 0.25 DIP change must NOT trigger Responsive rebuild.
	subWidth := NewState(float32(300))
	subBuilds := 0
	tvSub, err := NewTestView(func(c *Ctx) {
		Box(c).Size(Px(subWidth.Get(c)), Px(40)).Body(func() {
			Responsive(c, func(c *Ctx, w, h float32) {
				subBuilds++
				Box(c).Fill()
			})
		})
	}, TestViewOptions{Width: 400, Height: 60, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView sub-threshold: %v", err)
	}
	defer tvSub.Close()
	tvSub.StepFrame(0)
	beforeSub := subBuilds
	subWidth.Set(300.25)
	tvSub.StepFrame(16 * time.Millisecond)
	if subBuilds != beforeSub {
		t.Fatalf("expected 0.25 DIP change not to rebuild Responsive: %d -> %d", beforeSub, subBuilds)
	}
}

