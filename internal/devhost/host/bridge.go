package host

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

type vaultListEntry struct {
	Key   string `json:"key"`
	Bytes int    `json:"bytes"`
}

type vaultStatusResult struct {
	KeyCount   int              `json:"key_count"`
	TotalBytes int              `json:"total_bytes"`
	Keys       []string         `json:"keys"`
	Entries    []vaultListEntry `json:"entries,omitempty"`
	Cleared    bool             `json:"cleared,omitempty"`
}

// ctlBridge exposes Process A's unified DevTools control server and lazily
// proxies UI/L2/probe commands to Process B's internal ctl server.
type ctlBridge struct {
	h                *Host
	srv              *ctl.Server
	supportsAttached bool

	upMu   sync.Mutex
	upAddr string
	upCli  *ctl.Client

	mountMu  sync.RWMutex
	mount    ctl.MountConfig
	onMount  func(ctl.MountConfig) (ctl.MountConfig, error)
	getMount func() ctl.MountConfig

	closed atomic.Bool
}

func newCtlBridge(h *Host, ctlAddr, upstreamAddr string) (*ctlBridge, error) {
	supportsAttached := false
	if h != nil && h.b != nil {
		if ap, ok := h.b.(driver.AttachedPanelBackend); ok {
			supportsAttached = ap.SupportsAttachedPanel()
		}
	}

	defaultMount := ctl.MountConfig{Mode: ctl.MountInWindow}
	if supportsAttached {
		defaultMount = ctl.MountConfig{
			Mode:   ctl.MountAttachedPanel,
			Edge:   "right",
			Width:  360,
			Height: 640,
		}
	}

	b := &ctlBridge{
		h:                h,
		supportsAttached: supportsAttached,
		upAddr:           strings.TrimSpace(upstreamAddr),
		mount:            defaultMount,
	}

	srv, err := ctl.ListenWithOptions(ctlAddr, nil, ctl.ServerOptions{
		DisableGlobals: true,
		Capabilities:   b.capabilities,
		Commands: map[string]ctl.RawCommandHandler{
			ctl.CmdExplainPixel: b.handleExplainPixel,
			ctl.CmdFrameCapture: b.handleFrameCapture,
			ctl.CmdJankBundle:   b.handleJankBundle,
			ctl.CmdVault:        b.handleVault,
			ctl.CmdDevMount:     b.handleDevMount,
		},
		Fallback: b.fallback,
	})
	if err != nil {
		return nil, err
	}
	b.srv = srv
	return b, nil
}

func (b *ctlBridge) Addr() string {
	if b == nil || b.srv == nil {
		return ""
	}
	return b.srv.Addr()
}

func (b *ctlBridge) SetUpstream(addr string) {
	if b == nil {
		return
	}
	addr = strings.TrimSpace(addr)
	b.upMu.Lock()
	if b.upAddr != addr {
		if b.upCli != nil {
			_ = b.upCli.Close()
			b.upCli = nil
		}
		b.upAddr = addr
	}
	b.upMu.Unlock()
}

func (b *ctlBridge) Close() error {
	if b == nil || b.closed.Swap(true) {
		return nil
	}
	var err error
	if b.srv != nil {
		err = b.srv.Close()
	}
	b.upMu.Lock()
	if b.upCli != nil {
		_ = b.upCli.Close()
		b.upCli = nil
	}
	b.upMu.Unlock()
	return err
}

func (b *ctlBridge) capabilities() ctl.Capabilities {
	return ctl.Capabilities{
		LiveHost:      true,
		AttachedPanel: b.supportsAttached,
		FrameCapture:  true,
		ExplainPixel:  true,
		StateVault:    true,
	}
}

func (b *ctlBridge) hasUpstream() bool {
	if b == nil || b.closed.Load() {
		return false
	}
	b.upMu.Lock()
	has := b.upAddr != ""
	b.upMu.Unlock()
	return has
}

func (b *ctlBridge) upstreamCommand(rawLine string) (ctl.Response, error) {
	if b == nil || b.closed.Load() {
		return ctl.Response{}, errors.New("ctl bridge: closed")
	}
	b.upMu.Lock()
	defer b.upMu.Unlock()

	if b.upAddr == "" {
		return ctl.Response{}, errors.New("ctl bridge: upstream process offline")
	}
	if b.upCli == nil {
		cli, err := ctl.Dial(b.upAddr)
		if err != nil {
			return ctl.Response{}, fmt.Errorf("ctl bridge: upstream %q offline: %w", b.upAddr, err)
		}
		b.upCli = cli
	}
	resp, err := b.upCli.Command(rawLine)
	if err != nil {
		_ = b.upCli.Close()
		b.upCli = nil

		cli, derr := ctl.Dial(b.upAddr)
		if derr != nil {
			return ctl.Response{}, fmt.Errorf("ctl bridge: upstream %q offline: %w", b.upAddr, derr)
		}
		b.upCli = cli
		resp, err = b.upCli.Command(rawLine)
		if err != nil {
			_ = b.upCli.Close()
			b.upCli = nil
			return ctl.Response{}, err
		}
	}
	return resp, nil
}

func (b *ctlBridge) fallback(rawLine string) (ctl.Response, bool, error) {
	resp, err := b.upstreamCommand(rawLine)
	if err != nil {
		return ctl.Response{}, false, err
	}
	return resp, true, nil
}

func (b *ctlBridge) snapshotLivePlanAndPixels(needPixels bool) (plan scene.FramePlan, hasPlan bool, pix []byte, stride, w, h int, scale float32) {
	if b.h == nil {
		return plan, false, nil, 0, 0, 0, 1
	}
	var hasApp bool
	ran := b.h.runOnMainSafe(func() {
		if b.h.hasAppFrame.Load() {
			deepCopyFramePlan(&plan, &b.h.appPlan)
			hasApp = true
		}
		_, _, ds := b.h.currentSurfaceSize()
		scale = float32(ds)
		if needPixels {
			pix, stride, w, h, _ = b.h.readPixelsOnMain()
		}
	})
	if ran && hasApp {
		if plan.Scale > 0 {
			scale = plan.Scale
		}
		return plan, true, pix, stride, w, h, scale
	}
	if b.h.xray != nil && b.h.xray.snapshotLatestPlan(&plan) {
		if plan.Scale > 0 {
			scale = plan.Scale
		}
		if needPixels {
			pix, stride, w, h, _ = b.h.LastPixels()
		}
		return plan, true, pix, stride, w, h, scale
	}
	if needPixels && !ran {
		pix, stride, w, h, _ = b.h.LastPixels()
	}
	return plan, false, pix, stride, w, h, scale
}

func (b *ctlBridge) handleExplainPixel(args []string, _ string) (any, error) {
	if len(args) < 2 {
		return nil, errors.New("usage: explain-pixel <x> <y>")
	}
	xf, err := strconv.ParseFloat(args[0], 64)
	if err != nil {
		return nil, fmt.Errorf("invalid x %q: %w", args[0], err)
	}
	yf, err := strconv.ParseFloat(args[1], 64)
	if err != nil {
		return nil, fmt.Errorf("invalid y %q: %w", args[1], err)
	}
	x := int(math.Round(xf))
	y := int(math.Round(yf))

	plan, hasPlan, pix, stride, w, h, scale := b.snapshotLivePlanAndPixels(true)
	var planPtr *scene.FramePlan
	if hasPlan {
		planPtr = &plan
	}
	res := explainPixel(x, y, planPtr, pix, stride, w, h, scale)

	if b.hasUpstream() {
		if resp, err := b.upstreamCommand(fmt.Sprintf("pick %d %d", x, y)); err == nil && resp.OK && len(resp.Data) > 0 {
			var hits []struct {
				ID     uint64 `json:"id"`
				TestID string `json:"test_id"`
				Label  string `json:"label"`
			}
			if jerr := json.Unmarshal(resp.Data, &hits); jerr == nil && len(hits) > 0 {
				res.L2HitIDs = make([]uint64, len(hits))
				for i, hit := range hits {
					res.L2HitIDs[i] = hit.ID
				}
				res.L2TopTestID = hits[0].TestID
				res.L2TopLabel = hits[0].Label
			}
		}
	}
	return res, nil
}

func (b *ctlBridge) handleFrameCapture(args []string, _ string) (any, error) {
	sub := "now"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "now":
		if b.h == nil || b.h.xray == nil {
			return nil, errors.New("frame-capture: xray store unavailable")
		}
		var (
			sum      ctl.FrameCaptureSummary
			captured bool
		)
		ran := b.h.runOnMainSafe(func() {
			if b.h.hasAppFrame.Load() {
				sum = b.h.xray.capture(&b.h.appPlan, b.h.nowFn().UnixNano())
				captured = true
			}
		})
		if captured {
			return sum, nil
		}
		if !ran {
			if last, ok := b.h.xray.last(); ok {
				return last, nil
			}
		}
		return nil, errors.New("frame-capture: no app frame available")

	case "last":
		sum, ok := b.h.xray.last()
		if !ok {
			return nil, errors.New("frame-capture: no captures recorded")
		}
		return sum, nil

	case "list":
		return b.h.xray.list(), nil

	case "clear":
		b.h.xray.clear()
		return map[string]any{"cleared": true}, nil

	case "arm":
		b.h.xray.armCapture()
		return map[string]any{"armed": true}, nil

	default:
		return nil, fmt.Errorf("unknown frame-capture subcommand %q (expected now|last|list|clear)", sub)
	}
}

func (b *ctlBridge) handleJankBundle(args []string, _ string) (any, error) {
	limit := 32
	if len(args) > 0 {
		v, err := strconv.Atoi(args[0])
		if err != nil || v <= 0 {
			return nil, fmt.Errorf("invalid limit %q", args[0])
		}
		limit = v
	}

	var recs []probe.FrameRecord
	if b.hasUpstream() {
		if resp, err := b.upstreamCommand("jank"); err == nil && resp.OK && len(resp.Data) > 0 {
			_ = json.Unmarshal(resp.Data, &recs)
		}
	}

	var captures []ctl.FrameCaptureSummary
	if b.h != nil && b.h.xray != nil {
		captures = b.h.xray.list()
	}

	thresholdMS := 16.6
	for _, r := range recs {
		if r.FrameBudget > 0 {
			thresholdMS = float64(r.FrameBudget) / float64(time.Millisecond)
			break
		}
	}

	frames := make([]ctl.JankFrameEntry, 0, max(len(recs), len(captures)))
	if len(recs) > 0 {
		for _, r := range recs {
			entry := ctl.JankFrameEntry{
				Seq:         r.Seq,
				TimestampNS: r.Timestamp.Nanoseconds(),
				TotalNS:     r.Total.Nanoseconds(),
				BuildNS:     r.Phases[probe.PhaseBuild].Nanoseconds(),
				LayoutNS:    r.Phases[probe.PhaseLayout].Nanoseconds(),
				CommitNS:    r.Phases[probe.PhaseCommit].Nanoseconds(),
				CompileNS:   r.Phases[probe.PhaseCompile].Nanoseconds(),
				RenderNS:    (r.Phases[probe.PhaseGPUEncode] + r.Phases[probe.PhaseGPUPresent]).Nanoseconds(),
				DirtyScopes: jankDirtyScopesForRecord(r),
				PrimCount:   int(r.Instances),
				BatchCount:  int(r.Draws),
			}
			if capMatch := matchCaptureForJank(r.Timestamp.Nanoseconds(), captures); capMatch != nil {
				entry.CaptureID = capMatch.CaptureID
				if entry.PrimCount == 0 {
					entry.PrimCount = capMatch.PrimCount
				}
				if entry.BatchCount == 0 {
					entry.BatchCount = capMatch.BatchCount
				}
			}
			frames = append(frames, entry)
		}
	} else if len(captures) > 0 {
		for _, c := range captures {
			frames = append(frames, ctl.JankFrameEntry{
				Seq:         c.CaptureID,
				TimestampNS: c.TimestampNS,
				PrimCount:   c.PrimCount,
				BatchCount:  c.BatchCount,
				CaptureID:   c.CaptureID,
			})
		}
	}

	if limit > 0 && len(frames) > limit {
		frames = frames[len(frames)-limit:]
	}

	return ctl.JankBundleResult{
		ThresholdMS: thresholdMS,
		Frames:      frames,
	}, nil
}

func jankDirtyScopesForRecord(r probe.FrameRecord) []string {
	var scopes []string
	if r.RootRebuild {
		scopes = append(scopes, "root-rebuild")
	}
	if r.RebuiltScopes > 0 {
		scopes = append(scopes, fmt.Sprintf("rebuilt:%d", r.RebuiltScopes))
	}
	if r.Wake != probe.WakeNone {
		scopes = append(scopes, "wake:"+r.Wake.String())
	}
	if r.FullDamage {
		scopes = append(scopes, "full-damage")
	}
	if r.BlurPasses > 0 {
		scopes = append(scopes, fmt.Sprintf("blur:%d", r.BlurPasses))
	}
	return scopes
}

func matchCaptureForJank(tsNS int64, captures []ctl.FrameCaptureSummary) *ctl.FrameCaptureSummary {
	if len(captures) == 0 {
		return nil
	}
	if tsNS <= 0 {
		return &captures[len(captures)-1]
	}
	bestIdx := len(captures) - 1
	bestDiff := int64(-1)
	for i := range captures {
		cts := captures[i].TimestampNS
		if cts <= 0 {
			continue
		}
		d := cts - tsNS
		if d < 0 {
			d = -d
		}
		if bestDiff < 0 || d < bestDiff {
			bestDiff = d
			bestIdx = i
		}
	}
	// If record and capture timestamps come from unrelated clock epochs, fall back to latest.
	if bestDiff > int64(5*time.Second) {
		bestIdx = len(captures) - 1
	}
	return &captures[bestIdx]
}

func (b *ctlBridge) handleVault(args []string, _ string) (any, error) {
	sub := "list"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "list":
		res := vaultStatusResult{Keys: []string{}}
		if b.h == nil || b.h.vault == nil {
			return res, nil
		}
		entries := b.h.vault.GetAll()
		slices.SortFunc(entries, func(a, c proto.StateEntry) int {
			return strings.Compare(a.Key, c.Key)
		})
		res.KeyCount, res.TotalBytes = b.h.vault.Stats()
		res.Keys = make([]string, len(entries))
		res.Entries = make([]vaultListEntry, len(entries))
		for i, e := range entries {
			res.Keys[i] = e.Key
			res.Entries[i] = vaultListEntry{Key: e.Key, Bytes: len(e.Value)}
		}
		return res, nil

	case "clear":
		if b.h != nil {
			b.h.ClearStateVault()
		}
		return vaultStatusResult{
			KeyCount:   0,
			TotalBytes: 0,
			Keys:       []string{},
			Cleared:    true,
		}, nil

	default:
		return nil, fmt.Errorf("unknown vault subcommand %q (expected list|clear)", sub)
	}
}

func (b *ctlBridge) handleDevMount(args []string, rawArgs string) (any, error) {
	sub := "get"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "get":
		b.mountMu.RLock()
		mc := b.mount
		getFn := b.getMount
		b.mountMu.RUnlock()
		if getFn != nil {
			mc = getFn()
		}
		return mc, nil

	case "set":
		if len(args) < 2 {
			return nil, errors.New("usage: dev-mount set <json ctl.MountConfig>")
		}
		idx := strings.Index(strings.ToLower(rawArgs), "set")
		payload := ""
		if idx >= 0 {
			payload = strings.TrimSpace(rawArgs[idx+len("set"):])
		}
		if payload == "" {
			return nil, errors.New("usage: dev-mount set <json ctl.MountConfig>")
		}
		var mc ctl.MountConfig
		if err := json.Unmarshal([]byte(payload), &mc); err != nil {
			return nil, fmt.Errorf("invalid mount config JSON: %w", err)
		}
		switch mc.Mode {
		case ctl.MountInWindow, ctl.MountDetachedWindow:
		case ctl.MountAttachedPanel:
			if !b.supportsAttached {
				return nil, errors.New("dev-mount: attached_panel not supported by backend")
			}
			if mc.Edge == "" {
				mc.Edge = "right"
			}
		default:
			return nil, fmt.Errorf("dev-mount: invalid mount mode %q", mc.Mode)
		}
		if mc.Edge != "" {
			edge := strings.ToLower(strings.TrimSpace(mc.Edge))
			switch edge {
			case "left", "right", "top", "bottom":
				mc.Edge = edge
			default:
				return nil, fmt.Errorf("dev-mount: invalid edge %q", mc.Edge)
			}
		}
		if mc.Width < 0 || mc.Height < 0 {
			return nil, errors.New("dev-mount: width and height must be non-negative")
		}
		b.mountMu.Lock()
		onFn := b.onMount
		b.mount = mc
		b.mountMu.Unlock()
		if onFn != nil {
			actual, err := onFn(mc)
			if err != nil {
				return nil, err
			}
			b.mountMu.Lock()
			b.mount = actual
			b.mountMu.Unlock()
			return actual, nil
		}
		return mc, nil

	default:
		return nil, fmt.Errorf("unknown dev-mount subcommand %q (expected get|set)", sub)
	}
}
