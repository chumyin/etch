//go:build !js

package desktop

import (
	"slices"
	"testing"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/internal/host"
)

func TestURLSchemes(t *testing.T) {
	prev, _ := host.PackageInfo()
	host.SetPackageMeta(prev.Name, prev.Version, prev.Identifier, "myapp,Other", "")
	defer host.SetPackageMeta(prev.Name, prev.Version, prev.Identifier, "", "")
	if err := RegisterURLScheme("Run.Time+x"); err != nil {
		t.Fatal(err)
	}
	defer UnregisterURLScheme("run.time+x")
	for _, bad := range []string{"", "1abc", "a b", "a:b"} {
		if err := RegisterURLScheme(bad); err == nil {
			t.Errorf("RegisterURLScheme(%q) succeeded", bad)
		}
	}
	id := appID()
	if got := fb.URLSchemes["run.time+x"]; got != id+" "+etch.App.Name() {
		t.Errorf("registered %q", got)
	}
	if !IsURLSchemeRegistered("run.time+x") || IsURLSchemeRegistered("myapp") {
		t.Error("IsURLSchemeRegistered")
	}

	args := []string{"--flag", "MyApp://a", "other:b", "run.time+x://c", "https://example.com", `C:\file.txt`, "nope://d", "myapp"}
	if got, want := host.URLArgs(args), []string{"MyApp://a", "other:b", "run.time+x://c"}; !slices.Equal(got, want) {
		t.Errorf("URLArgs = %q, want %q", got, want)
	}
	var opened []string
	off := etch.App.OnOpenURL(func(u string) { opened = append(opened, u) })
	host.OnMain(func() { host.DeliverArgs(args, "") })
	off()
	if len(opened) != 3 {
		t.Errorf("OnOpenURL got %q", opened)
	}

	if err := UnregisterURLScheme("run.time+x"); err != nil {
		t.Fatal(err)
	}
	if host.HandleScheme("run.time+x") || IsURLSchemeRegistered("run.time+x") {
		t.Error("the scheme is still handled after UnregisterURLScheme")
	}
}

func TestOpenAtLogin(t *testing.T) {
	if OpenAtLogin() || WasOpenedAtLogin() {
		t.Fatal("the test binary does not start at login")
	}
	if err := SetOpenAtLogin(true); err != nil {
		t.Fatal(err)
	}
	if !OpenAtLogin() || fb.LoginItem != appID()+" "+etch.App.Name()+" "+loginArg {
		t.Errorf("login item = %q", fb.LoginItem)
	}
	if err := SetOpenAtLogin(false); err != nil || OpenAtLogin() {
		t.Errorf("SetOpenAtLogin(false): %v", err)
	}

	args, ok := takeLoginArg([]string{"app", "-v", loginArg, "file.txt"})
	if !ok || !slices.Equal(args, []string{"app", "-v", "file.txt"}) {
		t.Errorf("takeLoginArg = %q, %v", args, ok)
	}
	if _, ok := takeLoginArg([]string{"app", "file.txt"}); ok {
		t.Error("takeLoginArg found the argument in a plain command line")
	}
}
