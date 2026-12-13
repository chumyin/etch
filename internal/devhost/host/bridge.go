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

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/devhost/devtools"
	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/internal/rt/probe"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
	"github.com/ekesti/etch/internal/os/input"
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

// ctlBridge exposes Process A's DevTools control server, handles host-owned L0/L1
// diagnostics (pixel, xray, capture, screenshot, vault, parity, mount), and
// lazily proxies Process B UI/L2 commands upstream.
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

func newCtlBridge(h *Host, ctlAddr, upstreamAddr string, rec *probe.Recorder) (*ctlBridge, error) {
	supportsAttached := h != nil && driver.SupportsAttachedPanel(h.cfg.Backend)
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

	var hooks ctl.Hooks
	if h != nil {
		hooks = h.ctlHooks()
	}
	srv, err := ctl.ListenWithOptions(ctlAddr, rec, ctl.ServerOptions{
		Hooks:          hooks,
		Capabilities:   b.capabilities,
		OnRulesChanged: b.onRulesChanged,
		Commands: map[string]ctl.RawCommandHandler{
			ctl.CmdPixel:      b.handlePixel,
			ctl.CmdXray:       b.handleXray,
			ctl.CmdCapture:    b.handleCapture,
			ctl.CmdJank:       b.handleJank,
			"frames":          b.handleFrames,
			ctl.CmdVault:      b.handleVault,
			ctl.CmdMount:      b.handleMount,
			ctl.CmdL1:         b.handleL1,
			ctl.CmdAudit:      b.handleAudit,
			ctl.CmdScreenshot: b.handleScreenshot,
			ctl.CmdInput:      b.handleInput,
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

func (b *ctlBridge) Server() *ctl.Server {
	if b == nil {
		return nil
	}
	return b.srv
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
	if changed && b.h != nil && b.h.mount != nil && addr != "" {
		if b.h.mount.IsOpen() {
			b.h.mount.syncUpstreamProbeAsync(true)
		}
		b.h.mount.ScheduleRefresh(devtools.RefreshMaskAll)
	}
	if changed && b.rulesWanted.Load() {
		b.syncRulePump(true, probe.Mask(b.rulesMask.Load()))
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
		Screenshot:    true,
		Chain:         true,
		Rules:         true,
	}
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

func (b *ctlBridge) hasUpstream() bool { return b.upstreamAddr() != "" }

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
		stopCh, doneCh, cli := b.pumpStop, b.pumpDone, b.pumpCli
		b.pumpActive, b.pumpAddr, b.pumpMask = false, "", 0
		b.pumpStop, b.pumpDone, b.pumpCli = nil, nil, nil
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
		stopCh, doneCh := make(chan struct{}), make(chan struct{})
		b.pumpActive, b.pumpAddr, b.pumpMask = true, addr, needMask
		b.pumpStop, b.pumpDone = stopCh, doneCh
		go b.runRuleStreamPump(addr, needMask, stopCh, doneCh)
	}
	b.pumpMu.Unlock()
}

func (b *ctlBridge) stopRulePump() { b.syncRulePump(false, 0) }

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
			tick.Frames, tick.Inputs, tick.Scopes = tick.Frames[:0], tick.Inputs[:0], tick.Scopes[:0]
			if json.Unmarshal(resp.Data, &tick) != nil {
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
	flags := []struct {
		bit  probe.Mask
		name string
	}{
		{probe.MaskFrame, "frame"},
		{probe.MaskPhases, "phases"},
		{probe.MaskJank, "jank"},
		{probe.MaskAttribution, "attribution"},
		{probe.MaskGPU, "gpu"},
		{probe.MaskMemory, "memory"},
		{probe.MaskInput, "input"},
		{probe.MaskSpans, "spans"},
	}
	for _, f := range flags {
		if m&f.bit != 0 {
			parts = append(parts, f.name)
		}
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

func (b *ctlBridge) snapshotLivePacketAndPixels(needPixels bool) (pkt proto.FramePacket, hasPkt bool, pix []byte, stride, w, h int, scale float32) {
	if b.h == nil {
		return pkt, false, nil, 0, 0, 0, 1
	}
	type liveSnap struct {
		pkt    proto.FramePacket
		hasPkt bool
		pix    []byte
		stride int
		w, h   int
		scale  float32
	}
	res, ran := runOnMainResult(b.h, func() liveSnap {
		var out liveSnap
		if b.h.hasPkt {
			deepCopyFramePacket(&out.pkt, &b.h.curPkt)
			out.hasPkt = true
		}
		if needPixels && len(b.h.lastPix) > 0 {
			out.pix = append([]byte(nil), b.h.lastPix...)
			out.stride, out.w, out.h, out.scale = b.h.lastStride, b.h.lastW, b.h.lastH, b.h.lastScale
		}
		return out
	})
	if ran {
		pkt, hasPkt, pix, stride, w, h, scale = res.pkt, res.hasPkt, res.pix, res.stride, res.w, res.h, res.scale
	}
	if !hasPkt && b.h.xray != nil && b.h.xray.latestPacket(&pkt) {
		hasPkt = true
	}
	if scale <= 0 {
		if pkt.Scene.Scale > 0 {
			scale = pkt.Scene.Scale
		} else {
			scale = 1
		}
	}
	return pkt, hasPkt, pix, stride, w, h, scale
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
	x, y := float32(xf), float32(yf)

	pkt, hasPkt, pix, stride, w, h, scale := b.snapshotLivePacketAndPixels(true)
	res := ctl.ExplainPixelResult{
		X:   x,
		Y:   y,
		Hex: "#00000000",
	}
	if len(pix) > 0 && w > 0 && h > 0 {
		px := min(max(int(math.Round(float64(x*scale))), 0), w-1)
		py := min(max(int(math.Round(float64(y*scale))), 0), h-1)
		off := py*max(stride, w*4) + px*4
		if off+3 < len(pix) {
			rgba := [4]uint8{pix[off], pix[off+1], pix[off+2], pix[off+3]}
			res.RGBA = rgba
			res.Hex = fmt.Sprintf("#%02x%02x%02x%02x", rgba[0], rgba[1], rgba[2], rgba[3])
		}
	}
	if hasPkt {
		sc := &pkt.Scene
		vp := sceneDIPViewport(sc)
		for i := len(sc.Items) - 1; i >= 0; i-- {
			it := &sc.Items[i]
			r := worldItemRect(sc, i, it, vp)
			if r.Empty() || float32(r.Min.X) > x || float32(r.Max.X) < x || float32(r.Min.Y) > y || float32(r.Max.Y) < y {
				continue
			}
			var nid uint64
			if i < len(pkt.DevItemToNode) {
				nid = pkt.DevItemToNode[i]
			}
			kind, _, _ := scene.UnpackItemKind(it.Kind)
			xfIdx, _ := scene.UnpackXFFlags(it.XFFlags)
			res.Primitives = append(res.Primitives, ctl.PixelPrimHit{
				Index:     i,
				Kind:      itemKindName(kind),
				NodeID:    nid,
				Transform: xfIdx,
				Bounds:    ctl.Rect{X: float32(r.Min.X), Y: float32(r.Min.Y), W: float32(r.Dx()), H: float32(r.Dy())},
				Opacity:   it.Color0[3],
			})
			if len(res.Primitives) >= 24 {
				break
			}
		}
	}
	if b.hasUpstream() {
		if resp, err := b.upstreamCommand(fmt.Sprintf("pick %v %v", x, y)); err == nil && resp.OK && len(resp.Data) > 0 {
			var pickObj struct {
				Hit    bool   `json:"hit"`
				NodeID uint64 `json:"node_id"`
				Node   *struct {
					ID     uint64 `json:"id"`
					TestID string `json:"test_id"`
					Label  string `json:"label"`
				} `json:"node"`
			}
			var hits []struct {
				ID     uint64 `json:"id"`
				TestID string `json:"test_id"`
				Label  string `json:"label"`
			}
			if json.Unmarshal(resp.Data, &pickObj) == nil && (pickObj.Hit || pickObj.NodeID != 0 || pickObj.Node != nil) {
				nid := pickObj.NodeID
				if pickObj.Node != nil {
					if pickObj.Node.ID != 0 {
						nid = pickObj.Node.ID
					}
					res.L2TopTestID = pickObj.Node.TestID
					res.L2TopLabel = pickObj.Node.Label
				}
				if nid != 0 {
					res.L2HitIDs = []uint64{nid}
				}
			} else if json.Unmarshal(resp.Data, &hits) == nil && len(hits) > 0 {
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

func (b *ctlBridge) handleXrayBundle() (ctl.XrayBundle, error) {
	var out ctl.XrayBundle
	if b.hasUpstream() {
		if resp, err := b.upstreamCommand(ctl.CmdXray); err == nil && resp.OK && len(resp.Data) > 0 {
			_ = json.Unmarshal(resp.Data, &out)
		}
	}
	if b.h == nil {
		return out, nil
	}
	type hostXraySnap struct {
		backend   string
		surfaces  int
		hasPkt    bool
		sum       ctl.FrameCaptureSummary
		passes    []ctl.RDGPassSummary
		tel       ctl.LavenderTelemetry
	}
	snap, ran := runOnMainResult(b.h, func() hostXraySnap {
		hs := hostXraySnap{
			backend:  b.h.resolvedBackendNameOnMain(),
			surfaces: len(b.h.wins),
		}
		if b.h.hasPkt {
			hs.hasPkt = true
			var sum ctl.FrameCaptureSummary
			if b.h.xray != nil && len(b.h.xray.list()) == 0 && !b.h.xray.userCleared.Load() {
				sum = b.h.xray.capture(&b.h.curPkt, &b.h.rdgPlan, b.h.nowFn().UnixNano())
			} else {
				sum = buildCaptureSummary(0, 0, &b.h.curPkt, &b.h.rdgPlan)
			}
			dump := buildCaptureDump(sum, &b.h.curPkt, &b.h.rdgPlan)
			hs.sum = dump.Summary
			hs.passes = dump.Passes
			t := b.h.curPkt.Telemetry
			hs.tel = ctl.LavenderTelemetry{
				ItemCount:         t.ItemCount,
				ParamCount:        t.ParamCount,
				TransformCount:    t.TransformCount,
				ClipCount:         t.ClipCount,
				GlyphRunCount:     t.GlyphRunCount,
				ActiveChannels:    t.ActiveChannels,
				ActiveHoverLeases: t.ActiveHoverLeases,
				BufferAgeHits:     t.BufferAgeHits,
				CullMode:          t.CullMode,
				MemorylessDepth:   t.MemorylessDepth,
				ScratchRTBytes:    t.ScratchRTBytes,
				SnapshotBuildNS:   t.SnapshotBuildNS,
			}
		}
		return hs
	})
	if ran {
		if snap.backend != "" {
			out.Backend = snap.backend
		}
		if snap.surfaces > 0 {
			out.Surfaces = snap.surfaces
		}
		if snap.hasPkt {
			out.CullMode = snap.sum.CullMode
			out.RDGMode = snap.sum.RDGMode
			out.DirtyArea = snap.sum.DirtyAreaFrac
			out.Passes = snap.passes
			out.Telemetry = snap.tel
		}
	}
	return out, nil
}

func (b *ctlBridge) handleXray(args []string, _ string) (any, error) {
	if len(args) == 0 {
		return b.handleXrayBundle()
	}
	sub := strings.ToLower(args[0])
	switch sub {
	case "now":
		if b.h != nil && b.h.xray != nil {
			type capRes struct {
				sum      ctl.FrameCaptureSummary
				captured bool
			}
			res, ran := runOnMainResult(b.h, func() capRes {
				if b.h.hasPkt {
					return capRes{
						sum:      b.h.xray.capture(&b.h.curPkt, &b.h.rdgPlan, b.h.nowFn().UnixNano()),
						captured: true,
					}
				}
				return capRes{}
			})
			if ran && res.captured {
				return res.sum, nil
			}
			if last, ok := b.h.xray.last(); ok {
				return last, nil
			}
		}
		if b.hasUpstream() {
			return b.forwardUpstreamJSON(ctl.CmdXray)
		}
		return nil, errors.New("xray: no frame available")
	case "last":
		sum, ok := b.h.xray.last()
		if !ok {
			return nil, errors.New("xray: no captures recorded")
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
	case "dump":
		var id uint64
		if len(args) > 1 {
			v, err := strconv.ParseUint(args[1], 10, 64)
			if err != nil {
				return nil, fmt.Errorf("invalid capture id %q", args[1])
			}
			id = v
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

func (b *ctlBridge) handleCapture(args []string, _ string) (any, error) {
	if b.h == nil || b.h.xray == nil {
		return nil, errors.New("capture: host unavailable")
	}
	sub := "list"
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "list":
		return b.h.xray.list(), nil
	case "snap":
		type snapRes struct {
			sum ctl.FrameCaptureSummary
			ok  bool
		}
		res, ran := runOnMainResult(b.h, func() snapRes {
			if b.h.hasPkt {
				return snapRes{
					sum: b.h.xray.capture(&b.h.curPkt, &b.h.rdgPlan, b.h.nowFn().UnixNano()),
					ok:  true,
				}
			}
			return snapRes{}
		})
		if !ran || !res.ok {
			return nil, errors.New("capture snap: no frame available")
		}
		return res.sum, nil
	case "scrub":
		if len(args) < 2 {
			return nil, errors.New("usage: capture scrub <id> [maxItems [maxSpans]]")
		}
		if args[1] == "exit" || args[1] == "off" {
			b.h.ExitScrub()
			return map[string]any{"scrubbing": false}, nil
		}
		id, err := strconv.ParseUint(args[1], 10, 64)
		if err != nil {
			return nil, fmt.Errorf("invalid capture id %q", args[1])
		}
		maxItems, maxSpans := -1, -1
		if len(args) > 2 {
			v, err := strconv.Atoi(args[2])
			if err != nil {
				return nil, fmt.Errorf("invalid item limit %q", args[2])
			}
			maxItems = v
		}
		if len(args) > 3 {
			v, err := strconv.Atoi(args[3])
			if err != nil {
				return nil, fmt.Errorf("invalid span limit %q", args[3])
			}
			maxSpans = v
		}
		if err := b.h.SetScrubState(id, maxItems, maxSpans); err != nil {
			return nil, err
		}
		return map[string]any{"scrubbing": true, "capture_id": id, "max_items": maxItems, "max_spans": maxSpans}, nil
	case "exit":
		b.h.ExitScrub()
		return map[string]any{"scrubbing": false}, nil
	case "export":
		if len(args) < 2 || strings.TrimSpace(args[1]) == "" {
			return nil, errors.New("usage: capture export <path.etch-snap>")
		}
		if err := b.h.WriteSnapBundle(args[1]); err != nil {
			return nil, err
		}
		return map[string]any{"exported": args[1], "frames": b.h.RecordedFrames()}, nil
	default:
		return nil, fmt.Errorf("unknown capture subcommand %q (expected list|snap|scrub|exit|export)", sub)
	}
}

func (b *ctlBridge) handleL1(_ []string, _ string) (any, error) {
	if b.hasUpstream() {
		return b.forwardUpstreamJSON(ctl.CmdL1)
	}
	var out ctl.L1Bundle
	if b.h != nil {
		if tel, ok := b.h.LastTelemetry(); ok {
			out.Telemetry = &ctl.LavenderTelemetry{
				ItemCount:         tel.ItemCount,
				ParamCount:        tel.ParamCount,
				TransformCount:    tel.TransformCount,
				ClipCount:         tel.ClipCount,
				GlyphRunCount:     tel.GlyphRunCount,
				ActiveChannels:    tel.ActiveChannels,
				ActiveHoverLeases: tel.ActiveHoverLeases,
				BufferAgeHits:     tel.BufferAgeHits,
				CullMode:          tel.CullMode,
				MemorylessDepth:   tel.MemorylessDepth,
				ScratchRTBytes:    tel.ScratchRTBytes,
				SnapshotBuildNS:   tel.SnapshotBuildNS,
			}
		}
	}
	return out, nil
}

func (b *ctlBridge) hostFallbackFrames(rawArgs string) []map[string]any {
	if b == nil || b.h == nil {
		return []map[string]any{}
	}
	limit := 240
	fields := strings.Fields(rawArgs)
	for i := 0; i < len(fields); i++ {
		a := fields[i]
		if val, ok := strings.CutPrefix(a, "--limit="); ok {
			if v, err := strconv.Atoi(val); err == nil && v > 0 {
				limit = v
			}
		} else if a == "--limit" && i+1 < len(fields) {
			i++
			if v, err := strconv.Atoi(fields[i]); err == nil && v > 0 {
				limit = v
			}
		}
	}
	if b.h.rec != nil {
		recs := b.h.rec.Recent(nil)
		if limit > 0 && len(recs) > limit {
			recs = recs[len(recs)-limit:]
		}
		if len(recs) > 0 {
			out := make([]map[string]any, 0, len(recs))
			for _, rec := range recs {
				raw, err := json.Marshal(rec)
				if err != nil {
					continue
				}
				var m map[string]any
				if json.Unmarshal(raw, &m) != nil {
					continue
				}
				seq := rec.Seq
				if seq == 0 {
					seq = rec.Frame
				}
				if seq != 0 {
					if ht, ok := b.h.lookupHostTiming(seq); ok {
						cp := ht
						m["host"] = &cp
					}
				}
				out = append(out, m)
			}
			if len(out) > 0 {
				return out
			}
		}
	}
	if recents := b.h.recentHostTimings(limit); len(recents) > 0 {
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
		return out
	}
	return []map[string]any{}
}

func (b *ctlBridge) handleFrames(_ []string, rawArgs string) (any, error) {
	if !b.hasUpstream() {
		return b.hostFallbackFrames(rawArgs), nil
	}
	cmd := "frames"
	if s := strings.TrimSpace(rawArgs); s != "" {
		cmd += " " + s
	}
	resp, err := b.upstreamCommand(cmd)
	if err != nil {
		if fb := b.hostFallbackFrames(rawArgs); len(fb) > 0 {
			return fb, nil
		}
		return nil, err
	}
	if !resp.OK {
		if fb := b.hostFallbackFrames(rawArgs); len(fb) > 0 {
			return fb, nil
		}
		if resp.Error != "" {
			return nil, errors.New(resp.Error)
		}
		return nil, errors.New("upstream frames failed")
	}
	var items []map[string]any
	if err := json.Unmarshal(resp.Data, &items); err != nil {
		return json.RawMessage(resp.Data), nil
	}
	if len(items) == 0 {
		return b.hostFallbackFrames(rawArgs), nil
	}
	if b.h != nil {
		for i := range items {
			var seq uint64
			if v, ok := items[i]["Frame"].(float64); ok && v > 0 {
				seq = uint64(v)
			} else if v, ok := items[i]["Seq"].(float64); ok && v > 0 {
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
		return b.handleJankBundle(args[1:])
	}
	line := ctl.CmdJank
	if s := strings.TrimSpace(rawArgs); s != "" {
		line += " " + s
	}
	return b.forwardUpstreamJSON(line)
}

func (b *ctlBridge) handleJankBundle(args []string) (any, error) {
	limit := 32
	for i := 0; i < len(args); i++ {
		a := args[i]
		if val, ok := strings.CutPrefix(a, "--limit="); ok {
			v, err := strconv.Atoi(val)
			if err != nil || v < 0 {
				return nil, fmt.Errorf("invalid --limit %q", val)
			}
			limit = v
		} else if a == "--limit" && i+1 < len(args) {
			i++
			v, err := strconv.Atoi(args[i])
			if err != nil || v < 0 {
				return nil, fmt.Errorf("invalid --limit %q", args[i])
			}
			limit = v
		}
	}
	var out ctl.JankBundleResult
	if b.hasUpstream() {
		if resp, err := b.upstreamCommand(fmt.Sprintf("%s bundle --limit %d", ctl.CmdJank, limit)); err == nil && resp.OK && len(resp.Data) > 0 {
			_ = json.Unmarshal(resp.Data, &out)
		}
	}
	if b.h != nil {
		captures := b.h.xray.list()
		for i := range out.Frames {
			f := &out.Frames[i]
			if ht, ok := b.h.lookupHostTiming(f.Seq); ok {
				cp := ht
				f.Host = &cp
			} else if ht, ok := b.h.lookupHostTiming(f.Frame); ok {
				cp := ht
				f.Host = &cp
			}
			if f.CaptureID == 0 && len(captures) > 0 {
				if c := matchCaptureForJank(f.TimestampNS, captures); c != nil {
					f.CaptureID = c.CaptureID
				}
			}
		}
	}
	return out, nil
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
			bestDiff, bestIdx = d, i
		}
	}
	if bestDiff > int64(5*time.Second) {
		bestIdx = len(captures) - 1
	}
	return &captures[bestIdx]
}

func (b *ctlBridge) handleAudit(args []string, rawArgs string) (any, error) {
	if len(args) == 0 {
		return b.handleAuditAll()
	}
	switch strings.ToLower(args[0]) {
	case "parity":
		return b.handleAuditParity(args[1:], rawArgs)
	case "all":
		return b.handleAuditAll()
	default:
		line := ctl.CmdAudit
		if s := strings.TrimSpace(rawArgs); s != "" {
			line += " " + s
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
		slices.SortFunc(entries, func(a, c proto.StateEntry) int { return strings.Compare(a.Key, c.Key) })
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
		return vaultStatusResult{Keys: []string{}, Cleared: true}, nil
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
		mc, getFn := b.mount, b.getMount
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

func (b *ctlBridge) handleInput(args []string, rawArgs string) (any, error) {
	if b == nil || b.h == nil {
		return nil, errors.New("input: host unavailable")
	}
	if len(args) == 0 || strings.EqualFold(args[0], "log") {
		if b.hasUpstream() {
			line := ctl.CmdInput + " log"
			if s := strings.TrimSpace(rawArgs); s != "" && len(args) > 0 {
				line = ctl.CmdInput + " " + s
			}
			if res, err := b.forwardUpstreamJSON(line); err == nil {
				return res, nil
			}
		}
		return ctl.ExplainInputResult{}, nil
	}

	dispatchMain := func(evs ...driver.SurfaceEvent) (driver.EventOutcome, error) {
		var last driver.EventOutcome
		ok := b.h.runOnMainSafe(func() {
			for _, ev := range evs {
				last = b.h.handleHostSurfaceEvent(ev)
			}
		})
		if !ok {
			return driver.OutcomeIgnored, errors.New("input: main thread unavailable")
		}
		return last, nil
	}
	outcomeLabel := func(o driver.EventOutcome) string {
		switch o {
		case driver.OutcomeHandled:
			return "handled"
		case driver.OutcomeTextInput:
			return "text_input"
		case driver.OutcomeDeferred:
			return "deferred"
		default:
			return "ignored"
		}
	}

	op := strings.ToLower(args[0])
	switch op {
	case "click", "rclick", "dblclick", "hover":
		if len(args) < 3 {
			return nil, fmt.Errorf("usage: input %s <x> <y>", op)
		}
		x, err := strconv.ParseFloat(args[1], 64)
		if err != nil {
			return nil, fmt.Errorf("input %s: invalid x %q", op, args[1])
		}
		y, err := strconv.ParseFloat(args[2], 64)
		if err != nil {
			return nil, fmt.Errorf("input %s: invalid y %q", op, args[2])
		}
		evs := []driver.SurfaceEvent{{Kind: input.PointerMove, X: x, Y: y}}
		btn := input.ButtonPrimary
		if op == "rclick" {
			btn = input.ButtonSecondary
		}
		if op != "hover" {
			evs = append(evs,
				driver.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Button: btn, Buttons: 1 << btn, Clicks: 1},
				driver.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Button: btn, Clicks: 1},
			)
		}
		if op == "dblclick" {
			evs = append(evs,
				driver.SurfaceEvent{Kind: input.PointerDown, X: x, Y: y, Button: btn, Buttons: 1 << btn, Clicks: 2},
				driver.SurfaceEvent{Kind: input.PointerUp, X: x, Y: y, Button: btn, Clicks: 2},
			)
		}
		out, derr := dispatchMain(evs...)
		if derr != nil {
			return nil, derr
		}
		return ctl.InputActionResult{Action: op, X: float32(x), Y: float32(y), Events: len(evs), Outcome: outcomeLabel(out)}, nil

	case "scroll":
		if len(args) < 5 {
			return nil, errors.New("usage: input scroll <x> <y> <dx> <dy>")
		}
		x, err := strconv.ParseFloat(args[1], 64)
		if err != nil {
			return nil, fmt.Errorf("input scroll: invalid x %q", args[1])
		}
		y, err := strconv.ParseFloat(args[2], 64)
		if err != nil {
			return nil, fmt.Errorf("input scroll: invalid y %q", args[2])
		}
		dx, err := strconv.ParseFloat(args[3], 64)
		if err != nil {
			return nil, fmt.Errorf("input scroll: invalid dx %q", args[3])
		}
		dy, err := strconv.ParseFloat(args[4], 64)
		if err != nil {
			return nil, fmt.Errorf("input scroll: invalid dy %q", args[4])
		}
		evs := []driver.SurfaceEvent{
			{Kind: input.PointerMove, X: x, Y: y},
			{Kind: input.PointerScroll, X: x, Y: y, DX: dx, DY: dy},
		}
		out, derr := dispatchMain(evs...)
		if derr != nil {
			return nil, derr
		}
		return ctl.InputActionResult{Action: op, X: float32(x), Y: float32(y), DX: float32(dx), DY: float32(dy), Events: len(evs), Outcome: outcomeLabel(out)}, nil

	case "key":
		if len(args) < 2 {
			return nil, errors.New("usage: input key <spec>")
		}
		spec := args[1]
		parts := strings.Split(spec, "+")
		var mods input.Modifiers
		keyPart := parts[len(parts)-1]
		for _, p := range parts[:len(parts)-1] {
			switch strings.ToLower(strings.TrimSpace(p)) {
			case "cmd", "super", "meta":
				mods |= input.ModSuper
			case "ctrl", "control":
				mods |= input.ModCtrl
			case "shift":
				mods |= input.ModShift
			case "alt", "opt", "option":
				mods |= input.ModAlt
			}
		}
		k, ok := input.KeyNamed(keyPart)
		if !ok {
			return nil, fmt.Errorf("input key: unknown key %q", keyPart)
		}
		evs := []driver.SurfaceEvent{
			{Kind: input.KeyPressed, Key: k, PhysicalKey: k, Mods: mods},
			{Kind: input.KeyReleased, Key: k, PhysicalKey: k, Mods: mods},
		}
		out, derr := dispatchMain(evs...)
		if derr != nil {
			return nil, derr
		}
		return ctl.InputActionResult{Action: op, Key: spec, Events: len(evs), Outcome: outcomeLabel(out)}, nil

	case "type":
		idx := strings.Index(strings.ToLower(rawArgs), "type")
		text := ""
		if idx >= 0 {
			text = strings.TrimSpace(rawArgs[idx+len("type"):])
		}
		if u, uerr := strconv.Unquote(text); uerr == nil {
			text = u
		}
		if text == "" {
			return nil, errors.New("usage: input type <text>")
		}
		ev := driver.SurfaceEvent{Kind: input.TextInput, Text: text}
		out, derr := dispatchMain(ev)
		if derr != nil {
			return nil, derr
		}
		return ctl.InputActionResult{Action: op, Text: text, Events: 1, Outcome: outcomeLabel(out)}, nil

	default:
		return nil, fmt.Errorf("unknown input op %q", args[0])
	}
}

var _ = geom.RectF{}
