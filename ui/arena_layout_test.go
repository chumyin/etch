package ui

import (
	"reflect"
	"testing"
	"unsafe"
)

func typeHasGCPointer(t reflect.Type) (string, bool) {
	switch t.Kind() {
	case reflect.Pointer, reflect.UnsafePointer, reflect.Chan, reflect.Func,
		reflect.Interface, reflect.Map, reflect.Slice, reflect.String:
		return t.String(), true
	case reflect.Array:
		return typeHasGCPointer(t.Elem())
	case reflect.Struct:
		for i := range t.NumField() {
			f := t.Field(i)
			if path, has := typeHasGCPointer(f.Type); has {
				return f.Name + "." + path, true
			}
		}
	}
	return "", false
}

func TestArenaSlabsZeroGCPointers(t *testing.T) {
	t.Parallel()
	if sz := unsafe.Sizeof(hotNode{}); sz > 96 {
		t.Fatalf("unsafe.Sizeof(hotNode{}) = %d, want <= 96", sz)
	}

	checks := []struct {
		name string
		typ  reflect.Type
	}{
		{"hotNode", reflect.TypeOf(hotNode{})},
		{"coldLayout", reflect.TypeOf(coldLayout{})},
		{"measureCacheSlot", reflect.TypeOf(measureCacheSlot{})},
		{"coldLayoutExtra", reflect.TypeOf(coldLayoutExtra{})},
		{"coldGrid", reflect.TypeOf(coldGrid{})},
		{"Track", reflect.TypeOf(Track{})},
		{"coldAnchor", reflect.TypeOf(coldAnchor{})},
		{"coldScroll", reflect.TypeOf(coldScroll{})},
		{"coldSticky", reflect.TypeOf(coldSticky{})},
		{"coldPaint", reflect.TypeOf(coldPaint{})},
		{"coldStatePaint", reflect.TypeOf(coldStatePaint{})},
		{"coldStateExtra", reflect.TypeOf(coldStateExtra{})},
		{"coldBorder", reflect.TypeOf(coldBorder{})},
		{"coldShadow", reflect.TypeOf(coldShadow{})},
		{"coldBlur", reflect.TypeOf(coldBlur{})},
		{"colorBindingRes", reflect.TypeOf(colorBindingRes{})},
		{"coldLayer", reflect.TypeOf(coldLayer{})},
		{"coldTransform3D", reflect.TypeOf(coldTransform3D{})},
		{"coldTransition", reflect.TypeOf(coldTransition{})},
		{"coldLayerLinks", reflect.TypeOf(coldLayerLinks{})},
		{"chunkCommitMemo", reflect.TypeOf(chunkCommitMemo{})},
	}

	for _, c := range checks {
		if fieldPath, has := typeHasGCPointer(c.typ); has {
			t.Errorf("%s contains GC pointer field %q; expected 0 GC pointers (noscan slab)", c.name, fieldPath)
		}
	}
}
