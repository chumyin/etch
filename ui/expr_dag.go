package ui

import (
	"math"
	"unsafe"

	"github.com/ekesti/etch/rt/binding"
)

const maxFloatExprDepth = 16

func (v *View) floatUsesExpr(f Float) bool {
	if f.handle == 0 || v == nil {
		return false
	}
	fe, ok := v.ctx.floatExprAt(f.handle)
	if !ok {
		return false
	}
	switch fe.kind {
	case floatExprScrollX, floatExprScrollProgressX, floatExprScrollY, floatExprScrollProgressY, floatExprLook, floatExprOp:
		return true
	}
	return false
}

func (v *View) hashFloatExpr(f Float) uint64 {
	return v.hashFloatExprDepth(f.handle, 0)
}

func (v *View) hashFloatExprDepth(handle uint32, depth int) uint64 {
	if handle == 0 || depth >= maxFloatExprDepth {
		return 0
	}
	fe, ok := v.ctx.floatExprAt(handle)
	if !ok {
		return 0
	}
	h := fnvOffset64
	h = fnvMixU32(h, uint32(fe.kind))
	switch fe.kind {
	case floatExprConst:
		h = fnvMixU32(h, math.Float32bits(fe.val))
	case floatExprState:
		h = fnvMixU64(h, uint64(uintptr(unsafe.Pointer(fe.state))))
	case floatExprTrack:
		h = fnvMixU64(h, uint64(fe.track.Slot)|(uint64(fe.track.Gen)<<32)|(uint64(fe.track.Kind)<<48))
	case floatExprLerp:
		h = fnvMixU32(h, uint32(fe.tKind))
		h = fnvMixU64(h, uint64(uintptr(unsafe.Pointer(fe.tSt))))
		h = fnvMixU64(h, uint64(fe.tTrk.Slot)|(uint64(fe.tTrk.Gen)<<32)|(uint64(fe.tTrk.Kind)<<48))
		h = fnvMixU32(h, math.Float32bits(fe.a))
		h = fnvMixU32(h, math.Float32bits(fe.b))
	case floatExprScrollX:
		h = fnvMixU64(h, uint64(uintptr(unsafe.Pointer(fe.scroll))))
		if fe.scroll != nil {
			fe.scroll.mu.Lock()
			h = fnvMixU32(h, uint32(fe.scroll.offsetXExpr))
			fe.scroll.mu.Unlock()
		}
	case floatExprScrollProgressX:
		h = fnvMixU64(h, uint64(uintptr(unsafe.Pointer(fe.scroll))))
		if fe.scroll != nil {
			fe.scroll.mu.Lock()
			h = fnvMixU32(h, uint32(fe.scroll.progressXExpr))
			fe.scroll.mu.Unlock()
		}
	case floatExprScrollY:
		h = fnvMixU64(h, uint64(uintptr(unsafe.Pointer(fe.scroll))))
		if fe.scroll != nil {
			fe.scroll.mu.Lock()
			h = fnvMixU32(h, uint32(fe.scroll.offsetYExpr))
			fe.scroll.mu.Unlock()
		}
	case floatExprScrollProgressY:
		h = fnvMixU64(h, uint64(uintptr(unsafe.Pointer(fe.scroll))))
		if fe.scroll != nil {
			fe.scroll.mu.Lock()
			h = fnvMixU32(h, uint32(fe.scroll.progressYExpr))
			fe.scroll.mu.Unlock()
		}
	case floatExprLook:
		h = fnvMixU32(h, uint32(fe.look))
		h = fnvMixU32(h, uint32(fe.lookCh))
	case floatExprOp:
		h = fnvMixU32(h, uint32(fe.op))
		h = fnvMixU32(h, math.Float32bits(fe.c0))
		h = fnvMixU32(h, math.Float32bits(fe.c1))
		h = fnvMixU32(h, math.Float32bits(fe.c2))
		h = fnvMixU32(h, math.Float32bits(fe.c3))
		h = fnvMixU64(h, v.hashFloatExprDepth(fe.argA, depth+1))
		h = fnvMixU64(h, v.hashFloatExprDepth(fe.argB, depth+1))
		h = fnvMixU64(h, v.hashFloatExprDepth(fe.argC, depth+1))
	}
	return h
}

func (v *View) compileFloatExpr(tbl *binding.Table, f Float, addExpr func(binding.ExprID), addScalar func(uint32)) binding.ExprID {
	if tbl == nil {
		return 0
	}
	if f.handle == 0 {
		id := tbl.AddExpr(binding.ExprSpec{Op: binding.ExprConst, Const0: f.val})
		if id != 0 && addExpr != nil {
			addExpr(id)
		}
		return id
	}
	return v.compileFloatHandle(tbl, f.handle, f.val, 0, addExpr, addScalar)
}

func (v *View) compileFloatHandle(tbl *binding.Table, handle uint32, fallback float32, depth int, addExpr func(binding.ExprID), addScalar func(uint32)) binding.ExprID {
	if handle == 0 {
		return 0
	}
	if depth >= maxFloatExprDepth {
		id := tbl.AddExpr(binding.ExprSpec{Op: binding.ExprConst, Const0: fallback})
		if id != 0 && addExpr != nil {
			addExpr(id)
		}
		return id
	}
	fe, ok := v.ctx.floatExprAt(handle)
	if !ok {
		return 0
	}
	recordExpr := func(spec binding.ExprSpec) binding.ExprID {
		id := tbl.AddExpr(spec)
		if id != 0 && addExpr != nil {
			addExpr(id)
		}
		return id
	}
	switch fe.kind {
	case floatExprConst:
		return recordExpr(binding.ExprSpec{Op: binding.ExprConst, Const0: fe.val})
	case floatExprState:
		if fe.state == nil {
			return recordExpr(binding.ExprSpec{Op: binding.ExprConst, Const0: fe.val})
		}
		slot, scID := v.acquireStateScalarSlot(fe.state)
		if slot != 0 && addScalar != nil {
			addScalar(slot)
		}
		return recordExpr(binding.ExprSpec{Op: binding.ExprScalar, Scalar: scID})
	case floatExprTrack:
		if !fe.track.IsValid() {
			return recordExpr(binding.ExprSpec{Op: binding.ExprConst, Const0: fe.val})
		}
		return recordExpr(binding.ExprSpec{Op: binding.ExprMotion, Motion: fe.track})
	case floatExprLerp:
		var tExpr binding.ExprID
		switch fe.tKind {
		case floatExprState:
			if fe.tSt != nil {
				slot, scID := v.acquireStateScalarSlot(fe.tSt)
				if slot != 0 && addScalar != nil {
					addScalar(slot)
				}
				tExpr = recordExpr(binding.ExprSpec{Op: binding.ExprScalar, Scalar: scID})
			}
		case floatExprTrack:
			if fe.tTrk.IsValid() {
				tExpr = recordExpr(binding.ExprSpec{Op: binding.ExprMotion, Motion: fe.tTrk})
			}
		}
		if tExpr == 0 {
			return recordExpr(binding.ExprSpec{Op: binding.ExprConst, Const0: fe.val})
		}
		return recordExpr(binding.ExprSpec{
			Op:     binding.ExprLerp,
			C:      tExpr,
			Const0: fe.a,
			Const1: fe.b,
		})
	case floatExprScrollX:
		if fe.scroll != nil {
			fe.scroll.mu.Lock()
			exprID := fe.scroll.offsetXExpr
			fe.scroll.mu.Unlock()
			if exprID != 0 {
				return exprID // Borrowed from coldScroll; owned & freed by Scroll node.
			}
		}
		return recordExpr(binding.ExprSpec{Op: binding.ExprConst, Const0: fe.val})
	case floatExprScrollProgressX:
		if fe.scroll != nil {
			fe.scroll.mu.Lock()
			exprID := fe.scroll.progressXExpr
			fe.scroll.mu.Unlock()
			if exprID != 0 {
				return exprID // Borrowed from coldScroll; owned & freed by Scroll node.
			}
		}
		return recordExpr(binding.ExprSpec{Op: binding.ExprConst, Const0: fe.val})
	case floatExprScrollY:
		if fe.scroll != nil {
			fe.scroll.mu.Lock()
			exprID := fe.scroll.offsetYExpr
			fe.scroll.mu.Unlock()
			if exprID != 0 {
				return exprID // Borrowed from coldScroll; owned & freed by Scroll node.
			}
		}
		return recordExpr(binding.ExprSpec{Op: binding.ExprConst, Const0: fe.val})
	case floatExprScrollProgressY:
		if fe.scroll != nil {
			fe.scroll.mu.Lock()
			exprID := fe.scroll.progressYExpr
			fe.scroll.mu.Unlock()
			if exprID != 0 {
				return exprID // Borrowed from coldScroll; owned & freed by Scroll node.
			}
		}
		return recordExpr(binding.ExprSpec{Op: binding.ExprConst, Const0: fe.val})
	case floatExprLook:
		return recordExpr(binding.ExprSpec{
			Op:      binding.ExprLook,
			Look:    fe.look,
			Channel: fe.lookCh,
		})
	case floatExprOp:
		aID := v.compileFloatHandle(tbl, fe.argA, fe.c0, depth+1, addExpr, addScalar)
		bID := v.compileFloatHandle(tbl, fe.argB, fe.c1, depth+1, addExpr, addScalar)
		cID := v.compileFloatHandle(tbl, fe.argC, fe.c2, depth+1, addExpr, addScalar)
		return recordExpr(binding.ExprSpec{
			Op:     fe.op,
			A:      aID,
			B:      bID,
			C:      cID,
			Const0: fe.c0,
			Const1: fe.c1,
			Const2: fe.c2,
			Const3: fe.c3,
		})
	default:
		return recordExpr(binding.ExprSpec{Op: binding.ExprConst, Const0: fe.val})
	}
}
