package devtools

import (
	"fmt"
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
	RefreshMaskTasks       uint32 = 1 << 8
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
	CallsitesEnabled   *ui.State[bool]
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
	Tasks         ctl.TasksResult
	Warnings      ctl.DevWarningsResult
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
		CallsitesEnabled:   ui.NewState(false),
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

// SnapshotWarnings returns a thread-safe snapshot of the cached L2 diagnostics.
func (s *Store) SnapshotWarnings() ctl.DevWarningsResult {
	if s == nil {
		return ctl.DevWarningsResult{}
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	out := s.Warnings
	if len(s.Warnings.Warnings) > 0 {
		out.Warnings = append([]ctl.DevDiagnostic(nil), s.Warnings.Warnings...)
	}
	return out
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
	warnCount = len(s.AuditLayout.Issues) + s.Tasks.LeakSuspects + len(s.Warnings.Warnings)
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

// TasksForScope snapshots active and historical ui.Task records belonging to scopeID.
func (s *Store) TasksForScope(scopeID uint32) (active, history []ctl.TaskInfo) {
	if s == nil || scopeID == 0 {
		return nil, nil
	}
	s.mu.RLock()
	for _, ti := range s.Tasks.Active {
		if ti.ScopeID == scopeID {
			active = append(active, ti)
		}
	}
	for _, ti := range s.Tasks.History {
		if ti.ScopeID == scopeID {
			history = append(history, ti)
		}
	}
	s.mu.RUnlock()
	return active, history
}

// JumpToTasks switches to TabPerf/Tasks sub-view and refreshes task telemetry.
func (s *Store) JumpToTasks() {
	if s == nil {
		return
	}
	s.setJumpFocus(TabPerf, "tasks", "tasks-xray", "Tasks X-Ray")
	if s.PerfSubView != nil {
		s.PerfSubView.Set("tasks")
	}
	s.ActiveTab.Set(TabPerf)
	_ = s.RefreshTasks()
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
		if err := cli.DoJSON(fmt.Sprintf("%s %d %d", ctl.CmdPixel, x, y), &res); err != nil {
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
