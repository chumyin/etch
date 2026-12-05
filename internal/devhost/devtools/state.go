package devtools

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

// l1TabRenderer, perfTabRenderer, and rootViewRenderer decouple Shell, Elements,
// L1 Runtime, and Perf/X-Ray modules so each panel compiles independently.
var (
	l1TabRenderer    func(c *ui.Ctx, st *Store)
	perfTabRenderer  func(c *ui.Ctx, st *Store)
	rootViewRenderer func(c *ui.Ctx, st *Store)
)

// RegisterL1Tab registers the L1 Runtime observability tab renderer.
func RegisterL1Tab(fn func(c *ui.Ctx, st *Store)) {
	l1TabRenderer = fn
}

// RenderL1Tab invokes the registered L1 Runtime renderer when present.
func RenderL1Tab(c *ui.Ctx, st *Store) {
	if l1TabRenderer != nil {
		l1TabRenderer(c, st)
	}
}

// RegisterPerfTab registers the full-stack Perf & X-Ray tab renderer.
func RegisterPerfTab(fn func(c *ui.Ctx, st *Store)) {
	perfTabRenderer = fn
}

// RenderPerfTab invokes the registered Perf & X-Ray renderer when present.
func RenderPerfTab(c *ui.Ctx, st *Store) {
	if perfTabRenderer != nil {
		perfTabRenderer(c, st)
	}
}

// RegisterRootRenderer registers the main DevTools workbench shell renderer.
func RegisterRootRenderer(fn func(c *ui.Ctx, st *Store)) {
	rootViewRenderer = fn
}

// RenderView renders the shared L2/L3 DevTools workbench inside any mount surface.
func RenderView(c *ui.Ctx, st *Store) {
	if rootViewRenderer != nil {
		rootViewRenderer(c, st)
	}
}

// TabID identifies the active DevTools workbench section.
type TabID string

const (
	TabElements TabID = "elements"
	TabL1       TabID = "l1"
	TabPerf     TabID = "perf"
	TabControls TabID = "controls"
	TabVault    TabID = "vault"
)

// TreeLens switches the left inspector pane between L2 UI nodes, L1 runtime scopes, and L0 layers/batches.
type TreeLens string

const (
	LensL2 TreeLens = "l2"
	LensL1 TreeLens = "l1"
	LensL0 TreeLens = "l0"
)

// JumpFocus tracks cross-pane navigation context so destination panes can spotlight
// the linked item, scroll it into view, and offer a one-click Return Back chip.
type JumpFocus struct {
	Tab         TabID
	SubView     string
	TargetKey   string
	SourceLabel string
	BackTab     TabID
	BackSubView string
	Rev         uint64
}

// TokenState lists registered DevColor and DevFloat hot-patch tokens.
type TokenState struct {
	Colors []string `json:"colors"`
	Floats []string `json:"floats"`
}

// EnvState mirrors Process B surface environment override status.
type EnvState struct {
	Dark         bool    `json:"dark"`
	ReduceMotion bool    `json:"reduce_motion"`
	RightToLeft  bool    `json:"right_to_left"`
	HighContrast bool    `json:"high_contrast"`
	Scale        float64 `json:"scale"`
	Locale       string  `json:"locale"`
}

// AtlasKindStats describes page count and byte occupancy of a GPU atlas tier.
type AtlasKindStats struct {
	Kind         string `json:"kind"`
	Pages        int    `json:"pages"`
	ActivePages  int    `json:"active_pages"`
	PinnedPages  int    `json:"pinned_pages"`
	UsedArea     int    `json:"used_area"`
	TotalArea    int    `json:"total_area"`
	BackingBytes int    `json:"backing_bytes"`
}

// AtlasSnapshot aggregates live Process A GPU atlas & image cache telemetry.
type AtlasSnapshot struct {
	TotalBytes uint64           `json:"total_bytes"`
	Kinds      []AtlasKindStats `json:"kinds,omitempty"`
	ImageCount int              `json:"image_count,omitempty"`
	ImageBytes uint64           `json:"image_bytes,omitempty"`
}

// RefreshMask bits select which Store telemetry slices to refresh asynchronously.
const (
	RefreshMaskNone        uint32 = 0
	RefreshMaskTree        uint32 = 1 << 0
	RefreshMaskAuditLayout uint32 = 1 << 1
	RefreshMaskPerf        uint32 = 1 << 2
	RefreshMaskControls    uint32 = 1 << 3
	RefreshMaskVault       uint32 = 1 << 4
	RefreshMaskTab         uint32 = 1 << 5
	RefreshMaskAll         uint32 = 1 << 6
	RefreshMaskL1          uint32 = 1 << 7
)

// Store holds reactive DevTools workbench state decoupled from mount targets
// (MountInWindow, macOS MountAttachedPanel, or MountDetachedWindow) and talks
// exclusively through ctl.DevClient.
type Store struct {
	mu     sync.RWMutex
	client ctl.DevClient

	// RunAsync optionally executes slow Store RPC work off the main thread and
	// posts onDone back onto the host/UI thread. When nil, Dispatch executes
	// synchronously so unit tests remain deterministic.
	RunAsync func(work func(), onDone func())

	// Reactive signals driving surgical UI rebuilds.
	Rev                *ui.State[uint64]
	ActiveTab          *ui.State[TabID]
	ActiveLens         *ui.State[TreeLens]
	SelectedNodeID     *ui.State[uint64]
	HoveredNodeID      *ui.State[uint64]
	SelectedLayerID    *ui.State[uint32]
	SelectedCaptureIdx *ui.State[int]
	SelectedPerfFrame  *ui.State[int]
	SelectedJankSeq    *ui.State[uint64]
	PerfLive           *ui.State[bool]
	PerfRecording      *ui.State[bool]
	PerfZoomWindow     *ui.State[int]
	PerfPanOffset      *ui.State[int]
	TimelineViewport   *ui.State[control.TimelineViewport]
	TimelineTool       *ui.State[control.TimelineDragTool]
	TimelineSelection  *ui.State[control.TimelineSelection]
	PerfSubView        *ui.State[string]
	JumpFocus          *ui.State[JumpFocus]
	ToastMessage       *ui.State[string]
	PickerActive       *ui.State[bool]
	ShowAuditOverlay   *ui.State[bool]
	PinnedFlexRev      *ui.State[uint64]
	Mount              *ui.State[ctl.MountConfig]
	ScrubMaxPrim       *ui.State[int]
	ScrubMaxBatch      *ui.State[int]
	TreeFilter         *ui.State[string]

	// Host/compositor hooks triggered when user interacts inside DevTools.
	OnHoverNodeChange   func(node *ui.DevNodeInfo)
	OnSelectNodeChange  func(node *ui.DevNodeInfo)
	OnPickToggle        func(active bool)
	OnOverlayPinsChange func()
	OnMountRequest      func(cfg ctl.MountConfig)
	OnScrubChange       func(captureID uint64, maxPrim, maxBatch int)
	OnCopyText          func(text string)

	// Pull-on-demand telemetry & inspection snapshots.
	Capabilities ctl.Capabilities
	Nodes        []ui.DevNodeInfo
	NodeByID     map[uint64]ui.DevNodeInfo
	NodeChildren map[uint64][]uint64
	RootIDs      []uint64

	AuditLayout   ctl.AuditLayoutResult
	AuditIdle     ctl.AuditIdleResult
	Overrides     ctl.NodeOverrideResult
	Frames        []probe.FrameRecord
	JankBundle    ctl.JankBundleResult
	Captures      []ctl.FrameCaptureSummary
	ActiveCapture ctl.FrameCaptureSummary
	PixelExplain  ctl.ExplainPixelResult
	Env           EnvState
	Motion        engine.MotionClockState
	OverlayMask   string
	Inputs        ctl.ExplainInputResult
	VaultKeys     []string
	Tokens        TokenState
	Atlas         AtlasSnapshot
	L1State       ctl.L1StateResult
	PinnedFlexIDs map[uint64]struct{}
	LastError     string
	LastSync      time.Time
}

// NewStore creates a DevTools Store backed by client (which may be attached later via SetClient).
func NewStore(client ctl.DevClient) *Store {
	return &Store{
		client:             client,
		Rev:                ui.NewState[uint64](0),
		ActiveTab:          ui.NewState(TabElements),
		ActiveLens:         ui.NewState(LensL2),
		SelectedNodeID:     ui.NewState[uint64](0),
		HoveredNodeID:      ui.NewState[uint64](0),
		SelectedLayerID:    ui.NewState[uint32](0),
		SelectedCaptureIdx: ui.NewState(-1),
		SelectedPerfFrame:  ui.NewState(-1),
		SelectedJankSeq:    ui.NewState[uint64](0),
		PerfLive:           ui.NewState(true),
		PerfRecording:      ui.NewState(true),
		PerfZoomWindow:     ui.NewState(120),
		PerfPanOffset:      ui.NewState(0),
		TimelineViewport:   ui.NewState(control.TimelineViewport{Span: 120, FollowLive: true}),
		TimelineTool:       ui.NewState(control.TimelineDragPan),
		TimelineSelection:  ui.NewState(control.TimelineSelection{}),
		PerfSubView:        ui.NewState("timeline"),
		JumpFocus:          ui.NewState(JumpFocus{}),
		ToastMessage:       ui.NewState(""),
		PickerActive:       ui.NewState(false),
		ShowAuditOverlay:   ui.NewState(false),
		PinnedFlexRev:      ui.NewState[uint64](0),
		Mount: ui.NewState(ctl.MountConfig{
			Mode:   ctl.MountInWindow,
			Edge:   "bottom",
			Width:  420,
			Height: 280,
		}),
		ScrubMaxPrim:  ui.NewState(-1),
		ScrubMaxBatch: ui.NewState(-1),
		TreeFilter:    ui.NewState(""),
		OverlayMask:   "off",
		NodeByID:      make(map[uint64]ui.DevNodeInfo),
		NodeChildren:  make(map[uint64][]uint64),
		PinnedFlexIDs: make(map[uint64]struct{}),
	}
}

func (s *Store) bump() {
	if s != nil && s.Rev != nil {
		s.Rev.Set(s.Rev.Peek() + 1)
	}
}

// Bump increments Rev to trigger a surgical UI rebuild on subscribed views.
func (s *Store) Bump() {
	s.bump()
}

// Dispatch executes work via RunAsync when configured, or synchronously in-place
// (work followed by onDone) when RunAsync is nil.
func (s *Store) Dispatch(work func(), onDone func()) {
	if s != nil && s.RunAsync != nil {
		s.RunAsync(work, onDone)
		return
	}
	if work != nil {
		work()
	}
	if onDone != nil {
		onDone()
	}
}

// SnapshotNodes returns a thread-safe snapshot of cached L2 nodes and hierarchy maps.
func (s *Store) SnapshotNodes() ([]ui.DevNodeInfo, map[uint64]ui.DevNodeInfo, map[uint64][]uint64) {
	if s == nil {
		return nil, nil, nil
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.Nodes, s.NodeByID, s.NodeChildren
}

// SnapshotAuditLayout returns a thread-safe snapshot of the cached layout audit result.
func (s *Store) SnapshotAuditLayout() ctl.AuditLayoutResult {
	if s == nil {
		return ctl.AuditLayoutResult{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.AuditLayout
}

// DiagnosticsSummary returns a thread-safe snapshot of active override/scrub flags
// and warning/jank counts for the status pill and diagnostics jump hooks.
func (s *Store) DiagnosticsSummary() (overrideActive, scrubActive bool, warnCount, jankCount int) {
	if s == nil {
		return false, false, 0, 0
	}
	scrubActive = s.ScrubMaxPrim.Peek() >= 0 || s.ScrubMaxBatch.Peek() >= 0
	s.mu.RLock()
	motionActive := s.Motion.Paused || (s.Motion.TimeScale != 0 && s.Motion.TimeScale != 1 && (s.Motion.TimeScale-1 > 1e-4 || 1-s.Motion.TimeScale > 1e-4))
	envActive := s.Env.RightToLeft || s.Env.HighContrast || s.Env.ReduceMotion ||
		len(s.Overrides.Active) > 0 || (s.OverlayMask != "" && strings.ToLower(s.OverlayMask) != "off")
	warnCount = len(s.AuditLayout.Issues)
	budgetMS := s.JankBundle.ThresholdMS
	if budgetMS <= 0 {
		budgetMS = 16.6
	}
	for _, f := range s.JankBundle.Frames {
		if float64(f.TotalNS)/float64(time.Millisecond) > budgetMS {
			jankCount++
		}
	}
	s.mu.RUnlock()
	overrideActive = scrubActive || motionActive || envActive
	return overrideActive, scrubActive, warnCount, jankCount
}

// NodeCount returns the number of cached L2 DevNodeInfo entries safely.
func (s *Store) NodeCount() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	n := len(s.Nodes)
	s.mu.RUnlock()
	return n
}

// LastSyncTime returns the timestamp of the most recent tree/store sync safely.
func (s *Store) LastSyncTime() time.Time {
	if s == nil {
		return time.Time{}
	}
	s.mu.RLock()
	t := s.LastSync
	s.mu.RUnlock()
	return t
}

// HasCapabilities reports whether Capabilities has been populated.
func (s *Store) HasCapabilities() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	caps := s.Capabilities
	s.mu.RUnlock()
	return caps.LiveHost || len(caps.Commands) > 0
}

// SetCapabilities updates cached DevClient capabilities safely.
func (s *Store) SetCapabilities(caps ctl.Capabilities) {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.Capabilities = caps
	s.mu.Unlock()
}

// SetClient updates the DevClient endpoint without losing UI selection state.
func (s *Store) SetClient(c ctl.DevClient) {
	s.mu.Lock()
	s.client = c
	s.mu.Unlock()
}

func (s *Store) getClient() ctl.DevClient {
	s.mu.RLock()
	c := s.client
	s.mu.RUnlock()
	return c
}

// SelectNode marks nodeID active across Tree, Box Model, and Live Edit without
// mutating Process B's scene with upstream highlight overlays.
func (s *Store) SelectNode(nodeID uint64) {
	s.SelectedNodeID.Set(nodeID)
	var copyNode *ui.DevNodeInfo
	s.mu.RLock()
	if n, ok := s.NodeByID[nodeID]; ok {
		cn := n
		copyNode = &cn
	}
	s.mu.RUnlock()
	if s.OnSelectNodeChange != nil {
		s.OnSelectNodeChange(copyNode)
	}
}

// HoverNode updates the hovered canvas inspection target (driving the Chrome-grade box mask).
func (s *Store) HoverNode(nodeID uint64) {
	if s.HoveredNodeID.Peek() == nodeID {
		return
	}
	s.HoveredNodeID.Set(nodeID)
	var copyNode *ui.DevNodeInfo
	s.mu.RLock()
	if n, ok := s.NodeByID[nodeID]; ok {
		cn := n
		copyNode = &cn
	}
	s.mu.RUnlock()
	if s.OnHoverNodeChange != nil {
		s.OnHoverNodeChange(copyNode)
	}
}

// JumpToElement selects nodeID in the Elements L2 tree and switches to TabElements.
func (s *Store) JumpToElement(nodeID uint64) {
	if s == nil {
		return
	}
	s.setJumpFocus(TabElements, "", fmt.Sprintf("node:%d", nodeID), "Node Inspector")
	s.ActiveLens.Set(LensL2)
	s.ActiveTab.Set(TabElements)
	if nodeID != 0 {
		s.SelectNode(nodeID)
	}
	s.bump()
}

// JumpToScope locates an L2 node belonging to scopeID (or filters the tree by scopeID)
// and switches to TabElements.
func (s *Store) JumpToScope(scopeID uint32) {
	if s == nil || scopeID == 0 {
		return
	}
	var matchID uint64
	s.mu.RLock()
	for _, n := range s.Nodes {
		if n.ScopeID == scopeID {
			matchID = uint64(n.ID)
			break
		}
	}
	s.mu.RUnlock()
	if matchID != 0 {
		s.setJumpFocus(TabElements, "", fmt.Sprintf("node:%d", matchID), fmt.Sprintf("Scope S%d", scopeID))
		s.ActiveLens.Set(LensL2)
		s.ActiveTab.Set(TabElements)
		s.SelectNode(matchID)
		s.bump()
		return
	}
	s.setJumpFocus(TabElements, "", fmt.Sprintf("scope:%d", scopeID), fmt.Sprintf("Scope S%d", scopeID))
	s.ActiveLens.Set(LensL2)
	s.ActiveTab.Set(TabElements)
	if s.TreeFilter != nil {
		s.TreeFilter.Set(fmt.Sprintf("S%d", scopeID))
	}
	s.bump()
}

// JumpToL1 switches to the dedicated L1 Runtime workbench tab and refreshes L1 telemetry.
func (s *Store) JumpToL1() {
	s.JumpToL1Section("l1-pacer", "L1 Deep Link")
}

// JumpToL1Section switches to TabL1, spotlights section ("l1-pacer"|"l1-wake"|"l1-hit"|"l1-motion"|"l1-bindings"),
// and records cross-pane back navigation context.
func (s *Store) JumpToL1Section(section, sourceLabel string) {
	if s == nil {
		return
	}
	if sourceLabel == "" {
		sourceLabel = "DevTools"
	}
	s.setJumpFocus(TabL1, "", section, sourceLabel)
	s.ActiveTab.Set(TabL1)
	_ = s.RefreshL1()
}

// JumpToAtlas switches to TabPerf/Atlas sub-view with cross-pane spotlight context.
func (s *Store) JumpToAtlas(sourceLabel string) {
	if s == nil {
		return
	}
	if sourceLabel == "" {
		sourceLabel = "Perf"
	}
	s.setJumpFocus(TabPerf, "atlas", "atlas-panel", sourceLabel)
	if s.PerfSubView != nil {
		s.PerfSubView.Set("atlas")
	}
	s.ActiveTab.Set(TabPerf)
	s.bump()
}

// JumpToControlsAudit switches to TabControls and spotlights the Layout Audit card.
func (s *Store) JumpToControlsAudit(sourceLabel string) {
	if s == nil {
		return
	}
	if sourceLabel == "" {
		sourceLabel = "Controls"
	}
	s.setJumpFocus(TabControls, "", "controls-audit", sourceLabel)
	s.ActiveTab.Set(TabControls)
	_ = s.RefreshControls()
}

func (s *Store) setJumpFocus(tab TabID, subView, targetKey, sourceLabel string) {
	if s == nil || s.JumpFocus == nil {
		return
	}
	curTab := s.ActiveTab.Peek()
	curSub := ""
	if curTab == TabPerf && s.PerfSubView != nil {
		curSub = s.PerfSubView.Peek()
	}
	// Preserve existing origin when bouncing within or refining the same destination,
	// unless switching from a genuinely different pane/sub-view.
	backTab := curTab
	backSub := curSub
	prev := s.JumpFocus.Peek()
	if curTab == tab && curSub == subView {
		if prev.BackTab == "" {
			return
		}
		backTab = prev.BackTab
		backSub = prev.BackSubView
	}
	s.JumpFocus.Set(JumpFocus{
		Tab:         tab,
		SubView:     subView,
		TargetKey:   targetKey,
		SourceLabel: sourceLabel,
		BackTab:     backTab,
		BackSubView: backSub,
		Rev:         prev.Rev + 1,
	})
}

// ClearJumpFocus dismisses the active cross-pane highlight/back banner.
func (s *Store) ClearJumpFocus() {
	if s == nil || s.JumpFocus == nil {
		return
	}
	cur := s.JumpFocus.Peek()
	if cur.TargetKey != "" || cur.SourceLabel != "" {
		s.JumpFocus.Set(JumpFocus{Rev: cur.Rev})
	}
}

// JumpBack returns to the pane recorded before the latest cross-pane jump.
func (s *Store) JumpBack() {
	if s == nil || s.JumpFocus == nil {
		return
	}
	cur := s.JumpFocus.Peek()
	if cur.BackTab == "" {
		s.ClearJumpFocus()
		return
	}
	backTab := cur.BackTab
	backSub := cur.BackSubView
	s.JumpFocus.Set(JumpFocus{Rev: cur.Rev})
	if backTab == TabPerf && backSub != "" && s.PerfSubView != nil {
		s.PerfSubView.Set(backSub)
	}
	s.ActiveTab.Set(backTab)
	s.bump()
}

// ExitScrub restores normal live frame rendering cleanly from any DevTools pane.
func (s *Store) ExitScrub() {
	if s == nil {
		return
	}
	if s.ScrubMaxPrim.Peek() < 0 && s.ScrubMaxBatch.Peek() < 0 {
		return
	}
	s.SetScrubLimit(-1, -1)
	s.bump()
}

// CopyText copies text via the host clipboard hook or devtools fallback and sets a status toast.
func (s *Store) CopyText(text, toast string) {
	if s == nil {
		return
	}
	if s.OnCopyText != nil && text != "" {
		s.OnCopyText(text)
	} else if text != "" {
		devCopyClipboard(text)
	}
	if toast != "" && s.ToastMessage != nil {
		s.ToastMessage.Set(toast)
	}
}

// ClearToast dismisses the current status toast banner.
func (s *Store) ClearToast() {
	if s != nil && s.ToastMessage != nil && s.ToastMessage.Peek() != "" {
		s.ToastMessage.Set("")
	}
}

// ExportPerfTraceJSON serializes buffered frames (or active selection slice), jank bundles,
// and L1/capture summaries into formatted JSON, copies it to clipboard, and shows a toast.
func (s *Store) ExportPerfTraceJSON() (string, error) {
	if s == nil {
		return "", fmt.Errorf("store is nil")
	}
	s.mu.RLock()
	frames := make([]probe.FrameRecord, len(s.Frames))
	copy(frames, s.Frames)
	janks := s.JankBundle
	if len(s.JankBundle.Frames) > 0 {
		janks.Frames = make([]ctl.JankFrameEntry, len(s.JankBundle.Frames))
		copy(janks.Frames, s.JankBundle.Frames)
	}
	caps := make([]ctl.FrameCaptureSummary, len(s.Captures))
	copy(caps, s.Captures)
	activeCap := s.ActiveCapture
	l1 := s.L1State
	atlas := s.Atlas
	s.mu.RUnlock()

	sliceLabel := "all"
	exportFrames := frames
	if s.TimelineSelection != nil {
		sel := s.TimelineSelection.Peek().Normalized(len(frames))
		if sel.Active {
			exportFrames = frames[sel.Start : sel.End+1]
			sliceLabel = fmt.Sprintf("%d..%d", sel.Start+1, sel.End+1)
		}
	}

	payloadStruct := struct {
		ExportedAt    string                    `json:"exported_at"`
		Slice         string                    `json:"slice"`
		FrameCount    int                       `json:"frame_count"`
		Frames        []probe.FrameRecord       `json:"frames"`
		JankBundle    ctl.JankBundleResult      `json:"jank_bundle"`
		Captures      []ctl.FrameCaptureSummary `json:"captures,omitempty"`
		ActiveCapture ctl.FrameCaptureSummary   `json:"active_capture,omitempty"`
		L1State       ctl.L1StateResult         `json:"l1_state,omitempty"`
		Atlas         AtlasSnapshot             `json:"atlas,omitempty"`
	}{
		ExportedAt:    time.Now().UTC().Format(time.RFC3339),
		Slice:         sliceLabel,
		FrameCount:    len(exportFrames),
		Frames:        exportFrames,
		JankBundle:    janks,
		Captures:      caps,
		ActiveCapture: activeCap,
		L1State:       l1,
		Atlas:         atlas,
	}
	raw, err := json.MarshalIndent(payloadStruct, "", "  ")
	if err != nil {
		return "", err
	}
	text := string(raw)
	s.CopyText(text, fmt.Sprintf("Copied Perf JSON (%d frames [%s], %d janks · %.1f KB)",
		len(exportFrames), sliceLabel, len(janks.Frames), float64(len(raw))/1024.0))
	return text, nil
}

// ExportCaptureJSON dumps detailed primitives/layers/batches for captureID (or ActiveCapture),
// copies JSON to clipboard, and shows a confirmation toast.
func (s *Store) ExportCaptureJSON(captureID uint64) (string, error) {
	if s == nil {
		return "", fmt.Errorf("store is nil")
	}
	cli := s.getClient()
	var dump ctl.FrameCaptureDump
	gotDump := false
	if cli != nil {
		cmd := ctl.CmdFrameCapture + " dump"
		if captureID != 0 {
			cmd = fmt.Sprintf("%s dump %d", ctl.CmdFrameCapture, captureID)
		}
		if err := cli.DoJSON(cmd, &dump); err == nil && (dump.Summary.CaptureID != 0 || len(dump.Primitives) > 0) {
			gotDump = true
		}
	}
	if !gotDump {
		s.mu.RLock()
		sum := s.ActiveCapture
		if captureID != 0 {
			for _, cp := range s.Captures {
				if cp.CaptureID == captureID {
					sum = cp
					break
				}
			}
		}
		s.mu.RUnlock()
		dump = ctl.FrameCaptureDump{
			Summary:     sum,
			Primitives:  []ctl.PixelPrimHit{},
			Layers:      sum.Layers,
			Batches:     sum.Batches,
			DamageRects: sum.DamageRects,
		}
	}
	raw, err := json.MarshalIndent(dump, "", "  ")
	if err != nil {
		return "", err
	}
	text := string(raw)
	s.CopyText(text, fmt.Sprintf("Copied Cap #%d JSON (%d prims, %d batches · %.1f KB)",
		dump.Summary.CaptureID, len(dump.Primitives), len(dump.Batches), float64(len(raw))/1024.0))
	return text, nil
}

// SyncTimelineViewport updates TimelineViewport and mirrors integer PerfZoomWindow /
// PerfPanOffset state so keyboard, button, wheel, and minimap controls stay in sync.
func (s *Store) SyncTimelineViewport(vp control.TimelineViewport) {
	if s == nil {
		return
	}
	s.mu.RLock()
	total := len(s.Frames)
	s.mu.RUnlock()
	clamped := vp.Clamp(total, 8, float64(max(total, 8)))
	if s.TimelineViewport != nil {
		s.TimelineViewport.Set(clamped)
	}
	if s.PerfZoomWindow != nil {
		s.PerfZoomWindow.Set(max(int(clamped.Span+0.5), 1))
	}
	if s.PerfPanOffset != nil {
		off := max(total-int(clamped.Start+clamped.Span+0.5), 0)
		if clamped.FollowLive {
			off = 0
		}
		s.PerfPanOffset.Set(off)
	}
}

// CenterTimelineOnFrame pans (and if needed preserves zoom) so sampleIdx sits in view.
func (s *Store) CenterTimelineOnFrame(frameIdx int) {
	if s == nil || frameIdx < 0 {
		return
	}
	s.mu.RLock()
	total := len(s.Frames)
	s.mu.RUnlock()
	if total <= 0 {
		return
	}
	cur := control.TimelineViewport{Span: 120, FollowLive: true}
	if s.TimelineViewport != nil {
		cur = s.TimelineViewport.Peek()
	}
	s.SyncTimelineViewport(cur.CenterOn(frameIdx, total, 8, float64(max(total, 8))))
}

// JumpToJank switches to TabPerf, selects seq in the inline Jank Inspector,
// highlights its matching frame on TimelineChart, and centers the viewport on it.
func (s *Store) JumpToJank(seq uint64) {
	if s == nil {
		return
	}
	s.ActiveTab.Set(TabPerf)
	if seq == 0 {
		s.mu.RLock()
		if n := len(s.JankBundle.Frames); n > 0 {
			seq = s.JankBundle.Frames[n-1].Seq
		}
		s.mu.RUnlock()
	}
	if seq != 0 {
		s.SelectJank(seq)
	}
	s.bump()
}

// JumpToLayer switches into the X-Ray / L0 view focused on layerID.
func (s *Store) JumpToLayer(layerID uint32) {
	s.setJumpFocus(TabElements, "", fmt.Sprintf("layer:%d", layerID), fmt.Sprintf("Layer #%d", layerID))
	s.SelectedLayerID.Set(layerID)
	s.ActiveLens.Set(LensL0)
	s.ActiveTab.Set(TabElements)
}

// JumpToCapture switches to Perf & X-Ray Scrubber inspecting captureID (resetting scrub limits).
func (s *Store) JumpToCapture(captureID uint64) {
	s.setJumpFocus(TabPerf, "scrubber", fmt.Sprintf("cap:%d", captureID), fmt.Sprintf("Capture #%d", captureID))
	if s.PerfSubView != nil {
		s.PerfSubView.Set("scrubber")
	}
	s.ActiveTab.Set(TabPerf)
	s.mu.Lock()
	found := -1
	for i, capSum := range s.Captures {
		if capSum.CaptureID == captureID {
			found = i
			s.ActiveCapture = capSum
			break
		}
	}
	s.mu.Unlock()
	if found >= 0 {
		s.SelectedCaptureIdx.Set(found)
		s.SetScrubLimit(-1, -1)
	} else {
		_ = s.RefreshPerf()
	}
	s.bump()
}

// JumpToPixel queries explain-pixel for (x, y) and switches to Perf & X-Ray Pixel sub-view.
func (s *Store) JumpToPixel(x, y int) error {
	s.setJumpFocus(TabPerf, "pixel", fmt.Sprintf("pixel:%d:%d", x, y), fmt.Sprintf("Pixel (%d,%d)", x, y))
	if s.PerfSubView != nil {
		s.PerfSubView.Set("pixel")
	}
	s.ActiveTab.Set(TabPerf)
	var res ctl.ExplainPixelResult
	var rpcErr error
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		if err := cli.DoJSON(fmt.Sprintf("%s %d %d", ctl.CmdExplainPixel, x, y), &res); err != nil {
			s.setErrData(err)
			rpcErr = err
			return
		}
		s.mu.Lock()
		s.PixelExplain = res
		s.mu.Unlock()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// SetScrubLimit updates the active Process A X-Ray primitive/batch draw limit (-1 = full frame).
func (s *Store) SetScrubLimit(maxPrim, maxBatch int) {
	s.ScrubMaxPrim.Set(maxPrim)
	s.ScrubMaxBatch.Set(maxBatch)
	s.mu.RLock()
	capID := s.ActiveCapture.CaptureID
	s.mu.RUnlock()
	if s.OnScrubChange != nil {
		s.OnScrubChange(capID, maxPrim, maxBatch)
	}
}

// TogglePicker toggles live canvas element pick mode.
func (s *Store) TogglePicker() {
	s.SetPickerActive(!s.PickerActive.Peek())
}

// SetPickerActive sets canvas element pick mode and notifies listeners.
func (s *Store) SetPickerActive(active bool) {
	if s.PickerActive.Peek() == active {
		return
	}
	s.PickerActive.Set(active)
	if !active {
		s.HoverNode(0)
	}
	if s.OnPickToggle != nil {
		s.OnPickToggle(active)
	}
}

// TogglePinnedFlex pins or unpins nodeID's Chrome-style flex layout overlay on the canvas.
func (s *Store) TogglePinnedFlex(nodeID uint64) bool {
	if s == nil || nodeID == 0 {
		return false
	}
	s.mu.Lock()
	if s.PinnedFlexIDs == nil {
		s.PinnedFlexIDs = make(map[uint64]struct{})
	}
	var pinned bool
	if _, ok := s.PinnedFlexIDs[nodeID]; ok {
		delete(s.PinnedFlexIDs, nodeID)
		pinned = false
	} else {
		s.PinnedFlexIDs[nodeID] = struct{}{}
		pinned = true
	}
	s.mu.Unlock()
	if s.PinnedFlexRev != nil {
		s.PinnedFlexRev.Set(s.PinnedFlexRev.Peek() + 1)
	}
	if s.OnOverlayPinsChange != nil {
		s.OnOverlayPinsChange()
	}
	s.bump()
	return pinned
}

// IsFlexPinned reports whether nodeID currently has a pinned flex canvas overlay.
func (s *Store) IsFlexPinned(nodeID uint64) bool {
	if s == nil || nodeID == 0 {
		return false
	}
	s.mu.RLock()
	_, ok := s.PinnedFlexIDs[nodeID]
	s.mu.RUnlock()
	return ok
}

// PinnedFlexCount returns the number of currently pinned flex overlays without allocating.
func (s *Store) PinnedFlexCount() int {
	if s == nil {
		return 0
	}
	s.mu.RLock()
	n := len(s.PinnedFlexIDs)
	s.mu.RUnlock()
	return n
}

// PinnedFlexSnapshot returns a deterministically sorted slice of pinned flex container node IDs.
func (s *Store) PinnedFlexSnapshot() []uint64 {
	if s == nil {
		return nil
	}
	s.mu.RLock()
	n := len(s.PinnedFlexIDs)
	if n == 0 {
		s.mu.RUnlock()
		return nil
	}
	out := make([]uint64, 0, n)
	for id := range s.PinnedFlexIDs {
		out = append(out, id)
	}
	s.mu.RUnlock()
	slices.Sort(out)
	return out
}

// ClearPinnedFlex removes all pinned flex layout overlays.
func (s *Store) ClearPinnedFlex() {
	if s == nil {
		return
	}
	s.mu.Lock()
	had := len(s.PinnedFlexIDs) > 0
	clear(s.PinnedFlexIDs)
	s.mu.Unlock()
	if !had {
		return
	}
	if s.PinnedFlexRev != nil {
		s.PinnedFlexRev.Set(s.PinnedFlexRev.Peek() + 1)
	}
	if s.OnOverlayPinsChange != nil {
		s.OnOverlayPinsChange()
	}
	s.bump()
}

// SetShowAuditOverlay toggles explicit canvas audit boundary outlines.
func (s *Store) SetShowAuditOverlay(on bool) {
	if s == nil || s.ShowAuditOverlay == nil || s.ShowAuditOverlay.Peek() == on {
		return
	}
	s.ShowAuditOverlay.Set(on)
	if s.OnOverlayPinsChange != nil {
		s.OnOverlayPinsChange()
	}
	s.bump()
}

// RequestMount asks the host MountManager to switch mount mode / placement.
func (s *Store) RequestMount(cfg ctl.MountConfig) error {
	s.Mount.Set(cfg)
	if s.OnMountRequest != nil {
		s.OnMountRequest(cfg)
	}
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	b, err := json.Marshal(cfg)
	if err != nil {
		return err
	}
	var actual ctl.MountConfig
	if err := cli.DoJSON(ctl.CmdDevMount+" set "+string(b), &actual); err != nil {
		s.setErr(err)
		return err
	}
	if actual.Mode != "" {
		s.Mount.Set(actual)
	}
	return nil
}

// RefreshForTab refreshes only the telemetry required by tab.
// When RunAsync is configured, the refresh executes off the main thread.
func (s *Store) RefreshForTab(tab TabID) error {
	var (
		nextIdx   int
		updateIdx bool
		rpcErr    error
	)
	s.Dispatch(func() {
		nextIdx, updateIdx, rpcErr = s.refreshForTabData(tab)
	}, func() {
		if updateIdx {
			s.SelectedCaptureIdx.Set(nextIdx)
		}
		s.bump()
	})
	return rpcErr
}

// RefreshForTabSync synchronously refreshes only the telemetry required by tab.
// Intended for background worker goroutines and CLI/test callers.
func (s *Store) RefreshForTabSync(tab TabID) error {
	nextIdx, updateIdx, err := s.refreshForTabData(tab)
	if updateIdx {
		s.SelectedCaptureIdx.Set(nextIdx)
	}
	s.bump()
	return err
}

func (s *Store) refreshForTabData(tab TabID) (nextIdx int, updateIdx bool, err error) {
	cli := s.getClient()
	if cli == nil {
		return 0, false, nil
	}
	switch tab {
	case TabL1:
		err = s.refreshL1Data()
	case TabPerf:
		nextIdx, updateIdx, err = s.refreshPerfData()
	case TabControls:
		if cerr := s.refreshControlsData(); cerr != nil && err == nil {
			err = cerr
		}
		if aerr := s.refreshAuditsData(); aerr != nil && err == nil {
			err = aerr
		}
		if verr := s.refreshVaultData(); verr != nil && err == nil {
			err = verr
		}
	case TabVault:
		if verr := s.refreshVaultData(); verr != nil {
			err = verr
		}
		_ = s.refreshTokensData()
	default: // TabElements
		includeOverrides := s.shouldFetchOverrides()
		if terr := s.refreshTreeData(includeOverrides); terr != nil {
			err = terr
		}
		if lerr := s.refreshAuditLayoutData(); lerr != nil && err == nil {
			err = lerr
		}
	}
	s.mu.Lock()
	s.LastSync = time.Now()
	s.mu.Unlock()
	return nextIdx, updateIdx, err
}

func (s *Store) shouldFetchOverrides() bool {
	sel := s.SelectedNodeID.Peek()
	s.mu.RLock()
	defer s.mu.RUnlock()
	if len(s.Overrides.Active) > 0 {
		return true
	}
	if sel != 0 {
		for _, p := range s.Overrides.Active {
			if p.NodeID == sel {
				return true
			}
		}
	}
	return false
}

// RefreshAll pulls capabilities, tree, audits, perf, controls, and vault state on demand.
// When RunAsync is configured, work executes off the main thread; explicit synchronous
// callers can use RefreshAllSync or leave RunAsync nil.
func (s *Store) RefreshAll() {
	var nextIdx int
	var updateIdx bool
	s.Dispatch(func() {
		nextIdx, updateIdx = s.refreshAllData()
	}, func() {
		if updateIdx {
			s.SelectedCaptureIdx.Set(nextIdx)
		}
		s.bump()
	})
}

// RefreshAllSync synchronously pulls all Store telemetry. Never call on Process A's main thread.
func (s *Store) RefreshAllSync() {
	nextIdx, updateIdx := s.refreshAllData()
	if updateIdx {
		s.SelectedCaptureIdx.Set(nextIdx)
	}
	s.bump()
}

func (s *Store) refreshAllData() (nextIdx int, updateIdx bool) {
	cli := s.getClient()
	if cli == nil {
		return 0, false
	}
	if caps, err := cli.Capabilities(); err == nil {
		s.mu.Lock()
		s.Capabilities = caps
		s.mu.Unlock()
	}
	_ = s.refreshTreeData(true)
	_ = s.refreshL1Data()
	_ = s.refreshAuditsData()
	nextIdx, updateIdx, _ = s.refreshPerfData()
	_ = s.refreshControlsData()
	_ = s.refreshVaultData()
	s.mu.Lock()
	s.LastSync = time.Now()
	s.mu.Unlock()
	return nextIdx, updateIdx
}

// RefreshTree pulls the L2 DevNodeInfo tree snapshot and active node overrides.
func (s *Store) RefreshTree() error {
	var rpcErr error
	s.Dispatch(func() {
		rpcErr = s.refreshTreeData(true)
	}, func() {
		s.bump()
	})
	return rpcErr
}

// RefreshTreeSync synchronously pulls the L2 DevNodeInfo tree snapshot.
func (s *Store) RefreshTreeSync() error {
	err := s.refreshTreeData(s.shouldFetchOverrides())
	s.bump()
	return err
}

func (s *Store) refreshTreeData(includeOverrides bool) error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var nodes []ui.DevNodeInfo
	if err := cli.DoJSON("tree", &nodes); err != nil {
		s.setErrData(err)
		return err
	}
	byID := make(map[uint64]ui.DevNodeInfo, len(nodes))
	children := make(map[uint64][]uint64, len(nodes)/2)
	var roots []uint64
	for _, n := range nodes {
		id := uint64(n.ID)
		byID[id] = n
		if n.Parent == 0 {
			roots = append(roots, id)
		} else {
			pid := uint64(n.Parent)
			children[pid] = append(children[pid], id)
		}
	}
	var ov ctl.NodeOverrideResult
	if includeOverrides {
		_ = cli.DoJSON(ctl.CmdNodeOverride+" get", &ov)
	}

	s.mu.Lock()
	s.Nodes = nodes
	s.NodeByID = byID
	s.NodeChildren = children
	s.RootIDs = roots
	if includeOverrides {
		s.Overrides = ov
	}
	s.LastError = ""
	s.LastSync = time.Now()
	s.mu.Unlock()
	return nil
}

// RefreshAudits pulls audit-layout and audit-idle telemetry.
func (s *Store) RefreshAudits() error {
	var rpcErr error
	s.Dispatch(func() {
		rpcErr = s.refreshAuditsData()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// RefreshAuditLayoutSync synchronously pulls only audit-layout telemetry.
func (s *Store) RefreshAuditLayoutSync() error {
	err := s.refreshAuditLayoutData()
	s.bump()
	return err
}

func (s *Store) refreshAuditLayoutData() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var layoutRes ctl.AuditLayoutResult
	if err := cli.DoJSON(ctl.CmdAuditLayout, &layoutRes); err != nil {
		s.setErrData(err)
		return err
	}
	s.mu.Lock()
	s.AuditLayout = layoutRes
	s.mu.Unlock()
	return nil
}

func (s *Store) refreshAuditsData() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var layoutRes ctl.AuditLayoutResult
	if err := cli.DoJSON(ctl.CmdAuditLayout, &layoutRes); err != nil {
		s.setErrData(err)
		return err
	}
	var idleRes ctl.AuditIdleResult
	_ = cli.DoJSON(ctl.CmdAuditIdle, &idleRes)

	s.mu.Lock()
	s.AuditLayout = layoutRes
	s.AuditIdle = idleRes
	s.mu.Unlock()
	return nil
}

// RefreshPerf pulls recent probe frames, jank bundle, and Process A FramePlan captures.
func (s *Store) RefreshPerf() error {
	var (
		nextIdx   int
		updateIdx bool
		rpcErr    error
	)
	s.Dispatch(func() {
		nextIdx, updateIdx, rpcErr = s.refreshPerfData()
	}, func() {
		if updateIdx {
			s.SelectedCaptureIdx.Set(nextIdx)
		}
		s.bump()
	})
	return rpcErr
}

// RefreshPerfSync synchronously pulls perf telemetry.
func (s *Store) RefreshPerfSync() error {
	nextIdx, updateIdx, err := s.refreshPerfData()
	if updateIdx {
		s.SelectedCaptureIdx.Set(nextIdx)
	}
	s.bump()
	return err
}

// HasL1State reports safely whether L1State has been populated at least once.
func (s *Store) HasL1State() bool {
	if s == nil {
		return false
	}
	s.mu.RLock()
	has := s.L1State.TimestampNS != 0 || s.L1State.Surface.FrameSeq != 0
	s.mu.RUnlock()
	return has
}

// RefreshL1 pulls the live L1 Surface/Pacer/Motion/Bindings/Hit/Probe/Scene state snapshot.
func (s *Store) RefreshL1() error {
	var rpcErr error
	s.Dispatch(func() {
		rpcErr = s.refreshL1Data()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// RefreshL1Sync synchronously pulls L1 state telemetry.
func (s *Store) RefreshL1Sync() error {
	err := s.refreshL1Data()
	s.bump()
	return err
}

func (s *Store) refreshL1Data() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var l1 ctl.L1StateResult
	if err := cli.DoJSON(ctl.CmdL1State, &l1); err != nil {
		return err
	}
	s.mu.Lock()
	s.L1State = l1
	s.mu.Unlock()
	return nil
}

// SelectJank selects a JankFrameEntry by sequence number and highlights its matching
// frame in the timeline window if still present.
func (s *Store) SelectJank(seq uint64) {
	if s == nil {
		return
	}
	if s.SelectedJankSeq != nil {
		s.SelectedJankSeq.Set(seq)
	}
	if seq != 0 {
		s.mu.RLock()
		matchIdx := -1
		for i, fr := range s.Frames {
			if fr.Seq == seq {
				matchIdx = i
				break
			}
		}
		s.mu.RUnlock()
		if matchIdx >= 0 {
			if s.SelectedPerfFrame != nil {
				s.SelectedPerfFrame.Set(matchIdx)
			}
			s.CenterTimelineOnFrame(matchIdx)
		}
	}
	s.bump()
}

// ClearPerf clears accumulated frames and jank entries from the live profiler window.
func (s *Store) ClearPerf() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.Frames = nil
	s.JankBundle.Frames = nil
	s.mu.Unlock()
	if s.SelectedPerfFrame != nil {
		s.SelectedPerfFrame.Set(-1)
	}
	if s.SelectedJankSeq != nil {
		s.SelectedJankSeq.Set(0)
	}
	if s.PerfPanOffset != nil {
		s.PerfPanOffset.Set(0)
	}
	if s.TimelineViewport != nil {
		s.TimelineViewport.Set(control.TimelineViewport{Span: 120, FollowLive: true})
	}
	s.bump()
}

const maxPerfFrameWindow = 2048
const maxJankEntryHistory = 64

func mergeRollingFrames(existing, incoming []probe.FrameRecord, maxCap int) []probe.FrameRecord {
	if len(incoming) == 0 {
		return existing
	}
	if len(existing) == 0 {
		if maxCap > 0 && len(incoming) > maxCap {
			incoming = incoming[len(incoming)-maxCap:]
		}
		out := make([]probe.FrameRecord, len(incoming))
		copy(out, incoming)
		return out
	}
	// Reset history if sequence wrapped backwards (e.g., Process B restarted).
	lastExistingSeq := existing[len(existing)-1].Seq
	lastIncomingSeq := incoming[len(incoming)-1].Seq
	if lastExistingSeq != 0 && lastIncomingSeq != 0 && lastIncomingSeq < lastExistingSeq {
		if maxCap > 0 && len(incoming) > maxCap {
			incoming = incoming[len(incoming)-maxCap:]
		}
		out := make([]probe.FrameRecord, len(incoming))
		copy(out, incoming)
		return out
	}

	out := make([]probe.FrameRecord, 0, min(len(existing)+len(incoming), maxCap+16))
	idxBySeq := make(map[uint64]int, len(existing))
	for _, fr := range existing {
		if fr.Seq != 0 {
			idxBySeq[fr.Seq] = len(out)
		}
		out = append(out, fr)
	}
	for _, fr := range incoming {
		if fr.Seq != 0 {
			if pos, ok := idxBySeq[fr.Seq]; ok {
				out[pos] = fr
				continue
			}
			idxBySeq[fr.Seq] = len(out)
		} else {
			// Skip exact duplicate zero-seq records when unchanged.
			dup := false
			for _, prev := range existing {
				if prev.Seq == 0 && prev.Frame == fr.Frame && prev.Timestamp == fr.Timestamp {
					dup = true
					break
				}
			}
			if dup {
				continue
			}
		}
		out = append(out, fr)
	}
	if maxCap > 0 && len(out) > maxCap {
		out = out[len(out)-maxCap:]
	}
	return out
}

func mergeRollingJank(existing, incoming ctl.JankBundleResult, maxCap int) ctl.JankBundleResult {
	res := existing
	if incoming.ThresholdMS > 0 {
		res.ThresholdMS = incoming.ThresholdMS
	}
	if len(incoming.Frames) == 0 {
		return res
	}
	out := make([]ctl.JankFrameEntry, 0, len(existing.Frames)+len(incoming.Frames))
	idxBySeq := make(map[uint64]int, len(existing.Frames))
	for _, jf := range existing.Frames {
		if jf.Seq != 0 {
			idxBySeq[jf.Seq] = len(out)
		}
		out = append(out, jf)
	}
	for _, jf := range incoming.Frames {
		if jf.Seq != 0 {
			if pos, ok := idxBySeq[jf.Seq]; ok {
				// Preserve non-empty local annotations if incoming omitted them.
				if len(jf.DirtyScopes) == 0 {
					jf.DirtyScopes = out[pos].DirtyScopes
				}
				if jf.CaptureID == 0 {
					jf.CaptureID = out[pos].CaptureID
				}
				out[pos] = jf
				continue
			}
			idxBySeq[jf.Seq] = len(out)
		}
		out = append(out, jf)
	}
	if maxCap > 0 && len(out) > maxCap {
		out = out[len(out)-maxCap:]
	}
	res.Frames = out
	return res
}

func (s *Store) refreshPerfData() (nextIdx int, updateIdx bool, err error) {
	cli := s.getClient()
	if cli == nil {
		return 0, false, nil
	}
	recording := s.PerfRecording == nil || s.PerfRecording.Peek()

	var frames []probe.FrameRecord
	var jank ctl.JankBundleResult
	if recording {
		_ = cli.DoJSON("frames 0", &frames)
		_ = cli.DoJSON(ctl.CmdJankBundle+" 16", &jank)
	}

	var captures []ctl.FrameCaptureSummary
	_ = cli.DoJSON(ctl.CmdFrameCapture+" list", &captures)

	s.mu.Lock()
	if recording {
		s.Frames = mergeRollingFrames(s.Frames, frames, maxPerfFrameWindow)
		s.JankBundle = mergeRollingJank(s.JankBundle, jank, maxJankEntryHistory)
	}
	s.Captures = captures
	if len(captures) > 0 {
		idx := s.SelectedCaptureIdx.Peek()
		if idx < 0 || idx >= len(captures) {
			idx = len(captures) - 1
			nextIdx = idx
			updateIdx = true
		}
		s.ActiveCapture = captures[idx]
	} else {
		if s.SelectedCaptureIdx.Peek() != -1 {
			nextIdx = -1
			updateIdx = true
		}
		s.ActiveCapture = ctl.FrameCaptureSummary{}
	}
	s.mu.Unlock()
	return nextIdx, updateIdx, nil
}

// CaptureFrameNow requests a single zero-cost Process A FramePlan snapshot and selects it.
func (s *Store) CaptureFrameNow() error {
	var (
		capSum    ctl.FrameCaptureSummary
		nextIdx   int
		updateIdx bool
		rpcErr    error
	)
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		if err := cli.DoJSON(ctl.CmdFrameCapture+" now", &capSum); err != nil {
			s.setErrData(err)
			rpcErr = err
			return
		}
		nextIdx, updateIdx, _ = s.refreshPerfData()
	}, func() {
		if rpcErr != nil {
			s.bump()
			return
		}
		if updateIdx {
			s.SelectedCaptureIdx.Set(nextIdx)
		}
		if capSum.CaptureID != 0 {
			s.JumpToCapture(capSum.CaptureID)
		} else {
			s.bump()
		}
	})
	return rpcErr
}

// RefreshControls pulls Env overrides, Motion clock, Overlay mask, explain-input, and tokens.
func (s *Store) RefreshControls() error {
	var rpcErr error
	s.Dispatch(func() {
		rpcErr = s.refreshControlsData()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// RefreshControlsSync synchronously pulls Controls telemetry.
func (s *Store) RefreshControlsSync() error {
	err := s.refreshControlsData()
	s.bump()
	return err
}

func (s *Store) refreshControlsData() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var env EnvState
	_ = cli.DoJSON("env get", &env)

	var mot engine.MotionClockState
	_ = cli.DoJSON("motion get", &mot)

	var ov struct {
		Overlay string `json:"overlay"`
	}
	_ = cli.DoJSON("overlay get", &ov)

	var inputs ctl.ExplainInputResult
	_ = cli.DoJSON(ctl.CmdExplainInput+" 16", &inputs)

	var toks TokenState
	_ = cli.DoJSON("token list", &toks)

	s.mu.Lock()
	s.Env = env
	s.Motion = mot
	if ov.Overlay != "" {
		s.OverlayMask = ov.Overlay
	}
	s.Inputs = inputs
	s.Tokens = toks
	s.mu.Unlock()
	return nil
}

func (s *Store) refreshTokensData() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var toks TokenState
	if err := cli.DoJSON("token list", &toks); err != nil {
		return err
	}
	s.mu.Lock()
	s.Tokens = toks
	s.mu.Unlock()
	return nil
}

// RefreshVault pulls persisted Session State Vault keys.
func (s *Store) RefreshVault() error {
	var rpcErr error
	s.Dispatch(func() {
		rpcErr = s.refreshVaultData()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// RefreshVaultSync synchronously pulls persisted Session State Vault keys.
func (s *Store) RefreshVaultSync() error {
	err := s.refreshVaultData()
	s.bump()
	return err
}

func (s *Store) refreshVaultData() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var v struct {
		Keys []string `json:"keys"`
	}
	if err := cli.DoJSON(ctl.CmdVault+" list", &v); err != nil {
		return err
	}
	s.mu.Lock()
	s.VaultKeys = v.Keys
	s.mu.Unlock()
	return nil
}

// ApplyNodeOverride sends a non-destructive NodeOverridePatch to Process B and refreshes.
func (s *Store) ApplyNodeOverride(patch ctl.NodeOverridePatch) error {
	b, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	var rpcErr error
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		var res ctl.NodeOverrideResult
		if err := cli.DoJSON(ctl.CmdNodeOverride+" set "+string(b), &res); err != nil {
			s.setErrData(err)
			rpcErr = err
			return
		}
		s.mu.Lock()
		s.Overrides = res
		s.mu.Unlock()
		_ = s.refreshTreeData(true)
	}, func() {
		s.bump()
	})
	return rpcErr
}

// ClearNodeOverride clears overrides for nodeID (0 clears all).
func (s *Store) ClearNodeOverride(nodeID uint64) error {
	var rpcErr error
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		cmd := ctl.CmdNodeOverride + " clear"
		if nodeID != 0 {
			cmd += " " + strconv.FormatUint(nodeID, 10)
		}
		var res ctl.NodeOverrideResult
		if err := cli.DoJSON(cmd, &res); err != nil {
			s.setErrData(err)
			rpcErr = err
			return
		}
		s.mu.Lock()
		s.Overrides = res
		s.mu.Unlock()
		_ = s.refreshTreeData(true)
	}, func() {
		s.bump()
	})
	return rpcErr
}

// SetEnv sends one key=value override to `env set` (e.g. "dark=true", "scale=2").
func (s *Store) SetEnv(kv string) error {
	var rpcErr error
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		if strings.TrimSpace(kv) == "reset" {
			var env EnvState
			if err := cli.DoJSON("env reset", &env); err == nil {
				s.mu.Lock()
				s.Env = env
				s.mu.Unlock()
			}
			_ = s.refreshControlsData()
			return
		}
		if err := cli.DoJSON("env set "+kv, nil); err != nil {
			s.setErrData(err)
			rpcErr = err
			return
		}
		_ = s.refreshControlsData()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// SetMotionScale adjusts the animation timescale factor in Process B.
func (s *Store) SetMotionScale(scale float64) error {
	var rpcErr error
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		if _, err := cli.Command(fmt.Sprintf("motion scale %.3f", scale)); err != nil {
			s.setErrData(err)
			rpcErr = err
			return
		}
		_ = s.refreshControlsData()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// ToggleMotionPause pauses or resumes surface motion clocks in Process B.
func (s *Store) ToggleMotionPause() error {
	s.mu.RLock()
	paused := s.Motion.Paused
	s.mu.RUnlock()
	sub := "pause"
	if paused {
		sub = "resume"
	}
	var rpcErr error
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		if _, err := cli.Command("motion " + sub); err != nil {
			s.setErrData(err)
			rpcErr = err
			return
		}
		_ = s.refreshControlsData()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// StepMotion advances paused animations by one frame (16.667ms).
func (s *Store) StepMotion() error {
	var rpcErr error
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		if _, err := cli.Command("motion step 16.667"); err != nil {
			s.setErrData(err)
			rpcErr = err
			return
		}
		_ = s.refreshControlsData()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// SetOverlayMask toggles a probe visual overlay mask ("off", "damage", "layout", "hits", "clips", "rebuilds", "all").
func (s *Store) SetOverlayMask(mode string) error {
	var rpcErr error
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		if _, err := cli.Command("overlay set " + mode); err != nil {
			s.setErrData(err)
			rpcErr = err
			return
		}
		_ = s.refreshControlsData()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// ApplyColorToken hot-patches a named DevColor token in Process B.
func (s *Store) ApplyColorToken(name, hex string) error {
	var rpcErr error
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		if _, err := cli.Command("token set " + name + " " + hex); err != nil {
			s.setErrData(err)
			rpcErr = err
		}
	}, func() {
		if rpcErr != nil {
			s.bump()
		}
	})
	return rpcErr
}

// ApplyFloatToken hot-patches a named DevFloat token in Process B.
func (s *Store) ApplyFloatToken(name string, val float32) error {
	var rpcErr error
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		if _, err := cli.Command(fmt.Sprintf("token set %s %g", name, val)); err != nil {
			s.setErrData(err)
			rpcErr = err
		}
	}, func() {
		if rpcErr != nil {
			s.bump()
		}
	})
	return rpcErr
}

// ClearVault clears persisted StateVault entries on Process A.
func (s *Store) ClearVault() error {
	var rpcErr error
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		if _, err := cli.Command(ctl.CmdVault + " clear"); err != nil {
			s.setErrData(err)
			rpcErr = err
			return
		}
		_ = s.refreshVaultData()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// UpdateAtlas stores an updated Process A GPU atlas occupancy snapshot into Store.
func (s *Store) UpdateAtlas(snap AtlasSnapshot) {
	s.mu.Lock()
	s.Atlas = snap
	s.mu.Unlock()
	s.bump()
}

// FindNodeForLayer locates the first L2 node matching layerID for L0->L2 navigation.
func (s *Store) FindNodeForLayer(layerID uint32) (uint64, bool) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, n := range s.Nodes {
		if n.LayerID == layerID {
			return uint64(n.ID), true
		}
	}
	return 0, false
}

// AncestorChain returns root-to-target DevNodeInfo path for breadcrumb display.
func (s *Store) AncestorChain(nodeID uint64) []ui.DevNodeInfo {
	s.mu.RLock()
	defer s.mu.RUnlock()
	var rev []ui.DevNodeInfo
	cur := nodeID
	for steps := 0; cur != 0 && steps < 64; steps++ {
		n, ok := s.NodeByID[cur]
		if !ok {
			break
		}
		rev = append(rev, n)
		cur = uint64(n.Parent)
	}
	out := make([]ui.DevNodeInfo, len(rev))
	for i := range rev {
		out[i] = rev[len(rev)-1-i]
	}
	return out
}

func (s *Store) setErrData(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	s.LastError = err.Error()
	s.mu.Unlock()
}

func (s *Store) setErr(err error) {
	if err == nil {
		return
	}
	s.setErrData(err)
	s.bump()
}
