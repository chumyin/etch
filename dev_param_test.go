package etch

import (
	"encoding/json"
	"math"
	"testing"
	"time"

	"github.com/ekesti/etch/rt/probe"
	"github.com/ekesti/etch/rt/probe/ctl"
)

func TestDevParamBasicAndNamedTypes(t *testing.T) {
	ResetDevParams()
	t.Cleanup(ResetDevParams)

	type myWeight int32
	type myRatio float32
	type myLabel string
	type myFlag bool

	DevParamEnterBuild()
	_ = DevParam[int](1, 10)
	_ = DevParam[float32](2, 1.5)
	_ = DevParam[uint32](3, 0x112233)
	_ = DevParam[string](4, "hello")
	_ = DevParam[bool](5, false)
	_ = DevParam[myWeight](6, 400)
	_ = DevParam[myRatio](7, 0.25)
	_ = DevParam[myLabel](8, "init")
	_ = DevParam[myFlag](9, false)
	_ = DevParam[time.Duration](10, 50*time.Millisecond)
	DevParamExitBuild()

	applied, stale, reason := ApplyDevParamPatches([]DevParamPatch{
		{ID: 1, Kind: "int", Value: "-42"},
		{ID: 2, Kind: "int", Value: "12"}, // float32 seamlessly accepts int literals like Px(12)
		{ID: 3, Kind: "uint", Value: "0xFF8800"},
		{ID: 4, Kind: "string", Value: "world\nline"},
		{ID: 5, Kind: "bool", Value: "true"},
		{ID: 6, Kind: "int", Value: "700"},
		{ID: 7, Kind: "float", Value: "0.75"},
		{ID: 8, Kind: "string", Value: "updated"},
		{ID: 9, Kind: "bool", Value: "true"},
		{ID: 10, Kind: "int", Value: "150000000"},
	})
	if stale || applied != 10 || reason != "" {
		t.Fatalf("ApplyDevParamPatches failed: applied=%d stale=%v reason=%q", applied, stale, reason)
	}

	if got := DevParam[int](1, 10); got != -42 {
		t.Fatalf("slot 1 = %d, want -42", got)
	}
	if got := DevParam[float32](2, 1.5); math.Abs(float64(got-12)) > 1e-6 {
		t.Fatalf("slot 2 = %v, want 12", got)
	}
	if got := DevParam[uint32](3, 0x112233); got != 0xFF8800 {
		t.Fatalf("slot 3 = %#x, want 0xff8800", got)
	}
	if got := DevParam[string](4, "hello"); got != "world\nline" {
		t.Fatalf("slot 4 = %q, want %q", got, "world\nline")
	}
	if got := DevParam[bool](5, false); !got {
		t.Fatal("slot 5 = false, want true")
	}
	if got := DevParam[myWeight](6, 400); got != 700 {
		t.Fatalf("slot 6 = %d, want 700", got)
	}
	if got := DevParam[myRatio](7, 0.25); got != 0.75 {
		t.Fatalf("slot 7 = %v, want 0.75", got)
	}
	if got := DevParam[myLabel](8, "init"); got != "updated" {
		t.Fatalf("slot 8 = %q, want updated", got)
	}
	if got := DevParam[myFlag](9, false); !got {
		t.Fatal("slot 9 = false, want true")
	}
	if got := DevParam[time.Duration](10, 50*time.Millisecond); got != 150*time.Millisecond {
		t.Fatalf("slot 10 = %v, want 150ms", got)
	}
	if got := DevParam[int8](1, 5); got != -42 {
		t.Fatalf("int8 conversion = %d, want -42", got)
	}
}

func TestDevParamAtomicStaleRejection(t *testing.T) {
	ResetDevParams()
	t.Cleanup(ResetDevParams)

	// Slot 1 evaluated inside View build; slot 2 evaluated outside View build (e.g. main()).
	DevParamEnterBuild()
	_ = DevParam[int](1, 10)
	DevParamExitBuild()
	_ = DevParam[int](2, 99)

	changes := 0
	unsub := OnDevParamChange(func() { changes++ })
	defer unsub()

	// Mixed batch containing slot 1 (live) + slot 2 (not in View build) must reject atomically.
	applied, stale, reason := ApplyDevParamPatches([]DevParamPatch{
		{ID: 1, Kind: "int", Value: "25"},
		{ID: 2, Kind: "int", Value: "123"},
	})
	if !stale || applied != 0 || reason == "" {
		t.Fatalf("expected atomic stale rejection, got applied=%d stale=%v reason=%q", applied, stale, reason)
	}
	if changes != 0 {
		t.Fatalf("expected 0 change notifications on rejected batch, got %d", changes)
	}
	if got := DevParam[int](1, 10); got != 10 {
		t.Fatalf("slot 1 mutated despite atomic batch rejection: got %d, want 10", got)
	}

	// Non-existent high slot must also reject atomically.
	_, stale, _ = ApplyDevParamPatches([]DevParamPatch{{ID: 9999, Kind: "int", Value: "1"}})
	if !stale {
		t.Fatal("expected missing high slot to report stale=true")
	}
}

func TestDevParamCtlPatchAndClearReset(t *testing.T) {
	resetDevStateForTest(t)
	ResetDevParams()
	t.Cleanup(ResetDevParams)

	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	t.Setenv("ETCH_DEV_STATE", "")
	t.Setenv("ETCH_DEV_HOST", "")

	DevParamEnterBuild()
	_ = DevParam[float32](1, 16)
	DevParamExitBuild()

	unregCmd := ctl.RegisterRawCommand("devparam", handleCtlDevParam)
	defer unregCmd()

	srv, err := ctl.StartEnv(probe.NewRecorderMask(probe.MaskDefault))
	if err != nil {
		t.Fatalf("StartEnv: %v", err)
	}
	defer func() { _ = ctl.CloseActive() }()

	cl, err := ctl.Dial(srv.Addr())
	if err != nil {
		t.Fatalf("ctl.Dial: %v", err)
	}
	defer cl.Close()

	resp, err := cl.Command(`devparam patch [{"id":1,"kind":"float","val":"24.5"}]`)
	if err != nil || !resp.OK {
		t.Fatalf("ctl devparam patch failed: err=%v resp=%+v", err, resp)
	}
	var res struct {
		Applied int    `json:"applied"`
		Stale   bool   `json:"stale"`
		Reason  string `json:"reason"`
	}
	if err := json.Unmarshal(resp.Data, &res); err != nil {
		t.Fatalf("unmarshal devparam response: %v", err)
	}
	if res.Applied != 1 || res.Stale {
		t.Fatalf("unexpected devparam response: %+v", res)
	}
	if got := DevParam[float32](1, 16); got != 24.5 {
		t.Fatalf("slot 1 = %v, want 24.5", got)
	}

	ClearReloadState()
	if got := DevParam[float32](1, 16); got != 16 {
		t.Fatalf("expected ClearReloadState -> ResetDevParams to restore default 16, got %v", got)
	}
}

func BenchmarkDevParamReadUnpatched(b *testing.B) {
	ResetDevParams()
	b.Cleanup(ResetDevParams)
	DevParamEnterBuild()
	_ = DevParam[float32](1, 16)
	DevParamExitBuild()

	b.ReportAllocs()
	b.ResetTimer()
	var sink float32
	for i := 0; i < b.N; i++ {
		sink += DevParam[float32](1, 16)
	}
	_ = sink
}

func BenchmarkDevParamReadPatched(b *testing.B) {
	ResetDevParams()
	b.Cleanup(ResetDevParams)
	DevParamEnterBuild()
	_ = DevParam[float32](1, 16)
	DevParamExitBuild()
	_, _, _ = ApplyDevParamPatches([]DevParamPatch{{ID: 1, Kind: "float", Value: "24"}})

	b.ReportAllocs()
	b.ResetTimer()
	var sink float32
	for i := 0; i < b.N; i++ {
		sink += DevParam[float32](1, 16)
	}
	_ = sink
}
