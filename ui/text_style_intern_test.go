package ui

import (
	"fmt"
	"testing"
	"time"
	"unsafe"

	"github.com/ekesti/etch/gfx/text"
)

func TestTextStyleInterningDeduplicationAndInvalidation(t *testing.T) {
	t.Parallel()
	if sz := unsafe.Sizeof(coldText{}); sz > 192 {
		t.Fatalf("expected slimmed coldText <= 192 B after interning, got %d", sz)
	}

	useAlt := NewState(false)
	tv, err := NewTestView(func(c *Ctx) {
		alt := useAlt.Get(c)
		stMain := text.Style{Family: "system-ui", Size: 14, Weight: 500}
		stBadge := text.Style{Family: "system-ui", Size: 11, Weight: 600}
		stMuted := text.Style{Family: "system-ui", Size: 13, LineHeight: 1.4}
		Col(c.KeyStr("root")).Size(Px(400), Hug).Body(func() {
			for i := range 333 {
				Text(c, fmt.Sprintf("a-%d", i), stMain).NoWrap(true)
				Text(c, fmt.Sprintf("b-%d", i), stBadge).MaxLines(1)
				if alt && i == 0 {
					Text(c, fmt.Sprintf("c-%d", i), stBadge).NoWrap(true)
				} else {
					Text(c, fmt.Sprintf("c-%d", i), stMuted)
				}
			}
			Text(c, "zero", text.Style{})
		})
	}, TestViewOptions{Width: 420, Height: 300, Scale: 1, Backend: "software"})
	if err != nil {
		t.Fatalf("NewTestView: %v", err)
	}
	defer tv.Close()
	tv.StepFrame(0)

	// Sentinel 0 + intermediate/final style+opts pairs = 6 entries across 1,000 text nodes.
	if got := len(tv.View.textStyles); got != 6 {
		t.Fatalf("interned textStyles count = %d, want 6", got)
	}

	// Mutating one text's style+opts adds only the newly used combination cleanly.
	useAlt.Set(true)
	tv.StepFrame(8 * time.Millisecond)
	if got := len(tv.View.textStyles); got != 7 {
		t.Fatalf("interned textStyles count after mutation = %d, want 7", got)
	}
}
