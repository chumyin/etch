package etch

import (
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

// DevParamScalar constrains all scalar types (including user-defined named
// types with matching underlying types) that can be live-patched in Tier 0.
type DevParamScalar interface {
	~int | ~int8 | ~int16 | ~int32 | ~int64 |
		~uint | ~uint8 | ~uint16 | ~uint32 | ~uint64 | ~uintptr |
		~float32 | ~float64 | ~string | ~bool
}

// DevParamPatch describes a typed runtime override for one instrumented literal slot.
type DevParamPatch struct {
	ID    uint32 `json:"id"`
	Kind  string `json:"kind"` // "int", "uint", "float", "string", "bool"
	Value string `json:"val"`
}

type devParamValue struct {
	kind string
	i64  int64
	u64  uint64
	f64  float64
	str  string
	b    bool
}

type devParamSlot struct {
	liveInView  atomic.Bool
	hasOverride atomic.Bool
	override    atomic.Pointer[devParamValue]
}

type devParamTable struct {
	slots []*devParamSlot
}

type devParamListenerEntry struct {
	id uint64
	fn func()
}

var (
	devParamTbl        atomic.Pointer[devParamTable]
	devParamBuildDepth atomic.Int32

	devParamMu         sync.Mutex
	devParamNextSubID  uint64
	devParamListeners  []devParamListenerEntry
)

// DevParamEnterBuild marks the start of an active retained UI build pass so
// DevParam calls encountered inside it are eligible for Tier 0 hot-patching.
func DevParamEnterBuild() {
	devParamBuildDepth.Add(1)
}

// DevParamExitBuild marks the end of an active retained UI build pass.
func DevParamExitBuild() {
	if devParamBuildDepth.Add(-1) < 0 {
		devParamBuildDepth.Store(0)
	}
}

// DevParamSuspendBuild temporarily zeroes build depth (for example inside
// ui.Use mount-only initializers) and returns the previous depth.
func DevParamSuspendBuild() int32 {
	return devParamBuildDepth.Swap(0)
}

// DevParamRestoreBuild restores build depth previously returned by DevParamSuspendBuild.
func DevParamRestoreBuild(prev int32) {
	devParamBuildDepth.Store(prev)
}

// DevParam reads a live-patchable literal slot indexed by id, returning any
// active runtime override converted to T, or def when unpatched.
func DevParam[T DevParamScalar](id uint32, def T) T {
	if id == 0 {
		return def
	}
	tbl := devParamTbl.Load()
	var slot *devParamSlot
	if tbl != nil && int(id) < len(tbl.slots) {
		slot = tbl.slots[id]
	}
	if slot == nil {
		slot = ensureDevParamSlot(id)
	}
	if devParamBuildDepth.Load() > 0 && !slot.liveInView.Load() {
		slot.liveInView.Store(true)
	}
	if !slot.hasOverride.Load() {
		return def
	}
	ov := slot.override.Load()
	if ov == nil {
		return def
	}
	return convertDevParamValue(*ov, def)
}

func ensureDevParamSlot(id uint32) *devParamSlot {
	devParamMu.Lock()
	defer devParamMu.Unlock()
	tbl := devParamTbl.Load()
	if tbl != nil && int(id) < len(tbl.slots) && tbl.slots[id] != nil {
		return tbl.slots[id]
	}
	need := int(id) + 1
	oldLen := 0
	if tbl != nil {
		oldLen = len(tbl.slots)
	}
	newCap := max(64, max(oldLen*2, need))
	nextSlots := make([]*devParamSlot, newCap)
	if tbl != nil {
		copy(nextSlots, tbl.slots)
	}
	for i := 1; i < len(nextSlots); i++ {
		if nextSlots[i] == nil {
			nextSlots[i] = &devParamSlot{}
		}
	}
	nextTbl := &devParamTable{slots: nextSlots}
	devParamTbl.Store(nextTbl)
	return nextSlots[id]
}

// OnDevParamChange registers fn to be invoked whenever Tier 0 patches are
// applied. Returns an idempotent unregister function.
func OnDevParamChange(fn func()) func() {
	if fn == nil {
		return func() {}
	}
	devParamMu.Lock()
	devParamNextSubID++
	id := devParamNextSubID
	devParamListeners = append(devParamListeners, devParamListenerEntry{id: id, fn: fn})
	devParamMu.Unlock()

	var once sync.Once
	return func() {
		once.Do(func() {
			devParamMu.Lock()
			for i := range devParamListeners {
				if devParamListeners[i].id == id {
					devParamListeners = slices.Delete(devParamListeners, i, i+1)
					break
				}
			}
			devParamMu.Unlock()
		})
	}
}

// ApplyDevParamPatches atomically validates and applies patches to active
// UI-build DevParam slots. If any target slot is missing or has never been
// evaluated inside a View build pass, no slots are modified and stale=true is
// returned so the supervisor can promote seamlessly to a Tier 1 rebuild.
func ApplyDevParamPatches(patches []DevParamPatch) (applied int, stale bool, reason string) {
	if len(patches) == 0 {
		return 0, false, ""
	}
	parsed := make([]devParamValue, len(patches))
	for i, p := range patches {
		if p.ID == 0 {
			return 0, true, "slot 0 is invalid"
		}
		v, err := parseDevParamPatch(p)
		if err != nil {
			return 0, true, fmt.Sprintf("slot %d invalid %s value: %v", p.ID, p.Kind, err)
		}
		parsed[i] = v
	}

	devParamMu.Lock()
	tbl := devParamTbl.Load()
	if tbl == nil {
		devParamMu.Unlock()
		return 0, true, fmt.Sprintf("slot %d not initialized in view", patches[0].ID)
	}
	for _, p := range patches {
		idx := int(p.ID)
		if idx >= len(tbl.slots) || tbl.slots[idx] == nil {
			devParamMu.Unlock()
			return 0, true, fmt.Sprintf("slot %d not present in binary", p.ID)
		}
		if !tbl.slots[idx].liveInView.Load() {
			devParamMu.Unlock()
			return 0, true, fmt.Sprintf("slot %d not on active view render path", p.ID)
		}
	}
	for i, p := range patches {
		slot := tbl.slots[p.ID]
		val := parsed[i]
		slot.override.Store(&val)
		slot.hasOverride.Store(true)
	}
	listeners := append([]devParamListenerEntry(nil), devParamListeners...)
	devParamMu.Unlock()

	for _, l := range listeners {
		if l.fn != nil {
			l.fn()
		}
	}
	return len(patches), false, ""
}

// ResetDevParams clears all active DevParam overrides and build-liveness flags.
func ResetDevParams() {
	devParamMu.Lock()
	if tbl := devParamTbl.Load(); tbl != nil {
		for _, s := range tbl.slots {
			if s != nil {
				s.hasOverride.Store(false)
				s.override.Store(nil)
				s.liveInView.Store(false)
			}
		}
	}
	devParamBuildDepth.Store(0)
	devParamMu.Unlock()
}

func parseDevParamPatch(p DevParamPatch) (devParamValue, error) {
	switch p.Kind {
	case "int":
		v, err := strconv.ParseInt(p.Value, 0, 64)
		if err != nil {
			return devParamValue{}, err
		}
		return devParamValue{kind: "int", i64: v}, nil
	case "uint":
		v, err := strconv.ParseUint(p.Value, 0, 64)
		if err != nil {
			return devParamValue{}, err
		}
		return devParamValue{kind: "uint", u64: v}, nil
	case "float":
		v, err := strconv.ParseFloat(p.Value, 64)
		if err != nil {
			return devParamValue{}, err
		}
		if math.IsNaN(v) || math.IsInf(v, 0) {
			return devParamValue{}, errors.New("non-finite float")
		}
		return devParamValue{kind: "float", f64: v}, nil
	case "string":
		return devParamValue{kind: "string", str: p.Value}, nil
	case "bool":
		v, err := strconv.ParseBool(p.Value)
		if err != nil {
			return devParamValue{}, err
		}
		return devParamValue{kind: "bool", b: v}, nil
	default:
		return devParamValue{}, fmt.Errorf("unknown kind %q", p.Kind)
	}
}

func (v devParamValue) asInt64() (int64, bool) {
	switch v.kind {
	case "int":
		return v.i64, true
	case "uint":
		if v.u64 <= math.MaxInt64 {
			return int64(v.u64), true
		}
		return 0, false
	case "float":
		if v.f64 == math.Trunc(v.f64) && v.f64 >= float64(math.MinInt64) && v.f64 <= float64(math.MaxInt64) {
			return int64(v.f64), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func (v devParamValue) asUint64() (uint64, bool) {
	switch v.kind {
	case "uint":
		return v.u64, true
	case "int":
		if v.i64 >= 0 {
			return uint64(v.i64), true
		}
		return 0, false
	case "float":
		if v.f64 >= 0 && v.f64 == math.Trunc(v.f64) && v.f64 <= float64(math.MaxUint64) {
			return uint64(v.f64), true
		}
		return 0, false
	default:
		return 0, false
	}
}

func (v devParamValue) asFloat64() (float64, bool) {
	switch v.kind {
	case "float":
		return v.f64, true
	case "int":
		return float64(v.i64), true
	case "uint":
		return float64(v.u64), true
	default:
		return 0, false
	}
}

func convertDevParamValue[T DevParamScalar](ov devParamValue, def T) T {
	// Zero-alloc fast path for all built-in scalar types.
	switch d := any(def).(type) {
	case int:
		if x, ok := ov.asInt64(); ok && x >= math.MinInt && x <= math.MaxInt {
			return any(int(x)).(T)
		}
		return any(d).(T)
	case int8:
		if x, ok := ov.asInt64(); ok && x >= math.MinInt8 && x <= math.MaxInt8 {
			return any(int8(x)).(T)
		}
		return any(d).(T)
	case int16:
		if x, ok := ov.asInt64(); ok && x >= math.MinInt16 && x <= math.MaxInt16 {
			return any(int16(x)).(T)
		}
		return any(d).(T)
	case int32:
		if x, ok := ov.asInt64(); ok && x >= math.MinInt32 && x <= math.MaxInt32 {
			return any(int32(x)).(T)
		}
		return any(d).(T)
	case int64:
		if x, ok := ov.asInt64(); ok {
			return any(x).(T)
		}
		return any(d).(T)
	case uint:
		if x, ok := ov.asUint64(); ok && x <= math.MaxUint {
			return any(uint(x)).(T)
		}
		return any(d).(T)
	case uint8:
		if x, ok := ov.asUint64(); ok && x <= math.MaxUint8 {
			return any(uint8(x)).(T)
		}
		return any(d).(T)
	case uint16:
		if x, ok := ov.asUint64(); ok && x <= math.MaxUint16 {
			return any(uint16(x)).(T)
		}
		return any(d).(T)
	case uint32:
		if x, ok := ov.asUint64(); ok && x <= math.MaxUint32 {
			return any(uint32(x)).(T)
		}
		return any(d).(T)
	case uint64:
		if x, ok := ov.asUint64(); ok {
			return any(x).(T)
		}
		return any(d).(T)
	case uintptr:
		if x, ok := ov.asUint64(); ok {
			return any(uintptr(x)).(T)
		}
		return any(d).(T)
	case float32:
		if f, ok := ov.asFloat64(); ok {
			f32 := float32(f)
			if !math.IsInf(float64(f32), 0) && !math.IsNaN(float64(f32)) {
				return any(f32).(T)
			}
		}
		return any(d).(T)
	case float64:
		if f, ok := ov.asFloat64(); ok {
			return any(f).(T)
		}
		return any(d).(T)
	case string:
		if ov.kind == "string" {
			return any(ov.str).(T)
		}
		return any(d).(T)
	case bool:
		if ov.kind == "bool" {
			return any(ov.b).(T)
		}
		return any(d).(T)
	}

	// Fallback for named scalar types (~int, ~uint32, ~float32, ~string, ~bool).
	out := def
	rv := reflect.ValueOf(&out).Elem()
	switch rv.Kind() {
	case reflect.Int, reflect.Int8, reflect.Int16, reflect.Int32, reflect.Int64:
		if x, ok := ov.asInt64(); ok && !rv.OverflowInt(x) {
			rv.SetInt(x)
			return out
		}
	case reflect.Uint, reflect.Uint8, reflect.Uint16, reflect.Uint32, reflect.Uint64, reflect.Uintptr:
		if x, ok := ov.asUint64(); ok && !rv.OverflowUint(x) {
			rv.SetUint(x)
			return out
		}
	case reflect.Float32, reflect.Float64:
		if f, ok := ov.asFloat64(); ok && !rv.OverflowFloat(f) {
			rv.SetFloat(f)
			return out
		}
	case reflect.String:
		if ov.kind == "string" {
			rv.SetString(ov.str)
			return out
		}
	case reflect.Bool:
		if ov.kind == "bool" {
			rv.SetBool(ov.b)
			return out
		}
	}
	return def
}

func handleCtlDevParam(args []string, rawArgs string) (any, error) {
	sub := ""
	if len(args) > 0 {
		sub = strings.ToLower(args[0])
	}
	switch sub {
	case "patch":
		payload := rawArgs
		if idx := strings.IndexAny(payload, " \t"); idx >= 0 {
			payload = strings.TrimSpace(payload[idx+1:])
		} else {
			payload = ""
		}
		if payload == "" {
			return nil, errors.New("usage: devparam patch <json-array>")
		}
		var patches []DevParamPatch
		if err := json.Unmarshal([]byte(payload), &patches); err != nil {
			return nil, fmt.Errorf("invalid devparam JSON: %w", err)
		}
		applied, stale, reason := ApplyDevParamPatches(patches)
		return map[string]any{
			"applied": applied,
			"stale":   stale,
			"reason":  reason,
		}, nil
	case "reset":
		ResetDevParams()
		return map[string]bool{"reset": true}, nil
	default:
		return nil, errors.New("usage: devparam <patch <json>|reset>")
	}
}
