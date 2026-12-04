//go:build windows && (amd64 || arm64)

package windows

import (
	"testing"

	"github.com/ekesti/etch/internal/os/driver"
)

// What the suggestions of a field complete (aria-autocomplete) is in its
// AriaProperties, as IAccessible2's object attribute says it, after the
// other states there; a field completing nothing has none.
func TestUIAAutoComplete(t *testing.T) {
	tree := newTestTree(t, false)
	tree.update(&driver.AccessTree{Nodes: []driver.AccessNode{
		{ID: 1, Parent: -1, Role: driver.RoleGroup, Label: "Form"},
		{ID: 2, Parent: 0, Role: driver.RoleComboBox, Label: "City", AutoComplete: driver.AutoCompleteList},
		{ID: 3, Parent: 0, Role: driver.RoleComboBox, Label: "Search", AutoComplete: driver.AutoCompleteBoth, States: driver.AccessBusy},
		{ID: 4, Parent: 0, Role: driver.RoleTextField, Label: "Word", AutoComplete: driver.AutoCompleteInline},
		{ID: 5, Parent: 0, Role: driver.RoleTextField, Label: "Note"},
	}})
	for id, want := range map[uint64]string{2: "autocomplete=list", 3: "busy=true;autocomplete=both", 4: "autocomplete=inline"} {
		var v variant
		if tree.nodes[id].property(uiaAriaPropertiesProperty, &v); v.VT != vtBSTR || bstrString(uintptr(v.Val)) != want {
			t.Errorf("node %d's AriaProperties %+v, want %q", id, v, want)
		}
	}
	var v variant
	if tree.nodes[5].property(uiaAriaPropertiesProperty, &v); v.VT == vtBSTR && bstrString(uintptr(v.Val)) != "" {
		t.Errorf("Note's AriaProperties %q, want none", bstrString(uintptr(v.Val)))
	}
}
