package appconfig

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestLoadDefaultsWithoutFile(t *testing.T) {
	t.Parallel()
	dir := filepath.Join(t.TempDir(), "My Cool App")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load missing file: %v", err)
	}
	if cfg.HasFile() {
		t.Fatal("expected HasFile() == false")
	}
	if cfg.Name != "My Cool App" || cfg.Slug != "my-cool-app" {
		t.Fatalf("unexpected defaults: name=%q slug=%q", cfg.Name, cfg.Slug)
	}
	if cfg.Main != "." || cfg.Out != "dist" || cfg.Version != "0.1.0" {
		t.Fatalf("unexpected build defaults: %+v", cfg)
	}
}

func TestLoadValidManifestAndSchema(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	raw := `{
  "$schema": "https://etch.dev/schema/etch.json",
  "name": "Incipit",
  "id": "fm.elm.incipit",
  "version": "1.0.0-alpha.12",
  "copyright": "Copyright © 2026 Yu (Caelyreth)",
  "license": "AGPL-3.0-only",
  "main": "./cmd/incipit",
  "i18n": { "dir": "locales", "source": "en", "lookup": true },
  "macos": { "icon": "assets/profile.icon" },
  "fileAssociations": [
    { "ext": ["md", "markdown"], "name": "Markdown", "mimeType": "text/markdown", "role": "Editor" }
  ]
}`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatalf("Load valid: %v", err)
	}
	if !cfg.HasFile() {
		t.Fatal("expected HasFile() == true")
	}
	if cfg.Slug != "incipit" || cfg.MacOS.MinVersion != "13.0" || !cfg.I18n.Lookup {
		t.Fatalf("unexpected parsed fields: %+v", cfg)
	}
	if got := cfg.PublisherName(); got != "Yu (Caelyreth)" {
		t.Fatalf("PublisherName() = %q, want Yu (Caelyreth)", got)
	}
}

func TestRejectUnknownFieldAndInvalidValues(t *testing.T) {
	t.Parallel()
	cases := []struct {
		name string
		json string
	}{
		{"unknown_field", `{"name":"App","bogus":1}`},
		{"bad_slug", `{"name":"App","slug":"Bad Slug!"}`},
		{"bad_i18n_source", `{"name":"App","i18n":{"dir":"locales","source":"en-XA"}}`},
		{"bad_i18n_dir", `{"name":"App","i18n":{"dir":"../outside","source":"en"}}`},
		{"bad_ext", `{"name":"App","fileAssociations":[{"ext":[".md"]}]}`},
		{"bad_macos_icon", `{"name":"App","macos":{"icon":"icon.bmp"}}`},
		{"bad_exclude", `{"name":"App","resourcesExclude":["foo/**bar"]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			t.Parallel()
			dir := t.TempDir()
			if err := os.WriteFile(filepath.Join(dir, FileName), []byte(tc.json), 0o644); err != nil {
				t.Fatal(err)
			}
			if _, err := Load(dir); err == nil {
				t.Fatalf("expected validation error for %s", tc.name)
			}
		})
	}
}

func TestDiscoverLanguagesAndCollectResources(t *testing.T) {
	t.Parallel()
	dir := t.TempDir()
	for _, rel := range []string{
		"locales/en.json",
		"locales/zh-Hans.json",
		"locales/ja.json",
		"locales/.i18n-state.json",
		"resources/data/theme.json",
		"resources/skip.go",
		"resources/design/raw.psd",
		"resources/darwin/helper.sh",
		"resources/darwin-arm64/arm.bin",
		"resources/darwin-amd64/x86.bin",
		"resources/linux/linux.so",
		"extra/notice.txt",
	} {
		p := filepath.Join(dir, rel)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte("{}"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	raw := `{
  "name": "Demo",
  "i18n": {"dir": "locales", "source": "en"},
  "resources": ["extra/notice.txt"],
  "resourcesExclude": ["**/*.psd"]
}`
	if err := os.WriteFile(filepath.Join(dir, FileName), []byte(raw), 0o644); err != nil {
		t.Fatal(err)
	}
	cfg, err := Load(dir)
	if err != nil {
		t.Fatal(err)
	}
	langs, err := cfg.DiscoverLanguages()
	if err != nil {
		t.Fatal(err)
	}
	wantLangs := []string{"en", "ja", "zh-Hans"}
	if !slices.Equal(langs, wantLangs) {
		t.Fatalf("DiscoverLanguages() = %v, want %v", langs, wantLangs)
	}

	res, err := cfg.CollectResources("darwin", "arm64")
	if err != nil {
		t.Fatal(err)
	}
	var got []string
	for _, r := range res {
		got = append(got, r.RelPath)
	}
	slices.Sort(got)
	wantRes := []string{"arm.bin", "data/theme.json", "helper.sh", "notice.txt"}
	if !slices.Equal(got, wantRes) {
		t.Fatalf("CollectResources() = %v, want %v", got, wantRes)
	}
}
