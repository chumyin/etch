package devtools

import (
	"encoding/json"
	"fmt"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

// perfTabRenderer and rootViewRenderer decouple Shell, Elements, and Perf/X-Ray
// modules so each panel and host mount target compiles independently.
var (
	perfTabRenderer  func(c *ui.Ctx, st *Store)
	rootViewRenderer func(c *ui.Ctx, st *Store)
)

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
	TabPerf     TabID = "perf"
	TabControls TabID = "controls"
	TabVault    TabID = "vault"
)

// TreeLens switches the left inspector pane between L2 UI nodes and L0 layers/batches.
type TreeLens string

const (
	LensL2 TreeLens = "l2"
	LensL0 TreeLens = "l0"
)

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

// Store holds reactive DevTools workbench state decoupled from mount targets
// (MountInWindow, macOS MountAttachedPanel, or MountDetachedWindow) and talks
// exclusively through ctl.DevClient.
type Store struct {
	mu     sync.RWMutex
	client ctl.DevClient

	// Reactive signals driving surgical UI rebuilds.
	Rev                *ui.State[uint64]
	ActiveTab          *ui.State[TabID]
	ActiveLens         *ui.State[TreeLens]
	SelectedNodeID     *ui.State[uint64]
	HoveredNodeID      *ui.State[uint64]
	SelectedLayerID    *ui.State[uint32]
	SelectedCaptureIdx *ui.State[int]
	SelectedPerfFrame  *ui.State[int]
	PickerActive       *ui.State[bool]
	Mount              *ui.State[ctl.MountConfig]
	ScrubMaxPrim       *ui.State[int]
	ScrubMaxBatch      *ui.State[int]
	TreeFilter         *ui.State[string]

	// Host/compositor hooks triggered when user interacts inside DevTools.
	OnHoverNodeChange  func(node *ui.DevNodeInfo)
	OnSelectNodeChange func(node *ui.DevNodeInfo)
	OnPickToggle       func(active bool)
	OnMountRequest     func(cfg ctl.MountConfig)
	OnScrubChange      func(captureID uint64, maxPrim, maxBatch int)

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
		PickerActive:       ui.NewState(false),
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
	}
}

func (s *Store) bump() {
	if s != nil && s.Rev != nil {
		s.Rev.Set(s.Rev.Peek() + 1)
	}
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

// SelectNode marks nodeID active across Tree, Box Model, Live Edit, and highlight overlay.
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
	if cli := s.getClient(); cli != nil {
		if nodeID == 0 {
			_, _ = cli.Command("highlight off")
		} else {
			_, _ = cli.Command(fmt.Sprintf("highlight %d", nodeID))
		}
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

// JumpToLayer switches into the X-Ray / L0 view focused on layerID.
func (s *Store) JumpToLayer(layerID uint32) {
	s.SelectedLayerID.Set(layerID)
	s.ActiveLens.Set(LensL0)
	s.ActiveTab.Set(TabElements)
}

// JumpToCapture switches to Perf & X-Ray inspecting captureID (resetting scrub limits).
func (s *Store) JumpToCapture(captureID uint64) {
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

// JumpToPixel queries explain-pixel for (x, y) and switches to Perf & X-Ray.
func (s *Store) JumpToPixel(x, y int) error {
	s.ActiveTab.Set(TabPerf)
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var res ctl.ExplainPixelResult
	if err := cli.DoJSON(fmt.Sprintf("%s %d %d", ctl.CmdExplainPixel, x, y), &res); err != nil {
		s.setErr(err)
		return err
	}
	s.mu.Lock()
	s.PixelExplain = res
	s.mu.Unlock()
	s.bump()
	return nil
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

// RefreshAll pulls capabilities, tree, audits, perf, controls, and vault state on demand.
func (s *Store) RefreshAll() {
	cli := s.getClient()
	if cli == nil {
		return
	}
	if caps, err := cli.Capabilities(); err == nil {
		s.mu.Lock()
		s.Capabilities = caps
		s.mu.Unlock()
	}
	_ = s.RefreshTree()
	_ = s.RefreshAudits()
	_ = s.RefreshPerf()
	_ = s.RefreshControls()
	_ = s.RefreshVault()
	s.mu.Lock()
	s.LastSync = time.Now()
	s.mu.Unlock()
	s.bump()
}

// RefreshTree pulls the L2 DevNodeInfo tree snapshot and active node overrides.
func (s *Store) RefreshTree() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var nodes []ui.DevNodeInfo
	if err := cli.DoJSON("tree", &nodes); err != nil {
		s.setErr(err)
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
	_ = cli.DoJSON(ctl.CmdNodeOverride+" get", &ov)

	s.mu.Lock()
	s.Nodes = nodes
	s.NodeByID = byID
	s.NodeChildren = children
	s.RootIDs = roots
	s.Overrides = ov
	s.LastError = ""
	s.mu.Unlock()
	s.bump()
	return nil
}

// RefreshAudits pulls audit-layout and audit-idle telemetry.
func (s *Store) RefreshAudits() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var layoutRes ctl.AuditLayoutResult
	if err := cli.DoJSON(ctl.CmdAuditLayout, &layoutRes); err != nil {
		s.setErr(err)
		return err
	}
	var idleRes ctl.AuditIdleResult
	_ = cli.DoJSON(ctl.CmdAuditIdle, &idleRes)

	s.mu.Lock()
	s.AuditLayout = layoutRes
	s.AuditIdle = idleRes
	s.mu.Unlock()
	s.bump()
	return nil
}

// RefreshPerf pulls recent probe frames, jank bundle, and Process A FramePlan captures.
func (s *Store) RefreshPerf() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var frames []probe.FrameRecord
	_ = cli.DoJSON("frames 0", &frames)

	var jank ctl.JankBundleResult
	_ = cli.DoJSON(ctl.CmdJankBundle+" 16", &jank)

	var captures []ctl.FrameCaptureSummary
	_ = cli.DoJSON(ctl.CmdFrameCapture+" list", &captures)

	s.mu.Lock()
	s.Frames = frames
	s.JankBundle = jank
	s.Captures = captures
	if len(captures) > 0 {
		idx := s.SelectedCaptureIdx.Peek()
		if idx < 0 || idx >= len(captures) {
			idx = len(captures) - 1
			s.SelectedCaptureIdx.Set(idx)
		}
		s.ActiveCapture = captures[idx]
	} else {
		s.SelectedCaptureIdx.Set(-1)
		s.ActiveCapture = ctl.FrameCaptureSummary{}
	}
	s.mu.Unlock()
	s.bump()
	return nil
}

// CaptureFrameNow requests a single zero-cost Process A FramePlan snapshot and selects it.
func (s *Store) CaptureFrameNow() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var capSum ctl.FrameCaptureSummary
	if err := cli.DoJSON(ctl.CmdFrameCapture+" now", &capSum); err != nil {
		s.setErr(err)
		return err
	}
	_ = s.RefreshPerf()
	s.JumpToCapture(capSum.CaptureID)
	return nil
}

// RefreshControls pulls Env overrides, Motion clock, Overlay mask, explain-input, and tokens.
func (s *Store) RefreshControls() error {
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
	s.bump()
	return nil
}

// RefreshVault pulls persisted Session State Vault keys.
func (s *Store) RefreshVault() error {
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
	s.bump()
	return nil
}

// ApplyNodeOverride sends a non-destructive NodeOverridePatch to Process B and refreshes.
func (s *Store) ApplyNodeOverride(patch ctl.NodeOverridePatch) error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	b, err := json.Marshal(patch)
	if err != nil {
		return err
	}
	var res ctl.NodeOverrideResult
	if err := cli.DoJSON(ctl.CmdNodeOverride+" set "+string(b), &res); err != nil {
		s.setErr(err)
		return err
	}
	s.mu.Lock()
	s.Overrides = res
	s.mu.Unlock()
	_ = s.RefreshTree()
	return nil
}

// ClearNodeOverride clears overrides for nodeID (0 clears all).
func (s *Store) ClearNodeOverride(nodeID uint64) error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	cmd := ctl.CmdNodeOverride + " clear"
	if nodeID != 0 {
		cmd += " " + strconv.FormatUint(nodeID, 10)
	}
	var res ctl.NodeOverrideResult
	if err := cli.DoJSON(cmd, &res); err != nil {
		s.setErr(err)
		return err
	}
	s.mu.Lock()
	s.Overrides = res
	s.mu.Unlock()
	_ = s.RefreshTree()
	return nil
}

// SetEnv sends one key=value override to `env set` (e.g. "dark=true", "scale=2").
func (s *Store) SetEnv(kv string) error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	if strings.TrimSpace(kv) == "reset" {
		_ = cli.DoJSON("env reset", &s.Env)
		return s.RefreshControls()
	}
	if err := cli.DoJSON("env set "+kv, nil); err != nil {
		s.setErr(err)
		return err
	}
	return s.RefreshControls()
}

// SetMotionScale adjusts the animation timescale factor in Process B.
func (s *Store) SetMotionScale(scale float64) error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	if _, err := cli.Command(fmt.Sprintf("motion scale %.3f", scale)); err != nil {
		s.setErr(err)
		return err
	}
	return s.RefreshControls()
}

// ToggleMotionPause pauses or resumes surface motion clocks in Process B.
func (s *Store) ToggleMotionPause() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	s.mu.RLock()
	paused := s.Motion.Paused
	s.mu.RUnlock()
	sub := "pause"
	if paused {
		sub = "resume"
	}
	if _, err := cli.Command("motion " + sub); err != nil {
		s.setErr(err)
		return err
	}
	return s.RefreshControls()
}

// StepMotion advances paused animations by one frame (16.667ms).
func (s *Store) StepMotion() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	if _, err := cli.Command("motion step 16.667"); err != nil {
		s.setErr(err)
		return err
	}
	return s.RefreshControls()
}

// SetOverlayMask toggles a probe visual overlay mask ("off", "damage", "layout", "hits", "clips", "rebuilds", "all").
func (s *Store) SetOverlayMask(mode string) error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	if _, err := cli.Command("overlay set " + mode); err != nil {
		s.setErr(err)
		return err
	}
	return s.RefreshControls()
}

// ApplyColorToken hot-patches a named DevColor token in Process B.
func (s *Store) ApplyColorToken(name, hex string) error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	if _, err := cli.Command("token set " + name + " " + hex); err != nil {
		s.setErr(err)
		return err
	}
	return nil
}

// ApplyFloatToken hot-patches a named DevFloat token in Process B.
func (s *Store) ApplyFloatToken(name string, val float32) error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	if _, err := cli.Command(fmt.Sprintf("token set %s %g", name, val)); err != nil {
		s.setErr(err)
		return err
	}
	return nil
}

// ClearVault clears persisted StateVault entries on Process A.
func (s *Store) ClearVault() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	if _, err := cli.Command(ctl.CmdVault + " clear"); err != nil {
		s.setErr(err)
		return err
	}
	return s.RefreshVault()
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

func (s *Store) setErr(err error) {
	if err == nil {
		return
	}
	s.mu.Lock()
	s.LastError = err.Error()
	s.mu.Unlock()
	s.bump()
}
