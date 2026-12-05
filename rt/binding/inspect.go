package binding

import "math/bits"

// TableStats summarizes live binding populations, active animation/link lists,
// and non-destructively sampled dirty ScopeIDs for L1 diagnostics.
type TableStats struct {
	Epoch             uint64   `json:"epoch"`
	Tokens            int      `json:"tokens"`
	Looks             int      `json:"looks"`
	ActiveLooks       int      `json:"active_looks"`
	Scalars           int      `json:"scalars"`
	ActiveScalars     int      `json:"active_scalars"`
	Exprs             int      `json:"exprs"`
	ActiveExprs       int      `json:"active_exprs"`
	Colors            int      `json:"colors"`
	Brushes           int      `json:"brushes"`
	Layers            int      `json:"layers"`
	Links             int      `json:"links"`
	ActiveLinks       int      `json:"active_links"`
	PendingScopeCount int      `json:"pending_scope_count"`
	PendingScopeIDs   []uint32 `json:"pending_scope_ids,omitempty"`
}

// Snapshot inspects live binding counts and non-destructively enumerates dirty
// ScopeIDs from t.Scopes.bits (preserving all dirty bits). When maxDirtyScopes > 0,
// PendingScopeIDs is capped at maxDirtyScopes while PendingScopeCount reports the full count.
func (t *Table) Snapshot(maxDirtyScopes int) TableStats {
	if t == nil {
		return TableStats{}
	}
	stats := TableStats{
		Epoch:         t.epoch,
		Tokens:        max(len(t.tokens)-1-len(t.freeTokens), 0),
		Looks:         max(len(t.looks)-1-len(t.freeLooks), 0),
		ActiveLooks:   len(t.activeLooks),
		Scalars:       max(len(t.scalars)-1-len(t.freeScalars), 0),
		ActiveScalars: len(t.activeScalars),
		Exprs:         max(len(t.exprs)-1-len(t.freeExprs), 0),
		ActiveExprs:   len(t.activeExprs),
		Colors:        max(len(t.colors)-1-len(t.freeColors), 0),
		Brushes:       max(len(t.brushes)-1-len(t.freeBrushes), 0),
		Layers:        max(len(t.layers)-1-len(t.freeLayers), 0),
		Links:         max(len(t.links)-1-len(t.freeLinks), 0),
		ActiveLinks:   len(t.activeLinks),
	}

	for wi, w := range t.Scopes.bits {
		if w == 0 {
			continue
		}
		stats.PendingScopeCount += bits.OnesCount64(w)
		if maxDirtyScopes > 0 && len(stats.PendingScopeIDs) >= maxDirtyScopes {
			continue
		}
		base := uint32(wi) << 6
		rem := w
		for rem != 0 {
			if maxDirtyScopes > 0 && len(stats.PendingScopeIDs) >= maxDirtyScopes {
				break
			}
			b := bits.TrailingZeros64(rem)
			stats.PendingScopeIDs = append(stats.PendingScopeIDs, base+uint32(b))
			rem &= rem - 1
		}
	}
	return stats
}
