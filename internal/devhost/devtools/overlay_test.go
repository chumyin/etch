package devtools

import (
	"slices"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/rt"
	"ekesti.dev/etch/internal/rt/probe"
	"ekesti.dev/etch/internal/rt/probe/ctl"
	"ekesti.dev/etch/internal/uibridge"
	"ekesti.dev/etch/ui"
)

func TestNormalizeOverlayMask(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"", "off"},
		{"off", "off"},
		{"none", "off"},
		{"  NONE  ", "off"},
		{"damage", "damage"},
		{"DAMAGE", "damage"},
		{"layout", "layout"},
		{"hits", "hits"},
		{"rebuilds", "rebuilds"},
		{"all", "all"},
		{"unknown", "off"},
	}
	for _, tc := range cases {
		if got := NormalizeOverlayMask(tc.in); got != tc.want {
			t.Fatalf("NormalizeOverlayMask(%q) = %q, want %q", tc.in, got, tc.want)
		}
	}
}

func TestStoreSetOverlayMaskReactiveSnapshotsAndOneShotRefresh(t *testing.T) {
	var nilStore *Store
	if got := nilStore.OverlayMaskSnapshot(); got != "off" {
		t.Fatalf("nil Store.OverlayMaskSnapshot() = %q, want off", got)
	}
	if got := nilStore.NodesSnapshot(); got != nil {
		t.Fatalf("nil Store.NodesSnapshot() = %v, want nil", got)
	}
	if got := nilStore.RecentScopesSnapshot(); got != nil {
		t.Fatalf("nil Store.RecentScopesSnapshot() = %v, want nil", got)
	}

	cli := &mockDevClient{
		caps: ctl.Capabilities{LiveHost: true},
		resp: map[string]any{
			"tree": []ui.DevNodeInfo{
				{ID: 1, Kind: "Box", Bounds: geom.RectF{W: 320, H: 200}, ScopeID: 7, Visible: true},
			},
			ctl.CmdXray: ctl.XrayBundle{
				Backend: "metal",
				RecentScopes: []ctl.ScopeAttributionOut{
					{Seq: 12, Frame: 12, ScopeID: 7, Reason: probe.ReasonStateMutation, Label: "Card"},
				},
			},
		},
	}
	st := NewStore(cli)
	var pinCallbacks int
	st.OnOverlayPinsChange = func() { pinCallbacks++ }

	// Damage mode should fire OnOverlayPinsChange without extra tree/xray RPCs.
	rev0 := st.Rev.Peek()
	if err := st.SetOverlayMask("damage"); err != nil {
		t.Fatalf("SetOverlayMask(damage): %v", err)
	}
	if got := st.OverlayMaskSnapshot(); got != "damage" {
		t.Fatalf("OverlayMaskSnapshot() = %q, want damage", got)
	}
	if st.Rev.Peek() <= rev0 {
		t.Fatalf("expected Rev to bump on SetOverlayMask")
	}
	if pinCallbacks != 1 {
		t.Fatalf("pinCallbacks after damage = %d, want 1", pinCallbacks)
	}
	if slices.Contains(cli.cmds, "tree") || slices.Contains(cli.cmds, ctl.CmdXray) {
		t.Fatalf("damage mode unexpectedly triggered extra RPCs: %v", cli.cmds)
	}
	if !slices.Contains(cli.cmds, "probe overlay damage") {
		t.Fatalf("expected wire command 'probe overlay damage', got %v", cli.cmds)
	}

	// Normalizing "none" and "" -> "off".
	if err := st.SetOverlayMask("none"); err != nil {
		t.Fatalf("SetOverlayMask(none): %v", err)
	}
	if got := st.OverlayMaskSnapshot(); got != "off" {
		t.Fatalf("OverlayMaskSnapshot() after none = %q, want off", got)
	}
	if cli.cmds[len(cli.cmds)-1] != "probe overlay off" {
		t.Fatalf("last cmd after none = %q, want 'probe overlay off'", cli.cmds[len(cli.cmds)-1])
	}
	if err := st.SetOverlayMask(""); err != nil {
		t.Fatalf("SetOverlayMask(''): %v", err)
	}
	if got := st.OverlayMaskSnapshot(); got != "off" {
		t.Fatalf("OverlayMaskSnapshot() after '' = %q, want off", got)
	}
	if cli.cmds[len(cli.cmds)-1] != "probe overlay off" {
		t.Fatalf("last cmd after '' = %q, want 'probe overlay off'", cli.cmds[len(cli.cmds)-1])
	}

	// Turning on layout with empty Nodes performs one-shot tree refresh (no xray).
	cli.cmds = nil
	pinCallbacks = 0
	if err := st.SetOverlayMask("layout"); err != nil {
		t.Fatalf("SetOverlayMask(layout): %v", err)
	}
	if got := st.OverlayMaskSnapshot(); got != "layout" {
		t.Fatalf("OverlayMaskSnapshot() = %q, want layout", got)
	}
	if !slices.Contains(cli.cmds, "tree") {
		t.Fatalf("expected one-shot tree refresh for layout, got %v", cli.cmds)
	}
	if slices.Contains(cli.cmds, ctl.CmdXray) {
		t.Fatalf("layout should not fetch xray, got %v", cli.cmds)
	}
	if pinCallbacks != 2 {
		t.Fatalf("expected immediate + post-refresh OnOverlayPinsChange (2), got %d", pinCallbacks)
	}
	nodes := st.NodesSnapshot()
	if len(nodes) != 1 || nodes[0].ID != 1 {
		t.Fatalf("NodesSnapshot() = %+v, want 1 node", nodes)
	}
	// Mutating returned snapshot must not mutate store state.
	nodes[0].Kind = "Mutated"
	if st.NodesSnapshot()[0].Kind != "Box" {
		t.Fatal("NodesSnapshot did not return an isolated copy")
	}

	// Switching to hits when Nodes are already populated must NOT re-fetch tree.
	cli.cmds = nil
	if err := st.SetOverlayMask("hits"); err != nil {
		t.Fatalf("SetOverlayMask(hits): %v", err)
	}
	if slices.Contains(cli.cmds, "tree") {
		t.Fatalf("hits should not re-fetch tree when already populated, got %v", cli.cmds)
	}

	// Switching to rebuilds with empty RecentScopes performs one-shot xray refresh.
	cli.cmds = nil
	if err := st.SetOverlayMask("rebuilds"); err != nil {
		t.Fatalf("SetOverlayMask(rebuilds): %v", err)
	}
	if !slices.Contains(cli.cmds, ctl.CmdXray) {
		t.Fatalf("expected one-shot xray refresh for rebuilds, got %v", cli.cmds)
	}
	scopes := st.RecentScopesSnapshot()
	if len(scopes) != 1 || scopes[0].ScopeID != 7 || scopes[0].Seq != 12 {
		t.Fatalf("RecentScopesSnapshot() = %+v, want scope 7 seq 12", scopes)
	}
	scopes[0].Label = "Mutated"
	if st.RecentScopesSnapshot()[0].Label != "Card" {
		t.Fatal("RecentScopesSnapshot did not return an isolated copy")
	}

	// Switching to all when Nodes and RecentScopes are already populated sends only probe overlay all.
	cli.cmds = nil
	if err := st.SetOverlayMask("all"); err != nil {
		t.Fatalf("SetOverlayMask(all): %v", err)
	}
	if len(cli.cmds) != 1 || cli.cmds[0] != "probe overlay all" {
		t.Fatalf("expected only probe overlay all when snapshots cached, got %v", cli.cmds)
	}
}

func TestRefreshControlsDetectsExternalOverlayChange(t *testing.T) {
	overlayResp := map[string]string{"overlay": "none"}
	cli := &mockDevClient{
		caps: ctl.Capabilities{LiveHost: true},
		resp: map[string]any{
			ctl.CmdProbe + " overlay": overlayResp,
		},
	}
	st := NewStore(cli)
	var callbacks int
	st.OnOverlayPinsChange = func() { callbacks++ }

	// "none" normalizes to "off", matching initial state -> no callback.
	st.RefreshMaskSync(RefreshMaskControls)
	if got := st.OverlayMaskSnapshot(); got != "off" {
		t.Fatalf("OverlayMaskSnapshot() = %q, want off", got)
	}
	if callbacks != 0 {
		t.Fatalf("callbacks = %d, want 0 when overlay unchanged", callbacks)
	}

	// External `etch ctl probe overlay damage` changes wire response -> fires callback once.
	overlayResp["overlay"] = "damage"
	st.RefreshMaskSync(RefreshMaskControls)
	if got := st.OverlayMaskSnapshot(); got != "damage" {
		t.Fatalf("OverlayMaskSnapshot() = %q, want damage", got)
	}
	if callbacks != 1 {
		t.Fatalf("callbacks = %d, want 1 after external overlay change", callbacks)
	}

	// Repeated refresh with same mode -> no extra callback.
	st.RefreshMaskSync(RefreshMaskControls)
	if callbacks != 1 {
		t.Fatalf("callbacks = %d, want 1 on steady overlay", callbacks)
	}

	// External reset to "none" -> normalizes to "off" and fires callback.
	overlayResp["overlay"] = "none"
	st.RefreshMaskSync(RefreshMaskControls)
	if got := st.OverlayMaskSnapshot(); got != "off" {
		t.Fatalf("OverlayMaskSnapshot() = %q, want off", got)
	}
	if callbacks != 2 {
		t.Fatalf("callbacks = %d, want 2 after external reset to none", callbacks)
	}

	// External `etch ctl probe overlay layout` when Nodes is empty -> one-shot tree fetch BEFORE callback.
	cli.resp["tree"] = []ui.DevNodeInfo{
		{ID: 42, Kind: "Box", Bounds: geom.RectF{W: 120, H: 40}, ScopeID: 9, Visible: true},
	}
	cli.resp[ctl.CmdXray] = ctl.XrayBundle{
		Backend: "metal",
		RecentScopes: []ctl.ScopeAttributionOut{
			{Seq: 5, Frame: 5, ScopeID: 9, Reason: probe.ReasonStateMutation, Label: "IdlePanel"},
		},
	}
	var nodesAtCallback int
	var scopesAtCallback int
	st.OnOverlayPinsChange = func() {
		callbacks++
		nodesAtCallback = len(st.NodesSnapshot())
		scopesAtCallback = len(st.RecentScopesSnapshot())
	}
	cli.cmds = nil
	overlayResp["overlay"] = "layout"
	st.RefreshMaskSync(RefreshMaskControls)
	if got := st.OverlayMaskSnapshot(); got != "layout" {
		t.Fatalf("OverlayMaskSnapshot() = %q, want layout", got)
	}
	if callbacks != 3 {
		t.Fatalf("callbacks = %d, want 3 after external layout", callbacks)
	}
	if nodesAtCallback != 1 {
		t.Fatalf("expected NodesSnapshot populated before callback (1), got %d", nodesAtCallback)
	}
	if !slices.Contains(cli.cmds, "tree") {
		t.Fatalf("expected one-shot tree fetch on external layout, got %v", cli.cmds)
	}
	if slices.Contains(cli.cmds, ctl.CmdXray) {
		t.Fatalf("external layout should not fetch xray, got %v", cli.cmds)
	}

	// Steady refresh on layout must NOT re-fetch tree.
	cli.cmds = nil
	st.RefreshMaskSync(RefreshMaskControls)
	if slices.Contains(cli.cmds, "tree") {
		t.Fatalf("steady layout refresh should not re-fetch tree, got %v", cli.cmds)
	}

	// External `rebuilds` with empty RecentScopes -> one-shot xray fetch BEFORE callback (and no tree re-fetch).
	cli.cmds = nil
	overlayResp["overlay"] = "rebuilds"
	st.RefreshMaskSync(RefreshMaskControls)
	if callbacks != 4 {
		t.Fatalf("callbacks = %d, want 4 after external rebuilds", callbacks)
	}
	if scopesAtCallback != 1 {
		t.Fatalf("expected RecentScopesSnapshot populated before callback (1), got %d", scopesAtCallback)
	}
	if !slices.Contains(cli.cmds, ctl.CmdXray) {
		t.Fatalf("expected one-shot xray fetch on external rebuilds, got %v", cli.cmds)
	}
	if slices.Contains(cli.cmds, "tree") {
		t.Fatalf("external rebuilds should not re-fetch cached tree, got %v", cli.cmds)
	}
}

func TestOverlayActiveFramesDoNotPolluteJankOrStatusCounts(t *testing.T) {
	cli := &mockDevClient{
		caps: ctl.Capabilities{LiveHost: true},
		resp: map[string]any{
			"frames --limit=240": []probe.FrameRecord{
				{Seq: 10, Frame: 10, Timestamp: 100 * time.Millisecond, Total: 19 * time.Millisecond, Flags: probe.FrameFlagJank},
				{Seq: 11, Frame: 11, Timestamp: 120 * time.Millisecond, Total: 22 * time.Millisecond, Flags: probe.FrameFlagJank | probe.FrameFlagOverlayActive},
				{Seq: 12, Frame: 12, Timestamp: 140 * time.Millisecond, Total: 4 * time.Millisecond, Flags: probe.FrameFlagOverlayActive},
			},
			ctl.CmdJank + " bundle --limit=64": ctl.JankBundleResult{
				ThresholdMS: 16.6,
				Frames: []ctl.JankFrameEntry{
					{Seq: 10, Frame: 10, TimestampNS: int64(100 * time.Millisecond), TotalNS: int64(19 * time.Millisecond)},
					{Seq: 11, Frame: 11, TimestampNS: int64(120 * time.Millisecond), TotalNS: int64(22 * time.Millisecond)},
				},
			},
		},
	}
	st := NewStore(cli)
	if err := st.RefreshForTabSync(TabPerf); err != nil {
		t.Fatalf("RefreshForTabSync(TabPerf): %v", err)
	}

	// With overlay off, only non-overlay frame #10 counts as jank; overlay-active #11 is filtered out.
	_, janks, _ := st.StatusCounts()
	if janks != 1 {
		t.Fatalf("StatusCounts janks with overlay off = %d, want 1", janks)
	}

	// While overlay is active, StatusCounts suppresses pill jank noise completely.
	if err := st.SetOverlayMask("damage"); err != nil {
		t.Fatalf("SetOverlayMask(damage): %v", err)
	}
	_, janks, _ = st.StatusCounts()
	if janks != 0 {
		t.Fatalf("StatusCounts janks while overlay active = %d, want 0", janks)
	}

	// Render Perf timeline + jank views and Controls tab while overlay is active to ensure zero audit issues.
	sr, err := rt.NewOffscreenRenderer("software", 960, 640, 1)
	if err != nil {
		t.Fatalf("NewOffscreenRenderer: %v", err)
	}
	defer sr.Destroy()

	view := uibridge.NewHeadlessView(sr, 960, 640, 1, func(c *ui.Ctx) {
		RenderView(c, st)
	}, ui.RootOpts{}).(*ui.Root)
	defer view.Detach()

	st.ActiveTab.Set(TabPerf)
	st.PerfSubView.Set("timeline")
	renderTestViewPass(t, view, "perf-timeline-overlay-active")
	st.PerfSubView.Set("jank")
	renderTestViewPass(t, view, "perf-jank-overlay-active")
	st.ActiveTab.Set(TabControls)
	renderTestViewPass(t, view, "controls-overlay-active")

	// Turning overlay off restores real non-overlay jank count (still excluding #11).
	if err := st.SetOverlayMask("off"); err != nil {
		t.Fatalf("SetOverlayMask(off): %v", err)
	}
	_, janks, _ = st.StatusCounts()
	if janks != 1 {
		t.Fatalf("StatusCounts janks after overlay off = %d, want 1", janks)
	}
}

func TestStoreOverlayConcurrentSnapshotsRaceFree(t *testing.T) {
	cli := &mockDevClient{
		caps: ctl.Capabilities{LiveHost: true},
		resp: map[string]any{
			ctl.CmdProbe + " overlay": map[string]string{"overlay": "layout"},
		},
	}
	var mu sync.Mutex
	safeCli := &syncMockClient{mu: &mu, inner: cli}
	st := NewStore(safeCli)

	var wg sync.WaitGroup
	var asyncDone atomic.Int32
	st.RunAsync = func(work func(), onDone func()) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if work != nil {
				work()
			}
			if onDone != nil {
				onDone()
			}
			asyncDone.Add(1)
		}()
	}

	st.OnOverlayPinsChange = func() {
		_ = st.OverlayMaskSnapshot()
		_, _, _ = st.StatusCounts()
	}

	modes := []string{"damage", "layout", "hits", "rebuilds", "all", "none", "off"}
	wg.Add(1)
	go func() {
		defer wg.Done()
		for range 8 {
			st.RefreshMaskSync(RefreshMaskControls)
		}
	}()
	for i := range 16 {
		_ = st.SetOverlayMask(modes[i%len(modes)])
		_ = st.OverlayMaskSnapshot()
		_ = st.NodesSnapshot()
		_ = st.RecentScopesSnapshot()
		_, _, _ = st.StatusCounts()
	}
	wg.Wait()
	if asyncDone.Load() != 16 {
		t.Fatalf("asyncDone = %d, want 16", asyncDone.Load())
	}
}

type syncMockClient struct {
	mu    *sync.Mutex
	inner *mockDevClient
}

func (s *syncMockClient) Command(line string) (ctl.Response, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.Command(line)
}

func (s *syncMockClient) DoJSON(line string, dst any) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.DoJSON(line, dst)
}

func (s *syncMockClient) Capabilities() (ctl.Capabilities, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.inner.Capabilities()
}
