package showcase_test

import (
	"slices"
	"testing"
	"time"

	"github.com/ekesti/etch/examples/showcase"
	"github.com/ekesti/etch/kit/overlay"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/ui"
	"github.com/ekesti/etch/ui/uitest"
)

func TestShowcaseEndToEndAllPagesAndPatterns(t *testing.T) {
	t.Parallel()
	st := showcase.NewShowcaseState()
	var clipBuf string
	st.WriteClip = func(s string) { clipBuf = s }

	tv, err := uitest.NewTestView(func(c *ui.Ctx) {
		showcase.BuildShowcase(c, st)
	}, uitest.TestViewOptions{Width: 640, Height: 480, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.SetAccessibility(true)
	tv.StepFrame(0)
	tv.WaitTasks(t, 2*time.Second)
	tv.StepFrame(0)

	// 1. Overview page: AsyncImage loaded, Theme switch updates Context tokens, Selectable copies, Pan card uses 0 Go rebuilds.
	tv.ClickTestID(t, "theme-switch")
	tv.StepFrame(16 * time.Millisecond)
	if !st.DarkMode.Peek() || !st.Tokens.Peek().Dark {
		t.Fatal("expected dark mode Context tokens updated via theme switch")
	}

	selNode := tv.MustFindByTestID(t, "sel-copy")
	tv.DoubleClick(selNode)
	tv.PressKey(input.KeyA, input.ModSuper)
	tv.PressKey(input.KeyC, input.ModSuper)
	if st.CopiedText.Peek() != "Copyable build hash 9f8a2b" || clipBuf != "Copyable build hash 9f8a2b" {
		t.Fatalf("expected selectable copy 'Copyable build hash 9f8a2b', got state=%q clip=%q", st.CopiedText.Peek(), clipBuf)
	}

	card := tv.MustFindByTestID(t, "pan-card")
	baseBuilds := st.PanBuilds
	tv.Drag(card.Bounds.X+20, card.Bounds.Y+15, card.Bounds.X+100, card.Bounds.Y+15)
	if st.PanBuilds != baseBuilds {
		t.Fatalf("pan card SpringState caused unexpected rebuilds: %d -> %d", baseBuilds, st.PanBuilds)
	}

	// 2. Forms page: FormField label click focus + live Error alert + live Slider.
	tv.ClickTestID(t, "tab-Forms")
	tv.Settle(20)
	tv.ClickTestID(t, "validate-btn")
	tv.StepFrame(16 * time.Millisecond)
	tv.MustFindByTestID(t, "email-err")
	if len(tv.Alerts()) == 0 {
		t.Fatal("expected live error alert on FormField validation")
	}
	tv.MustFindByTestID(t, "vol-slider")

	// 3. Data page: Table keyboard resize (RoleSplitter) + VirtualList Alt+Down reorder.
	tv.ClickTestID(t, "tab-Data")
	tv.Settle(20)
	tv.FocusTestID(t, "tbl-resize-name")
	tv.PressKey(input.KeyRight)
	if st.TableState.ColWidths.Peek()[0] != 150 {
		t.Fatalf("expected Service column resized to 150, got %v", st.TableState.ColWidths.Peek()[0])
	}
	tv.FocusTestID(t, "task-vlist")
	tv.PressKey(input.KeyDown, input.ModAlt)
	if got := st.ListItems.Peek(); !slices.Equal(got, []string{"Task B", "Task A", "Task C", "Task D"}) {
		t.Fatalf("expected Alt+ArrowDown reorder in showcase VirtualList, got %v", got)
	}

	// 4. Overlays page: CommandPalette inline search + Dialog InitialFocus + modal-exempt Toast over Dialog.
	tv.ClickTestID(t, "tab-Overlays")
	tv.Settle(20)
	tv.ClickTestID(t, "palette")
	tv.TypeText("new")
	tv.PressKey(input.KeyEnter)
	if st.LastCommand.Peek() != "New File" {
		t.Fatalf("expected CommandPalette command 'New File', got %q", st.LastCommand.Peek())
	}

	tv.ClickTestID(t, "open-dlg-btn")
	tv.StepFrame(16 * time.Millisecond)
	confirm := tv.MustFindByTestID(t, "dlg-confirm")
	if fk, _ := tv.View.FocusedKey(); fk != confirm.Key {
		t.Fatalf("expected Dialog SetInitialFocus on Confirm (%v), got %v", confirm.Key, fk)
	}

	// Push toast while modal Dialog is open -> toast accessible & dismissable without closing Dialog.
	st.Toasts.Push(overlay.ToastSpec{Title: "Background done", Severity: overlay.ToastInfo})
	tv.StepFrame(16 * time.Millisecond)
	tv.ClickTestID(t, "ds-toast-dismiss")
	tv.StepFrame(16 * time.Millisecond)
	if !st.DialogOpen.Peek() || st.Toasts.Len() != 0 {
		t.Fatalf("expected modal-exempt toast dismissed cleanly while dialog stays open: dlg=%v toasts=%d", st.DialogOpen.Peek(), st.Toasts.Len())
	}

	// Close modal & switch away from Overview so AsyncImage unmounts cleanly with 0 leaked ImageCacheBytes.
	tv.Click(confirm)
	tv.Settle(20)
	if got := tv.Harness.Runtime.Images.UsedBytes(); got != 0 {
		t.Fatalf("expected 0 leaked ImageCacheBytes after AsyncImage unmounted, got %d", got)
	}
	tv.AssertNoDevWarnings(t)
}
