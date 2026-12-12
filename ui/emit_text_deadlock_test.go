package ui

import (
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/gfx/textbridge"
	"github.com/ekesti/etch/internal/gpu/software"
	"github.com/ekesti/etch/internal/rt"
)

func runWithDeadlockWatchdog(t *testing.T, name string, fn func() error) {
	t.Helper()
	errCh := make(chan error, 1)
	go func() {
		errCh <- fn()
	}()
	select {
	case err := <-errCh:
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
	case <-time.After(10 * time.Second):
		t.Fatalf("%s: timed out (self-deadlock under non-concurrent raster textbridge.Lock)", name)
	}
}

// TestDocLayoutEmitNoSelfDeadlockNonConcurrentRaster exercises both DocLayout
// emit paths (banded encodeDocBandLocked and inline emitDocTextInline) against
// a non-concurrent-raster text.System (!concurrentRaster(), mirroring Linux
// Pango) where textbridge.Lock acquires System.mu. Calling any DocLayout or
// System layout method while holding textbridge.Lock deterministically
// self-deadlocks on every OS.
func TestDocLayoutEmitNoSelfDeadlockNonConcurrentRaster(t *testing.T) {
	// Precondition: prove textbridge.NewNonConcurrentSystem genuinely holds
	// System.mu across textbridge.Lock/Unlock (otherwise a regression would go
	// undetected on macOS/Windows).
	t.Run("LockHoldsSystemMutex", func(t *testing.T) {
		sys := textbridge.NewNonConcurrentSystem().(*text.System)
		defer sys.CloseEngine()

		textbridge.Lock(sys)
		genDone := make(chan uint64, 1)
		go func() {
			genDone <- sys.Generation()
		}()
		select {
		case <-genDone:
			textbridge.Unlock(sys)
			t.Fatal("sys.Generation() did not block while textbridge.Lock was held on non-concurrent raster System")
		case <-time.After(25 * time.Millisecond):
		}
		textbridge.Unlock(sys)
		select {
		case <-genDone:
		case <-time.After(2 * time.Second):
			t.Fatal("sys.Generation() did not unblock after textbridge.Unlock")
		}
	})

	makeSource := func(n int) *text.Source {
		var sb strings.Builder
		for i := range n {
			if i > 0 {
				sb.WriteByte('\n')
			}
			fmt.Fprintf(&sb, "Paragraph %03d: The quick brown fox jumps over the lazy dog across wrapped lines.", i)
		}
		return text.NewSource(sb.String())
	}

	// Site A: banded DocLayout emission via encodeDocBandLocked (initial frame,
	// scroll into unshaped bands, and dirty-band edit re-emission).
	t.Run("BandedEncodeDocBandLocked", func(t *testing.T) {
		runWithDeadlockWatchdog(t, "BandedEncodeDocBandLocked", func() error {
			sys := textbridge.NewNonConcurrentSystem().(*text.System)
			defer sys.CloseEngine()

			src := makeSource(240)
			scrollSt := NewScrollState()
			var docID NodeID
			sw := software.NewRenderer(420, 200, 1)
			v, err := bindSurface(func(c *Ctx) {
				Box(c).Scroll(ScrollOpts{State: scrollSt, Axes: ScrollVertical}).Size(Px(400), Px(180)).Body(func() {
					docID = TextSource(c, src, text.Style{Size: 14}).id
				})
			}, ViewOptions{DisableTasks: true}, func() (*rt.Surface, error) {
				return rt.NewSurface(sw, 420, 200, 1), nil
			}, sys)
			if err != nil {
				return err
			}
			defer v.Detach()

			if _, err := v.StepFrame(8*time.Millisecond, 8*time.Millisecond); err != nil {
				return err
			}
			tx := v.nodeText(docID)
			if tx == nil || len(tx.docBands) == 0 || tx.docBands[0].segID == 0 {
				return fmt.Errorf("expected banded DocLayout emission to populate docBands, got %+v", tx)
			}
			if len(v.surf.WorkScene().Items) == 0 {
				return fmt.Errorf("expected rendered scene items after initial banded emit")
			}

			// Scroll into previously unshaped bands so encodeDocBandLocked must
			// shape paragraphs before acquiring textbridge.Lock.
			scrollSt.ScrollTo(0, 2600)
			if _, err := v.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil {
				return err
			}
			v.RebuildFrame()
			if _, err := v.StepFrame(8*time.Millisecond, 24*time.Millisecond); err != nil {
				return err
			}
			if tx.docActiveFirst == 0 {
				sx, sy := scrollSt.Offset()
				return fmt.Errorf("expected active band window to advance after scroll (first=%d last=%d bands=%d scroll=(%v,%v) totalH=%v)", tx.docActiveFirst, tx.docActiveLast, len(tx.docBands), sx, sy, tx.doc.TotalHeight())
			}

			// Mutate an active paragraph to trigger dirty band re-emission.
			pIdx := tx.docActiveFirst * docBandSize
			ps, pe := src.ParagraphByteRange(pIdx)
			src.Edit(ps, pe-ps, "Updated paragraph inside non-concurrent raster band")
			v.markNodeDirty(docID, nodeDirtyLayout|nodeDirtySubtreeEmit)
			v.RebuildFrame()
			if _, err := v.StepFrame(8*time.Millisecond, 32*time.Millisecond); err != nil {
				return err
			}
			if len(v.surf.WorkScene().Items) == 0 {
				return fmt.Errorf("expected rendered scene items after dirty banded re-emit")
			}
			return nil
		})
	})

	// Site B: inline DocLayout emission via emitDocTextInline (forced by an
	// enclosing Opacity LayerOp span, where v.enc.CurrentSpan() != 0).
	t.Run("InlineEmitDocTextInline", func(t *testing.T) {
		runWithDeadlockWatchdog(t, "InlineEmitDocTextInline", func() error {
			sys := textbridge.NewNonConcurrentSystem().(*text.System)
			defer sys.CloseEngine()

			src := makeSource(16)
			var docID NodeID
			sw := software.NewRenderer(420, 260, 1)
			v, err := bindSurface(func(c *Ctx) {
				Box(c).Opacity(0.85).Size(Px(400), Px(240)).Body(func() {
					docID = TextSource(c, src, text.Style{Size: 14}).id
				})
			}, ViewOptions{DisableTasks: true}, func() (*rt.Surface, error) {
				return rt.NewSurface(sw, 420, 260, 1), nil
			}, sys)
			if err != nil {
				return err
			}
			defer v.Detach()

			if _, err := v.StepFrame(8*time.Millisecond, 8*time.Millisecond); err != nil {
				return err
			}
			tx := v.nodeText(docID)
			if tx == nil || tx.doc == nil {
				return fmt.Errorf("expected DocLayout on inline TextSource")
			}
			if len(tx.docBands) != 0 {
				return fmt.Errorf("expected Opacity LayerOp span to take inline emit path (docBands=0), got %d bands", len(tx.docBands))
			}
			if len(v.surf.WorkScene().Items) == 0 {
				return fmt.Errorf("expected rendered scene items after initial inline emit")
			}

			// Mutate paragraph 0 and emit again to exercise scratch slice reuse
			// and dirty paragraph re-shaping on the inline path.
			ps, pe := src.ParagraphByteRange(0)
			src.Edit(ps, pe-ps, "Updated inline paragraph under non-concurrent raster")
			v.markNodeDirty(docID, nodeDirtyLayout|nodeDirtySubtreeEmit)
			v.RebuildFrame()
			if _, err := v.StepFrame(8*time.Millisecond, 16*time.Millisecond); err != nil {
				return err
			}
			if len(v.surf.WorkScene().Items) == 0 {
				return fmt.Errorf("expected rendered scene items after dirty inline re-emit")
			}
			return nil
		})
	})
}
