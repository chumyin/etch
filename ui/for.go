package ui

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

	for i := range items {
		item := items[i]
		nk := deriveComparableKey(parentScope, keyFn(item))
		id := v.reconcileChild(parentNode, nk, nodeScope)
		n := &v.nodes[id]

		scID := n.ownedScope
		if scID != 0 && int(scID) < len(v.scopes) && v.scopes[scID].alive {
			ss := &v.scopes[scID]
			if !ss.dirty && !force && contextsEqual(ss.inheritedCtx, ctxStack) {
				continue
			}
			if ss.fn == nil {
				itemCopy := item
				ss.fn = func(c *Ctx) {
					render(c, itemCopy)
				}
			}
			if !contextsEqual(ss.inheritedCtx, ctxStack) {
				ss.inheritedCtx = append(ss.inheritedCtx[:0], ctxStack...)
				ss.dirty = true
			}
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
		itemCopy := item
		ss.fn = func(c *Ctx) {
			render(c, itemCopy)
		}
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
