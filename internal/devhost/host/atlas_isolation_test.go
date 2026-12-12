package host

import (
	"bytes"
	"image"
	"testing"

	"github.com/ekesti/etch/internal/devhost/proto"
	"github.com/ekesti/etch/internal/gfx/atlas"
	"github.com/ekesti/etch/internal/gfx/scene"
	"github.com/ekesti/etch/internal/os/driver"
)

func TestDevHostAtlasIsolationAcrossWindowsAndPrimaryFullReset(t *testing.T) {
	t.Parallel()

	h, err := New(Config{
		Addr:    shortSocketAddr(t),
		CtlAddr: shortSocketAddr(t),
		SHMDir:  t.TempDir(),
		GPUPref: "software",
		AppName: "AtlasIsolationTest",
	})
	if err != nil {
		t.Fatalf("host.New: %v", err)
	}
	defer h.Quit()

	fillRect := func(w, h int, v byte) []byte {
		return bytes.Repeat([]byte{v}, w*h)
	}
	sendAtlasFrame := func(winID uint32, seq uint64, flags proto.FrameFlags2, pages ...proto.AtlasPageDelta) {
		t.Helper()
		pkt := &proto.FramePacket{
			Header: proto.FrameHeader2{
				Version:     proto.FrameVersion2,
				Flags:       flags,
				FrameSeq:    seq,
				TimestampNS: int64(driver.MonotonicNow()),
			},
			Scene: scene.GPUScene{
				LayoutWidth:  128,
				LayoutHeight: 128,
				Scale:        1,
			},
			Resources: proto.FrameResources{Pages: pages},
		}
		raw := proto.AppendETCHFRM2(nil, pkt)
		ack, ok := h.handleFrame(proto.FrameReady{
			WinID:    winID,
			Slot:     -1,
			ByteLen:  uint32(len(raw)),
			Flags:    uint32(flags),
			FrameSeq: seq,
		}, raw)
		if !ok || ack.Contended {
			t.Fatalf("handleFrame(win=%d, seq=%d) failed: ok=%v ack=%+v", winID, seq, ok, ack)
		}
	}
	pixelAt := func(pa *atlas.PagedAtlas, x, y int) byte {
		t.Helper()
		pg := pa.Page(0)
		if pg == nil || len(pg.Pix) == 0 {
			t.Fatalf("expected active page 0")
		}
		return pg.Pix[y*pg.W+x]
	}

	// 1. Primary window (WinID 1) populates MaskAtlas Page 0, Gen 1.
	sendAtlasFrame(1, 1, proto.FrameFlagFullReset,
		proto.AtlasPageDelta{
			Kind: scene.AtlasMask, BPP: 1, FullReset: true, PageID: 0, W: 64, H: 64, Gen: 1,
			Rect: image.Rect(0, 0, 16, 16), Stride: 16, Pix: fillRect(16, 16, 0xAA),
		},
		proto.AtlasPageDelta{
			Kind: scene.AtlasMask, BPP: 1, FullReset: false, PageID: 0, W: 64, H: 64, Gen: 1,
			Rect: image.Rect(32, 0, 48, 16), Stride: 16, Pix: fillRect(16, 16, 0xBB),
		},
	)

	// 2. Child window (WinID 2, e.g. secondary etch.NewWindow with its own text.System starting at Page 0, Gen 1)
	// writes different glyphs at the exact same (0,0..16,16) rect.
	sendAtlasFrame(2, 2, proto.FrameFlagFullReset,
		proto.AtlasPageDelta{
			Kind: scene.AtlasMask, BPP: 1, FullReset: true, PageID: 0, W: 64, H: 64, Gen: 1,
			Rect: image.Rect(0, 0, 16, 16), Stride: 16, Pix: fillRect(16, 16, 0x55),
		},
	)

	// Verify primary window's atlas was NOT overwritten by child window, and child window has its own atlas.
	var win1P0, win1P1, win2P0, win2P1 byte
	var genBefore uint64
	runOnMainResult(h, func() struct{} {
		win1P0 = pixelAt(h.res.MaskAtlas, 4, 4)
		win1P1 = pixelAt(h.res.MaskAtlas, 36, 4)
		genBefore = h.res.MaskAtlas.Page(0).Generation()
		cr := h.childRenderers[2]
		if cr == nil {
			t.Fatalf("missing child renderer for win 2")
		}
		win2P0 = pixelAt(cr.res.MaskAtlas, 4, 4)
		win2P1 = pixelAt(cr.res.MaskAtlas, 36, 4)
		return struct{}{}
	})
	if win1P0 != 0xAA || win1P1 != 0xBB {
		t.Fatalf("child window corrupted primary MaskAtlas: got (0x%02X, 0x%02X), want (0xAA, 0xBB)", win1P0, win1P1)
	}
	if win2P0 != 0x55 || win2P1 != 0x00 {
		t.Fatalf("child window MaskAtlas unexpected: got (0x%02X, 0x%02X), want (0x55, 0x00)", win2P0, win2P1)
	}

	// 3. Same-client recreated primary window sends FrameFlagFullReset with fresh Page 0, Gen 1.
	sendAtlasFrame(1, 3, proto.FrameFlagFullReset,
		proto.AtlasPageDelta{
			Kind: scene.AtlasMask, BPP: 1, FullReset: true, PageID: 0, W: 64, H: 64, Gen: 1,
			Rect: image.Rect(0, 0, 16, 16), Stride: 16, Pix: fillRect(16, 16, 0xCC),
		},
	)
	var genAfter uint64
	runOnMainResult(h, func() struct{} {
		win1P0 = pixelAt(h.res.MaskAtlas, 4, 4)
		win1P1 = pixelAt(h.res.MaskAtlas, 36, 4)
		genAfter = h.res.MaskAtlas.Page(0).Generation()
		cr := h.childRenderers[2]
		if cr == nil {
			t.Fatalf("same-client primary full reset unexpectedly closed live child window 2")
		}
		win2P0 = pixelAt(cr.res.MaskAtlas, 4, 4)
		return struct{}{}
	})
	if genAfter == genBefore {
		t.Fatalf("expected primary FrameFlagFullReset to advance page generation, stayed %d", genAfter)
	}
	if win1P0 != 0xCC || win1P1 != 0x00 {
		t.Fatalf("primary FrameFlagFullReset leaked stale pixels: got (0x%02X, 0x%02X), want (0xCC, 0x00)", win1P0, win1P1)
	}
	if win2P0 != 0x55 {
		t.Fatalf("primary FrameFlagFullReset perturbed child window atlas: got 0x%02X, want 0x55", win2P0)
	}
}
