package devcmd

import (
	"os"
	"path/filepath"
	"testing"
)

func TestClassifyReloadEventAllTiers(t *testing.T) {
	t.Parallel()
	workDir := "/repo/etch"

	cases := []struct {
		name     string
		ev       watchEvent
		wantTier reloadTier
	}{
		{
			name: "native_metal_file_tier3",
			ev: watchEvent{
				Kind:        changeNative,
				NativeFiles: []string{filepath.Join(workDir, "internal/gpu/metal/shader.metal")},
			},
			wantTier: tier3HostRestart,
		},
		{
			name: "go_devhost_file_tier3",
			ev: watchEvent{
				Kind:    changeGo,
				GoFiles: []string{filepath.Join(workDir, "internal/devhost/host/host.go")},
			},
			wantTier: tier3HostRestart,
		},
		{
			name: "go_gfx_file_tier3",
			ev: watchEvent{
				Kind:    changeGo,
				GoFiles: []string{filepath.Join(workDir, "gfx/gpu/contracts.go")},
			},
			wantTier: tier3HostRestart,
		},
		{
			name: "token_only_file_tier0",
			ev: watchEvent{
				Kind:       changeToken,
				TokenFiles: []string{filepath.Join(workDir, "tokens.json")},
			},
			wantTier: tier0ParamPatch,
		},
		{
			name: "go_mod_tier1",
			ev: watchEvent{
				Kind:    changeGo,
				GoFiles: []string{filepath.Join(workDir, "go.mod")},
			},
			wantTier: tier1ProcessSwap,
		},
		{
			name: "app_go_without_tier0_tier1",
			ev: watchEvent{
				Kind:    changeGo,
				GoFiles: []string{filepath.Join(workDir, "app/screen.go")},
			},
			wantTier: tier1ProcessSwap,
		},
		{
			name: "locale_json_tier1",
			ev: watchEvent{
				Kind:        changeLocale,
				LocaleFiles: []string{filepath.Join(workDir, "locales/en.json")},
			},
			wantTier: tier1ProcessSwap,
		},
		{
			name: "empty_event_noop",
			ev: watchEvent{
				Kind: changeNone,
			},
			wantTier: tier0Noop,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			dec := classifyReloadEvent(tc.ev, workDir, nil)
			if dec.Tier != tc.wantTier {
				t.Fatalf("classifyReloadEvent = %s, want %s (reason=%q)", dec.Tier, tc.wantTier, dec.Reason)
			}
		})
	}
}

func TestParseDevConfigReadsEtchJSON(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	if err := os.WriteFile(filepath.Join(dir, "etch.json"), []byte(`{
  "name": "Demo",
  "main": "./cmd/demo",
  "i18n": {"dir": "locales", "source": "fr", "lookup": true}
}`), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := parseDevConfig(nil, dir)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Pkg != "./cmd/demo" || cfg.I18nSource != "fr" || !cfg.I18nLookup {
		t.Fatalf("unexpected dev config from etch.json: Pkg=%q Source=%q Lookup=%v", cfg.Pkg, cfg.I18nSource, cfg.I18nLookup)
	}
	override, err := parseDevConfig([]string{"./other"}, dir)
	if err != nil {
		t.Fatal(err)
	}
	if override.Pkg != "./other" {
		t.Fatalf("explicit pos arg overridden: got %q", override.Pkg)
	}
}
