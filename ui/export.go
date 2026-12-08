package ui

// ExportTexture marks this node's subtree to render into a persistent GPU export
// texture keyed by id while continuing to composite normally in the parent.
// Pass true for offscreenOnly to avoid compositing onto the main window.
func (h Handle) ExportTexture(id uint16, offscreenOnly ...bool) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil && id != 0 {
		v := h.c.v
		cl := v.allocColdLayer(v.nodes.at(int(h.id)))
		cl.exportID = id
		cl.exportOnly = len(offscreenOnly) > 0 && offscreenOnly[0]
		v.markNodeDirty(h.id, nodeDirtyCommit)
	}
	return h
}
