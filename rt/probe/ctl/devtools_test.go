package ctl

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"

	"github.com/ekesti/etch/rt/probe"
)

func TestServerOptionsAggregatorProxyAndGlobalIsolation(t *testing.T) {
	unreg := RegisterCommand("global-tree", func(args []string) (any, error) {
		return map[string]string{"from": "process-b", "arg": firstOrEmpty(args)}, nil
	})
	defer unreg()

	// 1. Upstream Process B server with probe Recorder + global commands.
	upRec := probe.NewRecorder(true)
	upRec.SetMask(probe.MaskAll)
	upSrv, err := Listen("127.0.0.1:0", upRec, Hooks{})
	if err != nil {
		t.Fatalf("Listen upstream: %v", err)
	}
	defer upSrv.Close()

	// Legacy upstream client without explicit Capabilities implementation falls back to commands.
	upCli, err := Dial(upSrv.Addr())
	if err != nil {
		t.Fatalf("Dial upstream: %v", err)
	}
	defer upCli.Close()
	upCaps, err := upCli.Capabilities()
	if err != nil {
		t.Fatalf("upstream Capabilities: %v", err)
	}
	if upCaps.LiveHost || !slices.Contains(upCaps.Commands, "global-tree") || !slices.Contains(upCaps.Commands, "status") {
		t.Fatalf("unexpected upstream capabilities: %+v", upCaps)
	}

	// 2. Aggregating Process A server with DisableGlobals: true and Fallback proxy.
	hostSrv, err := ListenWithOptions("127.0.0.1:0", nil, ServerOptions{
		DisableGlobals: true,
		Capabilities: func() Capabilities {
			return Capabilities{
				LiveHost:      true,
				AttachedPanel: true,
				FrameCapture:  true,
				ExplainPixel:  true,
				StateVault:    true,
			}
		},
		Commands: map[string]RawCommandHandler{
			CmdExplainPixel: func(args []string, _ string) (any, error) {
				return ExplainPixelResult{
					X:    120,
					Y:    240,
					RGBA: [4]uint8{22, 22, 26, 242},
					Hex:  "#16161AF2",
				}, nil
			},
		},
		Fallback: func(rawLine string) (Response, bool, error) {
			resp, err := upCli.Command(rawLine)
			if err != nil {
				return Response{}, false, err
			}
			return resp, true, nil
		},
	})
	if err != nil {
		t.Fatalf("ListenWithOptions host: %v", err)
	}
	defer hostSrv.Close()

	hostCli, err := Dial(hostSrv.Addr())
	if err != nil {
		t.Fatalf("Dial host: %v", err)
	}
	defer hostCli.Close()

	caps, err := hostCli.Capabilities()
	if err != nil {
		t.Fatalf("host Capabilities: %v", err)
	}
	if !caps.LiveHost || !caps.AttachedPanel || !caps.ExplainPixel || !slices.Contains(caps.Commands, CmdExplainPixel) {
		t.Fatalf("unexpected host capabilities: %+v", caps)
	}

	var px ExplainPixelResult
	if err := hostCli.DoJSON("explain-pixel 120 240", &px); err != nil {
		t.Fatalf("host explain-pixel: %v", err)
	}
	if px.Hex != "#16161AF2" || px.X != 120 || px.Y != 240 {
		t.Fatalf("unexpected explain-pixel payload: %+v", px)
	}

	var proxied map[string]string
	if err := hostCli.DoJSON("global-tree root", &proxied); err != nil {
		t.Fatalf("proxied global-tree: %v", err)
	}
	if proxied["from"] != "process-b" || proxied["arg"] != "root" {
		t.Fatalf("unexpected proxied reply: %+v", proxied)
	}

	// 3. Isolated server (DisableGlobals: true, Fallback: nil) must NOT leak global-tree.
	isoSrv, err := ListenWithOptions("127.0.0.1:0", nil, ServerOptions{DisableGlobals: true})
	if err != nil {
		t.Fatalf("ListenWithOptions isolated: %v", err)
	}
	defer isoSrv.Close()
	isoCli, err := Dial(isoSrv.Addr())
	if err != nil {
		t.Fatalf("Dial isolated: %v", err)
	}
	defer isoCli.Close()
	if resp, err := isoCli.Command("global-tree"); err != nil {
		t.Fatalf("isolated Command: %v", err)
	} else if resp.OK {
		t.Fatalf("expected isolated server to reject global-tree, got OK")
	}
}

func TestDevToolsPayloadJSONRoundTrip(t *testing.T) {
	gap := float32(12)
	bg := "#18181B"
	hidden := false
	samples := []any{
		MountConfig{Mode: MountAttachedPanel, Edge: "right", Open: true, Width: 360, Height: 640},
		Capabilities{LiveHost: true, AttachedPanel: true, Commands: []string{CmdCapabilities, CmdExplainPixel}},
		AuditLayoutResult{
			NodeCount: 42,
			Issues: []LayoutIssue{{
				Kind:   "zero_size",
				NodeID: 9,
				TestID: "empty-pill",
				Detail: "visible node laid out at 0x20",
				Bounds: Rect{X: 10, Y: 20, W: 0, H: 20},
			}},
		},
		AuditIdleResult{
			Idle:          false,
			ActiveMotions: 1,
			Blockers:      []IdleBlocker{{Kind: "motion", ID: "dock-x", Detail: "v=12.4"}},
		},
		ExplainInputResult{
			Events: []InputEventRecord{{
				Seq:          4,
				TimestampNS:  1000,
				Kind:         "PointerDown",
				X:            100,
				Y:            200,
				Outcome:      "Handled",
				TargetNodeID: 7,
				HitStack:     []uint64{1, 3, 7},
			}},
		},
		NodeOverrideResult{
			Active:    []NodeOverridePatch{{NodeID: 7, TestID: "card", Gap: &gap, Bg: &bg, Hidden: &hidden}},
			GoSnippet: `.Gap(12).Bg(ui.Hex(0x18181B))`,
		},
		ExplainPixelResult{
			X:           50,
			Y:           60,
			RGBA:        [4]uint8{255, 255, 255, 255},
			Hex:         "#FFFFFFFF",
			Primitives:  []PixelPrimHit{{Index: 2, Kind: "rect", LayerID: 1, Bounds: Rect{X: 0, Y: 0, W: 100, H: 100}, Opacity: 1}},
			L2HitIDs:    []uint64{1, 7},
			L2TopTestID: "card",
		},
		FrameCaptureSummary{
			CaptureID:   3,
			Viewport:    [2]int{960, 640},
			Scale:       2,
			PrimCount:   180,
			BatchCount:  6,
			LayerCount:  3,
			EarlyZPrims: 90,
			DamageRects: []Rect{{X: 0, Y: 0, W: 960, H: 640}},
			Layers:      []LayerSummary{{ID: 0, Opacity: 1, PrimCount: 150, Visible: true}},
			Batches:     []BatchSummary{{Index: 0, Kind: "rect", LayerID: 0, PrimCount: 90, BreakReason: "layer_change"}},
		},
		JankBundleResult{
			ThresholdMS: 16.6,
			Frames: []JankFrameEntry{{
				Seq:         12,
				TotalNS:     24_000_000,
				BuildNS:     4_000_000,
				LayoutNS:    8_000_000,
				DirtyScopes: []string{"dashboard.root"},
				CaptureID:   3,
			}},
		},
	}

	for _, s := range samples {
		b, err := json.Marshal(s)
		if err != nil {
			t.Fatalf("marshal %T: %v", s, err)
		}
		dst := reflect.New(reflect.TypeOf(s))
		if err := json.Unmarshal(b, dst.Interface()); err != nil {
			t.Fatalf("unmarshal %T: %v", s, err)
		}
		if !reflect.DeepEqual(s, dst.Elem().Interface()) {
			t.Fatalf("round-trip mismatch for %T:\ngot:  %+v\nwant: %+v", s, dst.Elem().Interface(), s)
		}
	}
}

func firstOrEmpty(args []string) string {
	if len(args) == 0 {
		return ""
	}
	return args[0]
}
