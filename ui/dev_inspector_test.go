package ui

import (
	"encoding/json"
	"image"
	"math"
	"strings"
	"testing"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/text"
)

func findDevNodeByTestID(snap []DevNodeInfo, testID string) (DevNodeInfo, bool) {
	for _, n := range snap {
		if n.TestID == testID {
			return n, true
		}
	}
	return DevNodeInfo{}, false
}

func TestDevInspectorEnrichedTelemetryAndPick(t *testing.T) {
	if sz := unsafe.Sizeof(hotNode{}); sz > 96 {
		t.Fatalf("unsafe.Sizeof(hotNode{}) = %d, want <= 96", sz)
	}
	if sz := unsafe.Sizeof(hotNode{}); sz != 96 {
		t.Fatalf("unsafe.Sizeof(hotNode{}) = %d, want 96", sz)
	}

	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")

	scState := NewScrollState()
	accent := NewState(Hex(0x3b82f6))
	cardOpacity := NewState(float32(0.75))

	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(400), Px(300)).Pad(PadTRBL(4, 8, 12, 16)).Gap(10).
			Align(AlignSpaceBetween, AlignCenter).
			Access(Access{TestID: "root-col"}).Body(func() {
			Row(c).Size(Px(360), Px(60)).Gap(6).
				Align(AlignSpaceAround, AlignEnd).
				Bg(StateColor(c, accent)).
				Corners(2, 4, 6, 8).
				BindOpacity(StateFloat(c, cardOpacity)).
				Clip(ClipRounded).
				Access(Access{TestID: "header-row"}).Body(func() {
				Box(c).Size(Px(40), Px(20)).Radius(5).Bg(HexA(0xff0000ff)).CornerStyle(CornerContinuous).Clip(ClipRounded).
					Access(Access{TestID: "badge-box"})
				Text(c, "Title", text.Style{Size: 14}).Access(Access{TestID: "title-text"})
			})

			ZStack(c).Size(Px(200), Px(40)).Align(AlignCenter, AlignCenter).
				Access(Access{TestID: "stack-box"}).Body(func() {
				Box(c).Size(Px(20), Px(20)).Opacity(1).Access(Access{TestID: "opaque-box"})
			})

			Col(c).Size(Px(300), Px(120)).Clip(ClipRect).
				Scroll(ScrollOpts{State: scState, Axes: ScrollHorizontal | ScrollVertical}).
				Access(Access{TestID: "scroller"}).Body(func() {
				Box(c).Size(Px(450), Px(260)).Access(Access{TestID: "scroll-child"})
			})
		})
	}, TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	scState.ScrollTo(35, 80)
	tv.StepFrame(16 * time.Millisecond)

	snap := tv.View.Dev().TreeSnapshot()
	if len(snap) == 0 {
		t.Fatal("expected non-empty DevTreeSnapshot")
	}

	rootCol, ok := findDevNodeByTestID(snap, "root-col")
	if !ok {
		t.Fatal("missing root-col in snapshot")
	}
	if rootCol.Pad != ([4]float32{4, 8, 12, 16}) {
		t.Fatalf("rootCol.Pad = %v, want [4 8 12 16]", rootCol.Pad)
	}
	if rootCol.Gap != 10 {
		t.Fatalf("rootCol.Gap = %v, want 10", rootCol.Gap)
	}
	if rootCol.FlexDir != "col" {
		t.Fatalf("rootCol.FlexDir = %q, want col", rootCol.FlexDir)
	}
	if rootCol.MainAlign != "space-between" || rootCol.CrossAlign != "center" {
		t.Fatalf("rootCol align = (%q, %q), want (space-between, center)", rootCol.MainAlign, rootCol.CrossAlign)
	}
	if rootCol.ChildCount != 3 {
		t.Fatalf("rootCol.ChildCount = %d, want 3", rootCol.ChildCount)
	}
	if rootCol.BgHex != "" || rootCol.Clip != "" || rootCol.Opacity != 0 {
		t.Fatalf("unexpected unset style fields on rootCol: %+v", rootCol)
	}

	headerRow, ok := findDevNodeByTestID(snap, "header-row")
	if !ok {
		t.Fatal("missing header-row in snapshot")
	}
	if headerRow.FlexDir != "row" || headerRow.Gap != 6 {
		t.Fatalf("headerRow FlexDir/Gap = (%q, %v), want (row, 6)", headerRow.FlexDir, headerRow.Gap)
	}
	if headerRow.MainAlign != "space-around" || headerRow.CrossAlign != "end" {
		t.Fatalf("headerRow align = (%q, %q), want (space-around, end)", headerRow.MainAlign, headerRow.CrossAlign)
	}
	if headerRow.Clip != "rounded" {
		t.Fatalf("headerRow.Clip = %q, want rounded", headerRow.Clip)
	}
	if headerRow.BgHex != "#3b82f6ff" {
		t.Fatalf("headerRow.BgHex = %q, want #3b82f6ff", headerRow.BgHex)
	}
	if headerRow.Radius != ([4]float32{2, 4, 6, 8}) {
		t.Fatalf("headerRow.Radius = %v, want [2 4 6 8]", headerRow.Radius)
	}
	if headerRow.Opacity != 0.75 {
		t.Fatalf("headerRow.Opacity = %v, want 0.75", headerRow.Opacity)
	}
	if headerRow.ChildCount != 2 {
		t.Fatalf("headerRow.ChildCount = %d, want 2", headerRow.ChildCount)
	}

	badgeBox, ok := findDevNodeByTestID(snap, "badge-box")
	if !ok {
		t.Fatal("missing badge-box in snapshot")
	}
	if badgeBox.FlexDir != "" {
		t.Fatalf("badgeBox.FlexDir = %q, want empty", badgeBox.FlexDir)
	}
	if badgeBox.Clip != "squircle" {
		t.Fatalf("badgeBox.Clip = %q, want squircle", badgeBox.Clip)
	}
	if badgeBox.BgHex != "#ff0000ff" {
		t.Fatalf("badgeBox.BgHex = %q, want #ff0000ff", badgeBox.BgHex)
	}
	if badgeBox.Radius != ([4]float32{5, 5, 5, 5}) {
		t.Fatalf("badgeBox.Radius = %v, want [5 5 5 5]", badgeBox.Radius)
	}

	stackBox, ok := findDevNodeByTestID(snap, "stack-box")
	if !ok {
		t.Fatal("missing stack-box in snapshot")
	}
	if stackBox.FlexDir != "stack" || stackBox.MainAlign != "center" || stackBox.CrossAlign != "center" {
		t.Fatalf("stackBox flex = (%q, %q, %q), want (stack, center, center)", stackBox.FlexDir, stackBox.MainAlign, stackBox.CrossAlign)
	}

	opaqueBox, ok := findDevNodeByTestID(snap, "opaque-box")
	if !ok {
		t.Fatal("missing opaque-box in snapshot")
	}
	if opaqueBox.Opacity != 0 {
		t.Fatalf("opaqueBox.Opacity = %v, want 0 (omitted when == 1)", opaqueBox.Opacity)
	}

	// Verify DevPick returns enriched fields on picked nodes (pick inside badge-box).
	pickX := float32(badgeBox.Bounds.X + badgeBox.Bounds.W*0.5)
	pickY := float32(badgeBox.Bounds.Y + badgeBox.Bounds.H*0.5)
	hits := tv.View.Dev().Pick(pickX, pickY)
	if len(hits) == 0 || hits[0].TestID != "badge-box" {
		t.Fatalf("DevPick(%.1f, %.1f) = %+v, want badge-box first", pickX, pickY, hits)
	}
	if hits[0].Clip != "squircle" || hits[0].BgHex != "#ff0000ff" || hits[0].Radius != ([4]float32{5, 5, 5, 5}) {
		t.Fatalf("picked badge-box missing enriched fields: %+v", hits[0])
	}
	tv.View.Dev().ClearHighlight()

	// Verify reactive zero-rebuild StateColor/StateFloat updates are reflected in snapshot.
	accent.Set(Hex(0x10b981))
	cardOpacity.Set(0.4)
	tv.StepFrame(16 * time.Millisecond)

	snap2 := tv.View.Dev().TreeSnapshot()
	headerRow2, _ := findDevNodeByTestID(snap2, "header-row")
	if headerRow2.BgHex != "#10b981ff" {
		t.Fatalf("after StateColor Set, headerRow.BgHex = %q, want #10b981ff", headerRow2.BgHex)
	}
	if headerRow2.Opacity < 0.39 || headerRow2.Opacity > 0.41 {
		t.Fatalf("after StateFloat Set, headerRow.Opacity = %v, want ~0.4", headerRow2.Opacity)
	}

	scroller, ok := findDevNodeByTestID(snap2, "scroller")
	if !ok {
		t.Fatal("missing scroller in snapshot")
	}
	if scroller.Clip != "rect" {
		t.Fatalf("scroller.Clip = %q, want rect", scroller.Clip)
	}
	if scroller.ScrollX != 35 || scroller.ScrollY != 80 {
		t.Fatalf("scroller offset = (%v, %v), want (35, 80)", scroller.ScrollX, scroller.ScrollY)
	}
	if scroller.ContentW != 450 || scroller.ContentH != 260 {
		t.Fatalf("scroller content = (%v, %v), want (450, 260)", scroller.ContentW, scroller.ContentH)
	}

	// Verify JSON omitempty omits empty optional telemetry on simple nodes.
	titleText, ok := findDevNodeByTestID(snap2, "title-text")
	if !ok {
		t.Fatal("missing title-text in snapshot")
	}
	rawJSON, err := json.Marshal(titleText)
	if err != nil {
		t.Fatalf("marshal titleText: %v", err)
	}
	sJSON := string(rawJSON)
	for _, omittedKey := range []string{`"gap"`, `"flex_dir"`, `"main_align"`, `"cross_align"`, `"clip"`, `"bg_hex"`, `"opacity"`, `"scroll_x"`, `"scroll_y"`, `"content_w"`, `"content_h"`, `"child_count"`} {
		if strings.Contains(sJSON, omittedKey) {
			t.Fatalf("expected %s to be omitted from JSON on plain Text node, got %s", omittedKey, sJSON)
		}
	}
}

func TestDevInspectorScopeRebuildCounts(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")

	count := NewState(1)
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(200), Px(100)).Access(Access{TestID: "outer-col"}).Body(func() {
			Scope(c, func(sc *Ctx) {
				v := count.Get(sc)
				Box(sc).Size(Px(80), Px(30)).Access(Access{TestID: "scoped-box"}).Body(func() {
					if v > 0 {
						Text(sc, "scoped", text.Style{Size: 12}).Access(Access{TestID: "scoped-text"})
					}
				})
			})
		})
	}, TestViewOptions{Width: 200, Height: 100, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)
	snap1 := tv.View.Dev().TreeSnapshot()

	outer1, ok := findDevNodeByTestID(snap1, "outer-col")
	if !ok || outer1.RebuildCount != 1 {
		t.Fatalf("initial outer-col RebuildCount = %d (found=%v), want 1", outer1.RebuildCount, ok)
	}
	scopedBox1, ok := findDevNodeByTestID(snap1, "scoped-box")
	if !ok || scopedBox1.RebuildCount != 1 {
		t.Fatalf("initial scoped-box RebuildCount = %d (found=%v), want 1", scopedBox1.RebuildCount, ok)
	}
	var scopeNode1 DevNodeInfo
	for _, n := range snap1 {
		if n.Kind == "Scope" && n.Parent == outer1.ID {
			scopeNode1 = n
			break
		}
	}
	if scopeNode1.ID == 0 || scopeNode1.RebuildCount != 1 {
		t.Fatalf("initial child Scope node = %+v, want RebuildCount == 1", scopeNode1)
	}

	// Trigger reactive rebuild ONLY in the inner Scope twice.
	count.Set(2)
	tv.StepFrame(16 * time.Millisecond)
	count.Set(3)
	tv.StepFrame(16 * time.Millisecond)

	snap2 := tv.View.Dev().TreeSnapshot()
	outer2, _ := findDevNodeByTestID(snap2, "outer-col")
	if outer2.RebuildCount != 1 {
		t.Fatalf("outer-col RebuildCount = %d after inner-scope updates, want 1", outer2.RebuildCount)
	}
	scopedBox2, _ := findDevNodeByTestID(snap2, "scoped-box")
	if scopedBox2.RebuildCount != 3 {
		t.Fatalf("scoped-box RebuildCount = %d, want 3", scopedBox2.RebuildCount)
	}
	scopedText2, _ := findDevNodeByTestID(snap2, "scoped-text")
	if scopedText2.RebuildCount != 3 {
		t.Fatalf("scoped-text RebuildCount = %d, want 3", scopedText2.RebuildCount)
	}
	var scopeNode2 DevNodeInfo
	for _, n := range snap2 {
		if n.ID == scopeNode1.ID {
			scopeNode2 = n
			break
		}
	}
	if scopeNode2.RebuildCount != 3 {
		t.Fatalf("child Scope node RebuildCount = %d, want 3", scopeNode2.RebuildCount)
	}
}

func TestDevTreeSnapshotScrollLayerIDMatchesLiveLayerTransform(t *testing.T) {
	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "")

	scState := NewScrollState()
	tv, err := NewTestView(func(c *Ctx) {
		Col(c).Size(Px(400), Px(300)).Access(Access{TestID: "root-col"}).Body(func() {
			Col(c).Size(Px(300), Px(140)).Clip(ClipRect).
				Scroll(ScrollOpts{State: scState, Axes: ScrollVertical}).
				Access(Access{TestID: "scroller"}).Body(func() {
				Box(c).Size(Px(280), Px(500)).Access(Access{TestID: "scroll-child"})
			})
			Box(c).Size(Px(80), Px(30)).Portal(PortalOpts{}).Pos(20, 40).Access(Access{TestID: "portal-box"})
		})
	}, TestViewOptions{Width: 400, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()

	tv.StepFrame(0)

	snap := tv.View.Dev().TreeSnapshot()
	scroller, ok := findDevNodeByTestID(snap, "scroller")
	if !ok {
		t.Fatal("missing scroller in DevTreeSnapshot")
	}
	if scroller.LayerID == 0 || scroller.ScrollLayerID == 0 || scroller.ScrollLayerID == scroller.LayerID {
		t.Fatalf("unexpected scroll layer IDs: LayerID=%d ScrollLayerID=%d", scroller.LayerID, scroller.ScrollLayerID)
	}
	portalBox, ok := findDevNodeByTestID(snap, "portal-box")
	if !ok || !portalBox.Portal {
		t.Fatalf("expected portal-box with Portal=true, got %+v (ok=%v)", portalBox, ok)
	}

	// Scroll cleanly on L1 motion path without rebuilding L2 tree.
	scState.ScrollTo(0, 120)
	tv.StepFrame(16 * time.Millisecond)

	plan := tv.Harness.Surface.Scene().Compile(image.Rect(0, 0, 400, 300), 1, 0)
	if int(scroller.LayerID) >= len(plan.Layers) || int(scroller.ScrollLayerID) >= len(plan.Layers) {
		t.Fatalf("layer IDs out of bounds: LayerID=%d ScrollLayerID=%d len=%d", scroller.LayerID, scroller.ScrollLayerID, len(plan.Layers))
	}
	clipL := plan.Layers[scroller.LayerID]
	contentL := plan.Layers[scroller.ScrollLayerID]
	dy := contentL.Transform[5] - clipL.Transform[5]
	if math.Abs(float64(dy-(-120))) > 1e-3 {
		t.Fatalf("contentLayer - clipLayer Transform[5] = %v, want -120 (clip=%v content=%v)", dy, clipL.Transform[5], contentL.Transform[5])
	}
}
