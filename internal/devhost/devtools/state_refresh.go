package devtools

import (
	"time"

	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
	"github.com/ekesti/etch/ui"
)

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
		if s.PerfSubView != nil && s.PerfSubView.Peek() == "tasks" {
			_ = s.refreshTasksData()
		}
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
		if s.hasActiveTasksInNodes() {
			_ = s.refreshTasksData()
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
	var csState struct {
		Enabled bool `json:"enabled"`
	}
	if cli.DoJSON(ctl.CmdCallsites+" status", &csState) == nil &&
		s.CallsitesEnabled != nil && s.CallsitesEnabled.Peek() != csState.Enabled {
		s.CallsitesEnabled.Set(csState.Enabled)
	}
	_ = s.refreshL1Data()
	_ = s.refreshAuditsData()
	nextIdx, updateIdx, _ = s.refreshPerfData()
	_ = s.refreshTasksData()
	var warnRes ctl.DevWarningsResult
	if cli.DoJSON(ctl.CmdWarnings, &warnRes) == nil {
		s.mu.Lock()
		s.Warnings = warnRes
		s.mu.Unlock()
	}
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
		_ = cli.DoJSON(ctl.CmdNode+" override get", &ov)
	}
	hasAnyCallsite := false
	for i := range nodes {
		if nodes[i].Callsite != "" {
			hasAnyCallsite = true
			break
		}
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
	if s.SelectedNodeID != nil {
		if sel := s.SelectedNodeID.Peek(); sel != 0 {
			if _, ok := byID[sel]; !ok {
				s.SelectedNodeID.Set(0)
			}
		}
	}
	if s.HoveredNodeID != nil {
		if hov := s.HoveredNodeID.Peek(); hov != 0 {
			if _, ok := byID[hov]; !ok {
				s.HoveredNodeID.Set(0)
			}
		}
	}
	if hasAnyCallsite && s.CallsitesEnabled != nil && !s.CallsitesEnabled.Peek() {
		s.CallsitesEnabled.Set(true)
	}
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
	if err := cli.DoJSON(ctl.CmdAudit+" layout", &layoutRes); err != nil {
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
	if err := cli.DoJSON(ctl.CmdAudit+" layout", &layoutRes); err != nil {
		s.setErrData(err)
		return err
	}
	var idleRes ctl.AuditIdleResult
	_ = cli.DoJSON(ctl.CmdAudit+" idle", &idleRes)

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
	if err := cli.DoJSON(ctl.CmdL1, &l1); err != nil {
		return err
	}
	s.mu.Lock()
	s.L1State = l1
	s.mu.Unlock()
	return nil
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
		_ = cli.DoJSON(ctl.CmdJank+" bundle 16", &jank)
	}

	var captures []ctl.FrameCaptureSummary
	_ = cli.DoJSON(ctl.CmdXray+" list", &captures)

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

func (s *Store) hasActiveTasksInNodes() bool {
	s.mu.RLock()
	defer s.mu.RUnlock()
	for i := range s.Nodes {
		if s.Nodes[i].ActiveTasks > 0 {
			return true
		}
	}
	return false
}

// RefreshTasks pulls active/historical ui.Task goroutine telemetry on demand.
func (s *Store) RefreshTasks() error {
	var rpcErr error
	s.Dispatch(func() {
		rpcErr = s.refreshTasksData()
	}, func() {
		s.bump()
	})
	return rpcErr
}

// RefreshTasksSync synchronously pulls ui.Task telemetry.
func (s *Store) RefreshTasksSync() error {
	err := s.refreshTasksData()
	s.bump()
	return err
}

func (s *Store) refreshTasksData() error {
	cli := s.getClient()
	if cli == nil {
		return nil
	}
	var res ctl.TasksResult
	if err := cli.DoJSON(ctl.CmdTasks, &res); err != nil {
		return err
	}
	s.mu.Lock()
	s.Tasks = res
	s.mu.Unlock()
	return nil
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
	_ = cli.DoJSON("probe overlay get", &ov)

	var inputs ctl.ExplainInputResult
	_ = cli.DoJSON(ctl.CmdInput+" log 16", &inputs)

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
