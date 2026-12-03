package binding

import "github.com/ekesti/etch/rt/motion"

// ExprID is a generation-packed dense handle referencing a reactive DAG expression node in Table.
// Zero is unset/invalid.
type ExprID uint32

// ExprOp identifies the operation evaluated by an ExprID node.
type ExprOp uint8

const (
	// ExprConst evaluates to Spec.Const0.
	ExprConst ExprOp = iota
	// ExprMotion samples Spec.Motion from motion.Manager (0 when unset/nil).
	ExprMotion
	// ExprScalar reads Spec.Scalar from Table (0 when unset/dead).
	ExprScalar
	// ExprLook reads Spec.Channel weight from Spec.Look (0 when unset/dead/out-of-range).
	ExprLook
	// ExprAdd evaluates lhs + rhs (using A/B or Const0/Const1 when A or B is 0).
	ExprAdd
	// ExprSub evaluates lhs - rhs (using A/B or Const0/Const1 when A or B is 0).
	ExprSub
	// ExprMul evaluates lhs * rhs (using A/B or Const0/Const1 when A or B is 0).
	ExprMul
	// ExprClamp clamps A to [B|Const0, C|Const1].
	ExprClamp
	// ExprRemap linearly remaps A from [Const0..Const1] to [Const2..Const3] (unclamped; returns Const2 if Const0 == Const1).
	ExprRemap
	// ExprLerp linearly interpolates (A|Const0) -> (B|Const1) by (C|Const2).
	ExprLerp
	// ExprSmoothstep evaluates Hermite smoothstep of A across [B|Const0, C|Const1].
	ExprSmoothstep
	// ExprStep returns 1 when A >= (B|Const0), else 0.
	ExprStep
	// ExprMin evaluates min(lhs, rhs) (using A/B or Const0/Const1 when A or B is 0).
	ExprMin
	// ExprMax evaluates max(lhs, rhs) (using A/B or Const0/Const1 when A or B is 0).
	ExprMax
)

// ExprSpec declaratively describes a pointer-free expression node in Table's reactive DAG.
type ExprSpec struct {
	Op      ExprOp
	A, B, C ExprID
	Motion  motion.TrackID
	Scalar  ScalarID
	Look    LookID
	Channel LookChannel
	Const0  float32
	Const1  float32
	Const2  float32
	Const3  float32
}

// exprSlot is stored in a flat noscan slice (0 Go pointers).
type exprSlot struct {
	alive        bool
	dirty        bool
	forceDirty   bool
	active       bool
	inActiveList bool
	gen          uint32
	inDeg        uint32
	subEpoch     uint64
	evalEpoch    uint64
	value        float32
	spec         ExprSpec
	outExprHead  uint32
	outLinkHead  uint32
	outColorHead uint32
}

// exprEdge is an intrusive singly-linked edge pool entry (0 Go pointers / noscan).
type exprEdge struct {
	target uint32
	next   uint32
}

func makeExprID(idx, gen uint32) ExprID { return ExprID(packGenID(idx, gen)) }

func (t *Table) exprSlotFor(id ExprID) (uint32, *exprSlot) {
	if id == 0 || t == nil {
		return 0, nil
	}
	idx, gen := unpackGenID(uint32(id))
	if idx == 0 || int(idx) >= len(t.exprs) {
		return 0, nil
	}
	e := &t.exprs[idx]
	if !e.alive || e.gen != gen {
		return 0, nil
	}
	return idx, e
}

func (t *Table) exprValueAndActive(id ExprID) (float32, bool) {
	if _, e := t.exprSlotFor(id); e != nil {
		return e.value, e.active
	}
	return 0, false
}

func (t *Table) exprValueOrZero(id ExprID) float32 {
	if _, e := t.exprSlotFor(id); e != nil {
		return e.value
	}
	return 0
}

func (t *Table) addExprEdgeUnique(head *uint32, target uint32) {
	for cur := *head; cur != 0; cur = t.exprEdges[cur].next {
		if t.exprEdges[cur].target == target {
			return
		}
	}
	var edgeIdx uint32
	if n := len(t.freeExprEdges); n > 0 {
		edgeIdx = t.freeExprEdges[n-1]
		t.freeExprEdges = t.freeExprEdges[:n-1]
	} else {
		edgeIdx = uint32(len(t.exprEdges))
		t.exprEdges = append(t.exprEdges, exprEdge{})
	}
	t.exprEdges[edgeIdx] = exprEdge{target: target, next: *head}
	*head = edgeIdx
}

func (t *Table) removeExprEdge(head *uint32, target uint32) {
	prev := uint32(0)
	cur := *head
	for cur != 0 {
		nxt := t.exprEdges[cur].next
		if t.exprEdges[cur].target == target {
			if prev == 0 {
				*head = nxt
			} else {
				t.exprEdges[prev].next = nxt
			}
			t.exprEdges[cur] = exprEdge{}
			t.freeExprEdges = append(t.freeExprEdges, cur)
			return
		}
		prev = cur
		cur = nxt
	}
}

func (t *Table) freeExprEdgeList(head *uint32) {
	cur := *head
	*head = 0
	for cur != 0 {
		nxt := t.exprEdges[cur].next
		t.exprEdges[cur] = exprEdge{}
		t.freeExprEdges = append(t.freeExprEdges, cur)
		cur = nxt
	}
}

func (t *Table) attachExprDeps(idx uint32, spec ExprSpec) {
	for _, dep := range [3]ExprID{spec.A, spec.B, spec.C} {
		if depIdx, depSlot := t.exprSlotFor(dep); depSlot != nil && depIdx != idx {
			t.addExprEdgeUnique(&depSlot.outExprHead, idx)
		}
	}
	if spec.Op == ExprScalar && spec.Scalar != 0 {
		if _, sc := t.scalarSlotFor(spec.Scalar); sc != nil {
			t.addExprEdgeUnique(&sc.exprHead, idx)
		}
	}
	if spec.Op == ExprLook && spec.Look != 0 {
		if _, l := t.lookSlotFor(spec.Look); l != nil {
			t.addExprEdgeUnique(&l.exprHead, idx)
		}
	}
	if spec.Op == ExprMotion && spec.Motion.IsValid() {
		t.trackExprs = appendUniqueID(t.trackExprs, idx)
	}
}

func (t *Table) detachExprDeps(idx uint32, spec ExprSpec) {
	for _, dep := range [3]ExprID{spec.A, spec.B, spec.C} {
		if depIdx, depSlot := t.exprSlotFor(dep); depSlot != nil && depIdx != idx {
			t.removeExprEdge(&depSlot.outExprHead, idx)
		}
	}
	if spec.Op == ExprScalar && spec.Scalar != 0 {
		if _, sc := t.scalarSlotFor(spec.Scalar); sc != nil {
			t.removeExprEdge(&sc.exprHead, idx)
		}
	}
	if spec.Op == ExprLook && spec.Look != 0 {
		if _, l := t.lookSlotFor(spec.Look); l != nil {
			t.removeExprEdge(&l.exprHead, idx)
		}
	}
	if spec.Op == ExprMotion && spec.Motion.IsValid() {
		t.trackExprs = swapRemoveID(t.trackExprs, idx)
	}
}

func (t *Table) markExprDirty(idx uint32, force bool) {
	if idx == 0 || int(idx) >= len(t.exprs) {
		return
	}
	e := &t.exprs[idx]
	if !e.alive {
		return
	}
	if force {
		e.forceDirty = true
	}
	if !e.dirty {
		e.dirty = true
		t.dirtyExprs = append(t.dirtyExprs, idx)
	}
}

// AddExpr registers a reactive expression node in Table and returns its generation-checked ExprID.
func (t *Table) AddExpr(spec ExprSpec) ExprID {
	if t == nil {
		return 0
	}
	var idx uint32
	if n := len(t.freeExprs); n > 0 {
		idx = t.freeExprs[n-1]
		t.freeExprs = t.freeExprs[:n-1]
	} else {
		idx = uint32(len(t.exprs))
		t.exprs = append(t.exprs, exprSlot{})
	}
	gen := nextGen12(t.exprs[idx].gen)
	t.exprs[idx] = exprSlot{alive: true, gen: gen, spec: spec}
	t.attachExprDeps(idx, spec)
	val, act := t.evalExprSpec(spec, nil)
	t.exprs[idx].value = val
	t.exprs[idx].active = act
	t.markExprDirty(idx, true)
	return makeExprID(idx, gen)
}

// UpdateExpr updates id's ExprSpec in place, rewiring upstream dependencies while
// preserving slot identity, generation, and downstream Expr/Link/Color dependents.
func (t *Table) UpdateExpr(id ExprID, spec ExprSpec) bool {
	idx, e := t.exprSlotFor(id)
	if e == nil {
		return false
	}
	if e.spec == spec {
		return true
	}
	t.detachExprDeps(idx, e.spec)
	e.spec = spec
	t.attachExprDeps(idx, spec)
	val, act := t.evalExprSpec(spec, nil)
	e.value = val
	e.active = act
	t.markExprDirty(idx, true)
	return true
}

// RemoveExpr frees id, detaches its upstream dependencies, and marks surviving
// downstream Expr, Link, and ColorBinding dependents dirty.
func (t *Table) RemoveExpr(id ExprID) {
	idx, e := t.exprSlotFor(id)
	if e == nil {
		return
	}
	t.detachExprDeps(idx, e.spec)
	if e.inActiveList {
		t.activeExprs = swapRemoveID(t.activeExprs, idx)
	}
	for edge := e.outExprHead; edge != 0; {
		nxt := t.exprEdges[edge].next
		t.markExprDirty(t.exprEdges[edge].target, true)
		t.exprEdges[edge] = exprEdge{}
		t.freeExprEdges = append(t.freeExprEdges, edge)
		edge = nxt
	}
	for edge := e.outLinkHead; edge != 0; {
		nxt := t.exprEdges[edge].next
		t.markLinkDirty(LinkID(t.exprEdges[edge].target))
		t.exprEdges[edge] = exprEdge{}
		t.freeExprEdges = append(t.freeExprEdges, edge)
		edge = nxt
	}
	for edge := e.outColorHead; edge != 0; {
		nxt := t.exprEdges[edge].next
		t.markColorDirty(ColorBindingID(t.exprEdges[edge].target))
		t.exprEdges[edge] = exprEdge{}
		t.freeExprEdges = append(t.freeExprEdges, edge)
		edge = nxt
	}
	gen := e.gen
	*e = exprSlot{gen: gen}
	t.freeExprs = append(t.freeExprs, idx)
}

// ExprValue returns the current cached float32 value of id.
func (t *Table) ExprValue(id ExprID) (float32, bool) {
	if _, e := t.exprSlotFor(id); e != nil {
		return e.value, true
	}
	return 0, false
}

func (t *Table) exprOrConst(id ExprID, fallback float32) (float32, bool) {
	if id == 0 {
		return fallback, false
	}
	return t.exprValueAndActive(id)
}

func (t *Table) binaryExprOperands(spec ExprSpec) (float32, float32, bool) {
	if spec.A != 0 && spec.B != 0 {
		a, actA := t.exprValueAndActive(spec.A)
		b, actB := t.exprValueAndActive(spec.B)
		return a, b, actA || actB
	}
	if spec.A != 0 {
		a, actA := t.exprValueAndActive(spec.A)
		return a, spec.Const0, actA
	}
	if spec.B != 0 {
		b, actB := t.exprValueAndActive(spec.B)
		return spec.Const0, b, actB
	}
	return spec.Const0, spec.Const1, false
}

func (t *Table) evalExprSpec(spec ExprSpec, mot *motion.Manager) (float32, bool) {
	switch spec.Op {
	case ExprConst:
		return spec.Const0, false
	case ExprMotion:
		if mot == nil || !spec.Motion.IsValid() {
			return 0, false
		}
		v, _ := mot.Value(spec.Motion)
		return v, mot.IsActive(spec.Motion)
	case ExprScalar:
		if _, s := t.scalarSlotFor(spec.Scalar); s != nil {
			return s.value, s.active
		}
		return 0, false
	case ExprLook:
		if _, l := t.lookSlotFor(spec.Look); l != nil {
			var v float32
			if int(spec.Channel) < len(l.weights) {
				v = l.weights[spec.Channel]
			}
			return v, l.active
		}
		return 0, false
	case ExprAdd:
		a, b, act := t.binaryExprOperands(spec)
		return a + b, act
	case ExprSub:
		a, b, act := t.binaryExprOperands(spec)
		return a - b, act
	case ExprMul:
		a, b, act := t.binaryExprOperands(spec)
		return a * b, act
	case ExprMin:
		a, b, act := t.binaryExprOperands(spec)
		if b < a {
			return b, act
		}
		return a, act
	case ExprMax:
		a, b, act := t.binaryExprOperands(spec)
		if b > a {
			return b, act
		}
		return a, act
	case ExprClamp:
		x, act := t.exprValueAndActive(spec.A)
		lo, loAct := t.exprOrConst(spec.B, spec.Const0)
		hi, hiAct := t.exprOrConst(spec.C, spec.Const1)
		act = act || loAct || hiAct
		if lo > hi {
			lo, hi = hi, lo
		}
		if !(x >= lo) {
			return lo, act
		}
		if x > hi {
			return hi, act
		}
		return x, act
	case ExprRemap:
		x, act := t.exprValueAndActive(spec.A)
		inMin, inMax := spec.Const0, spec.Const1
		outMin, outMax := spec.Const2, spec.Const3
		span := inMax - inMin
		if span == 0 {
			return outMin, act
		}
		return outMin + (outMax-outMin)*((x-inMin)/span), act
	case ExprLerp:
		a, aAct := t.exprOrConst(spec.A, spec.Const0)
		b, bAct := t.exprOrConst(spec.B, spec.Const1)
		u, uAct := t.exprOrConst(spec.C, spec.Const2)
		return a + (b-a)*u, aAct || bAct || uAct
	case ExprSmoothstep:
		x, act := t.exprValueAndActive(spec.A)
		edge0, act0 := t.exprOrConst(spec.B, spec.Const0)
		edge1, act1 := t.exprOrConst(spec.C, spec.Const1)
		act = act || act0 || act1
		span := edge1 - edge0
		if span == 0 {
			if x >= edge1 {
				return 1, act
			}
			return 0, act
		}
		u := clamp01f((x - edge0) / span)
		return u * u * (3 - 2*u), act
	case ExprStep:
		x, act := t.exprValueAndActive(spec.A)
		edge, actE := t.exprOrConst(spec.B, spec.Const0)
		act = act || actE
		if x >= edge {
			return 1, act
		}
		return 0, act
	default:
		return 0, false
	}
}

func (t *Table) flushActiveExprs(mot *motion.Manager) {
	for i := 0; i < len(t.activeExprs); {
		idx := t.activeExprs[i]
		e := &t.exprs[idx]
		if !e.alive || e.spec.Op != ExprMotion || !e.spec.Motion.IsValid() {
			e.inActiveList = false
			t.activeExprs = swapRemoveAt(t.activeExprs, i)
			continue
		}
		nowActive := false
		var v float32
		var ok bool
		if mot != nil {
			nowActive = mot.IsActive(e.spec.Motion)
			v, ok = mot.Value(e.spec.Motion)
		}
		if e.active != nowActive || (ok && v != e.value) {
			t.markExprDirty(idx, false)
		}
		if !nowActive && !e.dirty {
			e.inActiveList = false
			t.activeExprs = swapRemoveAt(t.activeExprs, i)
			continue
		}
		i++
	}
}

func (t *Table) evalExprNode(u uint32, mot *motion.Manager) {
	ue := &t.exprs[u]
	ue.evalEpoch = t.flushEpoch
	oldVal := ue.value
	oldActive := ue.active
	forced := ue.forceDirty
	ue.forceDirty = false

	newVal, newActive := t.evalExprSpec(ue.spec, mot)
	ue.value = newVal
	ue.active = newActive
	if newActive && ue.spec.Op == ExprMotion && ue.spec.Motion.IsValid() && !ue.inActiveList {
		ue.inActiveList = true
		t.activeExprs = append(t.activeExprs, u)
	}

	valChanged := newVal != oldVal
	activeChanged := newActive != oldActive
	propagated := valChanged || activeChanged || forced

	for edge := ue.outExprHead; edge != 0; edge = t.exprEdges[edge].next {
		v := t.exprEdges[edge].target
		if int(v) >= len(t.exprs) {
			continue
		}
		ve := &t.exprs[v]
		if !ve.alive || ve.subEpoch != t.flushEpoch || ve.evalEpoch == t.flushEpoch {
			continue
		}
		if ve.inDeg > 0 {
			ve.inDeg--
		}
		if ve.inDeg == 0 {
			t.exprQueue = append(t.exprQueue, v)
		}
	}

	if propagated {
		for edge := ue.outLinkHead; edge != 0; edge = t.exprEdges[edge].next {
			t.markLinkDirty(LinkID(t.exprEdges[edge].target))
		}
	}
	if valChanged || forced {
		for edge := ue.outColorHead; edge != 0; edge = t.exprEdges[edge].next {
			t.markColorDirty(ColorBindingID(t.exprEdges[edge].target))
		}
	}
}

func (t *Table) drainExprQueue(mot *motion.Manager) {
	for head := 0; head < len(t.exprQueue); head++ {
		u := t.exprQueue[head]
		if t.exprs[u].evalEpoch != t.flushEpoch && t.exprs[u].alive {
			t.evalExprNode(u, mot)
		}
	}
	t.exprQueue = t.exprQueue[:0]
}

func (t *Table) flushExprs(mot *motion.Manager) {
	if len(t.dirtyExprs) == 0 {
		return
	}

	sub := t.evalExprSubgraph[:0]
	t.exprQueue = t.exprQueue[:0]

	// Pass 1: Collect reachable dirty subgraph via BFS and count subgraph in-degrees.
	for _, root := range t.dirtyExprs {
		if int(root) >= len(t.exprs) {
			continue
		}
		e := &t.exprs[root]
		e.dirty = false
		if !e.alive || e.subEpoch == t.flushEpoch {
			continue
		}
		e.subEpoch = t.flushEpoch
		e.inDeg = 0
		sub = append(sub, root)
		t.exprQueue = append(t.exprQueue, root)
	}
	t.dirtyExprs = t.dirtyExprs[:0]

	for head := 0; head < len(t.exprQueue); head++ {
		u := t.exprQueue[head]
		for edge := t.exprs[u].outExprHead; edge != 0; edge = t.exprEdges[edge].next {
			v := t.exprEdges[edge].target
			if int(v) >= len(t.exprs) || !t.exprs[v].alive {
				continue
			}
			ve := &t.exprs[v]
			if ve.subEpoch != t.flushEpoch {
				ve.subEpoch = t.flushEpoch
				ve.inDeg = 1
				sub = append(sub, v)
				t.exprQueue = append(t.exprQueue, v)
			} else {
				ve.inDeg++
			}
		}
	}

	// Pass 2: Evaluate in Kahn topological order, breaking cycles safely if any remain.
	t.exprQueue = t.exprQueue[:0]
	for _, idx := range sub {
		if t.exprs[idx].inDeg == 0 {
			t.exprQueue = append(t.exprQueue, idx)
		}
	}
	t.drainExprQueue(mot)

	for _, idx := range sub {
		if t.exprs[idx].evalEpoch != t.flushEpoch && t.exprs[idx].alive {
			t.evalExprNode(idx, mot)
			t.drainExprQueue(mot)
		}
	}

	t.evalExprSubgraph = sub[:0]
}
