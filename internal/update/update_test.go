package update

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/ed25519"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"encoding/json/v2"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
)

func TestCompareAndSystemSatisfied(t *testing.T) {
	for _, c := range []struct {
		a, b string
		want int
	}{
		{"1.2.3", "1.2.3", 0},
		{"1.2.3", "1.2.10", -1},
		{"1.10.0", "1.9.9", 1},
		{"v2.0.0", "1.99.0", 1},
		{"1.2", "1.2.0", -1},
		{"1.0.0-beta.1", "1.0.0", -1},
		{"1.0.0-beta.2", "1.0.0-beta.10", -1},
		{"1.0.0-alpha", "1.0.0-beta", -1},
		{"1.0.0-1", "1.0.0-alpha", -1},
		{"1.0.0+build.5", "1.0.0", 0},
	} {
		if got := Compare(c.a, c.b); got != c.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", c.a, c.b, got, c.want)
		}
		if got := Compare(c.b, c.a); got != -c.want {
			t.Errorf("Compare(%q, %q) = %d, want %d", c.b, c.a, got, -c.want)
		}
	}

	for _, c := range []struct {
		v    string
		want bool
	}{
		{"1.0.0", false},
		{"v1.2.3+build.9", false},
		{"1.0.0-alpha.15", true},
		{"v2.0.0-rc.1+meta", true},
		{"1.0.0-", false},
	} {
		if got := IsPrerelease(c.v); got != c.want {
			t.Errorf("IsPrerelease(%q) = %v, want %v", c.v, got, c.want)
		}
	}

	for _, c := range []struct {
		min, cur string
		want     bool
	}{
		{"", "14.0", true},
		{"14.0", "", true},
		{"14.0", "14.0", true},
		{"14.0", "15.2.1", true},
		{"14.0", "13.6", false},
	} {
		if got := SystemSatisfied(c.min, c.cur); got != c.want {
			t.Errorf("SystemSatisfied(%q, %q) = %v, want %v", c.min, c.cur, got, c.want)
		}
	}
}

func TestManifestAndHistoryPaths(t *testing.T) {
	if got := ManifestName("darwin-arm64"); got != "update-darwin-arm64.json" {
		t.Errorf("ManifestName = %q", got)
	}
	if got := ManifestPath("", "darwin-arm64"); got != "release/update-darwin-arm64.json" {
		t.Errorf("ManifestPath default = %q", got)
	}
	if got := ManifestPath("prerelease", "linux-amd64"); got != "prerelease/update-linux-amd64.json" {
		t.Errorf("ManifestPath prerelease = %q", got)
	}
	if got := HistoryName("windows-amd64"); got != "history-windows-amd64.json" {
		t.Errorf("HistoryName = %q", got)
	}
	if got := HistoryPath("", "windows-amd64"); got != "release/history-windows-amd64.json" {
		t.Errorf("HistoryPath default = %q", got)
	}
}

func TestSignaturesAndKeyringRotation(t *testing.T) {
	pub1, priv1, _ := ed25519.GenerateKey(nil)
	pub2, priv2, _ := ed25519.GenerateKey(nil)
	pub3, _, _ := ed25519.GenerateKey(nil)

	pk1, err := ParsePublicKey(base64.StdEncoding.EncodeToString(pub1))
	if err != nil {
		t.Fatal(err)
	}
	sk1, err := ParsePrivateKey(base64.StdEncoding.EncodeToString(priv1))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := ParsePublicKey("not a key"); err == nil {
		t.Error("ParsePublicKey accepted garbage")
	}
	if _, err := ParsePrivateKey("not a key"); err == nil {
		t.Error("ParsePrivateKey accepted garbage")
	}

	// ParsePrivateKeys supports comma/whitespace and JSON array forms.
	privList := base64.StdEncoding.EncodeToString(priv1) + ", " + base64.StdEncoding.EncodeToString(priv2)
	if keys, err := ParsePrivateKeys(privList); err != nil || len(keys) != 2 {
		t.Fatalf("ParsePrivateKeys(csv) = %d, %v", len(keys), err)
	}
	privJSON, _ := json.Marshal([]string{
		base64.StdEncoding.EncodeToString(priv1),
		base64.StdEncoding.EncodeToString(priv2),
	})
	if keys, err := ParsePrivateKeys(string(privJSON)); err != nil || len(keys) != 2 {
		t.Fatalf("ParsePrivateKeys(json) = %d, %v", len(keys), err)
	}

	// ParseKeyring deduplicates keys and supports JSON arrays.
	ring, err := ParseKeyring(EncodeKeyring([]ed25519.PublicKey{pub1, pub2, pub1}))
	if err != nil || len(ring) != 2 {
		t.Fatalf("ParseKeyring = %+v, %v", ring, err)
	}
	pubJSON, _ := json.Marshal([]string{
		base64.StdEncoding.EncodeToString(pub1),
		base64.StdEncoding.EncodeToString(pub2),
	})
	if ringJSON, err := ParseKeyring(string(pubJSON)); err != nil || len(ringJSON) != 2 {
		t.Fatalf("ParseKeyring(json) = %+v, %v", ringJSON, err)
	}

	// Artifact signing and verification (single key + keyring).
	sum := sha256.Sum256([]byte("archive"))
	sig := SignArtifact(sk1, sum[:])
	if err := VerifyArtifact(pk1, sum[:], sig); err != nil {
		t.Fatal(err)
	}
	if err := VerifyArtifactAny(ring, sum[:], sig); err != nil {
		t.Fatal(err)
	}
	other := sha256.Sum256([]byte("tampered"))
	if VerifyArtifact(pk1, other[:], sig) == nil {
		t.Error("a tampered archive verified")
	}
	if VerifyArtifact(pub3, sum[:], sig) == nil {
		t.Error("another key verified the signature")
	}
	ringOnly3, _ := ParseKeyring(base64.StdEncoding.EncodeToString(pub3))
	if VerifyArtifactAny(ringOnly3, sum[:], sig) == nil {
		t.Error("VerifyArtifactAny accepted untrusted key")
	}

	// Multi-key SignedManifest envelope, key rotation, localized notes, mirrors, Sequence, LegacyArchive.
	m := &Manifest{
		Target:     "darwin-arm64",
		Channel:    "release",
		Version:    "1.2.0",
		Sequence:   42,
		Date:       "2026-11-26T00:00:00Z",
		MinSystem:  "13.0",
		MinVersion: "1.0.0",
		Notes:      "English notes",
		NotesByLang: map[string]string{
			"ja":      "日本語ノート",
			"zh-Hans": "简体中文说明",
		},
		Mirrors: []string{"https://r2.example.com/app", "https://github.com/o/r/releases/download/v{version}"},
		Artifact: Artifact{
			URL:       "app-1.2.0-darwin-arm64.tar.zst",
			Size:      1024,
			SHA256:    hex.EncodeToString(sum[:]),
			Signature: sig,
		},
		LegacyArchive: &Artifact{
			URL:    "app-1.2.0-darwin-arm64.tar.gz",
			Size:   2048,
			SHA256: strings.Repeat("c", 64),
		},
		Deltas: []Delta{{
			From:   "1.1.0",
			URL:    "app-1.1.0-to-1.2.0.delta.tar.zst",
			Size:   256,
			SHA256: strings.Repeat("d", 64),
		}},
	}
	// Sign with both old and new key (plus duplicate to test dedup).
	signedBoth, err := SignManifest([]ed25519.PrivateKey{priv1, priv2, priv2}, m)
	if err != nil {
		t.Fatal(err)
	}
	var envCheck SignedManifest
	if err := json.Unmarshal(signedBoth, &envCheck); err != nil {
		t.Fatal(err)
	}
	if envCheck.V != EnvelopeVersion || len(envCheck.Signatures) != 2 {
		t.Fatalf("envelope = %+v, want v=%d and 2 signatures", envCheck, EnvelopeVersion)
	}

	// Verify with ring containing only pub1, only pub2, and both (with extra outer whitespace).
	ringOnly1, _ := ParseKeyring(base64.StdEncoding.EncodeToString(pub1))
	ringOnly2, _ := ParseKeyring(base64.StdEncoding.EncodeToString(pub2))
	for _, r := range []Keyring{ring, ringOnly1, ringOnly2} {
		verified, err := VerifyManifest(r, append([]byte("  \n"), signedBoth...))
		if err != nil {
			t.Fatalf("VerifyManifest failed: %v", err)
		}
		if verified.Sequence != 42 || verified.MinSystem != "13.0" || verified.MinVersion != "1.0.0" {
			t.Errorf("unexpected manifest fields: %+v", verified)
		}
		if verified.LegacyArchive == nil || verified.LegacyArchive.Size != 2048 {
			t.Errorf("LegacyArchive lost: %+v", verified.LegacyArchive)
		}
		if d := verified.Delta("1.1.0"); d == nil || d.Size != 256 {
			t.Errorf("Delta(1.1.0) = %+v", d)
		}
		if verified.Delta("0.9.0") != nil {
			t.Errorf("unexpected delta for 0.9.0")
		}
		if got := verified.ResolveNotes("zh-Hans"); got != "简体中文说明" {
			t.Errorf("ResolveNotes(zh-Hans) = %q", got)
		}
		if got := verified.ResolveNotes("zh_Hans"); got != "简体中文说明" {
			t.Errorf("ResolveNotes(zh_Hans) = %q", got)
		}
		if got := verified.ResolveNotes("ja-JP"); got != "日本語ノート" {
			t.Errorf("ResolveNotes(ja-JP) = %q", got)
		}
		if got := verified.ResolveNotes("fr-FR"); got != "English notes" {
			t.Errorf("ResolveNotes(fr-FR) = %q", got)
		}
		urls := verified.Artifact.CandidateURLs(verified.Mirrors, verified.Version)
		wantURLs := []string{
			"https://r2.example.com/app/app-1.2.0-darwin-arm64.tar.zst",
			"https://github.com/o/r/releases/download/v1.2.0/app-1.2.0-darwin-arm64.tar.zst",
		}
		if !slices.Equal(urls, wantURLs) {
			t.Errorf("CandidateURLs = %v, want %v", urls, wantURLs)
		}
	}

	// Sign with priv2 only -> ringOnly1 must reject, ring must accept.
	signed2, err := SignManifest([]ed25519.PrivateKey{priv2}, m)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := VerifyManifest(ringOnly1, signed2); err == nil {
		t.Error("VerifyManifest accepted key not in keyring")
	}
	if _, err := VerifyManifest(ring, signed2); err != nil {
		t.Fatalf("VerifyManifest rejected rotated key in keyring: %v", err)
	}

	// Tampered envelope version must fail.
	tamperedVer := bytes.ReplaceAll(signed2, []byte(`"v": 2`), []byte(`"v": 1`))
	if _, err := VerifyManifest(ring, tamperedVer); err == nil {
		t.Error("VerifyManifest accepted wrong envelope version")
	}
	// Tampered payload byte must fail.
	var tamEnv SignedManifest
	_ = json.Unmarshal(signed2, &tamEnv)
	tamEnv.Payload = bytes.ReplaceAll(tamEnv.Payload, []byte("1.2.0"), []byte("1.2.1"))
	tamRaw, _ := json.Marshal(tamEnv)
	if _, err := VerifyManifest(ring, tamRaw); err == nil {
		t.Error("VerifyManifest accepted tampered payload")
	}
	// Corrupted signature byte must fail.
	idx := bytes.Index(signed2, []byte(`"sig": "`)) + len(`"sig": "`)
	badSig := append([]byte(nil), signed2...)
	badSig[idx] ^= 1
	if _, err := VerifyManifest(ring, badSig); err == nil {
		t.Error("VerifyManifest accepted corrupted signature")
	}
}

func TestVerifyManifestSkipsMalformedHistoricalDelta(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	ring, _ := ParseKeyring(base64.StdEncoding.EncodeToString(pub))
	m := Manifest{
		Schema:  SchemaVersion,
		Target:  "darwin-arm64",
		Version: "1.2.0",
		Artifact: Artifact{
			URL:    "https://dl.example.com/app.tar.zst",
			Size:   100,
			SHA256: strings.Repeat("a", 64),
		},
		Deltas: []Delta{
			{From: "1.1.0", URL: "https://dl.example.com/delta.tar.zst", Size: 20, SHA256: strings.Repeat("b", 64)},
			{From: "1.0.0", URL: "https://dl.example.com/bad.tar.zst", Size: -1, SHA256: "bad"},
		},
	}
	payload, _ := json.Marshal(m)
	env := SignedManifest{
		V:       EnvelopeVersion,
		Payload: payload,
		Signatures: []Signature{{
			KeyID: KeyID(pub),
			Sig:   base64.StdEncoding.EncodeToString(ed25519.Sign(priv, append([]byte(manifestDomain), payload...))),
		}},
	}
	raw, _ := json.Marshal(env)
	got, err := VerifyManifest(ring, raw)
	if err != nil {
		t.Fatalf("VerifyManifest failed despite valid Artifact: %v", err)
	}
	if len(got.Deltas) != 1 || got.Deltas[0].From != "1.1.0" {
		t.Fatalf("Deltas = %+v, want only valid delta 1.1.0", got.Deltas)
	}
}

func TestArchive(t *testing.T) {
	src := t.TempDir()
	write := func(name, content string, mode os.FileMode) {
		p := filepath.Join(src, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(content), mode); err != nil {
			t.Fatal(err)
		}
	}
	write("App.app/Contents/MacOS/App", "binary", 0o755)
	write("App.app/Contents/Resources/data/a.txt", "a", 0o644)
	if runtime.GOOS != "windows" {
		if err := os.Symlink("data/a.txt", filepath.Join(src, "App.app/Contents/Resources/link")); err != nil {
			t.Fatal(err)
		}
	}
	var buf bytes.Buffer
	if err := WriteArchive(&buf, src, []string{"App.app"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(buf.Bytes(), zstdMagic) {
		t.Errorf("WriteArchive did not emit zstd")
	}
	dst := t.TempDir()
	if err := ExtractArchive(bytes.NewReader(buf.Bytes()), dst); err != nil {
		t.Fatal(err)
	}
	var gzBuf bytes.Buffer
	if err := WriteTarGZ(&gzBuf, src, []string{"App.app"}); err != nil {
		t.Fatal(err)
	}
	if !bytes.HasPrefix(gzBuf.Bytes(), gzipMagic) {
		t.Errorf("WriteTarGZ did not emit gzip")
	}
	if err := ExtractArchive(bytes.NewReader(gzBuf.Bytes()), t.TempDir()); err != nil {
		t.Fatalf("ExtractArchive failed on .tar.gz: %v", err)
	}
	if err := ExtractArchive(bytes.NewReader([]byte("not an archive")), t.TempDir()); err == nil {
		t.Error("ExtractArchive accepted unknown format")
	}
	if b, err := os.ReadFile(filepath.Join(dst, "App.app/Contents/Resources/data/a.txt")); err != nil || string(b) != "a" {
		t.Errorf("a.txt = %q, %v", b, err)
	}
	if runtime.GOOS != "windows" {
		if info, err := os.Stat(filepath.Join(dst, "App.app/Contents/MacOS/App")); err != nil || info.Mode().Perm()&0o100 == 0 {
			t.Errorf("the executable lost its mode: %v", err)
		}
		if link, err := os.Readlink(filepath.Join(dst, "App.app/Contents/Resources/link")); err != nil || link != "data/a.txt" {
			t.Errorf("link = %q, %v", link, err)
		}
	}
}

func TestReleaseNotes(t *testing.T) {
	changelog := "# Changelog\n\nIntro.\n\n## 1.2.0 - 2026-09-19\n\nFaster.\n\n### Fixed\n- Drafts\n\n## 1.1.0\n- Tray\n"
	if got := ReleaseNotes(changelog, "1.2.0"); got != "Faster.\n\n### Fixed\n- Drafts" {
		t.Errorf("notes = %q", got)
	}
	if got := ReleaseNotes(changelog, "v1.1.0"); got != "- Tray" {
		t.Errorf("notes = %q", got)
	}
	if got := ReleaseNotes(changelog, "1.3.0"); got != "" {
		t.Errorf("notes = %q", got)
	}

	// Keep a Changelog, with Windows CRLF line endings.
	keep := "# Changelog\r\n\r\n## [Unreleased]\r\n\r\n- Soon\r\n\r\n## [1.2.0] - 2026-09-19\r\n\r\n- Faster\r\n\r\n## [v1.1.0](https://example.com/compare/v1.0.0...v1.1.0)\r\n- Tray\r\n"
	for version, want := range map[string]string{"1.2.0": "- Faster", "1.1.0": "- Tray", "Unreleased": "- Soon", "1.0.0": ""} {
		if got := ReleaseNotes(keep, version); got != want {
			t.Errorf("notes of %s = %q, want %q", version, got, want)
		}
	}

	// Level-3 version headings with level-4 subsections.
	h3 := "### 1.0.0-alpha.1\n\nSummary.\n\n#### Writing\n\n- Live shaping\n\n### 0.9.0\n- Initial\n"
	if got := ReleaseNotes(h3, "1.0.0-alpha.1"); got != "Summary.\n\n#### Writing\n\n- Live shaping" {
		t.Errorf("h3 notes = %q", got)
	}
	if got := ReleaseNotes(h3, "0.9.0"); got != "- Initial" {
		t.Errorf("h3 older notes = %q", got)
	}
}

// writeTestArchive writes a gzip tar archive of the entries given, in order:
// a file of its body, or a link to a target.
func writeTestArchive(t *testing.T, entries ...[3]string) *bytes.Buffer {
	t.Helper()
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for _, e := range entries {
		kind, name, s := e[0], e[1], e[2]
		hdr := &tar.Header{Name: name, Mode: 0o644}
		switch kind {
		case "file":
			hdr.Typeflag, hdr.Size = tar.TypeReg, int64(len(s))
		case "link":
			hdr.Typeflag, hdr.Linkname = tar.TypeSymlink, s
		}
		if err := tw.WriteHeader(hdr); err != nil {
			t.Fatal(err)
		}
		if kind == "file" {
			if _, err := tw.Write([]byte(s)); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err := tw.Close(); err != nil {
		t.Fatal(err)
	}
	if err := gz.Close(); err != nil {
		t.Fatal(err)
	}
	return &buf
}

func TestExtractArchiveZipSlipAndSymlinks(t *testing.T) {
	base := t.TempDir()
	dir := filepath.Join(base, "app")
	if err := os.MkdirAll(filepath.Join(base, "x"), 0o755); err != nil {
		t.Fatal(err)
	}

	// Direct path traversal (zip-slip) must be rejected.
	for _, badName := range []string{"../escape", "/abs/path", "sub/../../escape", `sub\..\escape`} {
		ar := writeTestArchive(t, [3]string{"file", badName, "evil"})
		if err := ExtractArchive(ar, dir); err == nil {
			t.Errorf("ExtractArchive accepted invalid path %q", badName)
		}
	}

	// Absolute and escaping symlinks must be rejected.
	for _, badLink := range []string{"/etc/passwd", "../../outside"} {
		ar := writeTestArchive(t, [3]string{"link", "sub/l", badLink})
		if err := ExtractArchive(ar, dir); err == nil {
			t.Errorf("ExtractArchive accepted escaping symlink %q", badLink)
		}
	}

	// A chain of symlinks whose individual texts appear relative can still
	// point outside dir; os.OpenRoot blocks writing through it.
	ar := writeTestArchive(t, [3]string{"link", "a", "."}, [3]string{"link", "a/l", "../x"}, [3]string{"file", "a/l/evil", "!"})
	if err := ExtractArchive(ar, dir); err == nil {
		t.Fatal("unpacked through a chain of links")
	}
	if _, err := os.Stat(filepath.Join(base, "x", "evil")); err == nil {
		t.Fatal("a file was written outside the app")
	}

	// Symlinks staying inside dir still unpack.
	ok := writeTestArchive(t, [3]string{"file", "lib/real", "data"}, [3]string{"link", "lib/alias", "real"})
	if err := ExtractArchive(ok, t.TempDir()); err != nil {
		t.Fatalf("links inside the app: %v", err)
	}
}

func TestExtractArchiveLimit(t *testing.T) {
	old := MaxUnpackedSize
	MaxUnpackedSize = 10
	defer func() { MaxUnpackedSize = old }()
	if err := ExtractArchive(writeTestArchive(t, [3]string{"file", "a", "12345"}, [3]string{"file", "b", "12345"}), t.TempDir()); err != nil {
		t.Fatalf("at the limit: %v", err)
	}
	if err := ExtractArchive(writeTestArchive(t, [3]string{"file", "a", "123456"}, [3]string{"file", "b", "12345"}), t.TempDir()); err == nil {
		t.Fatal("over the limit, unpacked")
	}
}

func TestRefreshUninstallEntryNonWindows(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("covered by uninstall_windows_test.go")
	}
	if err := RefreshUninstallEntry(t.TempDir(), "com.example.app", "1.2.0"); err != nil {
		t.Fatalf("RefreshUninstallEntry on %s returned %v", runtime.GOOS, err)
	}
}

func TestWireCompatibilityAndReleaseIndex(t *testing.T) {
	pub, priv, _ := ed25519.GenerateKey(nil)
	ring, err := ParseKeyring(base64.StdEncoding.EncodeToString(pub))
	if err != nil {
		t.Fatal(err)
	}

	// Verify exact domain separation strings for both manifests and artifacts.
	payload := []byte(`{"schema":2,"target":"darwin-arm64","channel":"prerelease","version":"1.0.0-alpha.16","sequence":16,"artifact":{"url":"https://dl.example.com/app.tar.zst","size":1234,"sha256":"` + strings.Repeat("a", 64) + `"}}`)
	rawSig := ed25519.Sign(priv, append([]byte("app-update-manifest-v2\n"), payload...))
	rawEnv := `{"v":2,"payload":"` + base64.StdEncoding.EncodeToString(payload) + `","signatures":[{"kid":"` + KeyID(pub) + `","sig":"` + base64.StdEncoding.EncodeToString(rawSig) + `"}]}`
	m, err := VerifyManifest(ring, []byte(rawEnv))
	if err != nil {
		t.Fatalf("VerifyManifest rejected wire-format envelope: %v", err)
	}
	if m.Version != "1.0.0-alpha.16" || m.Channel != PrereleaseChannel || m.Sequence != 16 {
		t.Fatalf("unexpected decoded manifest: %+v", m)
	}

	digest := sha256.Sum256([]byte("payload-bytes"))
	artSig := base64.StdEncoding.EncodeToString(ed25519.Sign(priv, append([]byte("app-update-artifact-v2\n"), digest[:]...)))
	if got := SignArtifact(priv, digest[:]); got != artSig {
		t.Fatalf("SignArtifact mismatch: got %q, want %q", got, artSig)
	}
	if err := VerifyArtifactAny(ring, digest[:], artSig); err != nil {
		t.Fatalf("VerifyArtifactAny failed on wire-format signature: %v", err)
	}

	// ReleaseIndex round-trip + Archive.CandidateURLs.
	idx := ReleaseIndex{
		Target:  "darwin-arm64",
		Channel: DefaultChannel,
		History: []Archive{{
			Version: "1.0.0",
			URL:     "app-1.0.0.tar.zst",
			Size:    4096,
			SHA256:  hex.EncodeToString(digest[:]),
		}},
	}
	encoded, err := json.Marshal(idx)
	if err != nil {
		t.Fatal(err)
	}
	var decoded ReleaseIndex
	if err := json.Unmarshal(encoded, &decoded); err != nil {
		t.Fatal(err)
	}
	urls := decoded.History[0].CandidateURLs([]string{"https://dl.example.com/v{version}"})
	if !slices.Equal(urls, []string{"https://dl.example.com/v1.0.0/app-1.0.0.tar.zst"}) {
		t.Fatalf("Archive.CandidateURLs = %v", urls)
	}
}
