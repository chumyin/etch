package ctl

import "github.com/ekesti/etch/rt/probe"

// Canonical DevTools control-plane command names shared by Tier 0 agents (etch ctl)
// and Tier 0.5 GUI (DevToolsView) across standalone Process B and --live Process A.
const (
	CmdCapabilities = "capabilities"
	CmdAudit        = "audit"
	CmdInput        = "input"
	CmdNode         = "node"
	CmdPixel        = "pixel"
	CmdXray         = "xray"
	CmdJank         = "jank"
	CmdVault        = "vault"
	CmdMount        = "mount"
	CmdL1           = "l1"
	CmdTasks        = "tasks"
	CmdCallsites    = "callsites"
	CmdWarnings     = "warnings"
	CmdFocus        = "focus"
	CmdDiag         = "diag"
	CmdProbe        = "probe"
	CmdSession      = "session"
	CmdScreenshot   = "screenshot"
	CmdChain        = "chain"
	CmdRule         = "rule"
	CmdComplete     = "complete"
)

// MountMode selects how the DevTools workbench is mounted.
type MountMode string

const (
	MountInWindow       MountMode = "in_window"
	MountAttachedPanel  MountMode = "attached_panel"
	MountDetachedWindow MountMode = "detached_window"
)

// MountConfig describes the desired or active DevTools mount placement.
type MountConfig struct {
	Mode   MountMode `json:"mode"`
	Edge   string    `json:"edge,omitempty"`
	Open   bool      `json:"open"`
	Width  int       `json:"width,omitempty"`
	Height int       `json:"height,omitempty"`
}

// Capabilities advertises which DevTools features the connected endpoint supports.
type Capabilities struct {
	LiveHost      bool     `json:"live_host"`
	AttachedPanel bool     `json:"attached_panel"`
	FrameCapture  bool     `json:"frame_capture"`
	ExplainPixel  bool     `json:"explain_pixel"`
	StateVault    bool     `json:"state_vault"`
	L1State       bool     `json:"l1_state,omitempty"`
	Screenshot    bool     `json:"screenshot,omitempty"`
	Chain         bool     `json:"chain,omitempty"`
	Rules         bool     `json:"rules,omitempty"`
	Commands      []string `json:"commands,omitempty"`
}

// DevClient is the minimal transport contract shared by etch ctl (Tier 0 CLI)
// and DevToolsView (Tier 0.5 GUI) across standalone Process B and --live Process A hosts.
type DevClient interface {
	Command(line string) (Response, error)
	DoJSON(line string, dst any) error
	Capabilities() (Capabilities, error)
}

// Rect is a lightweight JSON-serializable DIP rectangle for diagnostic payloads.
type Rect struct {
	X float32 `json:"x"`
	Y float32 `json:"y"`
	W float32 `json:"w"`
	H float32 `json:"h"`
}

// LayoutIssue describes a single layout, clipping, or visibility anomaly found by audit-layout.
type LayoutIssue struct {
	Kind         string `json:"kind"`
	NodeID       uint64 `json:"node_id"`
	TestID       string `json:"test_id,omitempty"`
	Label        string `json:"label,omitempty"`
	Detail       string `json:"detail"`
	Bounds       Rect   `json:"bounds"`
	ParentBounds Rect   `json:"parent_bounds,omitempty"`
	Callsite     string `json:"callsite,omitempty"`
}

// DevDiagnostic describes a structured dev-mode warning or pitfall surfaced proactively.
type DevDiagnostic struct {
	Code       string `json:"code"`
	Severity   string `json:"severity"`
	Message    string `json:"message"`
	Hint       string `json:"hint,omitempty"`
	NodeID     uint64 `json:"node_id,omitempty"`
	ScopeID    uint32 `json:"scope_id,omitempty"`
	Callsite   string `json:"callsite,omitempty"`
	Count      uint64 `json:"count"`
	LastSeenNS int64  `json:"last_seen_ns"`
}

// DevWarningsResult is returned by CmdWarnings.
type DevWarningsResult struct {
	Warnings []DevDiagnostic `json:"warnings"`
	Total    uint64          `json:"total"`
}

// AuditLayoutResult is returned by CmdAuditLayout.
type AuditLayoutResult struct {
	NodeCount int           `json:"node_count"`
	Issues    []LayoutIssue `json:"issues"`
}

// IdleBlocker identifies an active motion track, dirty scope, or animation preventing idle settle.
type IdleBlocker struct {
	Kind   string `json:"kind"`
	ID     string `json:"id"`
	Detail string `json:"detail,omitempty"`
}

// AuditIdleResult is returned by CmdAudit idle.
type AuditIdleResult struct {
	Idle          bool          `json:"idle"`
	ActiveMotions int           `json:"active_motions"`
	PendingScopes int           `json:"pending_scopes"`
	ActiveTasks   int           `json:"active_tasks,omitempty"`
	ActiveTimers  int           `json:"active_timers,omitempty"`
	Blockers      []IdleBlocker `json:"blockers,omitempty"`
}

// ScopeMeta describes human-readable identity and source attribution for a UI scope.
type ScopeMeta struct {
	ScopeID  uint32 `json:"scope_id"`
	Label    string `json:"label,omitempty"`
	Callsite string `json:"callsite,omitempty"`
	Trigger  string `json:"trigger,omitempty"`
}

// ScopeAttributionOut enriches probe.ScopeAttribution with optional UI ScopeMeta.
type ScopeAttributionOut struct {
	Seq      uint64                  `json:"Seq"`
	Frame    uint64                  `json:"Frame"`
	ScopeID  uint32                  `json:"ScopeID"`
	Reason   probe.AttributionReason `json:"Reason"`
	Label    string                  `json:"label,omitempty"`
	Callsite string                  `json:"callsite,omitempty"`
	Trigger  string                  `json:"trigger,omitempty"`
}

// FocusStateResult is returned by CmdFocus.
type FocusStateResult struct {
	FocusedNodeID uint64   `json:"focused_node_id,omitempty"`
	RouterFocused uint64   `json:"router_focused,omitempty"`
	TestID        string   `json:"test_id,omitempty"`
	Label         string   `json:"label,omitempty"`
	Kind          string   `json:"kind,omitempty"`
	Role          string   `json:"role,omitempty"`
	TextEditing   bool     `json:"text_editing"`
	IMEActive     bool     `json:"ime_active,omitempty"`
	ModalStack    []uint64 `json:"modal_stack,omitempty"`
	Bounds        *Rect    `json:"bounds,omitempty"`
	ScreenBounds  *Rect    `json:"screen_bounds,omitempty"`
}

// AuditAllResult is returned by CmdAudit all.
type AuditAllResult struct {
	Layout *AuditLayoutResult `json:"layout,omitempty"`
	Idle   *AuditIdleResult   `json:"idle,omitempty"`
	Parity *AuditParityResult `json:"parity,omitempty"`
}

// TaskInfo describes one active or historical scope-bound ui.Task goroutine execution.
type TaskInfo struct {
	ID           uint64  `json:"id"`
	ScopeID      uint32  `json:"scope_id"`
	NodeID       uint64  `json:"node_id,omitempty"`
	TestID       string  `json:"test_id,omitempty"`
	Label        string  `json:"label,omitempty"`
	SlotKey      uint64  `json:"slot_key,omitempty"`
	Key          string  `json:"key"`
	KeyType      string  `json:"key_type,omitempty"`
	Status       string  `json:"status"`
	CancelReason string  `json:"cancel_reason,omitempty"`
	StartedAtNS  int64   `json:"started_at_ns"`
	CanceledAtNS int64   `json:"canceled_at_ns,omitempty"`
	EndedAtNS    int64   `json:"ended_at_ns,omitempty"`
	AgeMS        float64 `json:"age_ms,omitempty"`
	DurationMS   float64 `json:"duration_ms,omitempty"`
	DrainMS      float64 `json:"drain_ms,omitempty"`
	Restarts     uint32  `json:"restarts,omitempty"`
	LeakSuspect  bool    `json:"leak_suspect,omitempty"`
	Callsite     string  `json:"callsite,omitempty"`
}

// TasksResult is returned by CmdTasks with active goroutines, recent lifecycle history, and leak counters.
type TasksResult struct {
	ActiveCount    int        `json:"active_count"`
	CancelingCount int        `json:"canceling_count,omitempty"`
	LeakSuspects   int        `json:"leak_suspects,omitempty"`
	TotalStarted   uint64     `json:"total_started"`
	TotalCompleted uint64     `json:"total_completed"`
	TotalCanceled  uint64     `json:"total_canceled"`
	TotalRestarts  uint64     `json:"total_restarts"`
	Active         []TaskInfo `json:"active,omitempty"`
	History        []TaskInfo `json:"history,omitempty"`
}

// InputEventRecord captures pointer/key dispatch attribution for input log.
type InputEventRecord struct {
	Seq          uint64   `json:"seq"`
	TimestampNS  int64    `json:"ts_ns"`
	Kind         string   `json:"kind"`
	X            float32  `json:"x,omitempty"`
	Y            float32  `json:"y,omitempty"`
	Key          string   `json:"key,omitempty"`
	Outcome      string   `json:"outcome"`
	TargetNodeID uint64   `json:"target_node_id,omitempty"`
	TargetTestID string   `json:"target_test_id,omitempty"`
	HitStack     []uint64 `json:"hit_stack,omitempty"`
	CapturedBy   uint64   `json:"captured_by,omitempty"`
	BlockedBy    string   `json:"blocked_by,omitempty"`
}

// ExplainInputResult is returned by CmdInput log.
type ExplainInputResult struct {
	Events []InputEventRecord `json:"events"`
}

// NodeTargetQuery locates a UI node by NodeID, TestID, Label, or Text.
type NodeTargetQuery struct {
	NodeID uint64 `json:"node_id,omitempty"`
	TestID string `json:"test_id,omitempty"`
	Label  string `json:"label,omitempty"`
	Text   string `json:"text,omitempty"`
}

// NodeTargetMatch describes the resolved node target for input injection or bounds inspection.
type NodeTargetMatch struct {
	NodeID       uint64 `json:"node_id"`
	TestID       string `json:"test_id,omitempty"`
	Label        string `json:"label,omitempty"`
	Text         string `json:"text,omitempty"`
	Bounds       Rect   `json:"bounds"`
	ScreenBounds Rect   `json:"screen_bounds"`
}

// InputActionResult summarizes a synthesized pointer, key, or scroll action via CmdInput.
type InputActionResult struct {
	Action  string  `json:"action"`
	X       float32 `json:"x,omitempty"`
	Y       float32 `json:"y,omitempty"`
	DX      float32 `json:"dx,omitempty"`
	DY      float32 `json:"dy,omitempty"`
	NodeID  uint64  `json:"node_id,omitempty"`
	TestID  string  `json:"test_id,omitempty"`
	Key     string  `json:"key,omitempty"`
	Text    string  `json:"text,omitempty"`
	Events  int     `json:"events"`
	Outcome string  `json:"outcome,omitempty"`
}

// NodeOverridePatch specifies non-destructive live property tweaks applied in dev mode.
type NodeOverridePatch struct {
	NodeID  uint64      `json:"node_id"`
	TestID  string      `json:"test_id,omitempty"`
	Pad     *[4]float32 `json:"pad,omitempty"`
	Gap     *float32    `json:"gap,omitempty"`
	W       *float32    `json:"w,omitempty"`
	H       *float32    `json:"h,omitempty"`
	Radius  *float32    `json:"radius,omitempty"`
	Opacity *float32    `json:"opacity,omitempty"`
	Bg      *string     `json:"bg,omitempty"`
	Hidden  *bool       `json:"hidden,omitempty"`
}

// NodeOverrideResult is returned by CmdNodeOverride along with an exportable Go snippet.
type NodeOverrideResult struct {
	Active    []NodeOverridePatch `json:"active"`
	GoSnippet string              `json:"go_snippet,omitempty"`
}

// PixelPrimHit describes one L0 primitive covering a queried viewport pixel.
type PixelPrimHit struct {
	Index    int     `json:"index"`
	Kind     string  `json:"kind"`
	LayerID  uint32  `json:"layer_id"`
	Bounds   Rect    `json:"bounds"`
	Opacity  float32 `json:"opacity"`
	EarlyZ   bool    `json:"early_z,omitempty"`
	Clipped  bool    `json:"clipped,omitempty"`
	ColorHex string  `json:"color_hex,omitempty"`
}

// ExplainPixelResult is returned by CmdExplainPixel.
type ExplainPixelResult struct {
	X           int            `json:"x"`
	Y           int            `json:"y"`
	RGBA        [4]uint8       `json:"rgba"`
	Hex         string         `json:"hex"`
	Primitives  []PixelPrimHit `json:"primitives"`
	L2HitIDs    []uint64       `json:"l2_hit_ids,omitempty"`
	L2TopTestID string         `json:"l2_top_test_id,omitempty"`
	L2TopLabel  string         `json:"l2_top_label,omitempty"`
}

// LayerSummary describes one scene layer inside a captured L0 FramePlan.
type LayerSummary struct {
	ID        uint32  `json:"id"`
	Parent    uint32  `json:"parent"`
	Opacity   float32 `json:"opacity"`
	Clip      string  `json:"clip,omitempty"`
	PrimCount int     `json:"prim_count"`
	Visible   bool    `json:"visible"`
}

// BatchSummary describes one GPU draw batch and why batching split before it.
type BatchSummary struct {
	Index       int    `json:"index"`
	Kind        string `json:"kind"`
	LayerID     uint32 `json:"layer_id"`
	PrimCount   int    `json:"prim_count"`
	BreakReason string `json:"break_reason,omitempty"`
}

// FrameCaptureSummary is returned by CmdFrameCapture.
type FrameCaptureSummary struct {
	CaptureID          uint64         `json:"capture_id"`
	TimestampNS        int64          `json:"ts_ns"`
	Viewport           [2]int         `json:"viewport"`
	Scale              float32        `json:"scale"`
	PrimCount          int            `json:"prim_count"`
	BatchCount         int            `json:"batch_count"`
	LayerCount         int            `json:"layer_count"`
	EarlyZPrims        int            `json:"early_z_prims"`
	EarlyZActive       bool           `json:"early_z_active,omitempty"`
	EarlyZSkipReason   string         `json:"early_z_skip_reason,omitempty"`
	TileCacheHits      uint32         `json:"tile_cache_hits,omitempty"`
	TileCacheMisses    uint32         `json:"tile_cache_misses,omitempty"`
	IndirectActive     bool           `json:"indirect_active,omitempty"`
	IndirectGroups     int            `json:"indirect_groups,omitempty"`
	IndirectSkipReason string         `json:"indirect_skip_reason,omitempty"`
	DamageRects        []Rect         `json:"damage_rects,omitempty"`
	Layers             []LayerSummary `json:"layers,omitempty"`
	Batches            []BatchSummary `json:"batches,omitempty"`
}

// FrameCaptureDump exports detailed primitive, layer, batch, and damage state for one L0 capture.
type FrameCaptureDump struct {
	Summary     FrameCaptureSummary `json:"summary"`
	Primitives  []PixelPrimHit      `json:"primitives"`
	Layers      []LayerSummary      `json:"layers,omitempty"`
	Batches     []BatchSummary      `json:"batches,omitempty"`
	DamageRects []Rect              `json:"damage_rects,omitempty"`
}

// HostFrameTiming breaks down Process A compositor, decode, overlay, present, and DevTools timings.
type HostFrameTiming struct {
	FrameSeq            uint64 `json:"frame_seq"`
	HostDecodeNS        int64  `json:"host_decode_ns,omitempty"`
	HostRenderAppNS     int64  `json:"host_render_app_ns,omitempty"`
	HostRenderOverlayNS int64  `json:"host_render_overlay_ns,omitempty"`
	HostPresentNS       int64  `json:"host_present_ns,omitempty"`
	HostDevToolsNS      int64  `json:"host_devtools_ns,omitempty"`
	HostQueueWaitNS     int64  `json:"host_queue_wait_ns,omitempty"`
	HostDraws           uint32 `json:"host_draws,omitempty"`
	HostInstances       uint32 `json:"host_instances,omitempty"`
	DevToolsContended   bool   `json:"devtools_contended,omitempty"`
}

// JankFrameEntry summarizes one captured slow frame for Tier 0 triage and Tier 0.5 replay.
type JankFrameEntry struct {
	Seq           uint64    `json:"seq"`
	Frame         uint64    `json:"frame,omitempty"`
	TimestampNS   int64     `json:"ts_ns"`
	TotalNS       int64     `json:"total_ns"`
	InputNS       int64     `json:"input_ns,omitempty"`
	AnimateNS     int64     `json:"animate_ns,omitempty"`
	BuildNS       int64     `json:"build_ns"`
	LayoutNS      int64     `json:"layout_ns"`
	CommitNS      int64     `json:"commit_ns"`
	CompileNS     int64     `json:"compile_ns"`
	RenderNS      int64     `json:"render_ns"`
	AccessNS      int64     `json:"access_ns,omitempty"`
	WakeReason    string    `json:"wake_reason,omitempty"`
	WakeSource    string    `json:"wake_source,omitempty"`
	DirtyMask     []string  `json:"dirty_mask,omitempty"`
	RebuiltScopes uint32    `json:"rebuilt_scopes,omitempty"`
	RootRebuild   bool      `json:"root_rebuild,omitempty"`
	ResidencyTier string    `json:"residency_tier,omitempty"`
	ClipTiers     [4]uint16 `json:"clip_tiers,omitempty"`
	UploadedBytes uint64    `json:"uploaded_bytes,omitempty"`
	DamageRects   uint32    `json:"damage_rects,omitempty"`
	BlurPasses    uint32    `json:"blur_passes,omitempty"`
	FullDamage    bool      `json:"full_damage,omitempty"`
	DirtyScopes   []string  `json:"dirty_scopes,omitempty"`
	ScopeIDs      []uint32  `json:"scope_ids,omitempty"`
	PrimCount     int       `json:"prim_count,omitempty"`
	BatchCount    int       `json:"batch_count,omitempty"`
	CaptureID     uint64    `json:"capture_id,omitempty"`
	GCCycles      uint32           `json:"gc_cycles,omitempty"`
	GCPauseNS     uint64           `json:"gc_pause_ns,omitempty"`
	Host          *HostFrameTiming `json:"host,omitempty"`
	Cause         string           `json:"cause,omitempty"`
}

// JankBundleResult is returned by CmdJankBundle.
type JankBundleResult struct {
	ThresholdMS float64          `json:"threshold_ms"`
	Frames      []JankFrameEntry `json:"frames"`
}

// L1TimerInfo describes a live scheduled timer registered on the Surface.
type L1TimerInfo struct {
	ID         uint64  `json:"id"`
	Name       string  `json:"name,omitempty"`
	RepeatMS   float64 `json:"repeat_ms,omitempty"`
	NextFireMS float64 `json:"next_fire_ms"`
}

// L1SurfaceInfo summarizes Surface viewport, residency, dirty state, and wake attribution.
type L1SurfaceInfo struct {
	Viewport         [2]int        `json:"viewport"`
	DIPViewport      Rect          `json:"dip_viewport"`
	Scale            float32       `json:"scale"`
	Visible          bool          `json:"visible"`
	Focused          bool          `json:"focused"`
	AccessOn         bool          `json:"access_on"`
	AXNodeCount      int           `json:"ax_node_count"`
	AXLastSyncReason string        `json:"ax_last_sync_reason,omitempty"`
	AXLastSyncNS     int64         `json:"ax_last_sync_ns,omitempty"`
	ResidencyTier    string        `json:"residency_tier"`
	ResidencyIdleNS  int64         `json:"residency_idle_ns,omitempty"`
	ResidencyNextNS  int64         `json:"residency_next_ns,omitempty"`
	DirtyBits        []string      `json:"dirty_bits,omitempty"`
	LastWakeReason   string        `json:"last_wake_reason,omitempty"`
	PendingScopes    int           `json:"pending_scopes,omitempty"`
	PendingScopeIDs  []uint32      `json:"pending_scope_ids,omitempty"`
	ActiveTimers     []L1TimerInfo `json:"active_timers,omitempty"`
	FrameSeq         uint64        `json:"frame_seq"`
	AsyncPipeline    bool          `json:"async_pipeline,omitempty"`
}

// L1PacerInfo reports per-surface frame pacer metrics.
type L1PacerInfo struct {
	RefreshNS      int64   `json:"refresh_ns"`
	TargetHz       float64 `json:"target_hz"`
	P95NS          int64   `json:"p95_ns"`
	SafetyMarginNS int64   `json:"safety_margin_ns"`
	MotionActive   bool    `json:"motion_active"`
	Uncapped       bool    `json:"uncapped"`
	Frames         uint64  `json:"frames"`
	ColdWakes      uint64  `json:"cold_wakes"`
}

// L1MotionTrack describes a single live L1 animation or scroll track.
type L1MotionTrack struct {
	Kind     string  `json:"kind"`
	Slot     uint32  `json:"slot"`
	Gen      uint16  `json:"gen"`
	Active   bool    `json:"active"`
	Value    float32 `json:"value"`
	Target   float32 `json:"target"`
	Velocity float32 `json:"velocity,omitempty"`
	Dragging bool    `json:"dragging,omitempty"`
	Bouncing bool    `json:"bouncing,omitempty"`
}

// L1MotionInfo reports L1 motion manager counts, dev virtual clock, and sampled tracks.
type L1MotionInfo struct {
	ActiveCount    int             `json:"active_count"`
	Springs        int             `json:"springs"`
	Tweens         int             `json:"tweens"`
	Scrolls        int             `json:"scrolls"`
	Transitions    int             `json:"transitions"`
	Steppers       int             `json:"steppers"`
	PendingSettles int             `json:"pending_settles"`
	ReducedMotion  bool            `json:"reduced_motion"`
	Paused         bool            `json:"paused,omitempty"`
	TimeScale      float64         `json:"time_scale,omitempty"`
	Tracks         []L1MotionTrack `json:"tracks,omitempty"`
}

// L1BindingsInfo reports live binding populations and pending dirty scopes.
type L1BindingsInfo struct {
	Epoch             uint64   `json:"epoch"`
	Tokens            int      `json:"tokens"`
	Looks             int      `json:"looks"`
	ActiveLooks       int      `json:"active_looks"`
	Scalars           int      `json:"scalars"`
	ActiveScalars     int      `json:"active_scalars"`
	Exprs             int      `json:"exprs"`
	ActiveExprs       int      `json:"active_exprs"`
	Colors            int      `json:"colors"`
	Brushes           int      `json:"brushes"`
	Layers            int      `json:"layers"`
	Links             int      `json:"links"`
	ActiveLinks       int      `json:"active_links"`
	PendingScopeCount int      `json:"pending_scope_count"`
	PendingScopeIDs   []uint32 `json:"pending_scope_ids,omitempty"`
}

// L1HitInfo reports L1 hit index size, router state, pointer coordinates, and recent inputs.
type L1HitInfo struct {
	RegionCount   int                `json:"region_count"`
	Hovered       uint64             `json:"hovered,omitempty"`
	HoveredChain  []uint64           `json:"hovered_chain,omitempty"`
	Pressed       uint64             `json:"pressed,omitempty"`
	Captured      uint64             `json:"captured,omitempty"`
	Focused       uint64             `json:"focused,omitempty"`
	ModalDepth    int                `json:"modal_depth,omitempty"`
	ActiveModalID uint64             `json:"active_modal_id,omitempty"`
	Cursor        string             `json:"cursor,omitempty"`
	HasPointerPos bool               `json:"has_pointer_pos"`
	PointerX      float32            `json:"pointer_x,omitempty"`
	PointerY      float32            `json:"pointer_y,omitempty"`
	RecentInput   []InputEventRecord `json:"recent_input,omitempty"`
}

// L1ScopeAttribution describes one recorded scope rebuild event.
type L1ScopeAttribution struct {
	Seq     uint64 `json:"seq"`
	Frame   uint64 `json:"frame"`
	ScopeID uint32 `json:"scope_id"`
	Reason  string `json:"reason"`
}

// L1ProbeInfo summarizes probe telemetry totals, wake histograms, and recent scope attributions.
type L1ProbeInfo struct {
	Enabled      bool                 `json:"enabled"`
	Mask         uint32               `json:"mask"`
	TotalFrames  uint64               `json:"total_frames"`
	Wakeups      uint64               `json:"wakeups"`
	RootRebuilds uint64               `json:"root_rebuilds"`
	JankCount    uint64               `json:"jank_count"`
	TotalP50NS   int64                `json:"total_p50_ns,omitempty"`
	TotalP95NS   int64                `json:"total_p95_ns,omitempty"`
	TotalMaxNS   int64                `json:"total_max_ns,omitempty"`
	WakeInput    uint64               `json:"wake_input,omitempty"`
	WakeMotion   uint64               `json:"wake_motion,omitempty"`
	WakeDirty    uint64               `json:"wake_dirty,omitempty"`
	WakeEnv      uint64               `json:"wake_env,omitempty"`
	WakeResize   uint64               `json:"wake_resize,omitempty"`
	WakeExplicit uint64               `json:"wake_explicit,omitempty"`
	Attributions []L1ScopeAttribution `json:"attributions,omitempty"`
}

// L1SceneInfo summarizes the latest compiled L0 FramePlan counts.
type L1SceneInfo struct {
	Layers           int    `json:"layers"`
	Primitives       int    `json:"primitives"`
	Batches          int    `json:"batches"`
	EarlyZPrims      int    `json:"early_z_prims"`
	EarlyZSkipReason string `json:"early_z_skip_reason,omitempty"`
	TileCacheHits    uint32 `json:"tile_cache_hits,omitempty"`
	TileCacheMisses  uint32 `json:"tile_cache_misses,omitempty"`
	DamageRects      int    `json:"damage_rects"`
	FullDamage       bool   `json:"full_damage"`
	ExportPasses     int    `json:"export_passes,omitempty"`
	CustomDraws      int    `json:"custom_draws,omitempty"`
}

// L1GPUCapsInfo reports GPU IO and custom shader capabilities of the active backend.
type L1GPUCapsInfo struct {
	Backend         string `json:"backend"`
	UnifiedMemory   bool   `json:"unified_memory"`
	ExternalTexture bool   `json:"external_texture"`
	ExternalYCbCr   bool   `json:"external_ycbcr"`
	SubtreeExport   bool   `json:"subtree_export"`
	CustomShaders   bool   `json:"custom_shaders"`
	MaxTextureSize  int    `json:"max_texture_size"`
}

// L1ExternalTextureInfo describes a registered ExternalTexture slot for GPU interop.
type L1ExternalTextureInfo struct {
	ID           uint16 `json:"id"`
	Gen          uint32 `json:"gen"`
	HasCur       bool   `json:"has_cur"`
	Kind         string `json:"kind"`
	Width        int    `json:"width"`
	Height       int    `json:"height"`
	Format       string `json:"format"`
	ColorSpace   string `json:"color_space,omitempty"`
	Range        string `json:"range,omitempty"`
	BackendHint  string `json:"backend_hint,omitempty"`
	WatcherCount int    `json:"watcher_count,omitempty"`
	HasSyncFence bool   `json:"has_sync_fence,omitempty"`
	KeyedMutex   bool   `json:"keyed_mutex,omitempty"`
}

// L1MaterialInfo describes a registered portable custom shader Material slot.
type L1MaterialInfo struct {
	ID              uint16   `json:"id"`
	Gen             uint32   `json:"gen"`
	Name            string   `json:"name"`
	EntryPoint      string   `json:"entry_point"`
	BlendMode       string   `json:"blend_mode"`
	ExpectsTextures int      `json:"expects_textures,omitempty"`
	ReadsBackdrop   bool     `json:"reads_backdrop,omitempty"`
	Backends        []string `json:"backends,omitempty"`
}

// L1ExportPassInfo describes one active PassExport subtree-to-texture pass in the FramePlan.
type L1ExportPassInfo struct {
	ExportID   uint16 `json:"export_id"`
	LayerID    uint16 `json:"layer_id"`
	Width      int    `json:"width"`
	Height     int    `json:"height"`
	ExportOnly bool   `json:"export_only,omitempty"`
}

// L1GPUIOInfo captures bi-directional GPU interop and custom material state for DevTools.
type L1GPUIOInfo struct {
	Caps                 L1GPUCapsInfo           `json:"caps"`
	ExternalTextures     []L1ExternalTextureInfo `json:"external_textures,omitempty"`
	RetiredTextures      int                     `json:"retired_textures,omitempty"`
	TotalTextureWatchers int                     `json:"total_texture_watchers,omitempty"`
	Materials            []L1MaterialInfo        `json:"materials,omitempty"`
	RetiredMaterials     int                     `json:"retired_materials,omitempty"`
	ExportPasses         []L1ExportPassInfo      `json:"export_passes,omitempty"`
	ExternalTexBatches   int                     `json:"external_tex_batches,omitempty"`
	CustomBatchCount     int                     `json:"custom_batch_count,omitempty"`
	CustomPrimCount      int                     `json:"custom_prim_count,omitempty"`
	LayerEffectPasses    int                     `json:"layer_effect_passes,omitempty"`
}

// L1StateResult is returned by CmdL1State.
type L1StateResult struct {
	TimestampNS int64          `json:"ts_ns"`
	Surface     L1SurfaceInfo  `json:"surface"`
	Pacer       L1PacerInfo    `json:"pacer"`
	Motion      L1MotionInfo   `json:"motion"`
	Bindings    L1BindingsInfo `json:"bindings"`
	Hit         L1HitInfo      `json:"hit"`
	Probe       L1ProbeInfo    `json:"probe"`
	Scene       L1SceneInfo    `json:"scene"`
	GPUIO       L1GPUIOInfo    `json:"gpu_io,omitempty"`
}

// AuditParityResult is returned by CmdAuditParity to report FramePlan integrity,
// host GPU sync health counters, and offscreen cross-backend pixel parity.
type AuditParityResult struct {
	OK                   bool     `json:"ok"`
	Backend              string   `json:"backend"`
	Viewport             [2]int   `json:"viewport"`
	Scale                float32  `json:"scale"`
	PixelChecked         bool     `json:"pixel_checked"`
	MaxDelta             int      `json:"max_delta"`
	MismatchPixels       int      `json:"mismatch_pixels"`
	TotalPixels          int      `json:"total_pixels"`
	MismatchPct          float64  `json:"mismatch_pct"`
	FirstMismatchXY      [2]int   `json:"first_mismatch_xy,omitempty"`
	GotRGBA              [4]uint8 `json:"got_rgba,omitempty"`
	WantRGBA             [4]uint8 `json:"want_rgba,omitempty"`
	UnrenderedOverwrites uint64   `json:"unrendered_overwrites"`
	DrawableDeferrals    uint64   `json:"drawable_deferrals"`
	RenderErrors         uint64   `json:"render_errors"`
	SlabSyncRecoveries   uint64   `json:"slab_sync_recoveries"`
	IntegrityIssues      []string `json:"integrity_issues,omitempty"`
	Note                 string   `json:"note,omitempty"`
}
