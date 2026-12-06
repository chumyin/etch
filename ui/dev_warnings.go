package ui

import (
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"time"

	"github.com/ekesti/etch/rt/probe/ctl"
)

const maxDevDiagnostics = 64

// SetDiagnostics enables or disables dev-mode diagnostic collection on v.Dev().
// When disabled (v.dev == nil in release builds), diagnostic checks have zero cost.
func (dv DevView) SetDiagnostics(on bool) {
	if dv.v == nil {
		return
	}
	if !on {
		if dv.v.dev != nil {
			dv.v.dev.diagMu.Lock()
			dv.v.dev.diags = nil
			dv.v.dev.diagIndex = nil
			dv.v.dev.diagTotal = 0
			dv.v.dev.logWarnings = false
			dv.v.dev.diagMu.Unlock()
		}
		return
	}
	d := dv.v.ensureDevState()
	d.diagMu.Lock()
	d.logWarnings = os.Getenv("ETCH_DEV") != ""
	d.diagMu.Unlock()
}

// Diagnostics returns deduplicated dev-mode warnings captured on this View.
func (dv DevView) Diagnostics() ctl.DevWarningsResult {
	if dv.v == nil || dv.v.dev == nil {
		return ctl.DevWarningsResult{Warnings: []ctl.DevDiagnostic{}}
	}
	d := dv.v.dev
	d.diagMu.Lock()
	defer d.diagMu.Unlock()
	out := make([]ctl.DevDiagnostic, len(d.diags))
	copy(out, d.diags)
	return ctl.DevWarningsResult{
		Warnings: out,
		Total:    d.diagTotal,
	}
}

// ClearDiagnostics resets recorded dev diagnostics on v.Dev().
func (dv DevView) ClearDiagnostics() {
	if dv.v == nil || dv.v.dev == nil {
		return
	}
	d := dv.v.dev
	d.diagMu.Lock()
	d.diags = d.diags[:0]
	clear(d.diagIndex)
	d.diagTotal = 0
	d.diagMu.Unlock()
}

func (v *View) emitDevWarning(code, severity, dedupKey, msg, hint string, nodeID NodeID, scopeID ScopeID, callsite string) {
	if v == nil || v.dev == nil {
		return
	}
	emitDevWarningToState(v.dev, code, severity, dedupKey, msg, hint, nodeID, scopeID, callsite)
}

func emitDevWarningToState(d *viewDevState, code, severity, dedupKey, msg, hint string, nodeID NodeID, scopeID ScopeID, callsite string) {
	if d == nil {
		return
	}
	if severity == "" {
		severity = "warning"
	}
	key := code + "|" + dedupKey
	now := time.Now().UnixNano()

	d.diagMu.Lock()
	d.diagTotal++
	if d.diagIndex == nil {
		d.diagIndex = make(map[string]int, 16)
	}
	if idx, ok := d.diagIndex[key]; ok && idx < len(d.diags) {
		diag := &d.diags[idx]
		diag.Count++
		diag.LastSeenNS = now
		if callsite != "" && diag.Callsite == "" {
			diag.Callsite = callsite
		}
		d.diagMu.Unlock()
		return
	}
	if len(d.diags) >= maxDevDiagnostics {
		copy(d.diags, d.diags[1:])
		d.diags = d.diags[:maxDevDiagnostics-1]
		clear(d.diagIndex)
		for i := range d.diags {
			d.diagIndex[d.diags[i].Code+"|"+d.diags[i].Message] = i
		}
	}
	d.diagIndex[key] = len(d.diags)
	d.diags = append(d.diags, ctl.DevDiagnostic{
		Code:       code,
		Severity:   severity,
		Message:    msg,
		Hint:       hint,
		NodeID:     uint64(nodeID),
		ScopeID:    uint32(scopeID),
		Callsite:   callsite,
		Count:      1,
		LastSeenNS: now,
	})
	shouldLog := d.logWarnings
	d.diagMu.Unlock()

	if shouldLog {
		loc := ""
		if callsite != "" {
			loc = " at " + callsite
		}
		if hint != "" {
			fmt.Fprintf(os.Stderr, "etch dev [%s]%s: %s (hint: %s)\n", code, loc, msg, hint)
		} else {
			fmt.Fprintf(os.Stderr, "etch dev [%s]%s: %s\n", code, loc, msg)
		}
	}
}

func captureCallerLoc(skip int) string {
	var pcs [24]uintptr
	n := runtime.Callers(skip, pcs[:])
	if n == 0 {
		return ""
	}
	formatFrame := func(fr runtime.Frame) string {
		file := fr.File
		if dir := filepath.Base(filepath.Dir(file)); dir != "" && dir != "." {
			file = dir + "/" + filepath.Base(file)
		} else {
			file = filepath.Base(file)
		}
		return fmt.Sprintf("%s:%d", file, fr.Line)
	}
	frames := runtime.CallersFrames(pcs[:n])
	var kitFallback string
	for {
		fr, more := frames.Next()
		isRuntime := strings.HasPrefix(fr.Function, "runtime.") ||
			strings.HasPrefix(fr.Function, "testing.")
		isTestOrBench := strings.HasSuffix(fr.File, "_test.go") ||
			strings.Contains(fr.Function, ".Test") ||
			strings.Contains(fr.Function, ".Benchmark")
		isUIInternal := (strings.Contains(fr.Function, "github.com/ekesti/etch/ui.") ||
			strings.Contains(fr.Function, "github.com/ekesti/etch/ui.(*")) && !isTestOrBench
		if !isRuntime && !isUIInternal {
			loc := formatFrame(fr)
			isKit := strings.Contains(fr.Function, "github.com/ekesti/etch/kit/")
			if !isKit {
				return loc
			}
			if kitFallback == "" {
				kitFallback = loc
			}
		}
		if !more {
			break
		}
	}
	return kitFallback
}

func snapshotSortedWarnings(list []ctl.DevDiagnostic) []ctl.DevDiagnostic {
	out := slices.Clone(list)
	slices.SortFunc(out, func(a, b ctl.DevDiagnostic) int {
		if a.LastSeenNS > b.LastSeenNS {
			return -1
		}
		if a.LastSeenNS < b.LastSeenNS {
			return 1
		}
		return strings.Compare(a.Code, b.Code)
	})
	return out
}
