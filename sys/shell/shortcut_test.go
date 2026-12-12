package shell

import (
	"errors"
	"os"
	"os/exec"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/os/host"
	"github.com/ekesti/etch/internal/testutil"
)

func TestGlobalShortcut(t *testing.T) {
	pressed := make(chan struct{}, 1)
	if err := GlobalShortcut.Register("CmdOrCtrl+Shift+K", func() { pressed <- struct{}{} }); err != nil {
		t.Fatal(err)
	}
	if err := GlobalShortcut.Register("Shift+CmdOrCtrl+k", func() {}); err == nil {
		t.Error("equivalent accelerator registered twice")
	}
	if !GlobalShortcut.IsRegistered("cmdorctrl+shift+k") {
		t.Error("IsRegistered")
	}
	host.OnMain(func() { fb.PressHotkey("CmdOrCtrl+Shift+K") })
	testutil.For(t, "shortcut callback", pressed)
	GlobalShortcut.Unregister("CmdOrCtrl+Shift+K")
	if GlobalShortcut.IsRegistered("CmdOrCtrl+Shift+K") {
		t.Error("Unregister")
	}
}

func TestGlobalShortcutKeys(t *testing.T) {
	defer GlobalShortcut.UnregisterAll()
	const acc = "CmdOrCtrl+Alt+."
	var got []string
	opts := GlobalShortcutOptions{Description: "Stop all", OnKeys: func(keys string) { got = append(got, keys) }}
	if err := GlobalShortcut.RegisterWith(acc, opts, func() {}); err != nil {
		t.Fatal(err)
	}
	if err := GlobalShortcut.Register("CmdOrCtrl+Alt+,", func() {}); err != nil {
		t.Fatal(err)
	}
	host.OnMain(func() {
		if d := fb.HotkeyDescription(acc); d != "Stop all" {
			t.Errorf("the desktop heard the description %q", d)
		}
		if d := fb.HotkeyDescription("CmdOrCtrl+Alt+,"); d != "" {
			t.Errorf("a shortcut without a description got %q", d)
		}
		fb.BindHotkey("CmdOrCtrl+Alt+,", "Ctrl+Alt+,")
		fb.BindHotkey(acc, "")
		fb.BindHotkey(acc, "")
		fb.BindHotkey(acc, "Meta+S")
		fb.BindHotkey(acc, "Meta+S")
		fb.BindHotkey(acc, "")
	})
	if want := []string{"", "Meta+S", ""}; !slices.Equal(got, want) {
		t.Errorf("the shortcut heard the keys %q, want %q", got, want)
	}
	got = nil
	GlobalShortcut.Unregister(acc)
	if err := GlobalShortcut.RegisterWith(acc, opts, func() {}); err != nil {
		t.Fatal(err)
	}
	host.OnMain(func() { fb.BindHotkey(acc, "") })
	if want := []string{""}; !slices.Equal(got, want) {
		t.Errorf("registered again, the shortcut heard the keys %q, want %q", got, want)
	}
}

func TestGlobalShortcutRegisterRace(t *testing.T) {
	defer GlobalShortcut.UnregisterAll()
	const acc = "CmdOrCtrl+Alt+Shift+J"
	var bound, calls atomic.Int32
	start := make(chan struct{})
	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			if err := GlobalShortcut.Register(acc, func() { calls.Add(1) }); err == nil {
				bound.Add(1)
			}
		}()
	}
	close(start)
	wg.Wait()
	if n := bound.Load(); n != 1 {
		t.Errorf("Register(%q) succeeded %d times, want 1", acc, n)
	}
	GlobalShortcut.Unregister(acc)
	if GlobalShortcut.IsRegistered(acc) {
		t.Error("IsRegistered after Unregister")
	}
	host.OnMain(func() { fb.PressHotkey(acc) })
	if n := calls.Load(); n != 0 {
		t.Errorf("a shortcut left bound by a lost race fired %d time(s) after Unregister", n)
	}
}

func TestNotificationShowFails(t *testing.T) {
	host.OnMain(func() { fb.NotificationError = ErrNotificationsDenied })
	t.Cleanup(func() { host.OnMain(func() { fb.NotificationError = nil }) })
	n := NewNotification(NotificationOptions{Title: "Export finished"})
	if err := n.Show(); !errors.Is(err, ErrNotificationsDenied) {
		t.Errorf("Show = %v", err)
	}
	notifications.Lock()
	_, kept := notifications.byID[n.id]
	notifications.Unlock()
	if kept {
		t.Error("the notification is kept")
	}
}

func TestSingleInstanceIdentifier(t *testing.T) {
	if ok, err := RequestSingleInstanceLock(); err != nil || !ok {
		t.Fatalf("first instance did not get the lock: ok=%v err=%v", ok, err)
	}
	cmd := exec.Command(os.Args[0], "-test.run=^$")
	cmd.Env = append(os.Environ(), "ETCH_TEST_SECOND_INSTANCE=1", "ETCH_TEST_IDENTIFIER=com.example.etchtest.dev")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != "locked" {
		t.Fatalf("an app with another identifier printed %q", out)
	}
}

func TestSingleInstanceLockAndForward(t *testing.T) {
	if ok, err := RequestSingleInstanceLock(); err != nil || !ok {
		t.Fatalf("first instance did not get the lock: ok=%v err=%v", ok, err)
	}
	got := make(chan []string, 1)
	off := OnSecondInstance(func(args []string, wd string) {
		if wd == "" {
			t.Error("working directory not forwarded")
		}
		if fb.ActivationToken != "etch-test-token" {
			t.Errorf("activation token = %q", fb.ActivationToken)
		}
		got <- args
	})
	defer off()
	urls := make(chan string, 1)
	defer etch.App.OnOpenURL(func(u string) { urls <- u })()
	host.OnMain(func() { host.SetPackageMeta("", "", "", "etch-test", "") })
	defer host.OnMain(func() { host.SetPackageMeta("", "", "", "", "") })
	cmd := exec.Command(os.Args[0], "-test.run=^$", "--from-second", "instance", "etch-test://open?x=1")
	cmd.Env = append(os.Environ(), "ETCH_TEST_SECOND_INSTANCE=1", "XDG_ACTIVATION_TOKEN=etch-test-token")
	out, err := cmd.Output()
	if err != nil {
		t.Fatal(err)
	}
	if strings.TrimSpace(string(out)) != "forwarded\npassed the foreground on" {
		t.Fatalf("second instance printed %q", out)
	}
	args := testutil.For(t, "OnSecondInstance callback", got)
	if !slices.Contains(args, "--from-second") || !slices.Contains(args, "instance") {
		t.Errorf("forwarded args = %q", args)
	}
	if u := testutil.For(t, "OnOpenURL forwarded URL", urls); u != "etch-test://open?x=1" {
		t.Errorf("OnOpenURL got %q", u)
	}
}
