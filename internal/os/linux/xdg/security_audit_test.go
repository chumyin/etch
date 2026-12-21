//go:build linux && !android && (amd64 || arm64)

package xdg

import (
	"bufio"
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/godbus/dbus/v5"
	"golang.org/x/sys/unix"

	"ekesti.dev/etch/internal/os/driver"
)

// startPrivateSessionBus spawns an isolated dbus-daemon on a temp Unix socket,
// configures DBUS_SESSION_BUS_ADDRESS for the duration of t, and returns its
// address. Tests using it exercise real D-Bus routing including directed
// unicast signals from peer connections.
func startPrivateSessionBus(t *testing.T) string {
	t.Helper()
	bin, err := exec.LookPath("dbus-daemon")
	if err != nil {
		t.Skip("dbus-daemon not in PATH")
	}
	dir := t.TempDir()
	sock := filepath.Join(dir, "bus")
	cfgPath := filepath.Join(dir, "session.conf")
	cfg := fmt.Sprintf(`<!DOCTYPE busconfig PUBLIC "-//freedesktop//DTD D-Bus Bus Configuration 1.0//EN"
 "http://www.freedesktop.org/standards/dbus/1.0/busconfig.dtd">
<busconfig>
  <type>session</type>
  <listen>unix:path=%s</listen>
  <auth>EXTERNAL</auth>
  <policy context="default">
    <allow send_destination="*" eavesdrop="true"/>
    <allow eavesdrop="true"/>
    <allow own="*"/>
  </policy>
</busconfig>
`, sock)
	if err := os.WriteFile(cfgPath, []byte(cfg), 0o600); err != nil {
		t.Fatalf("write dbus config: %v", err)
	}

	cmd := exec.Command(bin, "--config-file="+cfgPath, "--nofork", "--nopidfile", "--print-address=1")
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		t.Fatalf("dbus-daemon stdout pipe: %v", err)
	}
	if err := cmd.Start(); err != nil {
		t.Fatalf("start dbus-daemon: %v", err)
	}
	t.Cleanup(func() {
		if cmd.Process != nil {
			_ = cmd.Process.Kill()
		}
		_ = cmd.Wait()
	})

	addrCh := make(chan string, 1)
	errCh := make(chan error, 1)
	go func() {
		line, err := bufio.NewReader(stdout).ReadString('\n')
		if err != nil {
			errCh <- err
			return
		}
		addrCh <- strings.TrimSpace(line)
	}()

	select {
	case addr := <-addrCh:
		if addr == "" {
			t.Fatal("dbus-daemon printed empty address")
		}
		t.Setenv("DBUS_SESSION_BUS_ADDRESS", addr)
		return addr
	case err := <-errCh:
		t.Fatalf("read dbus-daemon address: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for dbus-daemon address")
	}
	return ""
}

func dialPrivateBus(t *testing.T, addr string) *dbus.Conn {
	t.Helper()
	conn, err := dbus.Dial(addr)
	if err != nil {
		t.Fatalf("dbus.Dial: %v", err)
	}
	if err := conn.Auth(nil); err != nil {
		_ = conn.Close()
		t.Fatalf("dbus Auth: %v", err)
	}
	if err := conn.Hello(); err != nil {
		_ = conn.Close()
		t.Fatalf("dbus Hello: %v", err)
	}
	t.Cleanup(func() { _ = conn.Close() })
	return conn
}

func claimBusName(t *testing.T, conn *dbus.Conn, name string) {
	t.Helper()
	reply, err := conn.RequestName(name, dbus.NameFlagDoNotQueue|dbus.NameFlagReplaceExisting)
	if err != nil || (reply != dbus.RequestNameReplyPrimaryOwner && reply != dbus.RequestNameReplyAlreadyOwner) {
		t.Fatalf("RequestName(%q) = (%v, %v)", name, reply, err)
	}
}

// sendDirectedSignal sends a unicast D-Bus signal directly to destUniqueName,
// bypassing match rules just as a hostile session-bus peer can per D-Bus spec.
func sendDirectedSignal(t *testing.T, conn *dbus.Conn, destUniqueName string, path dbus.ObjectPath, iface, member string, body ...any) {
	t.Helper()
	msg := &dbus.Message{
		Type: dbus.TypeSignal,
		Headers: map[dbus.HeaderField]dbus.Variant{
			dbus.FieldDestination: dbus.MakeVariant(destUniqueName),
			dbus.FieldPath:        dbus.MakeVariant(path),
			dbus.FieldInterface:   dbus.MakeVariant(iface),
			dbus.FieldMember:      dbus.MakeVariant(member),
		},
		Body: body,
	}
	if len(body) > 0 {
		msg.Headers[dbus.FieldSignature] = dbus.MakeVariant(dbus.SignatureOf(body...))
	}
	call := conn.SendWithContext(context.Background(), msg, make(chan *dbus.Call, 1))
	<-call.Done
	if call.Err != nil {
		t.Fatalf("SendWithContext directed signal %s.%s: %v", iface, member, call.Err)
	}
}

func drainDispatcher(t *testing.T, ch <-chan func(), cond func() bool) {
	t.Helper()
	deadline := time.After(3 * time.Second)
	for !cond() {
		select {
		case fn := <-ch:
			fn()
		case <-deadline:
			t.Fatal("timed out draining main-loop dispatcher")
		}
	}
}

func drainDispatcherQuiet(ch <-chan func(), quiet time.Duration) {
	timer := time.NewTimer(quiet)
	defer timer.Stop()
	for {
		select {
		case fn := <-ch:
			fn()
			if !timer.Stop() {
				<-timer.C
			}
			timer.Reset(quiet)
		case <-timer.C:
			return
		}
	}
}

// --- Finding #1 & #54: Portal settings dispatch threading, shutdown suppression, and restart reload ---

func TestPortalWatchSettingsDispatchesOnMainThreadAndSuppressesAfterClose(t *testing.T) {
	addr := startPrivateSessionBus(t)

	// Fake portal whose ReadAll can be synchronized deterministically.
	portalConn := dialPrivateBus(t, addr)
	readAllEntered := make(chan struct{}, 1)
	readAllRelease := make(chan struct{})
	if err := portalConn.ExportMethodTable(map[string]any{
		"ReadAll": func(namespaces []string) (map[string]map[string]dbus.Variant, *dbus.Error) {
			select {
			case readAllEntered <- struct{}{}:
			default:
			}
			<-readAllRelease
			return map[string]map[string]dbus.Variant{
				AppearanceSettingsNS: {
					"color-scheme": dbus.MakeVariant(uint32(1)),
				},
				GnomeWMSettingsNS: {
					"button-layout": dbus.MakeVariant(":minimize,maximize,close"),
				},
			}, nil
		},
	}, PortalPath, SettingsPortalIface); err != nil {
		t.Fatalf("export Settings: %v", err)
	}
	claimBusName(t, portalConn, PortalDest)

	// Part 1: Verify WatchSettings delivers ONLY via the Bus dispatcher (never
	// directly from the background goroutine), racing safely with main-thread
	// map mutation under -race.
	dispatchCh := make(chan func(), 64)
	var onMainThread atomic.Bool
	bus := NewBus(func(fn func()) {
		dispatchCh <- fn
	})
	defer bus.Close()
	portal := NewPortal(bus)
	defer portal.Close()

	// Unsynchronized map owned exclusively by the "main thread", mirroring Backend.windows.
	windows := map[uint32]string{1: "win-1"}
	var notified []string

	portal.WatchSettings(func(ns, key string, _ dbus.Variant) {
		if !onMainThread.Load() {
			t.Errorf("settings listener ran off the main thread for %s/%s", ns, key)
		}
		// Mutate and iterate windows without locking; -race catches any off-thread execution.
		for k := range windows {
			_ = windows[k]
		}
		notified = append(notified, ns+":"+key)
	})

	<-readAllEntered
	// While warmup is in flight, getters must report pending=true and not block.
	if ready, pending := portal.settingsCachedOrPending(); ready || !pending {
		t.Fatalf("during warmup: ready=%v pending=%v, want (false, true)", ready, pending)
	}
	// Mutate windows on the main thread while releasing ReadAll concurrently.
	close(readAllRelease)
	for i := uint32(2); i < 64; i++ {
		windows[i] = "win"
		delete(windows, i)
	}

	// Wait for the warmup notification to be posted into dispatchCh.
	select {
	case fn := <-dispatchCh:
		if len(notified) != 0 {
			t.Fatalf("listener fired before main loop ran queued callback: %v", notified)
		}
		onMainThread.Store(true)
		fn()
		onMainThread.Store(false)
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for WatchSettings callback on dispatcher")
	}

	if len(notified) != 2 || notified[0] != AppearanceSettingsNS+":color-scheme" || notified[1] != GnomeWMSettingsNS+":button-layout" {
		t.Fatalf("notified = %v, want color-scheme and button-layout", notified)
	}
	if scheme, ok := portal.ColorScheme(); !ok || scheme != 1 {
		t.Fatalf("ColorScheme = (%d, %v), want (1, true)", scheme, ok)
	}

	// Part 2: Verify Portal.Close() and Bus.Close() suppress queued warmup callbacks
	// even if the main loop later drains already-posted closures.
	for _, closeBusFirst := range []bool{false, true} {
		q := make(chan func(), 64)
		b2 := NewBus(func(fn func()) { q <- fn })
		p2 := NewPortal(b2)
		var fired atomic.Int32
		p2.WatchSettings(func(string, string, dbus.Variant) {
			fired.Add(1)
		})
		// Wait until the warmup goroutine posts its notification onto q.
		var queued func()
		select {
		case queued = <-q:
		case <-time.After(3 * time.Second):
			t.Fatalf("closeBusFirst=%v: timed out waiting for queued callback", closeBusFirst)
		}
		if closeBusFirst {
			b2.Close()
			p2.Close()
		} else {
			p2.Close()
			b2.Close()
		}
		// Executing the previously queued closure after Close must be a no-op.
		queued()
		for len(q) > 0 {
			(<-q)()
		}
		if fired.Load() != 0 {
			t.Fatalf("closeBusFirst=%v: listener fired %d times after Close", closeBusFirst, fired.Load())
		}
	}
}

func TestPortalRestartReloadsSettingsAndClearsPending(t *testing.T) {
	// Unit check: portal disappearance must not leave settings permanently pending.
	pUnit := NewPortal(NewBus(nil))
	pUnit.mu.Lock()
	pUnit.settingsWatchStarted = true
	pUnit.settingsLoaded = true
	pUnit.settingsLoading = false
	pUnit.mu.Unlock()
	pUnit.handlePortalOwnerChanged(":1.10", "")
	if ready, pending := pUnit.settingsCachedOrPending(); ready || pending {
		t.Fatalf("after portal exit: ready=%v pending=%v, want (false, false)", ready, pending)
	}

	// End-to-end restart check over a private dbus-daemon.
	addr := startPrivateSessionBus(t)

	portal1 := dialPrivateBus(t, addr)
	if err := portal1.ExportMethodTable(map[string]any{
		"ReadAll": func([]string) (map[string]map[string]dbus.Variant, *dbus.Error) {
			return map[string]map[string]dbus.Variant{
				AppearanceSettingsNS: {"color-scheme": dbus.MakeVariant(uint32(1))},
				GnomeWMSettingsNS:    {"button-layout": dbus.MakeVariant(":minimize,maximize,close")},
			}, nil
		},
	}, PortalPath, SettingsPortalIface); err != nil {
		t.Fatalf("export portal1: %v", err)
	}
	claimBusName(t, portal1, PortalDest)

	dispatchCh := make(chan func(), 64)
	bus := NewBus(func(fn func()) { dispatchCh <- fn })
	defer bus.Close()
	portal := NewPortal(bus)
	defer portal.Close()

	var events []string
	portal.WatchSettings(func(ns, key string, _ dbus.Variant) {
		events = append(events, ns+":"+key)
	})
	drainDispatcher(t, dispatchCh, func() bool {
		scheme, ok := portal.ColorScheme()
		return ok && scheme == 1 && len(events) >= 2
	})
	if start, end := portal.ButtonLayout(); start != "" || end != "minimize,maximize,close" {
		t.Fatalf("initial ButtonLayout = (%q, %q)", start, end)
	}

	// Kill portal1 -> NameOwnerChanged(portal1, "") must clear loaded AND pending.
	_ = portal1.Close()
	drainDispatcher(t, dispatchCh, func() bool {
		ready, pending := portal.settingsCachedOrPending()
		return !ready && !pending && bus.sessionOwner(PortalDest) == ""
	})

	// Start portal2 with new settings -> NameOwnerChanged("", portal2) must trigger
	// an automatic reload and deliver the new settings on the dispatcher.
	events = nil
	portal2 := dialPrivateBus(t, addr)
	if err := portal2.ExportMethodTable(map[string]any{
		"ReadAll": func([]string) (map[string]map[string]dbus.Variant, *dbus.Error) {
			return map[string]map[string]dbus.Variant{
				AppearanceSettingsNS: {"color-scheme": dbus.MakeVariant(uint32(2))},
				GnomeWMSettingsNS:    {"button-layout": dbus.MakeVariant("close,minimize:")},
			}, nil
		},
	}, PortalPath, SettingsPortalIface); err != nil {
		t.Fatalf("export portal2: %v", err)
	}
	claimBusName(t, portal2, PortalDest)

	drainDispatcher(t, dispatchCh, func() bool {
		scheme, ok := portal.ColorScheme()
		return ok && scheme == 2 && len(events) >= 2
	})
	if start, end := portal.ButtonLayout(); start != "close,minimize" || end != "" {
		t.Fatalf("reloaded ButtonLayout = (%q, %q), want (close,minimize, \"\")", start, end)
	}
}

// --- Finding #8: Sender authentication, random tokens, and response validation ---

func TestBusSenderAuthenticationAndNameOwnerChanged(t *testing.T) {
	bus := NewBus(nil)
	ep := &bus.session
	ep.owners[PortalDest] = ownerEntry{owner: ":1.42", refs: 1}

	var portalHits int
	var ownerEvents [][2]string
	ep.subs[1] = signalSub{
		filter: signalFilter{
			Sender: PortalDest,
			Path:   PortalPath,
			Iface:  SettingsPortalIface,
			Member: "SettingChanged",
		},
		handler: func(*dbus.Signal) { portalHits++ },
	}
	ep.subs[2] = signalSub{
		filter: nameOwnerChangedFilter(PortalDest),
		handler: func(sig *dbus.Signal) {
			if _, oldO, newO, ok := parseNameOwnerChanged(sig); ok {
				ownerEvents = append(ownerEvents, [2]string{oldO, newO})
			}
		},
	}

	// Spoofed SettingChanged from wrong sender or empty sender must be dropped.
	bus.dispatchSignal(ep, &dbus.Signal{Sender: ":1.evil", Path: PortalPath, Name: SettingsPortalIface + ".SettingChanged"})
	bus.dispatchSignal(ep, &dbus.Signal{Sender: "", Path: PortalPath, Name: SettingsPortalIface + ".SettingChanged"})
	if portalHits != 0 {
		t.Fatalf("spoofed portal signals accepted: hits=%d", portalHits)
	}

	// Spoofed NameOwnerChanged from non-DBus peer must NOT update owners or fire callbacks.
	bus.dispatchSignal(ep, &dbus.Signal{
		Sender: ":1.evil",
		Path:   dbusPath,
		Name:   dbusDest + ".NameOwnerChanged",
		Body:   []any{PortalDest, ":1.42", ":1.evil"},
	})
	if got := bus.sessionOwner(PortalDest); got != ":1.42" || len(ownerEvents) != 0 {
		t.Fatalf("spoofed NameOwnerChanged mutated state: owner=%q events=%v", got, ownerEvents)
	}

	// Authentic SettingChanged from current owner is accepted.
	bus.dispatchSignal(ep, &dbus.Signal{Sender: ":1.42", Path: PortalPath, Name: SettingsPortalIface + ".SettingChanged"})
	if portalHits != 1 {
		t.Fatalf("authentic portal signal dropped: hits=%d", portalHits)
	}

	// Authentic NameOwnerChanged from org.freedesktop.DBus transitions owner.
	bus.dispatchSignal(ep, &dbus.Signal{
		Sender: dbusDest,
		Path:   dbusPath,
		Name:   dbusDest + ".NameOwnerChanged",
		Body:   []any{PortalDest, ":1.42", ":1.99"},
	})
	if got := bus.sessionOwner(PortalDest); got != ":1.99" || len(ownerEvents) != 1 {
		t.Fatalf("authentic NameOwnerChanged failed: owner=%q events=%v", got, ownerEvents)
	}

	// Old owner is now rejected; new owner is accepted.
	bus.dispatchSignal(ep, &dbus.Signal{Sender: ":1.42", Path: PortalPath, Name: SettingsPortalIface + ".SettingChanged"})
	if portalHits != 1 {
		t.Fatalf("retired owner signal accepted: hits=%d", portalHits)
	}
	bus.dispatchSignal(ep, &dbus.Signal{Sender: ":1.99", Path: PortalPath, Name: SettingsPortalIface + ".SettingChanged"})
	if portalHits != 2 {
		t.Fatalf("new owner signal dropped: hits=%d", portalHits)
	}
}

func TestPortalRandomTokensAndResponseValidationBeforeConsume(t *testing.T) {
	seen := map[string]bool{}
	for range 32 {
		tok, err := portalRandomToken("etch_")
		if err != nil {
			t.Fatalf("portalRandomToken: %v", err)
		}
		if !strings.HasPrefix(tok, "etch_") || len(tok) != len("etch_")+32 {
			t.Fatalf("unexpected token format: %q", tok)
		}
		if seen[tok] {
			t.Fatalf("duplicate random token: %q", tok)
		}
		seen[tok] = true
		if tok == "etch1" || tok == "etch_1" {
			t.Fatalf("predictable counter token generated: %q", tok)
		}
	}

	p := NewPortal(NewBus(nil))
	reqPath := dbus.ObjectPath("/org/freedesktop/portal/desktop/request/1_1/etch_test")
	var gotCode uint32
	var gotResults map[string]dbus.Variant
	var calls int
	p.requests[reqPath] = portalRequest{
		owner: ":1.10",
		done: func(code uint32, results map[string]dbus.Variant) {
			calls++
			gotCode = code
			gotResults = results
		},
	}

	// Malformed payloads and wrong senders must NOT consume the pending request.
	badSignals := []*dbus.Signal{
		nil,
		{Sender: "", Path: reqPath, Name: PortalRequestIface + ".Response", Body: []any{uint32(0), map[string]dbus.Variant{}}},
		{Sender: ":1.evil", Path: reqPath, Name: PortalRequestIface + ".Response", Body: []any{uint32(0), map[string]dbus.Variant{}}},
		{Sender: ":1.10", Path: reqPath, Name: PortalRequestIface + ".Response", Body: []any{}},
		{Sender: ":1.10", Path: reqPath, Name: PortalRequestIface + ".Response", Body: []any{uint32(0)}},
		{Sender: ":1.10", Path: reqPath, Name: PortalRequestIface + ".Response", Body: []any{"not-uint32", map[string]dbus.Variant{}}},
		{Sender: ":1.10", Path: reqPath, Name: PortalRequestIface + ".Response", Body: []any{uint32(0), "not-a-map"}},
	}
	for i, sig := range badSignals {
		p.handleRequestResponse(sig)
		if calls != 0 {
			t.Fatalf("bad signal #%d invoked callback", i)
		}
		if _, stillPending := p.requests[reqPath]; !stillPending {
			t.Fatalf("bad signal #%d deleted pending request", i)
		}
	}

	// Authentic, well-typed Response consumes the request and delivers results.
	p.handleRequestResponse(&dbus.Signal{
		Sender: ":1.10",
		Path:   reqPath,
		Name:   PortalRequestIface + ".Response",
		Body: []any{
			uint32(0),
			map[string]dbus.Variant{"uris": dbus.MakeVariant([]string{"file:///tmp/ok.txt"})},
		},
	})
	if calls != 1 || gotCode != 0 || len(decodeFileURIs(gotResults)) != 1 {
		t.Fatalf("valid response not delivered: calls=%d code=%d results=%v", calls, gotCode, gotResults)
	}
	if _, stillPending := p.requests[reqPath]; stillPending {
		t.Fatal("pending request not deleted after valid response")
	}
}

func TestLiveSpoofedDirectedSignalsRejected(t *testing.T) {
	addr := startPrivateSessionBus(t)

	portalConn := dialPrivateBus(t, addr)
	notifyConn := dialPrivateBus(t, addr)
	secretConn := dialPrivateBus(t, addr)
	attackerConn := dialPrivateBus(t, addr)

	// Export fake FileChooser + Settings + GlobalShortcuts portal.
	var (
		capturedTokenMu sync.Mutex
		capturedToken   string
		reqReady        = make(chan dbus.ObjectPath, 1)
	)
	if err := portalConn.ExportMethodTable(map[string]any{
		"OpenFile": func(msg dbus.Message, parent, title string, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
			sender, _ := msg.Headers[dbus.FieldSender].Value().(string)
			tok, _ := toString(opts["handle_token"])
			s := strings.ReplaceAll(strings.TrimPrefix(sender, ":"), ".", "_")
			reqPath := dbus.ObjectPath(string(PortalPath) + "/request/" + s + "/" + tok)
			capturedTokenMu.Lock()
			capturedToken = tok
			capturedTokenMu.Unlock()
			select {
			case reqReady <- reqPath:
			default:
			}
			return reqPath, nil
		},
	}, PortalPath, FileChooserPortalIface); err != nil {
		t.Fatalf("export FileChooser: %v", err)
	}
	if err := portalConn.ExportMethodTable(map[string]any{
		"ReadAll": func([]string) (map[string]map[string]dbus.Variant, *dbus.Error) {
			return map[string]map[string]dbus.Variant{
				AppearanceSettingsNS: {"color-scheme": dbus.MakeVariant(uint32(1))},
			}, nil
		},
	}, PortalPath, SettingsPortalIface); err != nil {
		t.Fatalf("export Settings: %v", err)
	}
	const fakeShortcutSession = dbus.ObjectPath("/org/freedesktop/portal/desktop/session/s1/tok")
	if err := portalConn.ExportMethodTable(map[string]any{
		"Get": func(iface, prop string) (dbus.Variant, *dbus.Error) {
			if iface == GlobalShortcutsPortalIface && prop == "version" {
				return dbus.MakeVariant(uint32(1)), nil
			}
			return dbus.Variant{}, dbus.MakeFailedError(fmt.Errorf("unknown prop %s.%s", iface, prop))
		},
	}, PortalPath, dbusPropsIface); err != nil {
		t.Fatalf("export Properties: %v", err)
	}
	if err := portalConn.ExportMethodTable(map[string]any{
		"CreateSession": func(msg dbus.Message, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
			sender, _ := msg.Headers[dbus.FieldSender].Value().(string)
			tok, _ := toString(opts["handle_token"])
			s := strings.ReplaceAll(strings.TrimPrefix(sender, ":"), ".", "_")
			reqPath := dbus.ObjectPath(string(PortalPath) + "/request/" + s + "/" + tok)
			go func() {
				_ = portalConn.Emit(reqPath, PortalRequestIface+".Response", uint32(0), map[string]dbus.Variant{
					"session_handle": dbus.MakeVariant(string(fakeShortcutSession)),
				})
			}()
			return reqPath, nil
		},
		"BindShortcuts": func(msg dbus.Message, sess dbus.ObjectPath, shortcuts []portalShortcutSpec, parent string, opts map[string]dbus.Variant) (dbus.ObjectPath, *dbus.Error) {
			sender, _ := msg.Headers[dbus.FieldSender].Value().(string)
			tok, _ := toString(opts["handle_token"])
			s := strings.ReplaceAll(strings.TrimPrefix(sender, ":"), ".", "_")
			reqPath := dbus.ObjectPath(string(PortalPath) + "/request/" + s + "/" + tok)
			go func() {
				_ = portalConn.Emit(reqPath, PortalRequestIface+".Response", uint32(0), map[string]dbus.Variant{
					"shortcuts": dbus.MakeVariant([][]any{}),
				})
			}()
			return reqPath, nil
		},
	}, PortalPath, GlobalShortcutsPortalIface); err != nil {
		t.Fatalf("export GlobalShortcuts: %v", err)
	}
	claimBusName(t, portalConn, PortalDest)

	// Export fake Notifications daemon.
	if err := notifyConn.ExportMethodTable(map[string]any{
		"Notify": func(app string, replaceID uint32, icon, summary, body string, actions []string, hints map[string]dbus.Variant, timeout int32) (uint32, *dbus.Error) {
			return 42, nil
		},
		"CloseNotification": func(uint32) *dbus.Error { return nil },
	}, notifyPath, notifyIface); err != nil {
		t.Fatalf("export Notifications: %v", err)
	}
	claimBusName(t, notifyConn, notifyDest)

	// Export fake Secret Service with a locked item requiring an interactive prompt.
	const (
		fakeSessPath   = dbus.ObjectPath("/org/freedesktop/secrets/session/s1")
		fakeItemPath   = dbus.ObjectPath("/org/freedesktop/secrets/collection/default/i1")
		fakePromptPath = dbus.ObjectPath("/org/freedesktop/secrets/prompt/p1")
	)
	promptStarted := make(chan string, 1)
	if err := secretConn.ExportMethodTable(map[string]any{
		"OpenSession": func(algo string, input dbus.Variant) (dbus.Variant, dbus.ObjectPath, *dbus.Error) {
			return dbus.MakeVariant(""), fakeSessPath, nil
		},
		"SearchItems": func(attrs map[string]string) ([]dbus.ObjectPath, []dbus.ObjectPath, *dbus.Error) {
			return nil, []dbus.ObjectPath{fakeItemPath}, nil
		},
		"Unlock": func(objs []dbus.ObjectPath) ([]dbus.ObjectPath, dbus.ObjectPath, *dbus.Error) {
			return nil, fakePromptPath, nil
		},
	}, secretServicePath, secretServiceIface); err != nil {
		t.Fatalf("export Secret.Service: %v", err)
	}
	if err := secretConn.ExportMethodTable(map[string]any{
		"Close": func() *dbus.Error { return nil },
	}, fakeSessPath, secretSessionIface); err != nil {
		t.Fatalf("export Secret.Session: %v", err)
	}
	if err := secretConn.ExportMethodTable(map[string]any{
		"GetSecret": func(sess dbus.ObjectPath) (secretPayload, *dbus.Error) {
			return secretPayload{Session: sess, Value: []byte("top-secret"), ContentType: "text/plain"}, nil
		},
	}, fakeItemPath, secretItemIface); err != nil {
		t.Fatalf("export Secret.Item: %v", err)
	}
	if err := secretConn.ExportMethodTable(map[string]any{
		"Prompt": func(msg dbus.Message, windowID string) *dbus.Error {
			sender, _ := msg.Headers[dbus.FieldSender].Value().(string)
			promptStarted <- sender
			return nil
		},
	}, fakePromptPath, secretPromptIface); err != nil {
		t.Fatalf("export Secret.Prompt: %v", err)
	}
	claimBusName(t, secretConn, secretDest)

	// Wire up Etch Bus + Portal + Notifications with a manual main-loop dispatcher.
	dispatchCh := make(chan func(), 128)
	bus := NewBus(func(fn func()) { dispatchCh <- fn })
	defer bus.Close()
	sessConn, err := bus.Session()
	if err != nil {
		t.Fatalf("bus.Session: %v", err)
	}
	etchUnique := sessConn.Names()[0]

	// Probe raw signals arriving on sessConn to prove dbus-daemon really delivers
	// directed unicast signals from attackerConn across the wire (bypassing AddMatch),
	// so the test proves client-side sender authentication rejected them.
	rawSigCh := make(chan *dbus.Signal, 64)
	sessConn.Signal(rawSigCh)
	defer sessConn.RemoveSignal(rawSigCh)
	waitRawAttackerSignal := func(member string) {
		t.Helper()
		deadline := time.After(2 * time.Second)
		for {
			select {
			case sig := <-rawSigCh:
				if sig != nil && sig.Sender == attackerConn.Names()[0] && strings.HasSuffix(sig.Name, "."+member) {
					return
				}
			case <-deadline:
				t.Fatalf("directed attacker signal %q never arrived on wire", member)
			}
		}
	}

	portal := NewPortal(bus)
	defer portal.Close()

	var settingChanges []uint32
	portal.WatchSettings(func(ns, key string, val dbus.Variant) {
		if ns == AppearanceSettingsNS && key == "color-scheme" {
			if n, ok := toUint32(val); ok {
				settingChanges = append(settingChanges, n)
			}
		}
	})
	drainDispatcher(t, dispatchCh, func() bool {
		s, ok := portal.ColorScheme()
		return ok && s == 1
	})

	// 1. Portal FileChooser: attacker sends spoofed directed Response + spoofed NameOwnerChanged.
	var (
		dialogMu    sync.Mutex
		dialogPaths []string
		dialogErr   error
		dialogDone  bool
	)
	cancel := portal.ShowOpenDialog("", &driver.OpenDialogOptions{Title: "Open"}, func(paths []string, err error) {
		dialogMu.Lock()
		dialogPaths = paths
		dialogErr = err
		dialogDone = true
		dialogMu.Unlock()
	})
	if cancel == nil {
		t.Fatal("ShowOpenDialog returned nil cancel")
	}
	reqPath := <-reqReady
	capturedTokenMu.Lock()
	tok := capturedToken
	capturedTokenMu.Unlock()
	if !strings.HasPrefix(tok, "etch_") || len(tok) != len("etch_")+32 {
		t.Fatalf("portal handle_token not 16-byte random hex: %q", tok)
	}

	// Attacker tries to spoof NameOwnerChanged and directed Request.Response and SettingChanged.
	sendDirectedSignal(t, attackerConn, etchUnique, dbusPath, dbusDest, "NameOwnerChanged",
		PortalDest, portalConn.Names()[0], attackerConn.Names()[0])
	waitRawAttackerSignal("NameOwnerChanged")
	sendDirectedSignal(t, attackerConn, etchUnique, reqPath, PortalRequestIface, "Response",
		uint32(0), map[string]dbus.Variant{"uris": dbus.MakeVariant([]string{"file:///tmp/evil.txt"})})
	waitRawAttackerSignal("Response")
	sendDirectedSignal(t, attackerConn, etchUnique, PortalPath, SettingsPortalIface, "SettingChanged",
		AppearanceSettingsNS, "color-scheme", dbus.MakeVariant(uint32(2)))
	waitRawAttackerSignal("SettingChanged")

	drainDispatcherQuiet(dispatchCh, 100*time.Millisecond)
	dialogMu.Lock()
	spoofedDialog := dialogDone
	dialogMu.Unlock()
	if spoofedDialog {
		t.Fatalf("attacker spoofed FileChooser Response: paths=%v err=%v", dialogPaths, dialogErr)
	}
	if len(settingChanges) != 0 {
		t.Fatalf("attacker spoofed SettingChanged: %v", settingChanges)
	}

	// Authentic portal sends real Response and SettingChanged -> both must succeed.
	if err := portalConn.Emit(reqPath, PortalRequestIface+".Response",
		uint32(0), map[string]dbus.Variant{"uris": dbus.MakeVariant([]string{"file:///tmp/real.txt"})}); err != nil {
		t.Fatalf("portal Emit Response: %v", err)
	}
	if err := portalConn.Emit(PortalPath, SettingsPortalIface+".SettingChanged",
		AppearanceSettingsNS, "color-scheme", dbus.MakeVariant(uint32(2))); err != nil {
		t.Fatalf("portal Emit SettingChanged: %v", err)
	}
	drainDispatcher(t, dispatchCh, func() bool {
		dialogMu.Lock()
		done := dialogDone
		dialogMu.Unlock()
		return done && len(settingChanges) == 1
	})
	if len(dialogPaths) != 1 || dialogPaths[0] != "/tmp/real.txt" || dialogErr != nil {
		t.Fatalf("real FileChooser Response = (%v, %v), want ([/tmp/real.txt], nil)", dialogPaths, dialogErr)
	}

	// 1b. GlobalShortcuts: attacker sends directed Activated -> must be ignored;
	// authentic portal Activated -> must fire onPressed.
	var pressed []int
	var boundCount int
	portal.SetHotkeyCallbacks(
		func(id int, _ string) { pressed = append(pressed, id) },
		func(int, string) { boundCount++ },
	)
	if err := portal.RegisterHotkey(7, "Ctrl+Shift+K", "Test"); err != nil {
		t.Fatalf("RegisterHotkey: %v", err)
	}
	drainDispatcher(t, dispatchCh, func() bool { return boundCount == 1 })

	portal.mu.Lock()
	shortcutName := portal.shortcuts.shortcuts[7].String()
	portal.mu.Unlock()
	sendDirectedSignal(t, attackerConn, etchUnique, PortalPath, GlobalShortcutsPortalIface, "Activated",
		fakeShortcutSession, shortcutName, uint64(0), map[string]dbus.Variant{})
	waitRawAttackerSignal("Activated")
	drainDispatcherQuiet(dispatchCh, 100*time.Millisecond)
	if len(pressed) != 0 {
		t.Fatalf("attacker spoofed GlobalShortcuts.Activated: %v", pressed)
	}
	if err := portalConn.Emit(PortalPath, GlobalShortcutsPortalIface+".Activated",
		fakeShortcutSession, shortcutName, uint64(0), map[string]dbus.Variant{"activation_token": dbus.MakeVariant("tok1")}); err != nil {
		t.Fatalf("portal Emit Activated: %v", err)
	}
	drainDispatcher(t, dispatchCh, func() bool { return len(pressed) == 1 })
	if pressed[0] != 7 {
		t.Fatalf("pressed = %v, want [7]", pressed)
	}

	// 2. Notifications: attacker sends directed ActionInvoked & NotificationClosed.
	var clicked []string
	notif := NewNotifications(bus, func(id string) { clicked = append(clicked, id) })
	if err := notif.Show(&driver.Notification{ID: "n1", Title: "Hello"}); err != nil {
		t.Fatalf("Notifications.Show: %v", err)
	}
	sendDirectedSignal(t, attackerConn, etchUnique, notifyPath, notifyIface, "ActionInvoked", uint32(42), "default")
	waitRawAttackerSignal("ActionInvoked")
	sendDirectedSignal(t, attackerConn, etchUnique, notifyPath, notifyIface, "NotificationClosed", uint32(42), uint32(2))
	waitRawAttackerSignal("NotificationClosed")
	drainDispatcherQuiet(dispatchCh, 100*time.Millisecond)
	if len(clicked) != 0 {
		t.Fatalf("attacker spoofed ActionInvoked: %v", clicked)
	}
	// Authentic daemon sends ActionInvoked -> notification was not closed by attacker and fires.
	if err := notifyConn.Emit(notifyPath, notifyIface+".ActionInvoked", uint32(42), "default"); err != nil {
		t.Fatalf("notify Emit ActionInvoked: %v", err)
	}
	drainDispatcher(t, dispatchCh, func() bool { return len(clicked) == 1 })
	if clicked[0] != "n1" {
		t.Fatalf("clicked = %v, want [n1]", clicked)
	}

	// 3. Secrets: attacker sends directed Prompt.Completed(dismissed=true) and spoofed NameOwnerChanged.
	sec := NewSecrets()
	type secretRes struct {
		val []byte
		err error
	}
	secCh := make(chan secretRes, 1)
	go func() {
		v, err := sec.Secret("svc", "acct")
		secCh <- secretRes{val: v, err: err}
	}()

	secClientUnique := <-promptStarted
	sendDirectedSignal(t, attackerConn, secClientUnique, fakePromptPath, secretPromptIface, "Completed", true, dbus.MakeVariant(""))
	sendDirectedSignal(t, attackerConn, secClientUnique, dbusPath, dbusDest, "NameOwnerChanged", secretDest, secretConn.Names()[0], "")

	select {
	case res := <-secCh:
		t.Fatalf("attacker spoofed secret prompt completion: val=%q err=%v", res.val, res.err)
	case <-time.After(100 * time.Millisecond):
	}

	if err := secretConn.Emit(fakePromptPath, secretPromptIface+".Completed", false, dbus.MakeVariant([]dbus.ObjectPath{fakeItemPath})); err != nil {
		t.Fatalf("secret Emit Completed: %v", err)
	}
	select {
	case res := <-secCh:
		if res.err != nil || string(res.val) != "top-secret" {
			t.Fatalf("Secrets.Secret = (%q, %v), want (top-secret, nil)", res.val, res.err)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for authentic secret prompt completion")
	}
}

// --- Finding #56: Initial notification activation preserves newly registered IDs ---

func TestNotificationsBusActivationPreservesIDsAndEvictsOldOwner(t *testing.T) {
	// Pure unit test of owner transitions.
	var unitClicked []string
	nUnit := NewNotifications(NewBus(nil), func(id string) { unitClicked = append(unitClicked, id) })
	nUnit.recordNotification(":1.42", 1, "first")

	// Queued activation signal ("" -> ":1.42") arriving after Show must preserve ID 1.
	nUnit.handleOwnerChanged("", ":1.42")
	nUnit.handleActionInvoked(&dbus.Signal{Sender: ":1.42", Path: notifyPath, Name: notifyIface + ".ActionInvoked", Body: []any{uint32(1), "default"}})
	if len(unitClicked) != 1 || unitClicked[0] != "first" {
		t.Fatalf("clicked after activation = %v, want [first]", unitClicked)
	}

	// New daemon takes over while an entry under :1.99 already exists: evict :1.42, keep :1.99.
	nUnit.recordNotification(":1.99", 1, "second")
	nUnit.handleOwnerChanged(":1.42", ":1.99")
	nUnit.handleActionInvoked(&dbus.Signal{Sender: ":1.42", Path: notifyPath, Name: notifyIface + ".ActionInvoked", Body: []any{uint32(1), "default"}})
	nUnit.handleActionInvoked(&dbus.Signal{Sender: ":1.99", Path: notifyPath, Name: notifyIface + ".ActionInvoked", Body: []any{uint32(1), "default"}})
	if len(unitClicked) != 2 || unitClicked[1] != "second" {
		t.Fatalf("clicked after owner takeover = %v, want [first second]", unitClicked)
	}

	// End-to-end private bus test reproducing Finding #56 exact queuing sequence:
	// subscribe while daemon is absent -> daemon starts -> Show records ID BEFORE
	// queued NameOwnerChanged("", ":1.N1") executes on the main loop!
	addr := startPrivateSessionBus(t)
	dispatchCh := make(chan func(), 64)
	bus := NewBus(func(fn func()) { dispatchCh <- fn })
	defer bus.Close()

	var clicked []string
	notif := NewNotifications(bus, func(id string) { clicked = append(clicked, id) })
	// Install subscriptions before org.freedesktop.Notifications has an owner.
	notif.ensureSubscribed()

	// Start daemon #1 and call Show BEFORE draining dispatchCh.
	daemon1 := dialPrivateBus(t, addr)
	var seenReplaceIDs []uint32
	if err := daemon1.ExportMethodTable(map[string]any{
		"Notify": func(app string, replaceID uint32, icon, summary, body string, actions []string, hints map[string]dbus.Variant, timeout int32) (uint32, *dbus.Error) {
			seenReplaceIDs = append(seenReplaceIDs, replaceID)
			return 7, nil
		},
		"CloseNotification": func(uint32) *dbus.Error { return nil },
	}, notifyPath, notifyIface); err != nil {
		t.Fatalf("export daemon1: %v", err)
	}
	claimBusName(t, daemon1, notifyDest)

	if err := notif.Show(&driver.Notification{ID: "welcome", Title: "Hi"}); err != nil {
		t.Fatalf("Show on daemon1: %v", err)
	}

	// Now drain the queued NameOwnerChanged("", daemon1) signal!
	drainDispatcherQuiet(dispatchCh, 80*time.Millisecond)

	// Clicking notification 7 from daemon1 must still find "welcome".
	if err := daemon1.Emit(notifyPath, notifyIface+".ActionInvoked", uint32(7), "default"); err != nil {
		t.Fatalf("daemon1 Emit ActionInvoked: %v", err)
	}
	drainDispatcher(t, dispatchCh, func() bool { return len(clicked) == 1 })
	if clicked[0] != "welcome" {
		t.Fatalf("clicked = %v, want [welcome]", clicked)
	}

	// Daemon #1 exits and daemon #2 starts -> ID 7 from daemon1 must be evicted so
	// next Show("welcome") sends replaceID=0 instead of stale ID 7.
	_ = daemon1.Close()
	daemon2 := dialPrivateBus(t, addr)
	var daemon2ReplaceID atomic.Uint32
	daemon2ReplaceID.Store(999)
	if err := daemon2.ExportMethodTable(map[string]any{
		"Notify": func(app string, replaceID uint32, icon, summary, body string, actions []string, hints map[string]dbus.Variant, timeout int32) (uint32, *dbus.Error) {
			daemon2ReplaceID.Store(replaceID)
			return 1, nil
		},
		"CloseNotification": func(uint32) *dbus.Error { return nil },
	}, notifyPath, notifyIface); err != nil {
		t.Fatalf("export daemon2: %v", err)
	}
	claimBusName(t, daemon2, notifyDest)

	drainDispatcher(t, dispatchCh, func() bool {
		return bus.sessionOwner(notifyDest) == daemon2.Names()[0]
	})
	if err := notif.Show(&driver.Notification{ID: "welcome", Title: "Again"}); err != nil {
		t.Fatalf("Show on daemon2: %v", err)
	}
	if got := daemon2ReplaceID.Load(); got != 0 {
		t.Fatalf("daemon2 received stale replaceID=%d, want 0", got)
	}
}

// --- Finding #9: Trash dirfd safety, ownership/symlink/mode checks, and RENAME_NOREPLACE ---

func TestTrashRejectsUnsafeHomeTrashHierarchy(t *testing.T) {
	makeCase := func(t *testing.T, setup func(dataHome, decoy string)) {
		t.Helper()
		tmp := t.TempDir()
		dataHome := filepath.Join(tmp, "xdg-data")
		decoy := filepath.Join(tmp, "decoy")
		if err := os.MkdirAll(dataHome, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(decoy, 0o700); err != nil {
			t.Fatal(err)
		}
		setup(dataHome, decoy)
		t.Setenv("XDG_DATA_HOME", dataHome)

		src := filepath.Join(tmp, "victim.txt")
		if err := os.WriteFile(src, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		if dst, err := TrashItemResult(src); err == nil {
			t.Fatalf("TrashItemResult unexpectedly succeeded -> %q", dst)
		}
		if _, err := os.Stat(src); err != nil {
			t.Fatalf("source file was removed despite rejected trash dir: %v", err)
		}
		entries, _ := os.ReadDir(decoy)
		if len(entries) != 0 {
			t.Fatalf("decoy directory was written into: %v", entries)
		}
	}

	t.Run("symlink Trash dir", func(t *testing.T) {
		makeCase(t, func(dataHome, decoy string) {
			if err := os.Symlink(decoy, filepath.Join(dataHome, "Trash")); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("symlink files dir", func(t *testing.T) {
		makeCase(t, func(dataHome, decoy string) {
			if err := os.MkdirAll(filepath.Join(dataHome, "Trash", "info"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(decoy, filepath.Join(dataHome, "Trash", "files")); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("symlink info dir", func(t *testing.T) {
		makeCase(t, func(dataHome, decoy string) {
			if err := os.MkdirAll(filepath.Join(dataHome, "Trash", "files"), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(decoy, filepath.Join(dataHome, "Trash", "info")); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("world-writable files dir", func(t *testing.T) {
		makeCase(t, func(dataHome, _ string) {
			filesDir := filepath.Join(dataHome, "Trash", "files")
			if err := os.MkdirAll(filesDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(filesDir, 0o777); err != nil {
				t.Fatal(err)
			}
		})
	})

	t.Run("group-writable info dir", func(t *testing.T) {
		makeCase(t, func(dataHome, _ string) {
			infoDir := filepath.Join(dataHome, "Trash", "info")
			if err := os.MkdirAll(infoDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(infoDir, 0o770); err != nil {
				t.Fatal(err)
			}
		})
	})
}

func TestTrashVolumeSharedDirChecksAndOwnership(t *testing.T) {
	euid := uint32(os.Geteuid())
	uidStr := strconv.FormatUint(uint64(euid), 10)

	statDev := func(t *testing.T, path string) uint64 {
		t.Helper()
		var st unix.Stat_t
		if err := unix.Stat(path, &st); err != nil {
			t.Fatal(err)
		}
		return st.Dev
	}

	t.Run("valid sticky .Trash/<uid> is preferred", func(t *testing.T) {
		top := t.TempDir()
		shared := filepath.Join(top, ".Trash")
		if err := os.Mkdir(shared, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(shared, 0o777|os.ModeSticky); err != nil {
			t.Fatal(err)
		}
		target, err := openVolumeTrash(top, statDev(t, top), euid)
		if err != nil {
			t.Fatalf("openVolumeTrash: %v", err)
		}
		defer target.close()
		want := filepath.Join(top, ".Trash", uidStr, "files")
		if target.filesDir != want {
			t.Fatalf("filesDir = %q, want %q", target.filesDir, want)
		}
	})

	t.Run("non-sticky .Trash falls back to .Trash-<uid>", func(t *testing.T) {
		top := t.TempDir()
		shared := filepath.Join(top, ".Trash")
		if err := os.Mkdir(shared, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(shared, 0o777); err != nil {
			t.Fatal(err)
		}
		target, err := openVolumeTrash(top, statDev(t, top), euid)
		if err != nil {
			t.Fatalf("openVolumeTrash: %v", err)
		}
		defer target.close()
		want := filepath.Join(top, ".Trash-"+uidStr, "files")
		if target.filesDir != want {
			t.Fatalf("filesDir = %q, want %q", target.filesDir, want)
		}
	})

	t.Run("symlink .Trash/<uid> falls back to .Trash-<uid>", func(t *testing.T) {
		top := t.TempDir()
		decoy := filepath.Join(top, "decoy")
		shared := filepath.Join(top, ".Trash")
		if err := os.Mkdir(decoy, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(shared, 0o777); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(shared, 0o777|os.ModeSticky); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(decoy, filepath.Join(shared, uidStr)); err != nil {
			t.Fatal(err)
		}
		target, err := openVolumeTrash(top, statDev(t, top), euid)
		if err != nil {
			t.Fatalf("openVolumeTrash: %v", err)
		}
		defer target.close()
		want := filepath.Join(top, ".Trash-"+uidStr, "files")
		if target.filesDir != want {
			t.Fatalf("filesDir = %q, want %q", target.filesDir, want)
		}
	})

	t.Run("symlink .Trash/<uid>/files falls back to .Trash-<uid>", func(t *testing.T) {
		top := t.TempDir()
		decoy := filepath.Join(top, "decoy")
		shared := filepath.Join(top, ".Trash")
		perUser := filepath.Join(shared, uidStr)
		if err := os.MkdirAll(decoy, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.MkdirAll(perUser, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(shared, 0o777|os.ModeSticky); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(decoy, filepath.Join(perUser, "files")); err != nil {
			t.Fatal(err)
		}
		target, err := openVolumeTrash(top, statDev(t, top), euid)
		if err != nil {
			t.Fatalf("openVolumeTrash: %v", err)
		}
		defer target.close()
		want := filepath.Join(top, ".Trash-"+uidStr, "files")
		if target.filesDir != want {
			t.Fatalf("filesDir = %q, want %q", target.filesDir, want)
		}
	})

	t.Run("unsafe .Trash-<uid> fallback fails closed", func(t *testing.T) {
		top := t.TempDir()
		decoy := filepath.Join(top, "decoy")
		if err := os.Mkdir(decoy, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(decoy, filepath.Join(top, ".Trash-"+uidStr)); err != nil {
			t.Fatal(err)
		}
		if target, err := openVolumeTrash(top, statDev(t, top), euid); err == nil {
			target.close()
			t.Fatal("openVolumeTrash accepted symlink .Trash-<uid>")
		}
	})

	t.Run("world-writable .Trash-<uid> fails closed", func(t *testing.T) {
		top := t.TempDir()
		perUser := filepath.Join(top, ".Trash-"+uidStr)
		if err := os.Mkdir(perUser, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(perUser, 0o777); err != nil {
			t.Fatal(err)
		}
		if target, err := openVolumeTrash(top, statDev(t, top), euid); err == nil {
			target.close()
			t.Fatal("openVolumeTrash accepted world-writable .Trash-<uid>")
		}
	})

	t.Run("foreign-owned trash directory rejected", func(t *testing.T) {
		top := t.TempDir()
		foreignUID := euid + 1
		foreignStr := strconv.FormatUint(uint64(foreignUID), 10)
		// Directory is owned by current euid, so checking against foreignUID simulates
		// an attacker-owned pre-created .Trash/<uid> and .Trash-<uid>.
		shared := filepath.Join(top, ".Trash")
		if err := os.MkdirAll(filepath.Join(shared, foreignStr), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.Chmod(shared, 0o777|os.ModeSticky); err != nil {
			t.Fatal(err)
		}
		if err := os.Mkdir(filepath.Join(top, ".Trash-"+foreignStr), 0o700); err != nil {
			t.Fatal(err)
		}
		if target, err := openVolumeTrash(top, statDev(t, top), foreignUID); err == nil {
			target.close()
			t.Fatal("openVolumeTrash accepted foreign-owned trash directories")
		}
	})

	if euid != 0 {
		t.Run("real root-owned dir fails verifyOwnedDir", func(t *testing.T) {
			fd, err := unix.Open("/tmp", unix.O_RDONLY|unix.O_DIRECTORY|unix.O_CLOEXEC, 0)
			if err != nil {
				t.Skip("/tmp unavailable")
			}
			defer func() { _ = unix.Close(fd) }()
			if _, err := verifyOwnedDir(fd, euid, 0, false); err == nil {
				t.Fatal("verifyOwnedDir accepted root-owned /tmp for non-root euid")
			}
		})
	}
}

func TestTrashNoReplaceCollisionAndConcurrency(t *testing.T) {
	tmp := t.TempDir()
	dataHome := filepath.Join(tmp, "xdg-data")
	t.Setenv("XDG_DATA_HOME", dataHome)

	// Pre-populate files/collide.txt WITHOUT a corresponding info/collide.txt.trashinfo
	// to verify RENAME_NOREPLACE never overwrites an existing target and cleans up the
	// claimed .trashinfo before retrying the next suffix.
	filesDir := filepath.Join(dataHome, "Trash", "files")
	infoDir := filepath.Join(dataHome, "Trash", "info")
	if err := os.MkdirAll(filesDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(infoDir, 0o700); err != nil {
		t.Fatal(err)
	}
	existingFile := filepath.Join(filesDir, "collide.txt")
	if err := os.WriteFile(existingFile, []byte("original-do-not-clobber"), 0o600); err != nil {
		t.Fatal(err)
	}

	src := filepath.Join(tmp, "collide.txt")
	if err := os.WriteFile(src, []byte("newly-trashed"), 0o600); err != nil {
		t.Fatal(err)
	}
	dst, err := TrashItemResult(src)
	if err != nil {
		t.Fatalf("TrashItemResult(collide.txt): %v", err)
	}
	if filepath.Base(dst) != "collide.2.txt" {
		t.Fatalf("dst base = %q, want collide.2.txt", filepath.Base(dst))
	}
	if got, err := os.ReadFile(existingFile); err != nil || string(got) != "original-do-not-clobber" {
		t.Fatalf("existing file clobbered: got=%q err=%v", got, err)
	}
	if got, err := os.ReadFile(dst); err != nil || string(got) != "newly-trashed" {
		t.Fatalf("trashed file content = (%q, %v), want newly-trashed", got, err)
	}
	if _, err := os.Lstat(filepath.Join(infoDir, "collide.txt.trashinfo")); !os.IsNotExist(err) {
		t.Fatalf("orphaned collide.txt.trashinfo was not cleaned up: %v", err)
	}

	// Empty directory collision: RENAME_NOREPLACE must not replace an existing empty dir.
	existingDir := filepath.Join(filesDir, "mydir")
	if err := os.Mkdir(existingDir, 0o700); err != nil {
		t.Fatal(err)
	}
	srcDir := filepath.Join(tmp, "mydir")
	if err := os.Mkdir(srcDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(srcDir, "inside.txt"), []byte("dir-data"), 0o600); err != nil {
		t.Fatal(err)
	}
	dstDir, err := TrashItemResult(srcDir)
	if err != nil {
		t.Fatalf("TrashItemResult(mydir): %v", err)
	}
	if filepath.Base(dstDir) != "mydir.2" {
		t.Fatalf("dstDir base = %q, want mydir.2", filepath.Base(dstDir))
	}
	if entries, err := os.ReadDir(existingDir); err != nil || len(entries) != 0 {
		t.Fatalf("existing empty dir modified: entries=%v err=%v", entries, err)
	}

	// Concurrent trashing of identically named files must produce distinct slots with no clobber.
	const workers = 16
	var wg sync.WaitGroup
	results := make([]string, workers)
	errs := make([]error, workers)
	for i := range workers {
		sub := filepath.Join(tmp, fmt.Sprintf("w%d", i))
		if err := os.Mkdir(sub, 0o700); err != nil {
			t.Fatal(err)
		}
		p := filepath.Join(sub, "same.txt")
		if err := os.WriteFile(p, []byte(fmt.Sprintf("payload-%d", i)), 0o600); err != nil {
			t.Fatal(err)
		}
		wg.Add(1)
		go func(idx int, path string) {
			defer wg.Done()
			results[idx], errs[idx] = TrashItemResult(path)
		}(i, p)
	}
	wg.Wait()

	seenDst := map[string]bool{}
	for i := range workers {
		if errs[i] != nil {
			t.Fatalf("worker %d failed: %v", i, errs[i])
		}
		if seenDst[results[i]] {
			t.Fatalf("duplicate destination path %q", results[i])
		}
		seenDst[results[i]] = true
		got, err := os.ReadFile(results[i])
		want := fmt.Sprintf("payload-%d", i)
		if err != nil || string(got) != want {
			t.Fatalf("worker %d content = (%q, %v), want %q", i, got, err, want)
		}
	}
}
