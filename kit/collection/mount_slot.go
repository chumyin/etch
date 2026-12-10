package collection

import "github.com/ekesti/etch/ui"

// refMountSlot tracks one realized item/cell Ref in a collection map and evicts it
// strictly on scope unmount so mounted-ref maps stay bounded to the viewport window
// and never retain dead refs that poison keyboard focus restoration.
type refMountSlot[K comparable] struct {
	m   map[K]*ui.Ref
	key K
	ref *ui.Ref
}

func (s *refMountSlot[K]) Dispose() {
	if s.m != nil && s.m[s.key] == s.ref {
		delete(s.m, s.key)
	}
}

func trackMountedRef[K comparable](c *ui.Ctx, m map[K]*ui.Ref, key K, ref *ui.Ref) {
	if m == nil || ref == nil {
		return
	}
	m[key] = ref
	slot := ui.Use(c, func() *refMountSlot[K] {
		return &refMountSlot[K]{}
	})
	if slot.m != nil && (slot.key != key || slot.ref != ref) {
		if slot.m[slot.key] == slot.ref {
			delete(slot.m, slot.key)
		}
	}
	slot.m = m
	slot.key = key
	slot.ref = ref
}
