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

	"github.com/ekesti/etch/gfx/gpu"
	"github.com/ekesti/etch/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/content"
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

	pumpMu      sync.Mutex
	pumpActive  bool
	pumpMask    probe.Mask
	pumpAddr    string
	pumpStop    chan struct{}
	pumpDone    chan struct{}
	pumpCli     *ctl.Client
	rulesWanted atomic.Bool
	rulesMask   atomic.Uint32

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
		OnRulesChanged: b.onRulesChanged,
		Commands: map[string]ctl.RawCommandHandler{
			ctl.CmdPixel:      b.handlePixel,
			ctl.CmdXray:       b.handleXray,
			ctl.CmdJank:       b.handleJank,
			"frames":          b.handleFrames,
			ctl.CmdVault:      b.handleVault,
			ctl.CmdMount:      b.handleMount,
			ctl.CmdL1:         b.handleL1,
			ctl.CmdAudit:      b.handleAudit,
			ctl.CmdScreenshot: b.handleScreenshot,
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

func (b *ctlBridge) resetUpstreamConn() {
	if b == nil {
		return
	}
	b.upMu.Lock()
	if b.upCli != nil {
		_ = b.upCli.Close()
		b.upCli = nil
	}
	b.upMu.Unlock()
}

func (b *ctlBridge) SetUpstream(addr string) {
	if b == nil {
		return
	}
	addr = strings.TrimSpace(addr)
	changed := false
	b.upMu.Lock()
	if b.upAddr != addr {
		if b.upCli != nil {
			_ = b.upCli.Close()
			b.upCli = nil
		}
		b.upAddr = addr
		changed = true
		if b.h != nil {
			b.h.lastSeenJankTotal.Store(0)
			b.h.lastSeenJankSeq.Store(0)
		}
	}
	b.upMu.Unlock()
	if changed && b.rulesWanted.Load() {
		b.syncRulePump(true, probe.Mask(b.rulesMask.Load()))
	}
	if changed && addr != "" && b.h != nil && b.h.mount != nil && b.h.mount.isOpen() {
		b.h.mount.scheduleRefresh(devtools.RefreshMaskTab | devtools.RefreshMaskTree)
	}
}

func (b *ctlBridge) Close() error {
	if b == nil || b.closed.Swap(true) {
		return nil
	}
	b.stopRulePump()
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
		L1State:       true,
		Screenshot:    true,
		Chain:         true,
		Rules:         true,
	}
}

func (b *ctlBridge) hasUpstream() bool {
	return b.upstreamAddr() != ""
}

func (b *ctlBridge) upstreamAddr() string {
	if b == nil || b.closed.Load() {
		return ""
	}
	b.upMu.Lock()
	addr := b.upAddr
	b.upMu.Unlock()
	return addr
}

func (b *ctlBridge) onRulesChanged(active bool, needMask probe.Mask) {
	b.rulesWanted.Store(active)
	b.rulesMask.Store(uint32(needMask))
	b.syncRulePump(active, needMask)
}

func (b *ctlBridge) syncRulePump(active bool, needMask probe.Mask) {
	if b == nil {
		return
	}
	addr := ""
	if active && !b.closed.Load() {
		addr = b.upstreamAddr()
	}

	b.pumpMu.Lock()
	alreadySame := b.pumpActive && addr != "" && b.pumpAddr == addr && (needMask&^b.pumpMask) == 0
	if !active || addr == "" || !alreadySame {
		stopCh := b.pumpStop
		doneCh := b.pumpDone
		cli := b.pumpCli
		b.pumpActive = false
		b.pumpAddr = ""
		b.pumpMask = 0
		b.pumpStop = nil
		b.pumpDone = nil
		b.pumpCli = nil
		if stopCh != nil || doneCh != nil {
			b.pumpMu.Unlock()
			if stopCh != nil {
				close(stopCh)
			}
			if cli != nil {
				_ = cli.Close()
			}
			if doneCh != nil {
				<-doneCh
			}
			b.pumpMu.Lock()
		}
	} else {
		b.pumpMu.Unlock()
		return
	}

	if active && addr != "" && !b.closed.Load() {
		stopCh := make(chan struct{})
		doneCh := make(chan struct{})
		b.pumpActive = true
		b.pumpAddr = addr
		b.pumpMask = needMask
		b.pumpStop = stopCh
		b.pumpDone = doneCh
		go b.runRuleStreamPump(addr, needMask, stopCh, doneCh)
	}
	b.pumpMu.Unlock()
}

func (b *ctlBridge) stopRulePump() {
	b.syncRulePump(false, 0)
}

func (b *ctlBridge) runRuleStreamPump(addr string, needMask probe.Mask, stopCh, doneCh chan struct{}) {
	defer close(doneCh)
	for {
		select {
		case <-stopCh:
			return
		default:
		}
		if b.closed.Load() || b.srv == nil {
			return
		}

		cli, err := ctl.Dial(addr)
		if err != nil {
			timer := time.NewTimer(100 * time.Millisecond)
			select {
			case <-stopCh:
				timer.Stop()
				return
			case <-timer.C:
				continue
			}
		}

		b.pumpMu.Lock()
		stillValid := b.pumpStop == stopCh && !b.closed.Load()
		if stillValid {
			b.pumpCli = cli
		}
		b.pumpMu.Unlock()
		if !stillValid {
			_ = cli.Close()
			return
		}

		if needMask != probe.MaskOff {
			_, _ = cli.Command("probe mask add " + formatPumpMask(needMask))
		}
		if err := cli.StartStream(50, 0); err != nil {
			_ = cli.Close()
			timer := time.NewTimer(100 * time.Millisecond)
			select {
			case <-stopCh:
				timer.Stop()
				return
			case <-timer.C:
				continue
			}
		}

		var tick struct {
			Frames []probe.FrameRecord      `json:"frames"`
			Inputs []probe.InputRecord      `json:"inputs"`
			Scopes []probe.ScopeAttribution `json:"scopes"`
		}
		for {
			select {
			case <-stopCh:
				_ = cli.Close()
				return
			default:
			}
			resp, err := cli.ReadNext()
			if err != nil {
				break
			}
			if !resp.OK || len(resp.Data) == 0 {
				continue
			}
			tick.Frames = tick.Frames[:0]
			tick.Inputs = tick.Inputs[:0]
			tick.Scopes = tick.Scopes[:0]
			if err := json.Unmarshal(resp.Data, &tick); err != nil {
				continue
			}
			for _, f := range tick.Frames {
				b.srv.NotifyFrame(f)
			}
			for _, in := range tick.Inputs {
				b.srv.NotifyInput(in)
			}
			for _, sc := range tick.Scopes {
				b.srv.NotifyScope(sc)
			}
		}
		_ = cli.Close()
	}
}

func formatPumpMask(m probe.Mask) string {
	if m == probe.MaskOff {
		return "off"
	}
	if m == probe.MaskAll {
		return "all"
	}
	var parts []string
	if m&probe.MaskFrame != 0 {
		parts = append(parts, "frame")
	}
	if m&probe.MaskPhases != 0 {
		parts = append(parts, "phases")
	}
	if m&probe.MaskJank != 0 {
		parts = append(parts, "jank")
	}
	if m&probe.MaskAttribution != 0 {
		parts = append(parts, "attribution")
	}
	if m&probe.MaskGPU != 0 {
		parts = append(parts, "gpu")
	}
	if m&probe.MaskMemory != 0 {
		parts = append(parts, "memory")
	}
	if m&probe.MaskInput != 0 {
		parts = append(parts, "input")
	}
	if m&probe.MaskSpans != 0 {
		parts = append(parts, "spans")
	}
	if len(parts) == 0 {
		return "frame"
	}
	return strings.Join(parts, ",")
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

func (b *ctlBridge) forwardUpstreamJSON(cmdLine string) (any, error) {
	resp, err := b.upstreamCommand(cmdLine)
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		if resp.Error != "" {
			return nil, errors.New(resp.Error)
		}
		return nil, fmt.Errorf("%s: upstream error", cmdLine)
	}
	if len(resp.Data) == 0 {
		return nil, nil
	}
	return json.RawMessage(resp.Data), nil
}

func (b *ctlBridge) handlePixel(args []string, _ string) (any, error) {
	if len(args) < 2 {
		return nil, errors.New("usage: pixel <x> <y>")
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

func (b *ctlBridge) handleXray(args []string, _ string) (any, error) {
	sub := "now"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "now":
		if b.h == nil || b.h.xray == nil {
			return nil, errors.New("xray: store unavailable")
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
		return nil, errors.New("xray: no app frame available")

	case "last":
		sum, ok := b.h.xray.last()
		if !ok {
			return nil, errors.New("xray: no captures recorded")
		}
		return sum, nil

	case "list":
		list := b.h.xray.list()
		if len(list) == 0 && b.h != nil && b.h.xray != nil && !b.h.xray.userCleared.Load() && b.h.hasAppFrame.Load() {
			b.h.runOnMainSafe(func() {
				if b.h.hasAppFrame.Load() && !b.h.xray.userCleared.Load() && len(b.h.xray.list()) == 0 {
					b.h.xray.capture(&b.h.appPlan, b.h.nowFn().UnixNano())
				}
			})
			list = b.h.xray.list()
		}
		return list, nil

	case "clear":
		b.h.xray.clear()
		return map[string]any{"cleared": true}, nil

	case "arm":
		b.h.xray.armCapture()
		return map[string]any{"armed": true}, nil

	case "dump":
		var id uint64
		if len(args) > 1 {
			parsed, err := strconv.ParseUint(args[1], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid capture id %q", args[1])
			}
			id = parsed
		}
		dump, ok := b.h.xray.dumpByID(id)
		if !ok {
			return nil, errors.New("xray: no matching capture found")
		}
		return dump, nil

	default:
		return nil, fmt.Errorf("unknown xray subcommand %q (expected now|last|list|dump|clear|arm)", sub)
	}
}

func (b *ctlBridge) handleL1(_ []string, _ string) (any, error) {
	if b.hasUpstream() {
		resp, err := b.upstreamCommand(ctl.CmdL1)
		if err != nil {
			return nil, err
		}
		if !resp.OK {
			if resp.Error != "" {
				return nil, errors.New(resp.Error)
			}
			return nil, errors.New("l1: upstream error")
		}
		var res ctl.L1StateResult
		if len(resp.Data) > 0 {
			if err := json.Unmarshal(resp.Data, &res); err != nil {
				return nil, err
			}
		}
		if res.Scene.Primitives == 0 {
			if plan, hasPlan, _, _, _, _, _ := b.snapshotLivePlanAndPixels(false); hasPlan {
				res.Scene = sceneInfoFromPlan(&plan)
			}
		}
		return res, nil
	}
	var res ctl.L1StateResult
	if b.h != nil {
		res.TimestampNS = b.h.nowFn().UnixNano()
	}
	if plan, hasPlan, _, _, _, _, _ := b.snapshotLivePlanAndPixels(false); hasPlan {
		res.Scene = sceneInfoFromPlan(&plan)
	}
	return res, nil
}

func sceneInfoFromPlan(p *scene.FramePlan) ctl.L1SceneInfo {
	if p == nil {
		return ctl.L1SceneInfo{}
	}
	prims := p.Stats.LivePrimitives
	if prims <= 0 {
		if len(p.Batches) > 0 {
			for _, batch := range p.Batches {
				prims += int(batch.Range.Count)
			}
		} else {
			prims = len(p.Primitives)
		}
	}
	earlyZ := int(p.EarlyZTotalPrims)
	if earlyZ == 0 && len(p.EarlyZBatches) > 0 {
		for _, eb := range p.EarlyZBatches {
			earlyZ += int(eb.Range.Count)
		}
	}
	return ctl.L1SceneInfo{
		Layers:      len(p.Layers),
		Primitives:  prims,
		Batches:     len(p.Batches),
		EarlyZPrims: earlyZ,
		DamageRects: len(p.DamageRects),
		FullDamage:  p.FullDamage,
	}
}

func (b *ctlBridge) handleFrames(_ []string, rawArgs string) (any, error) {
	if !b.hasUpstream() {
		if b.h != nil {
			if recents := b.h.recentHostTimings(0); len(recents) > 0 {
				out := make([]map[string]any, len(recents))
				for i := range recents {
					cp := recents[i]
					out[i] = map[string]any{
						"Frame":     cp.FrameSeq,
						"Draws":     cp.HostDraws,
						"Instances": cp.HostInstances,
						"host":      &cp,
					}
				}
				return out, nil
			}
		}
		return []any{}, nil
	}
	cmd := "frames"
	if s := strings.TrimSpace(rawArgs); s != "" {
		cmd += " " + s
	}
	resp, err := b.upstreamCommand(cmd)
	if err != nil {
		return nil, err
	}
	if !resp.OK {
		if resp.Error != "" {
			return nil, errors.New(resp.Error)
		}
		return nil, errors.New("upstream frames failed")
	}
	var items []map[string]any
	if err := json.Unmarshal(resp.Data, &items); err != nil {
		return resp.Data, nil
	}
	if b.h != nil {
		for i := range items {
			var seq uint64
			if v, ok := items[i]["Frame"].(float64); ok && v > 0 {
				seq = uint64(v)
			}
			if seq != 0 {
				if ht, ok := b.h.lookupHostTiming(seq); ok {
					cp := ht
					items[i]["host"] = &cp
				}
			}
		}
	}
	return items, nil
}

func (b *ctlBridge) handleJank(args []string, rawArgs string) (any, error) {
	if len(args) > 0 && strings.EqualFold(args[0], "bundle") {
		return b.handleJankBundle(args[1:], rawArgs)
	}
	line := ctl.CmdJank
	if strings.TrimSpace(rawArgs) != "" {
		line += " " + strings.TrimSpace(rawArgs)
	}
	return b.forwardUpstreamJSON(line)
}

func (b *ctlBridge) handleAudit(args []string, rawArgs string) (any, error) {
	if len(args) == 0 {
		return b.handleAuditAll()
	}
	sub := strings.ToLower(args[0])
	switch sub {
	case "parity":
		return b.handleAuditParity(args[1:], rawArgs)
	case "all":
		return b.handleAuditAll()
	default:
		line := ctl.CmdAudit
		if strings.TrimSpace(rawArgs) != "" {
			line += " " + strings.TrimSpace(rawArgs)
		}
		return b.forwardUpstreamJSON(line)
	}
}

func (b *ctlBridge) handleAuditAll() (ctl.AuditAllResult, error) {
	var out ctl.AuditAllResult
	if b.hasUpstream() {
		resp, err := b.upstreamCommand(ctl.CmdAudit + " all")
		if err != nil {
			return out, err
		}
		if !resp.OK {
			if resp.Error != "" {
				return out, errors.New(resp.Error)
			}
			return out, errors.New("audit all: upstream error")
		}
		if len(resp.Data) > 0 {
			_ = json.Unmarshal(resp.Data, &out)
		}
	}
	if parityAny, err := b.handleAuditParity(nil, ""); err == nil {
		if parity, ok := parityAny.(ctl.AuditParityResult); ok {
			out.Parity = &parity
		}
	}
	return out, nil
}

func (b *ctlBridge) handleJankBundle(args []string, _ string) (any, error) {
	limit := 32
	for i := 0; i < len(args); i++ {
		a := args[i]
		if val, ok := strings.CutPrefix(a, "--limit="); ok {
			v, err := strconv.Atoi(val)
			if err != nil || v < 0 {
				return nil, fmt.Errorf("invalid --limit %q", val)
			}
			limit = v
			continue
		}
		if a == "--limit" {
			if i+1 >= len(args) {
				return nil, errors.New("--limit requires a value")
			}
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil || v < 0 {
				return nil, fmt.Errorf("invalid --limit %q", args[i])
			}
			limit = v
			continue
		}
		v, err := strconv.Atoi(a)
		if err != nil || v <= 0 {
			return nil, fmt.Errorf("invalid limit %q", a)
		}
		limit = v
	}

	var recs []probe.FrameRecord
	var attrs []ctl.ScopeAttributionOut
	if b.hasUpstream() {
		if resp, err := b.upstreamCommand("jank"); err == nil && resp.OK && len(resp.Data) > 0 {
			_ = json.Unmarshal(resp.Data, &recs)
		}
		if resp, err := b.upstreamCommand("scopes"); err == nil && resp.OK && len(resp.Data) > 0 {
			_ = json.Unmarshal(resp.Data, &attrs)
		}
	}

	var captures []ctl.FrameCaptureSummary
	if b.h != nil && b.h.xray != nil {
		captures = b.h.xray.list()
	}

	if b.h != nil && len(recs) > 0 {
		var maxSeq uint64
		for _, r := range recs {
			if r.Seq > maxSeq {
				maxSeq = r.Seq
			}
		}
		prevSeq := b.h.lastSeenJankSeq.Load()
		prevTot := b.h.lastSeenJankTotal.Load()
		curTot := uint64(len(recs))
		hasNew := (maxSeq > 0 && maxSeq != prevSeq) || (maxSeq == 0 && curTot > prevTot)
		if hasNew {
			b.h.lastSeenJankSeq.Store(maxSeq)
			b.h.lastSeenJankTotal.Store(curTot)
			if b.h.xray != nil {
				if len(captures) == 0 && b.h.hasAppFrame.Load() {
					b.h.runOnMainSafe(func() {
						if b.h.hasAppFrame.Load() {
							b.h.xray.autoCaptureJankOnMain(&b.h.appPlan, b.h.nowFn().UnixNano())
						}
					})
					captures = b.h.xray.list()
				} else {
					b.h.xray.armCapture()
				}
			}
		}
	}

	thresholdMS := 16.6
	for _, r := range recs {
		if r.FrameBudget > 0 {
			thresholdMS = float64(r.FrameBudget) / float64(time.Millisecond)
			break
		}
	}

	frames := make([]ctl.JankFrameEntry, 0, len(recs))
	if len(recs) > 0 {
		for _, r := range recs {
			var wakeStr string
			if r.Wake != probe.WakeNone {
				wakeStr = r.Wake.String()
			}
			entry := ctl.JankFrameEntry{
				Seq:           r.Seq,
				Frame:         r.Frame,
				TimestampNS:   r.Timestamp.Nanoseconds(),
				TotalNS:       r.Total.Nanoseconds(),
				InputNS:       r.Phases[probe.PhaseInput].Nanoseconds(),
				AnimateNS:     r.Phases[probe.PhaseAnimate].Nanoseconds(),
				BuildNS:       r.Phases[probe.PhaseBuild].Nanoseconds(),
				LayoutNS:      r.Phases[probe.PhaseLayout].Nanoseconds(),
				CommitNS:      r.Phases[probe.PhaseCommit].Nanoseconds(),
				CompileNS:     r.Phases[probe.PhaseCompile].Nanoseconds(),
				RenderNS:      (r.Phases[probe.PhaseGPUEncode] + r.Phases[probe.PhaseGPUPresent]).Nanoseconds(),
				AccessNS:      r.Phases[probe.PhaseAccess].Nanoseconds(),
				WakeReason:    wakeStr,
				WakeSource:    r.WakeSource,
				DirtyMask:     jankDirtyMaskNames(r.DirtyMask),
				RebuiltScopes: r.RebuiltScopes,
				RootRebuild:   r.RootRebuild,
				ResidencyTier: jankResidencyTierName(r.ResidencyTier),
				ClipTiers:     r.ClipTiers,
				UploadedBytes: r.UploadedBytes,
				DamageRects:   r.DamageRects,
				BlurPasses:    r.BlurPasses,
				FullDamage:    r.FullDamage,
				DirtyScopes:   jankDirtyScopesForRecord(r, attrs),
				ScopeIDs:      matchScopeIDsForJank(r, attrs),
				PrimCount:     int(r.Instances),
				BatchCount:    int(r.Draws),
				GCCycles:      r.GCCycles,
				GCPauseNS:     r.GCPauseNS,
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
			if b.h != nil {
				if ht, ok := b.h.lookupHostTiming(r.Frame); ok {
					cp := ht
					entry.Host = &cp
				}
			}
			entry.Cause = synthesizeJankCause(r, entry.PrimCount)
			frames = append(frames, entry)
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

func jankDirtyMaskNames(raw uint8) []string {
	m := content.DirtyScope(raw)
	if m == 0 {
		return nil
	}
	var out []string
	if m&content.DirtyParam != 0 {
		out = append(out, "param")
	}
	if m&content.DirtyLayout != 0 {
		out = append(out, "layout")
	}
	if m&content.DirtyTree != 0 {
		out = append(out, "tree")
	}
	if m&content.DirtyAccess != 0 {
		out = append(out, "access")
	}
	if m&content.DirtyPaint != 0 {
		out = append(out, "paint")
	}
	if m&content.DirtyMotion != 0 {
		out = append(out, "motion")
	}
	return out
}

func jankResidencyTierName(tier uint8) string {
	switch gpu.ResidencyTier(tier) {
	case gpu.ResidencyActive:
		return "active"
	case gpu.ResidencyTier1A:
		return "tier1a"
	case gpu.ResidencyTier1B:
		return "tier1b"
	case gpu.ResidencyHidden:
		return "hidden"
	case gpu.ResidencyLowMemory:
		return "low_memory"
	default:
		return fmt.Sprintf("tier(%d)", tier)
	}
}

func matchScopeIDsForJank(r probe.FrameRecord, attrs []ctl.ScopeAttributionOut) []uint32 {
	if len(attrs) == 0 {
		return nil
	}
	var ids []uint32
	for _, a := range attrs {
		match := (r.Frame != 0 && a.Frame == r.Frame) || (r.Frame == 0 && r.Seq != 0 && a.Seq == r.Seq)
		if !match {
			continue
		}
		if !slices.Contains(ids, a.ScopeID) {
			ids = append(ids, a.ScopeID)
		}
	}
	return ids
}

func synthesizeJankCause(r probe.FrameRecord, primCount int) string {
	type phaseItem struct {
		name string
		dur  time.Duration
	}
	phases := [8]phaseItem{
		{name: "Input", dur: r.Phases[probe.PhaseInput]},
		{name: "Animate", dur: r.Phases[probe.PhaseAnimate]},
		{name: "Build", dur: r.Phases[probe.PhaseBuild]},
		{name: "Layout", dur: r.Phases[probe.PhaseLayout]},
		{name: "Commit", dur: r.Phases[probe.PhaseCommit]},
		{name: "Compile", dur: r.Phases[probe.PhaseCompile]},
		{name: "Render", dur: r.Phases[probe.PhaseGPUEncode] + r.Phases[probe.PhaseGPUPresent]},
		{name: "Access", dur: r.Phases[probe.PhaseAccess]},
	}
	var best phaseItem
	for _, p := range phases {
		if p.dur > best.dur {
			best = p
		}
	}

	if r.RootRebuild {
		cause := "Root rebuild"
		if r.Wake != probe.WakeNone {
			w := r.Wake.String()
			if len(w) > 0 {
				w = strings.ToUpper(w[:1]) + w[1:]
			}
			cause += " under Wake:" + w
		}
		var extras []string
		if r.FullDamage {
			extras = append(extras, "full damage")
		}
		if primCount > 0 {
			extras = append(extras, fmt.Sprintf("%d prims", primCount))
		}
		if r.RebuiltScopes > 0 {
			extras = append(extras, fmt.Sprintf("%d rebuilt scopes", r.RebuiltScopes))
		}
		if len(extras) > 0 {
			cause += " — " + strings.Join(extras, ", ")
		}
		return cause
	}

	if best.dur > 0 && r.Total > 0 {
		pct := int(math.Round(float64(best.dur) * 100 / float64(r.Total)))
		ms := float64(best.dur) / float64(time.Millisecond)
		cause := fmt.Sprintf("%s bottleneck (%.1fms / %d%%)", best.name, ms, pct)
		switch {
		case r.RebuiltScopes > 0:
			cause += fmt.Sprintf(" — %d rebuilt scopes", r.RebuiltScopes)
		case r.FullDamage:
			cause += " — full damage"
		case r.BlurPasses > 0:
			cause += fmt.Sprintf(" — %d blur passes", r.BlurPasses)
		case r.UploadedBytes >= 1024:
			cause += fmt.Sprintf(" — %d KB uploaded", r.UploadedBytes/1024)
		case primCount > 0:
			cause += fmt.Sprintf(" — %d prims", primCount)
		}
		return cause
	}
	if r.Skipped {
		return "Frame skipped"
	}
	if r.FullDamage {
		return "Full damage redraw"
	}
	return "Slow frame"
}

func jankDirtyScopesForRecord(r probe.FrameRecord, attrs []ctl.ScopeAttributionOut) []string {
	var scopes []string
	if r.RootRebuild {
		scopes = append(scopes, "root-rebuild")
	}
	if r.RebuiltScopes > 0 {
		scopes = append(scopes, fmt.Sprintf("rebuilt:%d", r.RebuiltScopes))
	}
	for _, a := range attrs {
		match := (r.Frame != 0 && a.Frame == r.Frame) || (r.Frame == 0 && r.Seq != 0 && a.Seq == r.Seq)
		if !match {
			continue
		}
		if a.Label != "" {
			tag := fmt.Sprintf("S%d(%s)", a.ScopeID, a.Label)
			if !slices.Contains(scopes, tag) {
				scopes = append(scopes, tag)
			}
		}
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

func (b *ctlBridge) handleMount(args []string, rawArgs string) (any, error) {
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
			return nil, errors.New("usage: mount set <json ctl.MountConfig>")
		}
		idx := strings.Index(strings.ToLower(rawArgs), "set")
		payload := ""
		if idx >= 0 {
			payload = strings.TrimSpace(rawArgs[idx+len("set"):])
		}
		if payload == "" {
			return nil, errors.New("usage: mount set <json ctl.MountConfig>")
		}
		var mc ctl.MountConfig
		if err := json.Unmarshal([]byte(payload), &mc); err != nil {
			return nil, fmt.Errorf("invalid mount config JSON: %w", err)
		}
		switch mc.Mode {
		case ctl.MountInWindow, ctl.MountDetachedWindow:
		case ctl.MountAttachedPanel:
			if !b.supportsAttached {
				return nil, errors.New("mount: attached_panel not supported by backend")
			}
			if mc.Edge == "" {
				mc.Edge = "right"
			}
		default:
			return nil, fmt.Errorf("mount: invalid mount mode %q", mc.Mode)
		}
		if mc.Edge != "" {
			edge := strings.ToLower(strings.TrimSpace(mc.Edge))
			switch edge {
			case "left", "right", "top", "bottom":
				mc.Edge = edge
			default:
				return nil, fmt.Errorf("mount: invalid edge %q", mc.Edge)
			}
		}
		if mc.Width < 0 || mc.Height < 0 {
			return nil, errors.New("mount: width and height must be non-negative")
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
		return nil, fmt.Errorf("unknown mount subcommand %q (expected get|set)", sub)
	}
}
