package ctl

// Canonical DevTools control-plane command names shared by Tier 0 agents (etch ctl)
// and Tier 0.5 GUI (DevToolsView) across standalone Process B and --live Process A.
const (
	CmdCapabilities = "capabilities"
	CmdAuditLayout  = "audit-layout"
	CmdAuditIdle    = "audit-idle"
	CmdExplainInput = "explain-input"
	CmdNodeOverride = "node-override"
	CmdExplainPixel = "explain-pixel"
	CmdFrameCapture = "frame-capture"
	CmdJankBundle   = "jank-bundle"
	CmdVault        = "vault"
	CmdDevMount     = "dev-mount"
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

// AuditIdleResult is returned by CmdAuditIdle.
type AuditIdleResult struct {
	Idle          bool          `json:"idle"`
	ActiveMotions int           `json:"active_motions"`
	PendingScopes int           `json:"pending_scopes"`
	Blockers      []IdleBlocker `json:"blockers,omitempty"`
}

// InputEventRecord captures pointer/key dispatch attribution for explain-input.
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

// ExplainInputResult is returned by CmdExplainInput.
type ExplainInputResult struct {
	Events []InputEventRecord `json:"events"`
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
	X          int            `json:"x"`
	Y          int            `json:"y"`
	RGBA       [4]uint8       `json:"rgba"`
	Hex        string         `json:"hex"`
	Primitives []PixelPrimHit `json:"primitives"`
	L2HitIDs   []uint64       `json:"l2_hit_ids,omitempty"`
	L2TopTestID string        `json:"l2_top_test_id,omitempty"`
	L2TopLabel  string        `json:"l2_top_label,omitempty"`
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
	CaptureID   uint64         `json:"capture_id"`
	TimestampNS int64          `json:"ts_ns"`
	Viewport    [2]int         `json:"viewport"`
	Scale       float32        `json:"scale"`
	PrimCount   int            `json:"prim_count"`
	BatchCount  int            `json:"batch_count"`
	LayerCount  int            `json:"layer_count"`
	EarlyZPrims int            `json:"early_z_prims"`
	DamageRects []Rect         `json:"damage_rects,omitempty"`
	Layers      []LayerSummary `json:"layers,omitempty"`
	Batches     []BatchSummary `json:"batches,omitempty"`
}

// JankFrameEntry summarizes one captured slow frame for Tier 0 triage and Tier 0.5 replay.
type JankFrameEntry struct {
	Seq         uint64   `json:"seq"`
	TimestampNS int64    `json:"ts_ns"`
	TotalNS     int64    `json:"total_ns"`
	BuildNS     int64    `json:"build_ns"`
	LayoutNS    int64    `json:"layout_ns"`
	CommitNS    int64    `json:"commit_ns"`
	CompileNS   int64    `json:"compile_ns"`
	RenderNS    int64    `json:"render_ns"`
	DirtyScopes []string `json:"dirty_scopes,omitempty"`
	PrimCount   int      `json:"prim_count,omitempty"`
	BatchCount  int      `json:"batch_count,omitempty"`
	CaptureID   uint64   `json:"capture_id,omitempty"`
}

// JankBundleResult is returned by CmdJankBundle.
type JankBundleResult struct {
	ThresholdMS float64          `json:"threshold_ms"`
	Frames      []JankFrameEntry `json:"frames"`
}
