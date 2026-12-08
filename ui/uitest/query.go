package uitest

import (
	"strings"
	"testing"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
)

// Node is a snapshot handle to an element in the retained UI / accessibility tree.
type Node struct {
	ID      uint64
	Key     ui.NodeKey
	Role    input.AccessRole
	Label   string
	TestID  string
	Value   string
	Bounds  geom.RectF
	States  input.AccessStates
	Actions input.AccessActions
	Text    string
	Focused bool
}

// Center returns the logical DIP center coordinates of the node's bounds.
func (n Node) Center() (x, y float64) {
	return n.Bounds.X + n.Bounds.W*0.5, n.Bounds.Y + n.Bounds.H*0.5
}

func (n Node) IsFocused() bool  { return n.Focused }
func (n Node) IsDisabled() bool { return n.States&input.AccessDisabled != 0 }
func (n Node) IsSelected() bool { return n.States&input.AccessSelected != 0 }
func (n Node) IsChecked() bool  { return n.States&input.AccessChecked != 0 }
func (n Node) IsExpanded() bool { return n.States&input.AccessExpanded != 0 }

// DefinitionFont describes font metadata passed to ShowDefinition.
type DefinitionFont struct {
	Family string
	Size   float64
	Weight int
	Italic bool
}

// DefinitionRecord records a ShowDefinition invocation on the test surface.
type DefinitionRecord struct {
	Text string
	X, Y float64
	Font DefinitionFont
}

func (tv *TestView) accessEnabled() bool {
	return tv != nil && tv.View != nil && tv.View.Surface() != nil && tv.View.Surface().AccessibilityOn()
}

func (tv *TestView) ensureAccessSynced() *input.AccessTree {
	if tv == nil || tv.Harness == nil {
		return nil
	}
	if tv.View != nil && tv.View.Surface() != nil && !tv.View.Surface().AccessibilityOn() {
		tv.Harness.SetAccessibility(true)
		tv.StepFrame(0)
	}
	tree, _ := tv.Harness.AccessTree()
	return tree
}

func (tv *TestView) devSnapshotAndAccess() ([]ui.DevNodeInfo, map[uint64]input.AccessNode, *input.AccessTree) {
	if tv == nil || tv.View == nil {
		return nil, nil, nil
	}
	snap := tv.View.Dev().TreeSnapshot()
	var axMap map[uint64]input.AccessNode
	var tree *input.AccessTree
	if tv.accessEnabled() && tv.Harness != nil {
		tree, _ = tv.Harness.AccessTree()
		if tree != nil {
			axMap = make(map[uint64]input.AccessNode, len(tree.Nodes))
			for i := range tree.Nodes {
				axMap[tree.Nodes[i].ID] = tree.Nodes[i]
			}
		}
	}
	return snap, axMap, tree
}

func (tv *TestView) nodeMapByID() map[uint64]ui.DevNodeInfo {
	if tv == nil || tv.View == nil {
		return nil
	}
	snap := tv.View.Dev().TreeSnapshot()
	m := make(map[uint64]ui.DevNodeInfo, len(snap))
	for i := range snap {
		m[uint64(snap[i].ID)] = snap[i]
	}
	return m
}

func nodeFromAccess(an input.AccessNode, devInfo *ui.DevNodeInfo) Node {
	n := Node{
		ID:      an.ID,
		Role:    an.Role,
		Label:   an.Label,
		TestID:  an.TestID,
		Value:   an.Value,
		Bounds:  an.Bounds,
		States:  an.States,
		Actions: an.Actions,
	}
	if devInfo != nil {
		n.Key = ui.NodeKey(devInfo.Key)
		n.Text = devInfo.Text
		n.Focused = devInfo.Focused
		if n.TestID == "" {
			n.TestID = devInfo.TestID
		}
	}
	return n
}

func nodeFromDev(d ui.DevNodeInfo) Node {
	states := d.States
	if d.Disabled {
		states |= input.AccessDisabled
	}
	return Node{
		ID:      uint64(d.ID),
		Key:     ui.NodeKey(d.Key),
		Role:    d.Role,
		Label:   d.Label,
		TestID:  d.TestID,
		Value:   d.Value,
		Bounds:  d.Bounds,
		States:  states,
		Actions: d.Actions,
		Text:    d.Text,
		Focused: d.Focused,
	}
}

// FindByTestID locates the first node matching testID in deterministic DFS tree order
// without silently enabling accessibility mode. When AT is already enabled, virtual
// accessibility nodes are also searched.
func (tv *TestView) FindByTestID(testID string) (Node, bool) {
	if tv == nil || testID == "" {
		return Node{}, false
	}
	all := tv.FindAllByTestID(testID)
	if len(all) == 0 {
		return Node{}, false
	}
	return all[0], true
}

// QueryByTestID is an alias for FindByTestID.
func (tv *TestView) QueryByTestID(testID string) (Node, bool) { return tv.FindByTestID(testID) }

// FindAllByTestID returns all nodes matching testID in deterministic tree order.
func (tv *TestView) FindAllByTestID(testID string) []Node {
	if tv == nil || testID == "" {
		return nil
	}
	snap, axMap, tree := tv.devSnapshotAndAccess()
	var out []Node
	seen := make(map[uint64]struct{}, len(snap))
	for i := range snap {
		info := snap[i]
		id := uint64(info.ID)
		if an, ok := axMap[id]; ok {
			tid := an.TestID
			if tid == "" {
				tid = info.TestID
			}
			if tid == testID {
				di := info
				out = append(out, nodeFromAccess(an, &di))
			}
			seen[id] = struct{}{}
			continue
		}
		if info.TestID == testID {
			out = append(out, nodeFromDev(info))
		}
		seen[id] = struct{}{}
	}
	if tree != nil {
		for _, an := range tree.Nodes {
			if _, ok := seen[an.ID]; ok {
				continue
			}
			if an.TestID == testID {
				out = append(out, nodeFromAccess(an, nil))
			}
		}
	}
	return out
}

// MustFindByTestID finds the node with testID or fails t immediately.
func (tv *TestView) MustFindByTestID(t testing.TB, testID string) Node {
	t.Helper()
	n, ok := tv.FindByTestID(testID)
	if !ok {
		t.Fatalf("uitest: node with TestID %q not found", testID)
	}
	return n
}

// FindByRole locates the first accessibility node matching role (and non-empty label if given).
func (tv *TestView) FindByRole(role input.AccessRole, label string) (Node, bool) {
	if tv == nil {
		return Node{}, false
	}
	tree := tv.ensureAccessSynced()
	if tree == nil {
		return Node{}, false
	}
	devByID := tv.nodeMapByID()
	for _, an := range tree.Nodes {
		if an.Role != role {
			continue
		}
		if label != "" && an.Label != label {
			continue
		}
		var di *ui.DevNodeInfo
		if info, ok := devByID[an.ID]; ok {
			di = &info
		}
		return nodeFromAccess(an, di), true
	}
	return Node{}, false
}

// QueryByRole is an alias for FindByRole.
func (tv *TestView) QueryByRole(role input.AccessRole, label string) (Node, bool) {
	return tv.FindByRole(role, label)
}

// MustFindByRole finds the first accessibility node matching role (and optional label) or fails t.
func (tv *TestView) MustFindByRole(t testing.TB, role input.AccessRole, label string) Node {
	t.Helper()
	n, ok := tv.FindByRole(role, label)
	if !ok {
		t.Fatalf("uitest: node with role %v label %q not found", role, label)
	}
	return n
}

// FindAllByRole returns all accessibility nodes matching role in tree order.
func (tv *TestView) FindAllByRole(role input.AccessRole) []Node {
	if tv == nil {
		return nil
	}
	tree := tv.ensureAccessSynced()
	if tree == nil {
		return nil
	}
	devByID := tv.nodeMapByID()
	var out []Node
	for _, an := range tree.Nodes {
		if an.Role != role {
			continue
		}
		var di *ui.DevNodeInfo
		if info, ok := devByID[an.ID]; ok {
			di = &info
		}
		out = append(out, nodeFromAccess(an, di))
	}
	return out
}

// FindByText returns the first node in deterministic tree order whose label, value,
// or text contains substr, without silently enabling accessibility mode.
func (tv *TestView) FindByText(substr string) (Node, bool) {
	all := tv.FindAllByText(substr)
	if len(all) == 0 {
		return Node{}, false
	}
	return all[0], true
}

// QueryByLabel returns the first node matching label/text without enabling accessibility.
func (tv *TestView) QueryByLabel(label string) (Node, bool) {
	return tv.FindByText(label)
}

// MustFindByText finds the first node whose label, value, or text contains substr or fails t.
func (tv *TestView) MustFindByText(t testing.TB, substr string) Node {
	t.Helper()
	n, ok := tv.FindByText(substr)
	if !ok {
		t.Fatalf("uitest: node containing text %q not found", substr)
	}
	return n
}

// FindAllByText returns all nodes in deterministic tree order matching substr.
func (tv *TestView) FindAllByText(substr string) []Node {
	if tv == nil || substr == "" {
		return nil
	}
	snap, axMap, tree := tv.devSnapshotAndAccess()
	var out []Node
	seen := make(map[uint64]struct{}, len(snap))
	for i := range snap {
		info := snap[i]
		id := uint64(info.ID)
		if an, ok := axMap[id]; ok {
			if strings.Contains(an.Label, substr) || strings.Contains(an.Value, substr) ||
				strings.Contains(info.Text, substr) {
				di := info
				out = append(out, nodeFromAccess(an, &di))
			}
			seen[id] = struct{}{}
			continue
		}
		if strings.Contains(info.Text, substr) {
			out = append(out, nodeFromDev(info))
		}
		seen[id] = struct{}{}
	}
	if tree != nil {
		for _, an := range tree.Nodes {
			if _, ok := seen[an.ID]; ok {
				continue
			}
			if strings.Contains(an.Label, substr) || strings.Contains(an.Value, substr) {
				out = append(out, nodeFromAccess(an, nil))
			}
		}
	}
	return out
}

// FocusedNode returns the currently focused UI node, if any.
func (tv *TestView) FocusedNode() (Node, bool) {
	if tv == nil || tv.View == nil {
		return Node{}, false
	}
	snap, axMap, _ := tv.devSnapshotAndAccess()
	for i := range snap {
		if snap[i].Focused {
			if an, ok := axMap[uint64(snap[i].ID)]; ok {
				di := snap[i]
				return nodeFromAccess(an, &di), true
			}
			return nodeFromDev(snap[i]), true
		}
	}
	return Node{}, false
}

// TextInputState returns the current IME / text input state reported by the harness.
func (tv *TestView) TextInputState() input.TextInputState {
	if tv == nil || tv.Harness == nil {
		return input.TextInputState{}
	}
	return tv.Harness.TextInputState()
}

// Cursor returns the active pointer cursor shape reported by the harness.
func (tv *TestView) Cursor() input.Cursor {
	if tv == nil || tv.Harness == nil {
		return 0
	}
	return tv.Harness.Cursor()
}

// Definitions returns recorded ShowDefinition calls from the harness.
func (tv *TestView) Definitions() []DefinitionRecord {
	if tv == nil || tv.Harness == nil {
		return nil
	}
	return tv.Harness.Definitions()
}

// FramePending reports whether the surface has a queued frame, dirty state, or active motion.
func (tv *TestView) FramePending() bool {
	return tv != nil && tv.Harness != nil && tv.Harness.FramePending()
}

// AssertAuditParity fails t if incremental UI rendering diverges from a fresh rebuild beyond maxDelta.
func (tv *TestView) AssertAuditParity(t testing.TB, maxDelta ...int) {
	t.Helper()
	md := 0
	if len(maxDelta) > 0 && maxDelta[0] > 0 {
		md = maxDelta[0]
	}
	if err := tv.AuditParity(md); err != nil {
		t.Fatalf("uitest.AssertAuditParity: %v", err)
	}
}

// DevWarnings returns deduplicated dev-mode diagnostics captured on tv.View.
func (tv *TestView) DevWarnings() []ui.DevWarning {
	if tv == nil || tv.View == nil {
		return nil
	}
	return tv.View.Dev().Diagnostics().Warnings
}

// AssertNoDevWarnings fails t if any dev-mode warnings were emitted during the test.
func (tv *TestView) AssertNoDevWarnings(t testing.TB) {
	t.Helper()
	warns := tv.DevWarnings()
	if len(warns) > 0 {
		t.Fatalf("uitest.AssertNoDevWarnings: unexpected %d dev warning(s): %+v", len(warns), warns)
	}
}
