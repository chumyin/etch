package uitest

import (
	"fmt"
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

func nodeFromAccess(an input.AccessNode, devInfo *ui.DevNodeInfo) Node {
	bounds := an.Bounds
	if devInfo != nil && devInfo.Bounds.W > 0 && devInfo.Bounds.H > 0 {
		bounds = devInfo.Bounds
	}
	n := Node{ID: an.ID, Role: an.Role, Label: an.Label, TestID: an.TestID, Value: an.Value, Bounds: bounds, States: an.States, Actions: an.Actions}
	if devInfo != nil {
		n.Key, n.Text, n.Focused = ui.NodeKey(devInfo.Key), devInfo.Text, devInfo.Focused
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
	return Node{ID: uint64(d.ID), Key: ui.NodeKey(d.Key), Role: d.Role, Label: d.Label, TestID: d.TestID, Value: d.Value, Bounds: d.Bounds, States: states, Actions: d.Actions, Text: d.Text, Focused: d.Focused}
}

func firstNode(nodes []Node) (Node, bool) {
	if len(nodes) == 0 {
		return Node{}, false
	}
	return nodes[0], true
}

func (tv *TestView) FindByTestID(testID string) (Node, bool) {
	return firstNode(tv.FindAllByTestID(testID))
}

func (tv *TestView) QueryByTestID(testID string) (Node, bool) { return tv.FindByTestID(testID) }

func (tv *TestView) filterNodes(matchDev func(ui.DevNodeInfo, *input.AccessNode) bool, matchAx func(input.AccessNode) bool) []Node {
	snap, axMap, tree := tv.devSnapshotAndAccess()
	var out []Node
	seen := make(map[uint64]struct{}, len(snap))
	for i := range snap {
		info := snap[i]
		id := uint64(info.ID)
		if an, ok := axMap[id]; ok {
			if matchDev(info, &an) {
				di := info
				out = append(out, nodeFromAccess(an, &di))
			}
		} else if matchDev(info, nil) {
			out = append(out, nodeFromDev(info))
		}
		seen[id] = struct{}{}
	}
	if tree != nil && matchAx != nil {
		for _, an := range tree.Nodes {
			if _, ok := seen[an.ID]; !ok && matchAx(an) {
				out = append(out, nodeFromAccess(an, nil))
			}
		}
	}
	return out
}

func mustNode(t testing.TB, n Node, ok bool, what string, arg any) Node {
	t.Helper()
	if !ok {
		t.Fatalf("uitest: node %s %q not found", what, arg)
	}
	return n
}

// FindAllByTestID returns all nodes matching testID in deterministic tree order.
func (tv *TestView) FindAllByTestID(testID string) []Node {
	if tv == nil || testID == "" {
		return nil
	}
	return tv.filterNodes(
		func(d ui.DevNodeInfo, ax *input.AccessNode) bool { return (ax != nil && ax.TestID == testID) || ((ax == nil || ax.TestID == "") && d.TestID == testID) },
		func(ax input.AccessNode) bool { return ax.TestID == testID },
	)
}

// MustFindByTestID finds the node with testID or fails t immediately.
func (tv *TestView) MustFindByTestID(t testing.TB, testID string) Node {
	t.Helper()
	n, ok := tv.FindByTestID(testID)
	return mustNode(t, n, ok, "with TestID", testID)
}

func (tv *TestView) findRoles(role input.AccessRole, label string, single bool) []Node {
	if tv == nil {
		return nil
	}
	tree := tv.ensureAccessSynced()
	if tree == nil {
		return nil
	}
	snap, _, _ := tv.devSnapshotAndAccess()
	var out []Node
	for _, an := range tree.Nodes {
		if an.Role != role || (label != "" && an.Label != label) {
			continue
		}
		var di *ui.DevNodeInfo
		for j := range snap {
			if uint64(snap[j].ID) == an.ID {
				di = &snap[j]
				break
			}
		}
		out = append(out, nodeFromAccess(an, di))
		if single {
			return out
		}
	}
	return out
}

func (tv *TestView) FindByRole(role input.AccessRole, label string) (Node, bool) {
	return firstNode(tv.findRoles(role, label, true))
}
func (tv *TestView) QueryByRole(role input.AccessRole, label string) (Node, bool) {
	return tv.FindByRole(role, label)
}
func (tv *TestView) MustFindByRole(t testing.TB, role input.AccessRole, label string) Node {
	t.Helper()
	n, ok := tv.FindByRole(role, label)
	return mustNode(t, n, ok, fmt.Sprintf("with role %v label", role), label)
}
func (tv *TestView) FindAllByRole(role input.AccessRole) []Node { return tv.findRoles(role, "", false) }
func (tv *TestView) FindByText(substr string) (Node, bool)      { return firstNode(tv.FindAllByText(substr)) }
func (tv *TestView) QueryByLabel(label string) (Node, bool)     { return tv.FindByText(label) }
func (tv *TestView) MustFindByText(t testing.TB, substr string) Node {
	t.Helper()
	n, ok := tv.FindByText(substr)
	return mustNode(t, n, ok, "containing text", substr)
}

// FindAllByText returns all nodes in deterministic tree order matching substr.
func (tv *TestView) FindAllByText(substr string) []Node {
	if tv == nil || substr == "" {
		return nil
	}
	return tv.filterNodes(
		func(d ui.DevNodeInfo, ax *input.AccessNode) bool {
			return strings.Contains(d.Text, substr) ||
				strings.Contains(d.Label, substr) ||
				strings.Contains(d.Value, substr) ||
				(ax != nil && (strings.Contains(ax.Label, substr) || strings.Contains(ax.Value, substr)))
		},
		func(ax input.AccessNode) bool {
			return strings.Contains(ax.Label, substr) || strings.Contains(ax.Value, substr)
		},
	)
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

func (tv *TestView) TextInputState() input.TextInputState { if tv != nil && tv.Harness != nil { return tv.Harness.TextInputState() }; return input.TextInputState{} }
func (tv *TestView) Cursor() input.Cursor                  { if tv != nil && tv.Harness != nil { return tv.Harness.Cursor() }; return 0 }
func (tv *TestView) Definitions() []DefinitionRecord      { if tv != nil && tv.Harness != nil { return tv.Harness.Definitions() }; return nil }
func (tv *TestView) FramePending() bool                   { return tv != nil && tv.Harness != nil && tv.Harness.FramePending() }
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
func (tv *TestView) DevWarnings() []ui.DevWarning { if tv != nil && tv.View != nil { return tv.View.Dev().Diagnostics().Warnings }; return nil }
func (tv *TestView) AssertNoDevWarnings(t testing.TB) {
	t.Helper()
	if warns := tv.DevWarnings(); len(warns) > 0 {
		t.Fatalf("uitest.AssertNoDevWarnings: unexpected %d dev warning(s): %+v", len(warns), warns)
	}
}
