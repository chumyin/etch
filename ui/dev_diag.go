package ui

import (
	"fmt"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ekesti/etch/internal/rt/probe"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

// DevWarning records a non-fatal runtime invariant warning captured in dev/uitest builds.
type DevWarning struct {
	Kind       string  `json:"kind"`
	Severity   string  `json:"severity"`
	Key        string  `json:"key"`
	Message    string  `json:"message"`
	Suggestion string  `json:"suggestion,omitempty"`
	NodeID     NodeID `json:"node_id,omitempty"`
	ScopeID    uint32 `json:"scope_id,omitempty"`
	Callsite   string `json:"callsite,omitempty"`
}

// DevDiagnostics holds captured runtime warnings and build metrics.
type DevDiagnostics struct {
	Warnings      []DevWarning
	ScopeRebuilds uint64
}

func (dv DevView) SetDiagnostics(on bool) {
	if dv.v == nil {
		return
	}
	if dv.v.dev == nil && on {
		dv.v.attachDev()
	}
	if dv.v.dev != nil {
		dv.v.dev.mu.Lock()
		dv.v.dev.enabled.Store(on)
		dv.v.dev.callsitesEnabled.Store(on)
		dv.v.dev.mu.Unlock()
	}
}

func (dv DevView) SetCallsites(on bool) {
	if dv.v == nil {
		return
	}
	if dv.v.dev == nil {
		if !on {
			return
		}
		dv.v.attachDev()
	}
	dv.v.dev.mu.Lock()
	dv.v.dev.callsitesEnabled.Store(on)
	if !on {
		clear(dv.v.dev.callsites)
		dv.v.dev.hasCallsites.Store(false)
	}
	dv.v.dev.mu.Unlock()
	if on {
		dv.v.dev.forceFullRebuild.Store(true)
		dv.v.enqueueDirtyScope(1)
		dv.v.markBuildDirty()
	}
}

func (dv DevView) CallsitesEnabled() bool {
	return dv.v != nil && dv.v.dev != nil && dv.v.dev.callsitesEnabled.Load()
}

func (dv DevView) ClearDiagnostics() {
	if dv.v == nil || dv.v.dev == nil {
		return
	}
	dv.v.dev.mu.Lock()
	dv.v.dev.warnings = dv.v.dev.warnings[:0]
	clear(dv.v.dev.warnSeen)
	dv.v.dev.mu.Unlock()
}

func (dv DevView) Diagnostics() DevDiagnostics {
	if dv.v == nil || dv.v.dev == nil {
		return DevDiagnostics{}
	}
	dv.v.dev.mu.Lock()
	warnings := append([]DevWarning(nil), dv.v.dev.warnings...)
	dv.v.dev.mu.Unlock()
	return DevDiagnostics{
		Warnings:      warnings,
		ScopeRebuilds: dv.v.dev.scopeRebuilds.Load(),
	}
}

// warningsSnapshot converts View.Dev().Diagnostics() into ctl.DevWarningsResult.
func (dv DevView) warningsSnapshot() ctl.DevWarningsResult {
	diag := dv.Diagnostics()
	out := ctl.DevWarningsResult{Total: uint64(len(diag.Warnings))}
	for _, w := range diag.Warnings {
		out.Warnings = append(out.Warnings, ctl.DevDiagnostic{
			Code:     w.Kind,
			Severity: w.Severity,
			Message:  w.Message,
			Hint:     w.Suggestion,
			NodeID:   uint64(w.NodeID),
			ScopeID:  uint32(w.ScopeID),
			Callsite: w.Callsite,
			Count:    1,
		})
	}
	return out
}

func (v *View) devCallsiteSafe(id NodeID) string {
	if v == nil || v.dev == nil || !v.dev.hasCallsites.Load() {
		return ""
	}
	v.dev.mu.Lock()
	loc := v.dev.callsites[id]
	v.dev.mu.Unlock()
	return loc
}

func (v *View) devRecordScopeRebuild(sc scopeID) {
	if v.dev == nil {
		return
	}
	v.dev.scopeRebuilds.Add(1)
	devActive := v.dev.enabled.Load() || v.dev.ctlAttached.Load()
	rec := probe.Default()
	attrOn := rec != nil && rec.Has(probe.MaskAttribution)
	if !devActive && !attrOn {
		return
	}
	v.dev.mu.Lock()
	if devActive {
		if v.dev.scopeRebuildsMap == nil {
			v.dev.scopeRebuildsMap = make(map[scopeID]uint64, 16)
		}
		v.dev.scopeRebuildsMap[sc]++
	}
	trig := v.dev.scopeTriggers[sc]
	v.dev.mu.Unlock()
	if devActive && int(sc) < len(v.scopes) && v.scopes[sc].alive {
		nid := v.scopes[sc].node
		lbl := fmt.Sprintf("scope#%d", sc)
		if tid := v.testIDs[nid]; tid != "" {
			lbl = tid
		}
		meta := ctl.ScopeMeta{
			ScopeID:  uint32(sc),
			Label:    lbl,
			Callsite: v.devCallsiteSafe(nid),
			Trigger:  trig,
		}
		v.dev.scopeMetaMu.Lock()
		if v.dev.scopeMeta == nil {
			v.dev.scopeMeta = make(map[scopeID]ctl.ScopeMeta, 16)
		}
		v.dev.scopeMeta[sc] = meta
		v.dev.scopeMetaMu.Unlock()
	}
	if attrOn {
		reason := probe.ReasonDirtyScope
		if trig == "env" {
			reason = probe.ReasonEnvChange
		} else if strings.Contains(trig, "state") {
			reason = probe.ReasonStateMutation
		}
		rec.RecordScope(v.frameSeq, uint32(sc), reason)
	}
}

func (v *View) devSetScopeTrigger(sc scopeID, trigger string) {
	if v.dev == nil {
		return
	}
	rec := probe.Default()
	attrOn := rec != nil && rec.Has(probe.MaskAttribution)
	if !v.dev.enabled.Load() && !v.dev.ctlAttached.Load() && !attrOn {
		return
	}
	v.dev.mu.Lock()
	if v.dev.scopeTriggers == nil {
		v.dev.scopeTriggers = make(map[scopeID]string, 16)
	}
	v.dev.scopeTriggers[sc] = trigger
	v.dev.mu.Unlock()
}

func (v *View) hasNodeCallsite(id NodeID) bool {
	if v.dev == nil || !v.dev.hasCallsites.Load() {
		return false
	}
	v.dev.mu.Lock()
	_, ok := v.dev.callsites[id]
	v.dev.mu.Unlock()
	return ok
}

func (v *View) captureNodeCallsite(id NodeID) {
	if v.dev == nil || !v.dev.callsitesEnabled.Load() {
		return
	}
	loc := captureCallerLoc(3)
	if loc != "" {
		v.dev.mu.Lock()
		if v.dev.callsites == nil {
			v.dev.callsites = make(map[NodeID]string, 16)
		}
		v.dev.callsites[id] = loc
		v.dev.hasCallsites.Store(true)
		v.dev.mu.Unlock()
	}
}

func (v *View) deleteNodeCallsite(id NodeID) {
	if v.dev != nil && v.dev.hasCallsites.Load() {
		v.dev.mu.Lock()
		delete(v.dev.callsites, id)
		v.dev.hasCallsites.Store(len(v.dev.callsites) > 0)
		v.dev.mu.Unlock()
	}
}

func (v *View) emitDevWarning(kind, severity, key, msg, suggestion string, nid NodeID, scID scopeID, callsite string) {
	if v == nil || v.dev == nil {
		return
	}
	v.dev.mu.Lock()
	if v.dev.warnSeen == nil {
		v.dev.warnSeen = make(map[string]struct{}, 16)
	}
	if _, seen := v.dev.warnSeen[key]; !seen {
		v.dev.warnSeen[key] = struct{}{}
		v.dev.warnings = append(v.dev.warnings, DevWarning{
			Kind:       kind,
			Severity:   severity,
			Key:        key,
			Message:    msg,
			Suggestion: suggestion,
			NodeID:     nid,
			ScopeID:    uint32(scID),
			Callsite:   callsite,
		})
	}
	v.dev.mu.Unlock()
}

func captureCallerLoc(skip int) string {
	var pcs [20]uintptr
	n := runtime.Callers(skip, pcs[:])
	if n == 0 {
		return ""
	}
	frames := runtime.CallersFrames(pcs[:n])
	var kitLoc string
	for {
		fr, more := frames.Next()
		isRt := strings.HasPrefix(fr.Function, "runtime.") || strings.HasPrefix(fr.Function, "testing.")
		isTest := strings.HasSuffix(fr.File, "_test.go") || strings.Contains(fr.Function, ".Test") || strings.Contains(fr.Function, ".Benchmark")
		isUI := (strings.Contains(fr.Function, "github.com/ekesti/etch/ui.") || strings.Contains(fr.Function, "github.com/ekesti/etch/ui.(*")) && !isTest
		if !isRt && !isUI {
			file := filepath.Base(fr.File)
			if dir := filepath.Base(filepath.Dir(fr.File)); dir != "" && dir != "." {
				file = dir + "/" + file
			}
			loc := fmt.Sprintf("%s:%d", file, fr.Line)
			if !strings.Contains(fr.Function, "github.com/ekesti/etch/kit/") {
				return loc
			}
			if kitLoc == "" {
				kitLoc = loc
			}
		}
		if !more {
			break
		}
	}
	return kitLoc
}
