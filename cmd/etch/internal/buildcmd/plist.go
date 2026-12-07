package buildcmd

import (
	"bytes"
	"encoding/xml"
	"fmt"
	"math"
	"os"
	"path/filepath"
	"slices"
	"strings"

	"github.com/ekesti/etch/cmd/etch/internal/appconfig"
	"github.com/ekesti/etch/i18n"
)

// BuildInfoPlist serializes the macOS bundle Info.plist from app metadata and
// resolved icon/localization state.
func BuildInfoPlist(opts Options, cfg *appconfig.Config, name, iconFile, iconName string, langs []string) []byte {
	bundleID := opts.BundleID
	if bundleID == "" {
		bundleID = "com.ekesti.etch.app"
	}
	version := opts.Version
	if version == "" {
		version = "0.1.0"
	}
	minVer := "13.0"
	var copyright string
	var category string
	var fileAssocs []appconfig.FileAssociation
	var extra map[string]any
	if cfg != nil {
		if cfg.MacOS.MinVersion != "" {
			minVer = cfg.MacOS.MinVersion
		}
		copyright = cfg.Copyright
		category = cfg.MacOS.Category
		fileAssocs = cfg.FileAssociations
		extra = cfg.MacOS.InfoPlist
	}

	d := map[string]any{
		"CFBundleDevelopmentRegion":             "en",
		"CFBundleExecutable":                    name,
		"CFBundleIdentifier":                    bundleID,
		"CFBundleInfoDictionaryVersion":         "6.0",
		"CFBundleName":                          name,
		"CFBundleDisplayName":                   name,
		"CFBundlePackageType":                   "APPL",
		"CFBundleShortVersionString":            version,
		"CFBundleVersion":                       version,
		"LSMinimumSystemVersion":                minVer,
		"NSHighResolutionCapable":               true,
		"NSPrincipalClass":                      "NSApplication",
		"NSSupportsAutomaticGraphicsSwitching":  true,
	}
	if len(langs) > 0 {
		d["CFBundleDevelopmentRegion"] = LProjName(langs[0])
		var lprojList []any
		for _, tag := range langs {
			lp := LProjName(tag)
			if !slices.Contains(lprojList, any(lp)) {
				lprojList = append(lprojList, lp)
			}
		}
		d["CFBundleLocalizations"] = lprojList
	}
	if iconFile != "" {
		d["CFBundleIconFile"] = iconFile
	}
	if iconName != "" {
		d["CFBundleIconName"] = iconName
	}
	if copyright != "" {
		d["NSHumanReadableCopyright"] = copyright
	}
	if category != "" {
		d["LSApplicationCategoryType"] = category
	}
	if len(opts.URLSchemes) > 0 {
		var cleanSchemes []any
		for _, s := range opts.URLSchemes {
			s = strings.TrimSpace(strings.TrimSuffix(s, "://"))
			if s != "" {
				cleanSchemes = append(cleanSchemes, s)
			}
		}
		if len(cleanSchemes) > 0 {
			d["CFBundleURLTypes"] = []any{
				map[string]any{
					"CFBundleURLName":    bundleID,
					"CFBundleURLSchemes": cleanSchemes,
				},
			}
		}
	}
	if len(fileAssocs) > 0 {
		var docs []any
		for _, fa := range fileAssocs {
			if len(fa.Ext) == 0 {
				continue
			}
			role := fa.Role
			if role == "" {
				role = "Editor"
			}
			docName := fa.Name
			if docName == "" {
				docName = strings.ToUpper(fa.Ext[0]) + " Document"
			}
			var exts []any
			for _, ext := range fa.Ext {
				exts = append(exts, ext)
			}
			doc := map[string]any{
				"CFBundleTypeName":       docName,
				"CFBundleTypeRole":       role,
				"LSHandlerRank":          "Default",
				"CFBundleTypeExtensions": exts,
			}
			if fa.MimeType != "" {
				doc["CFBundleTypeMIMETypes"] = []any{fa.MimeType}
			}
			docs = append(docs, doc)
		}
		if len(docs) > 0 {
			d["CFBundleDocumentTypes"] = docs
		}
	}
	for k, v := range extra {
		d[k] = v
	}
	return WritePlist(d)
}

// LProjName converts a BCP 47 tag to the Apple .lproj directory name expected
// by AppKit / CFBundleLocalizations.
func LProjName(tag string) string {
	norm := i18n.Normalize(tag)
	if norm == "" {
		norm = tag
	}
	switch norm {
	case "zh-Hans":
		return "zh_CN"
	case "zh-Hant":
		return "zh_TW"
	}
	return strings.ReplaceAll(norm, "-", "_")
}

// WriteLocalizations writes <lproj>.lproj/InfoPlist.strings inside resourcesDir
// for each shipped language, preserving any custom keys placed by resources.
func WriteLocalizations(resourcesDir string, langs []string) error {
	for _, tag := range langs {
		dir := filepath.Join(resourcesDir, LProjName(tag)+".lproj")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return err
		}
		path := filepath.Join(dir, "InfoPlist.strings")
		if _, err := os.Stat(path); err == nil {
			// Keep app-supplied InfoPlist.strings intact.
			continue
		}
		empty := WritePlist(map[string]any{})
		if err := os.WriteFile(path, empty, 0o644); err != nil {
			return err
		}
	}
	return nil
}

// WritePlist encodes dict as a UTF-8 Apple XML property list with deterministically
// sorted dictionary keys.
func WritePlist(dict map[string]any) []byte {
	var b bytes.Buffer
	b.WriteString(`<?xml version="1.0" encoding="UTF-8"?>` + "\n")
	b.WriteString(`<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">` + "\n")
	b.WriteString(`<plist version="1.0">` + "\n")
	writePlistValue(&b, dict, "")
	b.WriteString("</plist>\n")
	return b.Bytes()
}

func writePlistValue(b *bytes.Buffer, v any, indent string) {
	esc := func(s string) string {
		var eb bytes.Buffer
		_ = xml.EscapeText(&eb, []byte(s))
		return eb.String()
	}
	switch x := v.(type) {
	case map[string]any:
		b.WriteString(indent + "<dict>\n")
		keys := make([]string, 0, len(x))
		for k := range x {
			keys = append(keys, k)
		}
		slices.Sort(keys)
		for _, k := range keys {
			b.WriteString(indent + "\t<key>" + esc(k) + "</key>\n")
			writePlistValue(b, x[k], indent+"\t")
		}
		b.WriteString(indent + "</dict>\n")
	case []any:
		b.WriteString(indent + "<array>\n")
		for _, item := range x {
			writePlistValue(b, item, indent+"\t")
		}
		b.WriteString(indent + "</array>\n")
	case []string:
		b.WriteString(indent + "<array>\n")
		for _, s := range x {
			b.WriteString(indent + "\t<string>" + esc(s) + "</string>\n")
		}
		b.WriteString(indent + "</array>\n")
	case bool:
		if x {
			b.WriteString(indent + "<true/>\n")
		} else {
			b.WriteString(indent + "<false/>\n")
		}
	case int:
		fmt.Fprintf(b, "%s<integer>%d</integer>\n", indent, x)
	case int64:
		fmt.Fprintf(b, "%s<integer>%d</integer>\n", indent, x)
	case float64:
		if x == math.Trunc(x) && math.Abs(x) < float64(int64(1)<<53) {
			fmt.Fprintf(b, "%s<integer>%d</integer>\n", indent, int64(x))
		} else {
			fmt.Fprintf(b, "%s<real>%v</real>\n", indent, x)
		}
	case string:
		b.WriteString(indent + "<string>" + esc(x) + "</string>\n")
	case nil:
		b.WriteString(indent + "<string></string>\n")
	default:
		b.WriteString(indent + "<string>" + esc(fmt.Sprint(x)) + "</string>\n")
	}
}
