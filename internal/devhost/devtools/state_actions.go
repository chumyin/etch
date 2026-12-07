package devtools

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/ekesti/etch/kit/control"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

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
		cmd := ctl.CmdXray + " dump"
		if captureID != 0 {
			cmd = fmt.Sprintf("%s dump %d", ctl.CmdXray, captureID)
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
	if err := cli.DoJSON(ctl.CmdMount+" set "+string(b), &actual); err != nil {
		s.setErr(err)
		return err
	}
	if actual.Mode != "" {
		s.Mount.Set(actual)
	}
	return nil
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

// ResetForReload clears per-build diagnostics, perf/jank history, captures, transient
// messages, and error banners after a Process B rebuild swap while keeping user
// workbench preferences and the cached tree (which is immediately refreshed) intact.
func (s *Store) ResetForReload() {
	if s == nil {
		return
	}
	s.mu.Lock()
	s.Frames = nil
	s.JankBundle.Frames = nil
	s.Captures = nil
	s.ActiveCapture = ctl.FrameCaptureSummary{}
	s.Warnings = ctl.DevWarningsResult{}
	s.AuditLayout = ctl.AuditLayoutResult{}
	s.AuditIdle = ctl.AuditIdleResult{}
	s.Tasks = ctl.TasksResult{}
	s.L1State = ctl.L1StateResult{}
	s.Overrides = ctl.NodeOverrideResult{}
	s.PixelExplain = ctl.ExplainPixelResult{}
	s.LastError = ""
	s.mu.Unlock()

	s.ClearToast()
	s.ClearJumpFocus()
	if s.SelectedCaptureIdx != nil {
		s.SelectedCaptureIdx.Set(-1)
	}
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
	if s.TimelineSelection != nil {
		s.TimelineSelection.Set(control.TimelineSelection{})
	}
	if s.ScrubMaxPrim != nil {
		s.ScrubMaxPrim.Set(-1)
	}
	if s.ScrubMaxBatch != nil {
		s.ScrubMaxBatch.Set(-1)
	}
	s.bump()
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
		if err := cli.DoJSON(ctl.CmdXray+" now", &capSum); err != nil {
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
		if err := cli.DoJSON(ctl.CmdNode+" override set "+string(b), &res); err != nil {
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
		cmd := ctl.CmdNode + " override clear"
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
		if _, err := cli.Command("probe overlay set " + mode); err != nil {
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

// ClearTaskHistory clears recent ui.Task lifecycle history on the connected View.
func (s *Store) ClearTaskHistory() error {
	var rpcErr error
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		var res ctl.TasksResult
		if err := cli.DoJSON(ctl.CmdTasks+" clear", &res); err != nil {
			s.setErrData(err)
			rpcErr = err
			return
		}
		s.mu.Lock()
		s.Tasks = res
		s.mu.Unlock()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// ToggleCallsites toggles opt-in ui.View node callsite attribution on the connected target.
func (s *Store) ToggleCallsites(enable bool) error {
	var rpcErr error
	var next bool
	op := "off"
	if enable {
		op = "on"
	}
	s.Dispatch(func() {
		cli := s.getClient()
		if cli == nil {
			return
		}
		var res struct {
			Enabled bool `json:"enabled"`
		}
		if err := cli.DoJSON(ctl.CmdCallsites+" "+op, &res); err != nil {
			s.setErrData(err)
			rpcErr = err
			return
		}
		next = res.Enabled
		if s.CallsitesEnabled != nil {
			s.CallsitesEnabled.Set(next)
		}
	}, func() {
		if rpcErr == nil {
			_ = s.RefreshTree()
		}
		s.bump()
	})
	return rpcErr
}
