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
}

// Center returns the logical DIP center coordinates of the node's bounds.
func (n Node) Center() (x, y float64) {
	return n.Bounds.X + n.Bounds.W*0.5, n.Bounds.Y + n.Bounds.H*0.5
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
		if n.TestID == "" {
			n.TestID = devInfo.TestID
		}
		if n.Label == "" {
			n.Label = devInfo.Label
		}
	}
	return n
}

func nodeFromDev(d ui.DevNodeInfo) Node {
	return Node{
		ID:     uint64(d.ID),
		Key:    ui.NodeKey(d.Key),
		Label:  d.Label,
		TestID: d.TestID,
		Bounds: d.Bounds,
		Text:   d.Text,
	}
}

// FindByTestID locates the first node matching testID (checking the accessibility
// tree including virtualized children, then falling back to the UI dev snapshot).
func (tv *TestView) FindByTestID(testID string) (Node, bool) {
	if tv == nil || testID == "" {
		return Node{}, false
	}
	tree := tv.ensureAccessSynced()
	devByID := tv.nodeMapByID()
	if tree != nil {
		for _, an := range tree.Nodes {
			var di *ui.DevNodeInfo
			if info, ok := devByID[an.ID]; ok {
				di = &info
			}
			tid := an.TestID
			if tid == "" && di != nil {
				tid = di.TestID
			}
			if tid == testID {
				return nodeFromAccess(an, di), true
			}
		}
	}
	for _, info := range devByID {
		if info.TestID == testID {
			return nodeFromDev(info), true
		}
	}
	return Node{}, false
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

// FindByText returns the first node whose label, value, or text contains substr.
func (tv *TestView) FindByText(substr string) (Node, bool) {
	if tv == nil || substr == "" {
		return Node{}, false
	}
	tree := tv.ensureAccessSynced()
	devByID := tv.nodeMapByID()
	if tree != nil {
		for _, an := range tree.Nodes {
			var di *ui.DevNodeInfo
			if info, ok := devByID[an.ID]; ok {
				di = &info
			}
			if strings.Contains(an.Label, substr) || strings.Contains(an.Value, substr) ||
				(di != nil && (strings.Contains(di.Text, substr) || strings.Contains(di.Label, substr))) {
				return nodeFromAccess(an, di), true
			}
		}
	}
	if tv.View != nil {
		for _, info := range tv.View.Dev().TreeSnapshot() {
			if strings.Contains(info.Text, substr) || strings.Contains(info.Label, substr) {
				return nodeFromDev(info), true
			}
		}
	}
	return Node{}, false
}
