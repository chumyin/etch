package ui

// ExportTexture marks this node's subtree to also render into a persistent GPU
// export texture keyed by id while continuing to composite normally in the parent.
func (h Handle) ExportTexture(id uint16) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil && id != 0 {
		v := h.c.v
		cl := v.allocColdLayer(&v.nodes[h.id])
		cl.exportID = id
		cl.exportOnly = false
		v.markNodeDirty(h.id, nodeDirtyCommit)
	}
	return h
}

// ExportTextureOnly marks this node's subtree to render exclusively into a
// persistent GPU export texture keyed by id without compositing onto the main window.
func (h Handle) ExportTextureOnly(id uint16) Handle {
	if h.id != 0 && h.c != nil && h.c.v != nil && id != 0 {
		v := h.c.v
		cl := v.allocColdLayer(&v.nodes[h.id])
		cl.exportID = id
		cl.exportOnly = true
		v.markNodeDirty(h.id, nodeDirtyCommit)
	}
	return h
}
