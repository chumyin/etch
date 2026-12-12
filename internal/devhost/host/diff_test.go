package host

import (
	"testing"

	"github.com/ekesti/etch/internal/gfx/gpu"
	"github.com/ekesti/etch/internal/gfx/scene"
)

func TestComputeSceneDiffBoxesAndIntegrity(t *testing.T) {
	pktA := sampleScenePacket(1)
	pktB := sampleScenePacket(2)
	// Modify item 1 color, keep item 0, and add item 2.
	pktB.Scene.Items[1].Color0 = [4]float32{0.1, 0.1, 0.9, 1}
	pktB.Scene.Items = append(pktB.Scene.Items, scene.Item{
		Kind:    scene.PackItemKind(scene.KindRect, 0, 0),
		Geom:    [4]float32{120, 20, 30, 30},
		Color0:  [4]float32{1, 1, 0, 1},
		ClipIdx: scene.ClipNone,
	})
	pktB.Scene.Bounds = append(pktB.Scene.Bounds, scene.CullBounds{LX0: 120, LY0: 20, LX1: 150, LY1: 50})
	pktB.Scene.Spans[0].ItemCount = 3

	diffs := computeSceneDiffBoxes(snapshotSceneSigs(&pktA.Scene), snapshotSceneSigs(&pktB.Scene))
	if len(diffs) != 2 {
		t.Fatalf("got %d diffs (%+v), want 2", len(diffs), diffs)
	}
	if issues := CheckSceneIntegrity(&pktB.Scene, &gpu.RDGPlan{Passes: []gpu.RDGPass{{Kind: gpu.RDGPassMainRender, SpanStart: 0, SpanCount: 1, TargetIdx: -1}}}); len(issues) != 0 {
		t.Fatalf("expected 0 integrity issues, got %v", issues)
	}

	// Corrupt Span range and verify detection.
	pktB.Scene.Spans[0].ItemCount = 99
	if issues := CheckSceneIntegrity(&pktB.Scene, nil); len(issues) == 0 {
		t.Fatal("expected CheckSceneIntegrity to flag out-of-range span")
	}
}
