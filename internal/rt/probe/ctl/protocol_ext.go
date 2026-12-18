package ctl

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"errors"
	"fmt"
	"strconv"
	"strings"
)

// ScreenshotRequest configures an on-demand native dev-mode screenshot.
type ScreenshotRequest struct {
	Out     string  `json:"out,omitempty"`
	Inline  bool    `json:"inline,omitzero"`
	Backend string  `json:"backend,omitempty"` // "auto" (default), "metal", "vulkan", "software"
	Crop    *Rect   `json:"crop,omitempty"`    // DIP crop rect
	CropPx  *[4]int `json:"crop_px,omitempty"` // physical pixel crop [x, y, w, h]
	NodeID  uint64  `json:"node_id,omitzero"`
	Pad     float32 `json:"pad,omitzero"`   // extra DIP padding around node bounds
	Scale   float32 `json:"scale,omitzero"` // optional render scale override
}

// ScreenshotResult describes a rendered and PNG-encoded screenshot artifact.
type ScreenshotResult struct {
	Path       string  `json:"path,omitempty"`
	PNGBase64  string  `json:"png_base64,omitempty"`
	Width      int     `json:"width"`
	Height     int     `json:"height"`
	FullWidth  int     `json:"full_width"`
	FullHeight int     `json:"full_height"`
	Scale      float32 `json:"scale"`
	Backend    string  `json:"backend"`
	Format     string  `json:"format"`
	Bytes      int     `json:"bytes"`
	SHA256     string  `json:"sha256"`
	FrameSeq   uint64  `json:"frame_seq,omitzero"`
	NodeID     uint64  `json:"node_id,omitzero"`
	Crop       *Rect   `json:"crop,omitempty"`
	RenderMS   float64 `json:"render_ms"`
	EncodeMS   float64 `json:"encode_ms"`
}

// WaitUntilSpec configures a polling wait step inside a command chain.
type WaitUntilSpec struct {
	Cmd        string `json:"cmd"`
	Predicate  string `json:"predicate"`
	TimeoutMS  int    `json:"timeout_ms,omitzero"`
	IntervalMS int    `json:"interval_ms,omitzero"`
}

// ChainStep describes a single step in a chained ctl execution pipeline.
type ChainStep struct {
	ID         string         `json:"id,omitempty"`
	Cmd        string         `json:"cmd,omitempty"`
	WaitMS     int            `json:"wait_ms,omitzero"`
	WaitFrames int            `json:"wait_frames,omitzero"`
	WaitIdleMS int            `json:"wait_idle_ms,omitzero"`
	WaitUntil  *WaitUntilSpec `json:"wait_until,omitempty"`
	If         string         `json:"if,omitempty"`
	Unless     string         `json:"unless,omitempty"`
	OnError    string         `json:"on_error,omitempty"` // "stop" (default) or "continue"
}

// ChainSpec configures sequential/conditional server-side ctl command execution.
type ChainSpec struct {
	Steps     []ChainStep       `json:"steps"`
	StopOnErr *bool             `json:"stop_on_error,omitempty"`
	TimeoutMS int               `json:"timeout_ms,omitzero"`
	Vars      map[string]string `json:"vars,omitempty"`
}

// ChainStepResult captures the outcome of one executed or skipped step.
type ChainStepResult struct {
	Index      int            `json:"index"`
	ID         string         `json:"id,omitempty"`
	Kind       string         `json:"kind"` // cmd|wait|wait_frames|wait_idle|wait_until
	Cmd        string         `json:"cmd,omitempty"`
	Status     string         `json:"status"` // ok|skipped|error
	OK         bool           `json:"ok"`
	DurationMS float64        `json:"duration_ms"`
	Data       jsontext.Value `json:"data,omitzero"`
	Error      string         `json:"error,omitempty"`
}

// ChainResult aggregates step outcomes for CmdChain and trigger rule executions.
type ChainResult struct {
	OK         bool              `json:"ok"`
	DurationMS float64           `json:"duration_ms"`
	Executed   int               `json:"executed"`
	Succeeded  int               `json:"succeeded"`
	Skipped    int               `json:"skipped"`
	Failed     int               `json:"failed"`
	Error      string            `json:"error,omitempty"`
	Steps      []ChainStepResult `json:"steps"`
}

// RuleSpec configures an event- or poll-driven trigger rule that invokes chained commands.
type RuleSpec struct {
	ID             string      `json:"id,omitempty"`
	Name           string      `json:"name,omitempty"`
	Event          string      `json:"event,omitempty"` // ""/auto, frame, input, scope, poll, manual
	When           string      `json:"when,omitempty"`  // compiled predicate expression
	PollCmd        string      `json:"poll_cmd,omitempty"`
	PollMS         int         `json:"poll_ms,omitzero"`
	PostFrames     int         `json:"post_frames,omitzero"`
	DebounceFrames int         `json:"debounce_frames,omitzero"`
	CooldownMS     int         `json:"cooldown_ms,omitzero"`
	CooldownFrames int         `json:"cooldown_frames,omitzero"`
	MaxFires       int         `json:"max_fires,omitzero"`
	IncludeCold    bool        `json:"include_cold,omitzero"`
	Disabled       bool        `json:"disabled,omitzero"`
	Actions        []ChainStep `json:"actions"`
	StopOnErr      *bool       `json:"stop_on_error,omitempty"`
}

// RuleEventSummary holds key telemetry attributes captured when a rule fired.
type RuleEventSummary struct {
	TotalMS     float64 `json:"total_ms,omitzero"`
	Jank        bool    `json:"jank,omitzero"`
	RootRebuild bool    `json:"root_rebuild,omitzero"`
	FullDamage  bool    `json:"full_damage,omitzero"`
	Wake        string  `json:"wake,omitempty"`
	Draws       uint32  `json:"draws,omitzero"`
	Instances   uint32  `json:"instances,omitzero"`
	InputKind   uint8   `json:"input_kind,omitzero"`
	HitNode     uint64  `json:"hit_node,omitzero"`
	ScopeID     uint32  `json:"scope_id,omitzero"`
	ScopeReason string  `json:"scope_reason,omitempty"`
	Manual      bool    `json:"manual,omitzero"`
	PollMatched bool    `json:"poll_matched,omitzero"`
}

// RuleStatus summarizes a registered rule's configuration and counters.
type RuleStatus struct {
	ID             string    `json:"id"`
	Name           string    `json:"name,omitempty"`
	Event          string    `json:"event"`
	When           string    `json:"when,omitempty"`
	PollCmd        string    `json:"poll_cmd,omitempty"`
	PollMS         int       `json:"poll_ms,omitzero"`
	Enabled        bool      `json:"enabled"`
	PostFrames     int       `json:"post_frames,omitzero"`
	DebounceFrames int       `json:"debounce_frames,omitzero"`
	CooldownMS     int       `json:"cooldown_ms,omitzero"`
	CooldownFrames int       `json:"cooldown_frames,omitzero"`
	MaxFires       int       `json:"max_fires,omitzero"`
	Fires          uint64    `json:"fires"`
	Dropped        uint64    `json:"dropped,omitzero"`
	PendingPost    int       `json:"pending_post,omitzero"`
	LastFireNS     int64     `json:"last_fire_ns,omitzero"`
	ActionCount    int       `json:"action_count"`
	Spec           *RuleSpec `json:"spec,omitempty"`
}

// RuleFireRecord records one completed execution of a triggered rule's action chain.
type RuleFireRecord struct {
	FireID      uint64           `json:"fire_id"`
	RuleID      string           `json:"rule_id"`
	RuleName    string           `json:"rule_name,omitempty"`
	Hit         uint64           `json:"hit"`
	Event       string           `json:"event"`
	TimestampNS int64            `json:"ts_ns"`
	Frame       uint64           `json:"frame,omitzero"`
	Seq         uint64           `json:"seq,omitzero"`
	Summary     RuleEventSummary `json:"summary"`
	Chain       ChainResult      `json:"chain"`
}

// ParseScreenshotArgs parses JSON or key=value / flag tokens into a ScreenshotRequest.
func ParseScreenshotArgs(args []string, rawArgs string) (ScreenshotRequest, error) {
	var req ScreenshotRequest
	trimmed := strings.TrimSpace(rawArgs)
	if strings.HasPrefix(trimmed, "{") {
		if err := json.Unmarshal([]byte(trimmed), &req); err != nil {
			return ScreenshotRequest{}, fmt.Errorf("screenshot: invalid JSON payload: %w", err)
		}
		return req, validateScreenshotReq(req)
	}

	for i := 0; i < len(args); i++ {
		tok := strings.TrimSpace(args[i])
		if tok == "" {
			continue
		}
		if strings.HasPrefix(tok, "-") {
			name, val, hasEq := strings.Cut(strings.TrimLeft(tok, "-"), "=")
			nextVal := func() (string, error) {
				if hasEq {
					return val, nil
				}
				if i+1 >= len(args) {
					return "", fmt.Errorf("screenshot: flag %s requires a value", tok)
				}
				i++
				return args[i], nil
			}
			switch strings.ToLower(name) {
			case "o", "out":
				v, err := nextVal()
				if err != nil {
					return ScreenshotRequest{}, err
				}
				req.Out = v
			case "inline":
				if hasEq {
					b, err := strconv.ParseBool(val)
					if err != nil {
						return ScreenshotRequest{}, fmt.Errorf("screenshot: invalid inline %q", val)
					}
					req.Inline = b
				} else {
					req.Inline = true
				}
			case "backend":
				v, err := nextVal()
				if err != nil {
					return ScreenshotRequest{}, err
				}
				req.Backend = v
			case "crop":
				v, err := nextVal()
				if err != nil {
					return ScreenshotRequest{}, err
				}
				r, err := parseCropRect(v)
				if err != nil {
					return ScreenshotRequest{}, err
				}
				req.Crop = &r
			case "crop-px", "crop_px":
				v, err := nextVal()
				if err != nil {
					return ScreenshotRequest{}, err
				}
				px, err := parseCropPx(v)
				if err != nil {
					return ScreenshotRequest{}, err
				}
				req.CropPx = &px
			case "node", "node-id", "node_id":
				v, err := nextVal()
				if err != nil {
					return ScreenshotRequest{}, err
				}
				id, err := strconv.ParseUint(v, 10, 64)
				if err != nil || id == 0 {
					return ScreenshotRequest{}, fmt.Errorf("screenshot: invalid node id %q", v)
				}
				req.NodeID = id
			case "pad":
				v, err := nextVal()
				if err != nil {
					return ScreenshotRequest{}, err
				}
				p, err := strconv.ParseFloat(v, 32)
				if err != nil || p < 0 {
					return ScreenshotRequest{}, fmt.Errorf("screenshot: invalid pad %q", v)
				}
				req.Pad = float32(p)
			case "scale":
				v, err := nextVal()
				if err != nil {
					return ScreenshotRequest{}, err
				}
				s, err := strconv.ParseFloat(v, 32)
				if err != nil || s <= 0 {
					return ScreenshotRequest{}, fmt.Errorf("screenshot: invalid scale %q", v)
				}
				req.Scale = float32(s)
			default:
				return ScreenshotRequest{}, fmt.Errorf("screenshot: unknown option %q", tok)
			}
			continue
		}

		if k, v, ok := strings.Cut(tok, "="); ok {
			switch strings.ToLower(strings.TrimSpace(k)) {
			case "out", "o":
				req.Out = v
			case "inline":
				b, err := strconv.ParseBool(v)
				if err != nil {
					return ScreenshotRequest{}, fmt.Errorf("screenshot: invalid inline %q", v)
				}
				req.Inline = b
			case "backend":
				req.Backend = v
			case "crop":
				r, err := parseCropRect(v)
				if err != nil {
					return ScreenshotRequest{}, err
				}
				req.Crop = &r
			case "crop_px", "crop-px":
				px, err := parseCropPx(v)
				if err != nil {
					return ScreenshotRequest{}, err
				}
				req.CropPx = &px
			case "node", "node_id", "node-id":
				id, err := strconv.ParseUint(v, 10, 64)
				if err != nil || id == 0 {
					return ScreenshotRequest{}, fmt.Errorf("screenshot: invalid node id %q", v)
				}
				req.NodeID = id
			case "pad":
				p, err := strconv.ParseFloat(v, 32)
				if err != nil || p < 0 {
					return ScreenshotRequest{}, fmt.Errorf("screenshot: invalid pad %q", v)
				}
				req.Pad = float32(p)
			case "scale":
				s, err := strconv.ParseFloat(v, 32)
				if err != nil || s <= 0 {
					return ScreenshotRequest{}, fmt.Errorf("screenshot: invalid scale %q", v)
				}
				req.Scale = float32(s)
			default:
				return ScreenshotRequest{}, fmt.Errorf("screenshot: unknown argument %q", tok)
			}
			continue
		}

		if strings.EqualFold(tok, "inline") {
			req.Inline = true
			continue
		}
		if req.Out == "" {
			req.Out = tok
			continue
		}
		return ScreenshotRequest{}, fmt.Errorf("screenshot: unexpected argument %q", tok)
	}
	return req, validateScreenshotReq(req)
}

func validateScreenshotReq(req ScreenshotRequest) error {
	b := strings.ToLower(strings.TrimSpace(req.Backend))
	switch b {
	case "", "auto", "metal", "vulkan", "software", "d3d11":
	default:
		return fmt.Errorf("screenshot: unknown backend %q (expected auto|metal|vulkan|software)", req.Backend)
	}
	if req.Crop != nil && (req.Crop.W <= 0 || req.Crop.H <= 0) {
		return errors.New("screenshot: crop width and height must be positive")
	}
	if req.CropPx != nil && (req.CropPx[2] <= 0 || req.CropPx[3] <= 0) {
		return errors.New("screenshot: crop_px width and height must be positive")
	}
	if req.Pad < 0 {
		return errors.New("screenshot: pad must be non-negative")
	}
	if req.Scale < 0 {
		return errors.New("screenshot: scale must be positive")
	}
	return nil
}

func parseCropRect(s string) (Rect, error) {
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return Rect{}, fmt.Errorf("screenshot: invalid crop %q (expected x,y,w,h)", s)
	}
	var vals [4]float32
	for i := range 4 {
		v, err := strconv.ParseFloat(strings.TrimSpace(parts[i]), 32)
		if err != nil {
			return Rect{}, fmt.Errorf("screenshot: invalid crop %q: %w", s, err)
		}
		vals[i] = float32(v)
	}
	return Rect{X: vals[0], Y: vals[1], W: vals[2], H: vals[3]}, nil
}

func parseCropPx(s string) ([4]int, error) {
	var out [4]int
	parts := strings.Split(s, ",")
	if len(parts) != 4 {
		return out, fmt.Errorf("screenshot: invalid crop_px %q (expected x,y,w,h)", s)
	}
	for i := range 4 {
		v, err := strconv.Atoi(strings.TrimSpace(parts[i]))
		if err != nil {
			return out, fmt.Errorf("screenshot: invalid crop_px %q: %w", s, err)
		}
		out[i] = v
	}
	return out, nil
}
