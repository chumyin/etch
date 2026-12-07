package ui

type forItemBox[T any] struct {
	item T
}

// For renders each item in items inside its own keyed retained Scope, preserving
// clean item subtrees across reorders, insertions, and filtering without re-executing
// render. Per-item reactive updates should flow through State[T] or Context[T].
func For[T any, K comparable](c *Ctx, items []T, keyFn func(T) K, render func(*Ctx, T)) {
	if c == nil || c.v == nil || keyFn == nil || render == nil {
		return
	}
	c.hasNextKey = false
	v := c.v
	parentNode := c.curParent
	parentScope := c.curScope
	ctxStack := c.ctxStack
	force := c.forceRebuild
	var forRun func(*Ctx, any)
	getForRun := func() func(*Ctx, any) {
		if forRun == nil {
			forRun = func(c *Ctx, box any) {
				render(c, box.(*forItemBox[T]).item)
			}
		}
		return forRun
	}
	var boxSlab []forItemBox[T]
	allocBox := func(rem int, item T) *forItemBox[T] {
		if len(boxSlab) == 0 {
			n := min(rem, 256)
			if n < 1 {
				n = 1
			}
			boxSlab = make([]forItemBox[T], n)
		}
		b := &boxSlab[0]
		boxSlab = boxSlab[1:]
		b.item = item
		return b
	}

	if nItems := len(items); nItems >= 32 && parentNode != 0 && v.nodes[parentNode].firstChild == 0 {
		if need := nItems - len(v.freeScopes); need > cap(v.scopes)-len(v.scopes) {
			v.scopes = growSlab(v.scopes, len(v.scopes)+need)
		}
		if need := nItems - len(v.freeNodes); need > cap(v.nodes)-len(v.nodes) {
			v.nodes = growSlab(v.nodes, len(v.nodes)+need)
		}
	}

	var pathHash uint64
	if len(c.buildFrames) > 0 {
		pathHash = c.buildFrames[len(c.buildFrames)-1].pathHash
	}
	if pathHash == 0 {
		pathHash = uint64(parentScope)
	}
	for i := range items {
		item := items[i]
		nk := derivePathComparableKey(pathHash, keyFn(item))
		id, _ := v.reconcileChild(parentNode, nk, nodeScope)
		n := &v.nodes[id]

		scID := n.ownedScope
		if scID != 0 && int(scID) < len(v.scopes) && v.scopes[scID].alive {
			ss := &v.scopes[scID]
			box, ok := ss.forBox.(*forItemBox[T])
			if !ok {
				box = allocBox(len(items)-i, item)
				ss.forBox = box
				ss.forRun = nil
				ss.fn = nil
			} else {
				box.item = item
			}
			if !ss.dirty && !force && !contextsChangedForScope(ss, ctxStack) {
				if len(ss.inheritedCtx) > 0 || len(ctxStack) > 0 {
					ss.inheritedCtx = append(ss.inheritedCtx[:0], ctxStack...)
				}
				continue
			}
			ss.forRun = getForRun()
			ss.fn = nil
			if contextsChangedForScope(ss, ctxStack) {
				ss.dirty = true
			}
			ss.inheritedCtx = append(ss.inheritedCtx[:0], ctxStack...)
			v.runScopeBuild(c, scID, false)
			continue
		}

		scID = v.allocScope()
		n.ownedScope = scID
		ss := &v.scopes[scID]
		ss.alive = true
		ss.dirty = true
		ss.node = id
		ss.parent = parentScope
		if int(parentScope) < len(v.scopes) {
			ss.depth = v.scopes[parentScope].depth + 1
		}
		ss.key = nk
		if len(ctxStack) > 0 {
			ss.inheritedCtx = append(ss.inheritedCtx[:0], ctxStack...)
		}
		box := allocBox(len(items)-i, item)
		ss.forBox = box
		ss.forRun = getForRun()
		ss.fn = nil
		v.runScopeBuild(c, scID, false)
	}
}

func deriveComparableKey[K comparable](scope ScopeID, key K) NodeKey {
	switch p := any(&key).(type) {
	case *int:
		return deriveIntKey(scope, *p)
	case *string:
		return deriveStrKey(scope, *p)
	case *uint64:
		return deriveU64Key(scope, *p)
	case *int64:
		return deriveNodeKey(scope, *p, 0)
	case *uint32:
		return deriveNodeKey(scope, *p, 0)
	case *int32:
		return deriveNodeKey(scope, *p, 0)
	case *uint:
		return deriveNodeKey(scope, *p, 0)
	case *uintptr:
		return deriveNodeKey(scope, *p, 0)
	case *NodeKey:
		return deriveNodeKey(scope, *p, 0)
	default:
		return deriveNodeKey(scope, key, 0)
	}
}
