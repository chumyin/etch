package nav_test

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/kit/nav"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

// navItem is deliberately non-comparable (slice field) to exercise ItemKey.
type navItem struct {
	ID   string
	Tags []string
}

func navItems() []navItem {
	return []navItem{
		{ID: "a", Tags: []string{"x"}},
		{ID: "b", Tags: []string{"y"}},
		{ID: "c", Tags: []string{"z"}},
	}
}

func navItemKey(it navItem) string { return it.ID }

func clickAt(tv *uitest.TestView, x, y float64) {
	tv.SendEvent(uitest.Event{Kind: uitest.PointerMove, X: x, Y: y})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerDown, X: x, Y: y, Clicks: 1})
	tv.SendEvent(uitest.Event{Kind: uitest.PointerUp, X: x, Y: y})
	tv.StepFrame(16 * time.Millisecond)
}

func TestTabsNonComparableItemKeySwitching(t *testing.T) {
	t.Parallel()
	items := navItems()
	// Distinct copy (different Tags backing array) must still match by key.
	active := ui.NewState(navItem{ID: "b", Tags: []string{"other"}})
	var selected [3]bool
	var shownPanel string
	var changes []string

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(300), ui.Px(120)).Body(func() {
			nav.Tabs(c, active, items, func(c *ui.Ctx, api nav.TabsAPI[navItem]) {
				api.TabList(c, func(renderTabs func(func(*ui.Ctx, ui.Handle, navItem, nav.TabState))) {
					renderTabs(func(c *ui.Ctx, h ui.Handle, _ navItem, st nav.TabState) {
						selected[st.Index] = st.Selected
						h.Size(ui.Px(80), ui.Px(32))
					})
				}).Size(ui.Fill, ui.Px(32))
				for _, it := range items {
					api.Panel(c, it, func(c *ui.Ctx, h ui.Handle, st nav.TabPanelState) {
						if st.Shown {
							shownPanel = it.ID
						}
					})
				}
			}, nav.TabsOpts[navItem]{
				ItemKey:   navItemKey,
				ItemLabel: navItemKey,
				OnChange:  func(it navItem) { changes = append(changes, it.ID) },
			})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 120, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if selected != [3]bool{false, true, false} || shownPanel != "b" {
		t.Fatalf("initial: selected=%v shown=%q, want b", selected, shownPanel)
	}

	clickAt(tv, 2*80+40, 16)
	if got := active.Peek().ID; got != "c" {
		t.Fatalf("after click active=%q, want c", got)
	}
	if selected != [3]bool{false, false, true} || shownPanel != "c" {
		t.Fatalf("after click: selected=%v shown=%q, want c", selected, shownPanel)
	}

	// Re-clicking the active tab must not fire OnChange (key equality).
	clickAt(tv, 2*80+40, 16)
	clickAt(tv, 40, 16)
	if strings.Join(changes, ",") != "c,a" {
		t.Fatalf("changes=%v, want [c a]", changes)
	}
}

func TestSegmentedNonComparableItemKeySwitching(t *testing.T) {
	t.Parallel()
	items := navItems()
	active := ui.NewState(navItem{ID: "a"})
	var selected [3]bool
	var lastParts nav.SegmentedParts[navItem]
	var changes []string

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		ui.Col(c).Size(ui.Px(300), ui.Px(40)).Body(func() {
			nav.Segmented(c, active, items, func(c *ui.Ctx, parts nav.SegmentedParts[navItem]) {
				lastParts = parts
				parts.Indicator()
				parts.RenderItems(func(c *ui.Ctx, h ui.Handle, _ navItem, st nav.SegmentedItemState) {
					selected[st.Index] = st.Selected
					h.Size(ui.Px(60), ui.Px(28))
				})
			}, nav.SegmentedOpts[navItem]{
				ItemKey:  navItemKey,
				OnChange: func(it navItem) { changes = append(changes, it.ID) },
			})
		})
	}, uitest.TestViewOptions{Width: 300, Height: 40, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	if selected != [3]bool{true, false, false} {
		t.Fatalf("initial selected=%v, want a", selected)
	}
	clickAt(tv, 60+30, 14)
	if got := active.Peek().ID; got != "b" {
		t.Fatalf("after click active=%q, want b", got)
	}
	for i := 0; i < 60; i++ {
		tv.StepFrame(16 * time.Millisecond)
	}
	if selected != [3]bool{false, true, false} || lastParts.Active.ID != "b" {
		t.Fatalf("after click selected=%v active=%q, want b", selected, lastParts.Active.ID)
	}
	if !lastParts.HasIndicator || lastParts.IndicatorW != 60 {
		t.Fatalf("indicator = has:%v w:%.2f, want w=60", lastParts.HasIndicator, lastParts.IndicatorW)
	}
	clickAt(tv, 60+30, 14)
	if strings.Join(changes, ",") != "b" {
		t.Fatalf("changes=%v, want [b]", changes)
	}
}

func TestSegmentedIndicatorIsLazy(t *testing.T) {
	t.Parallel()
	items := []string{"a", "b"}
	active := ui.NewState("a")
	var rootKey ui.NodeKey
	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		nav.Segmented(c, active, items, func(c *ui.Ctx, parts nav.SegmentedParts[string]) {
			rootKey = parts.Root.Key()
			parts.RenderItems(func(c *ui.Ctx, h ui.Handle, _ string, _ nav.SegmentedItemState) {
				h.Size(ui.Px(40), ui.Px(20))
			})
		})
	}, uitest.TestViewOptions{Width: 200, Height: 40, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
	if rootKey == 0 {
		t.Fatal("expected root key")
	}
	if n := countChildren(tv, rootKey); n != len(items) {
		t.Fatalf("root children = %d, want %d (indicator must not be built unless requested)", n, len(items))
	}
}

func expectNotComparablePanic(t *testing.T, want string, build func(c *ui.Ctx)) {
	t.Helper()
	defer func() {
		r := recover()
		if r == nil {
			t.Fatalf("expected panic containing %q", want)
		}
		if msg := fmt.Sprint(r); !strings.Contains(msg, want) {
			t.Fatalf("panic = %q, want substring %q", msg, want)
		}
	}()
	tv, err := uitest.NewTestView(build, uitest.TestViewOptions{Width: 200, Height: 40, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)
}

func TestTabsNonComparableWithoutItemKeyPanics(t *testing.T) {
	t.Parallel()
	items := navItems()
	active := ui.NewState(items[0])
	expectNotComparablePanic(t, "nav.Tabs: T=nav_test.navItem is not comparable; set TabsOpts.ItemKey", func(c *ui.Ctx) {
		nav.Tabs(c, active, items, func(c *ui.Ctx, api nav.TabsAPI[navItem]) {})
	})
}

func TestSegmentedNonComparableWithoutItemKeyPanics(t *testing.T) {
	t.Parallel()
	items := navItems()
	active := ui.NewState(items[0])
	expectNotComparablePanic(t, "nav.Segmented: T=nav_test.navItem is not comparable; set SegmentedOpts.ItemKey", func(c *ui.Ctx) {
		nav.Segmented(c, active, items, func(c *ui.Ctx, parts nav.SegmentedParts[navItem]) {})
	})
}

func countChildren(tv *uitest.TestView, key ui.NodeKey) int {
	snap := tv.View().Dev().TreeSnapshot()
	var id ui.NodeID
	found := false
	for _, n := range snap {
		if n.Key == uint64(key) {
			id, found = n.ID, true
			break
		}
	}
	if !found {
		return -1
	}
	count := 0
	for _, n := range snap {
		if n.Parent == id {
			count++
		}
	}
	return count
}
