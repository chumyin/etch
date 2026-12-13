package gpu

import (
	"testing"

	"github.com/ekesti/etch/internal/gfx/scene"
)

func TestPoolSyncMultiSlotRangesAndFallbacks(t *testing.T) {
	t.Parallel()
	var ps PoolSync
	var slots [3]PoolSlotState
	sc := &scene.GPUScene{
		Transforms: make([]scene.TransformGPU, 32),
		Clips:      make([]scene.ClipNode, 16),
		Params:     make([]scene.ParamEntry, 64),
	}

	// Epoch 1: first publish -> all slots must do full upload.
	sc.BeginPoolEpoch(scene.DirtyTrackAll)
	ps.Record(sc)
	for k := range PoolSyncKinds {
		if full, _ := ps.Plan(&slots[0], sc, k, false); !full {
			t.Fatalf("slot 0 first frame pool %d: want full upload", k)
		}
	}
	ps.Commit(&slots[0], sc)

	// Epoch 2: mutate Transforms[5..6] and Params[10], commit to slot 1 (which still needs full).
	sc.BeginPoolEpoch(scene.DirtyTrackAll)
	sc.MarkPoolDirty(scene.DirtyTrackTransforms, 5, 2)
	sc.MarkPoolDirty(scene.DirtyTrackParams, 10, 1)
	ps.Record(sc)
	if full, _ := ps.Plan(&slots[1], sc, PoolSyncTransforms, false); !full {
		t.Fatal("slot 1 unseen: want full")
	}
	ps.Commit(&slots[1], sc)

	// Epoch 3: mutate Transforms[7] (adjacent to [5..6]!) and Params[2..4], commit to slot 2.
	sc.BeginPoolEpoch(scene.DirtyTrackAll)
	sc.MarkPoolDirty(scene.DirtyTrackTransforms, 7, 1)
	sc.MarkPoolDirty(scene.DirtyTrackParams, 2, 3)
	ps.Record(sc)
	ps.Commit(&slots[2], sc)

	// Now slot 0 returns at Epoch 3: missed epochs 2 and 3!
	// Transforms union should coalesce [5,2]+[7,1] -> [5,3].
	full, rgs := ps.Plan(&slots[0], sc, PoolSyncTransforms, false)
	if full || len(rgs) != 1 || rgs[0] != (scene.PoolRange{Start: 5, Count: 3}) {
		t.Fatalf("slot 0 Transforms plan = (full=%v, %+v), want (false, [{5 3}])", full, rgs)
	}
	// Clips untouched -> 0 ranges.
	full, rgs = ps.Plan(&slots[0], sc, PoolSyncClips, false)
	if full || len(rgs) != 0 {
		t.Fatalf("slot 0 Clips plan = (full=%v, %+v), want empty", full, rgs)
	}
	// Params union -> sorted [{2 3}, {10 1}].
	full, rgs = ps.Plan(&slots[0], sc, PoolSyncParams, false)
	if full || len(rgs) != 2 || rgs[0] != (scene.PoolRange{Start: 2, Count: 3}) || rgs[1] != (scene.PoolRange{Start: 10, Count: 1}) {
		t.Fatalf("slot 0 Params plan = (full=%v, %+v), want [{2 3} {10 1}]", full, rgs)
	}
	ps.Commit(&slots[0], sc)

	// Fallback on bufReset.
	if full, _ := ps.Plan(&slots[0], sc, PoolSyncParams, true); !full {
		t.Fatal("bufReset=true must force full upload")
	}
	// Fallback on length change.
	sc.Params = append(sc.Params, scene.ParamEntry{})
	if full, _ := ps.Plan(&slots[0], sc, PoolSyncParams, false); !full {
		t.Fatal("len change must force full upload")
	}
	sc.Params = sc.Params[:64]

	// Fallback on untracked pool bit.
	sc.BeginPoolEpoch(scene.DirtyTrackTransforms)
	ps.Record(sc)
	if full, _ := ps.Plan(&slots[0], sc, PoolSyncTransforms, false); full {
		t.Fatal("tracked Transforms should remain incremental")
	}
	if full, _ := ps.Plan(&slots[0], sc, PoolSyncParams, false); !full {
		t.Fatal("untracked Params must fall back to full")
	}

	// Fallback on > poolSyncHistory missed epochs.
	for range poolSyncHistory + 1 {
		sc.BeginPoolEpoch(scene.DirtyTrackAll)
		ps.Record(sc)
	}
	if full, _ := ps.Plan(&slots[1], sc, PoolSyncTransforms, false); !full {
		t.Fatal("missed > history epochs must fall back to full")
	}
}

func TestI420ExternalTextureDescValidationCloneAndSnapshot(t *testing.T) {
	t.Parallel()
	if !TexFormatI420.IsYCbCr() || TexFormatI420.Planes() != 3 || TexFormatI420.String() != "i420" {
		t.Fatalf("unexpected TexFormatI420 metadata: ycbcr=%v planes=%d str=%q", TexFormatI420.IsYCbCr(), TexFormatI420.Planes(), TexFormatI420.String())
	}
	cw, ch := ChromaSize420(9, 7)
	if cw != 5 || ch != 4 {
		t.Fatalf("ChromaSize420(9,7) = (%d,%d), want (5,4)", cw, ch)
	}
	desc := ExternalTextureDesc{
		Kind: ExternalHandleSoftwareBuffer, Width: 8, Height: 6,
		Format: TexFormatI420, ColorSpace: YCbCrBT2020, Range: YCbCrRangeFull,
		CPUPixels: make([]byte, 8*6), CPUChroma: make([]byte, 4*3), CPUChromaV: make([]byte, 4*3),
	}
	pl, ok := CPUPlanes(&desc)
	if !ok || pl.YStride != 8 || pl.ChromaW != 4 || pl.ChromaH != 3 || pl.ChromaStride != 4 {
		t.Fatalf("CPUPlanes valid I420 = (%+v, %v)", pl, ok)
	}
	bad := desc
	bad.CPUChromaV = make([]byte, 4*3-1)
	if _, ok := CPUPlanes(&bad); ok {
		t.Fatal("expected short CPUChromaV to fail CPUPlanes()")
	}

	desc.CPUChromaV[0] = 0xAB
	reg := NewTextureRegistry()
	defer reg.Close()
	h, ok := reg.Register(desc)
	if !ok {
		t.Fatal("Register I420 failed")
	}
	snap := reg.Snapshot()
	if len(snap.Entries) != 1 || snap.Entries[0].Format != "i420" || snap.Entries[0].ColorSpace != "bt2020" || snap.Entries[0].Range != "full" {
		t.Fatalf("unexpected I420 Snapshot: %+v", snap.Entries)
	}
	cloned := reg.CloneCPU()
	defer cloned.Close()
	desc.CPUChromaV[0] = 0x00
	e, ok := cloned.Get(TextureID(h))
	if !ok || len(e.Desc.CPUChromaV) != 12 || e.Desc.CPUChromaV[0] != 0xAB {
		t.Fatalf("CloneCPU did not deep-copy CPUChromaV: ok=%v len=%d v0=%#x", ok, len(e.Desc.CPUChromaV), e.Desc.CPUChromaV[0])
	}
}
