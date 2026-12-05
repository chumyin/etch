package ui

import (
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/transfer"
	"testing"
	"time"
)

func TestDnDSameFrameMultiTypeNegotiationAndZeroClick(t *testing.T) {
	t.Parallel()
	type cardItem struct{ ID int }

	var log []string
	var activeDuringEnter bool
	var chosenFmt transfer.Format
	var droppedLocal any
	var endRes transfer.Result
	srcClicks := 0
	var srcKey NodeKey

	tv, err := NewTestView(func(c *Ctx) {
		Row(c).Size(Px(360), Px(100)).Body(func() {
			srcKey = c.KeyStrID("src")
			Box(c.KeyStr("src")).Size(Px(80), Px(80)).OnClick(func(*InputEvent) {
				srcClicks++
			}).DragSource(DragSource{
				Threshold: 5,
				OnDragStart: func(ev *InputEvent) (DragPayload, bool) {
					log = append(log, "start")
					return DragPayload{
						Data: transfer.New(transfer.NewItem(
							transfer.Bytes(transfer.Markdown, []byte("# Title")),
							transfer.Bytes(transfer.Text, []byte("Title")),
						)),
						Local:      cardItem{ID: 42},
						Operations: transfer.Copy | transfer.Move,
					}, true
				},
				OnDragEnd: func(res transfer.Result) {
					endRes = res
					log = append(log, "end")
				},
			})

			// Target A wants PNG only -> must NOT match Markdown/Text drag.
			Box(c.KeyStr("dropA")).Size(Px(80), Px(80)).DropTarget(DropTarget{
				AcceptFormats: []transfer.Format{transfer.PNG},
				OnDragEnter:   func(*DragEvent) { log = append(log, "enterA") },
				OnDrop:        func(*DragEvent) bool { log = append(log, "dropA"); return true },
			})

			// Target B negotiates Markdown > Text and accepts Move.
			Box(c.KeyStr("dropB")).Size(Px(100), Px(80)).DropTarget(DropTarget{
				AcceptFormats: []transfer.Format{transfer.Text, transfer.Markdown},
				OnDragEnter: func(de *DragEvent) {
					st, ok := c.ActiveDrag()
					activeDuringEnter = ok && st.SourceKey == srcKey
					log = append(log, "enterB")
				},
				OnDragOver: func(de *DragEvent) transfer.Operation {
					if f, ok := de.Preferred(transfer.Markdown, transfer.Text); ok {
						chosenFmt = f
					}
					log = append(log, "overB")
					return transfer.Move
				},
				OnDrop: func(de *DragEvent) bool {
					droppedLocal = de.Local
					log = append(log, "dropB")
					return true
				},
			})
		})
	}, TestViewOptions{Width: 360, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Press down on src -> no drag yet.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20})
	if _, ok := tv.View.ActiveDrag(); ok {
		t.Fatal("drag started before crossing threshold")
	}

	// Move across dropA onto dropB -> same-frame drag start + immediate enterB/overB with zero 1-frame lag!
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 100, Y: 20})
	if len(log) != 1 || log[0] != "start" {
		t.Fatalf("after move over incompatible dropA: log=%v, want [start]", log)
	}

	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 200, Y: 20})
	if !activeDuringEnter {
		t.Fatal("ActiveDrag() was not visible synchronously inside same-frame OnDragEnter")
	}
	if chosenFmt != transfer.Markdown {
		t.Fatalf("chosenFmt = %q, want Markdown", chosenFmt)
	}
	st, ok := tv.View.ActiveDrag()
	if !ok || st.Effect != transfer.Move {
		t.Fatalf("ActiveDrag() = (%+v,%v), want Effect=Move", st, ok)
	}

	// Release over dropB -> dropB + end, NO click on src.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerUp, X: 200, Y: 20})
	wantLog := []string{"start", "enterB", "overB", "dropB", "end"}
	if !equalStringSlices(log, wantLog) {
		t.Fatalf("log = %v, want %v", log, wantLog)
	}
	if ci, ok := droppedLocal.(cardItem); !ok || ci.ID != 42 {
		t.Fatalf("droppedLocal = %#v, want cardItem{42}", droppedLocal)
	}
	if endRes.Operation != transfer.Move {
		t.Fatalf("endRes.Operation = %v, want Move", endRes.Operation)
	}
	if srcClicks != 0 {
		t.Fatalf("drag gesture should not fire OnClick (srcClicks=%d)", srcClicks)
	}
	if _, ok := tv.View.ActiveDrag(); ok {
		t.Fatal("ActiveDrag still true after drop")
	}
}

func TestDnDNativeExternalFileAndSourceUnmountCancel(t *testing.T) {
	t.Parallel()
	showSrc := NewState(true)
	var osDroppedText string
	var filesDropped []string
	var endRes transfer.Result

	tv, err := NewTestView(func(c *Ctx) {
		Row(c).Size(Px(300), Px(100)).Body(func() {
			if showSrc.Get(c) {
				Box(c.KeyStr("nsrc")).Size(Px(80), Px(80)).DragSource(DragSource{
					Threshold: 4,
					OnDragStart: func(*InputEvent) (DragPayload, bool) {
						return DragPayload{
							Data:       transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte("native")))),
							Operations: transfer.Copy,
							Native:     true,
						}, true
					},
					OnDragEnd: func(r transfer.Result) {
						endRes = r
					},
				})
			}
			Box(c.KeyStr("osdrop")).Size(Px(160), Px(80)).DropTarget(DropTarget{
				AcceptFormats: []transfer.Format{transfer.Text, transfer.FileList},
				OnDragOver:    func(*DragEvent) transfer.Operation { return transfer.Copy },
				OnDrop: func(de *DragEvent) bool {
					if len(de.Files) > 0 {
						filesDropped = append(filesDropped, de.Files...)
						return true
					}
					if f, ok := de.Preferred(transfer.Text); ok && len(de.Data.Items()) > 0 {
						b, _ := de.Data.Items()[0].Read(f)
						osDroppedText = string(b)
						return true
					}
					return false
				},
			})
		})
	}, TestViewOptions{Width: 300, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// External OS DataDragOver + DataDrop.
	dEv := &input.DataDragEvent{
		Offer:   transfer.Offer{Formats: []transfer.Format{transfer.Text}, Operations: transfer.Copy},
		Data:    transfer.New(transfer.NewItem(transfer.Bytes(transfer.Text, []byte("from-os")))),
		Formats: []transfer.Format{transfer.Text},
	}
	out := tv.SendEvent(input.SurfaceEvent{Kind: input.DataDragOver, X: 120, Y: 20, Drag: dEv})
	if !out.Consumed() || !dEv.Resolved || dEv.Operation != transfer.Copy {
		t.Fatalf("OS DataDragOver = (out=%v, resolved=%v, op=%v)", out, dEv.Resolved, dEv.Operation)
	}
	tv.SendEvent(input.SurfaceEvent{Kind: input.DataDrop, X: 120, Y: 20, Drag: dEv})
	if osDroppedText != "from-os" {
		t.Fatalf("osDroppedText = %q, want from-os", osDroppedText)
	}

	// External OS FileDrop.
	tv.SendEvent(input.SurfaceEvent{Kind: input.FileDragOver, X: 120, Y: 20, Files: []string{"/tmp/a.md"}})
	tv.SendEvent(input.SurfaceEvent{Kind: input.FileDrop, X: 120, Y: 20, Files: []string{"/tmp/a.md"}})
	if !equalStringSlices(filesDropped, []string{"/tmp/a.md"}) {
		t.Fatalf("filesDropped = %v, want [/tmp/a.md]", filesDropped)
	}

	// Native DragSource starts OS drag and cancels cleanly when source unmounts mid-drag.
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerDown, X: 20, Y: 20})
	tv.SendEvent(input.SurfaceEvent{Kind: input.PointerMove, X: 30, Y: 20})
	if tv.Harness.DataDrag() == nil {
		t.Fatal("expected native StartDataDrag invoked on Surface")
	}
	showSrc.Set(false)
	tv.StepFrame(16 * time.Millisecond)
	if tv.Harness.DataDrag() != nil {
		t.Fatal("expected native DataDrag canceled when source unmounted")
	}
	if _, ok := tv.View.ActiveDrag(); ok || !endRes.Canceled {
		t.Fatalf("expected active drag canceled on unmount (endRes=%+v)", endRes)
	}
}
