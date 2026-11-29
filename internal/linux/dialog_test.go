//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"unsafe"

	"github.com/ekesti/etch/internal/platform"
)

func TestPortalDefaultPath(t *testing.T) {
	dir := t.TempDir()
	filePath := filepath.Join(dir, "report.pdf")
	if err := os.WriteFile(filePath, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	cwd, err := os.Getwd()
	if err != nil {
		t.Fatal(err)
	}

	for _, tc := range []struct {
		in               string
		save             bool
		wantDir, wantNam string
	}{
		{"", true, "", ""},
		{dir, false, dir, ""},
		{filepath.Join(dir, "missing") + string(filepath.Separator), true, filepath.Join(dir, "missing"), ""},
		{filePath, false, dir, ""},
		{filePath, true, dir, "report.pdf"},
		{"export.pdf", true, "", "export.pdf"},
		{"export.pdf", false, "", ""},
		{"./export.pdf", true, cwd, "export.pdf"},
	} {
		folder, name := portalDefaultPath(tc.in, tc.save)
		if folder != tc.wantDir || name != tc.wantNam {
			t.Errorf("portalDefaultPath(%q, %v) = (%q, %q), want (%q, %q)", tc.in, tc.save, folder, name, tc.wantDir, tc.wantNam)
		}
	}
}

func TestPortalFilters(t *testing.T) {
	if err := load(); err != nil {
		t.Skip(err)
	}
	if v := portalFilters([]platform.FileFilter{{Name: "Empty"}}); v != 0 {
		gVariantUnref(v)
		t.Fatal("empty filter produced a variant")
	}

	v := portalFilters([]platform.FileFilter{
		{Name: "Images", Extensions: []string{".png", "*"}, MIMETypes: []string{"image/*"}},
		{Extensions: []string{"md"}, MIMETypes: []string{"text/markdown"}},
		{Name: "Skipped"},
	})
	defer gVariantUnref(v)

	if typ := goStr(gVariantGetTypeString(v)); typ != "a(sa(us))" {
		t.Fatalf("type = %q, want a(sa(us))", typ)
	}
	if n := gVariantNChildren(v); n != 2 {
		t.Fatalf("count = %d, want 2", n)
	}

	type rule struct {
		kind uint32
		pat  string
	}
	check := func(i uintptr, wantName string, wantRules []rule) {
		t.Helper()
		item := gVariantGetChildValue(v, i)
		defer gVariantUnref(item)
		nv := gVariantGetChildValue(item, 0)
		name := goStr(gVariantGetString(nv, nil))
		gVariantUnref(nv)
		rv := gVariantGetChildValue(item, 1)
		defer gVariantUnref(rv)
		var rules []rule
		for j := uintptr(0); j < gVariantNChildren(rv); j++ {
			r := gVariantGetChildValue(rv, j)
			k, p := gVariantGetChildValue(r, 0), gVariantGetChildValue(r, 1)
			rules = append(rules, rule{gVariantGetUint32(k), goStr(gVariantGetString(p, nil))})
			gVariantUnref(k)
			gVariantUnref(p)
			gVariantUnref(r)
		}
		if name != wantName || !slices.Equal(rules, wantRules) {
			t.Errorf("filter %d = (%q, %+v), want (%q, %+v)", i, name, rules, wantName, wantRules)
		}
	}
	check(0, "Images", []rule{{0, "*.png"}, {0, "*.PNG"}, {0, "*"}, {1, "image/*"}})
	check(1, "md, text/markdown", []rule{{0, "*.md"}, {0, "*.MD"}, {1, "text/markdown"}})
}

func TestPortalFileOptions(t *testing.T) {
	if err := load(); err != nil {
		t.Skip(err)
	}
	var getBytestring func(v ptr) ptr
	mustBind(libGLib, &getBytestring, "g_variant_get_bytestring")

	lookupBool := func(dict ptr, key string) (bool, bool) {
		v := gVariantLookupValue(dict, cs(key), 0)
		if v == 0 {
			return false, false
		}
		defer gVariantUnref(v)
		return gVariantGetBoolean(v), true
	}
	lookupBytes := func(dict ptr, key string) (string, uintptr, bool) {
		v := gVariantLookupValue(dict, cs(key), 0)
		if v == 0 {
			return "", 0, false
		}
		defer gVariantUnref(v)
		return goStr(getBytestring(v)), gVariantNChildren(v), goStr(gVariantGetTypeString(v)) == "ay"
	}

	dir := t.TempDir()
	openDict := vardict(portalFileReq{
		defaultPath: dir,
		buttonLabel: "Import",
		multiple:    true,
		filters:     []platform.FileFilter{{Name: "Markdown", Extensions: []string{"md"}}},
	}.options(true)...)
	defer gVariantUnref(openDict)

	if m, ok := lookupBool(openDict, "modal"); !ok || !m {
		t.Error("open modal want true")
	}
	if m, ok := lookupBool(openDict, "multiple"); !ok || !m {
		t.Error("open multiple want true")
	}
	if vardictString(openDict, "accept_label") != "Import" {
		t.Error("open accept_label mismatch")
	}
	if f := gVariantLookupValue(openDict, cs("filters"), 0); f == 0 {
		t.Error("open missing filters")
	} else {
		gVariantUnref(f)
	}
	if s, n, ok := lookupBytes(openDict, "current_folder"); !ok || s != dir || n != uintptr(len(dir)+1) {
		t.Errorf("open current_folder = (%q, len=%d, ay=%v), want (%q, len=%d, true)", s, n, ok, dir, len(dir)+1)
	}

	dirDict := vardict(portalFileReq{
		directory: true,
		filters:   []platform.FileFilter{{Name: "Ignored", Extensions: []string{"txt"}}},
	}.options(false)...)
	defer gVariantUnref(dirDict)

	if d, ok := lookupBool(dirDict, "directory"); !ok || !d {
		t.Error("dir dialog missing directory=true")
	}
	if f := gVariantLookupValue(dirDict, cs("filters"), 0); f != 0 {
		gVariantUnref(f)
		t.Error("dir dialog should omit filters")
	}

	saveDict := vardict(portalFileReq{defaultPath: "notes.md", save: true}.options(false)...)
	defer gVariantUnref(saveDict)

	if vardictString(saveDict, "current_name") != "notes.md" {
		t.Error("save missing current_name")
	}
	if _, _, ok := lookupBytes(saveDict, "current_folder"); ok {
		t.Error("bare save filename should omit current_folder")
	}
}

func TestPortalURIs(t *testing.T) {
	if err := load(); err != nil {
		t.Skip(err)
	}
	elems := []ptr{
		gVariantNewString(cs("file:///tmp/hello%20world.txt")),
		gVariantNewString(cs("https://example.com/ignored")),
		gVariantNewString(cs("file:///tmp/plain.md")),
	}
	res := vardict(vardictEntry("uris", gVariantNewArray(0, unsafe.Pointer(&elems[0]), uintptr(len(elems)))))
	defer gVariantUnref(res)

	if got, want := portalURIs(res), []string{"/tmp/hello world.txt", "/tmp/plain.md"}; !slices.Equal(got, want) {
		t.Errorf("portalURIs = %v, want %v", got, want)
	}
}
