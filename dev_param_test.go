package etch

import (
	"encoding/json"
	"testing"

	"github.com/ekesti/etch/internal/devparam"
	"github.com/ekesti/etch/internal/rt/probe"
	"github.com/ekesti/etch/internal/rt/probe/ctl"
)

func TestDevParamCtlPatchAndClearReset(t *testing.T) {
	resetDevStateForTest(t)
	devparam.Reset()
	t.Cleanup(devparam.Reset)

	t.Setenv("ETCH_DEV", "1")
	t.Setenv("ETCH_DEV_CTL", "127.0.0.1:0")
	t.Setenv("ETCH_DEV_STATE", "")
	t.Setenv("ETCH_DEV_HOST", "")

	devparam.EnterBuild()
	_ = DevParam[float32](1, 16)
	devparam.ExitBuild()

	unregCmd := ctl.RegisterRawCommand("devparam", devparam.HandleCtlCommand)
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
		t.Fatalf("expected ClearReloadState -> devparam.Reset to restore default 16, got %v", got)
	}
}

func BenchmarkDevParamReadUnpatched(b *testing.B) {
	devparam.Reset()
	b.Cleanup(devparam.Reset)
	devparam.EnterBuild()
	_ = DevParam[float32](1, 16)
	devparam.ExitBuild()

	b.ReportAllocs()
	b.ResetTimer()
	var sink float32
	for i := 0; i < b.N; i++ {
		sink += DevParam[float32](1, 16)
	}
	_ = sink
}

func BenchmarkDevParamReadPatched(b *testing.B) {
	devparam.Reset()
	b.Cleanup(devparam.Reset)
	devparam.EnterBuild()
	_ = DevParam[float32](1, 16)
	devparam.ExitBuild()
	_, _, _ = devparam.ApplyPatches([]devparam.Patch{{ID: 1, Kind: "float", Value: "24"}})

	b.ReportAllocs()
	b.ResetTimer()
	var sink float32
	for i := 0; i < b.N; i++ {
		sink += DevParam[float32](1, 16)
	}
	_ = sink
}
