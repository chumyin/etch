package ui

import (
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
	"testing"
	"time"
)

func TestPortalEscapesClipModalBlocksAndDismissesNested(t *testing.T) {
	t.Parallel()
	showP1 := NewState(true)
	showP2 := NewState(true)
	bgClicks := 0
	p1Clicks := 0
	p2Clicks := 0
	dismissed := []string{}
	sc := NewScrollState()

	var outerKey, p2BtnKey NodeKey

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(300), Px(200)).Body(func() {
			outerKey = c.KeyStrID("outerBtn")
			Box(c.KeyStr("outerBtn")).Size(Px(80), Px(24)).Focusable().OnClick(func(*InputEvent) {
				bgClicks++
			})

			// Narrow clipped scroll viewport containing a Portal positioned OUTSIDE the clip!
			Col(c).Size(Px(100), Px(60)).Clip(ClipRect).ScrollState(sc, ScrollOpts{Axes: ScrollVertical}).Body(func() {
				Box(c).Size(Px(100), Px(160))

				if showP1.Get(c) {
					Portal(c.KeyStr("p1"), PortalOpts{
						Modal:            true,
						DismissOnOutside: true,
						DismissOnEscape:  true,
						FocusTrap:        true,
						OnDismiss:        func() { dismissed = append(dismissed, "p1"); showP1.Set(false) },
					}).Pos(120, 40).Size(Px(120), Px(80)).Bg(RGBA(0.2, 0.2, 0.8, 1)).OnClick(func(*InputEvent) {
						p1Clicks++
					}).Body(func() {
						Box(c.KeyStr("p1In")).Size(Px(60), Px(20)).Focusable()
						if showP2.Get(c) {
							Portal(c.KeyStr("p2"), PortalOpts{
								Modal:            true,
								DismissOnOutside: true,
								DismissOnEscape:  true,
								FocusTrap:        true,
								OnDismiss:        func() { dismissed = append(dismissed, "p2"); showP2.Set(false) },
							}).Pos(20, 50).Size(Px(100), Px(60)).Bg(RGBA(0.9, 0.2, 0.2, 1)).OnClick(func(*InputEvent) {
								p2Clicks++
							}).Body(func() {
								p2BtnKey = c.KeyStrID("p2Btn")
								Box(c.KeyStr("p2Btn")).Size(Px(60), Px(20)).Focusable()
								c.Focus(p2BtnKey)
							})
						}
					})
				}
			})
		})
	}, TestViewOptions{Width: 300, Height: 200, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	v := tv.View
	// Focus should immediately be on p2Btn inside nested Portal p2.
	if !v.IsFocused(p2BtnKey) {
		got, _ := v.FocusedKey()
		t.Fatalf("expected p2Btn focused, got %v", got)
	}

	// Verify p1 & p2 escaped ClipRect parent (pixel inside p2 at (150, 120) renders red portal, NOT empty)!
	wPx, _, rgba := tv.Harness.Readback()
	idx := (120*wPx + 150) * 4
	if rgba[idx] < 150 {
		t.Fatalf("portal p2 at (150,120) was clipped by narrow ancestor! pixel=%v", rgba[idx:idx+4])
	}

	// Verify p1 & p2 layers are parented under RootLayerID (0).
	if p1ID := v.keyToNode[cKeyStr(v, "p1")]; p1ID != 0 {
		if l, ok := v.surf.Scene().Layers().Get(v.nodes[p1ID].layer); !ok || l.Parent != 0 {
			t.Fatalf("expected portal layer parented under RootLayerID(0), got %+v ok=%v", l, ok)
		}
	}

	// Modal blocks background button click AND background scroll!
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerScroll, X: 50, Y: 50, DY: 40, Precise: true})
	tv.StepFrame(16 * time.Millisecond)
	if _, sy := sc.Offset(); sy != 0 {
		t.Fatalf("expected modal to block background scroll, got sy=%.1f", sy)
	}

	// Click inside p2 succeeds and does NOT dismiss p2.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 160, Y: 130})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 160, Y: 130})
	if p2Clicks != 1 || len(dismissed) != 0 {
		t.Fatalf("p2 clicks=%d dismissed=%v", p2Clicks, dismissed)
	}

	// Click outside p2 (over outer background at (10,10)) dismisses ONLY topmost p2, and modal blocks outerBtn!
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 10, Y: 10})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 10, Y: 10})
	tv.StepFrame(32 * time.Millisecond)
	if !equalStringSlices(dismissed, []string{"p2"}) {
		t.Fatalf("dismissed = %v, want [p2]", dismissed)
	}
	if bgClicks != 0 {
		t.Fatalf("modal leaked click to background: bgClicks=%d", bgClicks)
	}

	// Escape dismisses remaining portal p1, allowing outerBtn click afterwards!
	tv.SendEvent(input.SurfaceEvent{Kind: input.KeyPressed, Key: input.KeyEscape})
	tv.StepFrame(48 * time.Millisecond)
	if !equalStringSlices(dismissed, []string{"p2", "p1"}) {
		t.Fatalf("dismissed after Escape = %v, want [p2 p1]", dismissed)
	}
	_ = outerKey

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 10, Y: 10})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 10, Y: 10})
	if bgClicks != 1 {
		t.Fatalf("after modals closed: bgClicks=%d p1Clicks=%d modalDepth=%d lastHit=%+v portalStack=%d",
			bgClicks, p1Clicks, tv.Harness.Surface.Router().ModalDepth(), tv.Harness.Surface.LastHit(), len(v.portalStack))
	}
}

func cKeyStr(v *View, s string) NodeKey {
	v.ctx.curScope = 1
	return v.ctx.KeyStrID(s)
}

func TestPortalFlyoutMeasureFitContentAndOnFit(t *testing.T) {
	t.Parallel()
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()

	v := NewView(rt, func(c *Ctx) {
		Col(c).Size(Hug, Hug).PadAll(10).Gap(6).Body(func() {
			Box(c).Size(Px(120), Px(20))
			Box(c).Size(Px(80), Px(30))
		})
	}, ViewOptions{})
	defer v.Detach()
	v.Surface().AttachTarget(engine.SurfaceTarget{
		InitialWidth:  10,
		InitialHeight: 10,
		InitialScale:  1,
		InitialEnv:    input.Env{Scale: 1, Active: true, Focused: true},
	})

	// MeasureFitContent measures intrinsically even on a tiny initial viewport without truncation.
	w, h := v.MeasureFitContent(400, 400)
	assertNear(t, "FitContent width (120+20)", w, 140)
	assertNear(t, "FitContent height (20+6+30+20)", h, 76)
}
