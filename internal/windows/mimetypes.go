//go:build windows && (amd64 || arm64)

package windows

import (
	"strings"
	"sync"

	"golang.org/x/sys/windows/registry"
)

// mimeTypes are the extensions of files the registry knows, with their
// MIME types (Content Type) and kinds (PerceivedType), as file dialogs
// filter by type (FileFilter.MIMETypes).
type mimeTypes struct {
	exts []mimeExtension
}

type mimeExtension struct {
	ext, contentType, perceived string
}

var readMIMETypes = sync.OnceValue(loadMIMETypes)

// loadMIMETypes reads the extensions of HKEY_CLASSES_ROOT that have a
// type or a kind: hundreds of keys, cached lazily on first dialog filter use.
func loadMIMETypes() *mimeTypes {
	t := &mimeTypes{}
	root, err := registry.OpenKey(registry.CLASSES_ROOT, "", registry.ENUMERATE_SUB_KEYS)
	if err != nil {
		return t
	}
	defer root.Close()
	names, err := root.ReadSubKeyNames(-1)
	if err != nil {
		return t
	}
	for _, name := range names {
		if len(name) < 2 || name[0] != '.' {
			continue
		}
		k, err := registry.OpenKey(registry.CLASSES_ROOT, name, registry.QUERY_VALUE)
		if err != nil {
			continue
		}
		ct, _, _ := k.GetStringValue("Content Type")
		pt, _, _ := k.GetStringValue("PerceivedType")
		k.Close()
		e := mimeExtension{ext: strings.ToLower(name), contentType: strings.ToLower(ct), perceived: strings.ToLower(pt)}
		if e.contentType != "" || e.perceived != "" {
			t.exts = append(t.exts, e)
		}
	}
	return t
}

// extensions returns the extensions, with their dots, of the MIME type m,
// or of every type of its kind for "kind/*": those whose type is of the
// kind, or whose PerceivedType is (image, audio, video, text). "*/*"
// is every file's, "*".
func (t *mimeTypes) extensions(m string) []string {
	m = strings.ToLower(strings.TrimSpace(m))
	if m == "*/*" || m == "*" {
		return []string{".*"}
	}
	kind, wild := strings.CutSuffix(m, "/*")
	var out []string
	for _, e := range t.exts {
		if wild && (strings.HasPrefix(e.contentType, kind+"/") || e.perceived == kind) || !wild && e.contentType == m {
			out = append(out, e.ext)
		}
	}
	return out
}
