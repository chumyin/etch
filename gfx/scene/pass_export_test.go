package scene

import (
	"image"
	"testing"
	"unsafe"
)

func TestPhase3StructSizesAndExternalImageBatchSeparation(t *testing.T) {
	t.Parallel()
	if sz := unsafe.Sizeof(Primitive{}); sz != 64 {
		t.Fatalf("Primitive size changed: got %d, want 64", sz)
	}
	if sz := unsafe.Sizeof(LayerGPU{}); sz != 64 {
		t.Fatalf("LayerGPU size changed: got %d, want 64", sz)
	}
	if sz := unsafe.Sizeof(DrawBatch{}); sz != 16 {
		t.Fatalf("DrawBatch size changed: got %d, want 16", sz)
	}

	s := NewScene(nil)
	s.AllocChunk(0, 0, []Primitive{
		ImagePrimitive(0, 1, 0, 0, 20, 20, 0, 0, 1, 1, 0, 0),
		ExternalImagePrimitive(0, 1, 30, 0, 20, 20, 0, 0, 1, 1, 0, 0, PrimFlagNormalizedUV),
	})

	plan := s.Compile(image.Rect(0, 0, 100, 100), 1, 0)
	if len(plan.Batches) != 2 {
		t.Fatalf("expected 2 separate batches (ImageCache vs ExternalTexture with same AuxID=1), got %d: %+v", len(plan.Batches), plan.Batches)
	}
	if plan.Batches[0].AtlasKind != ImageSourceCache || plan.Batches[1].AtlasKind != ImageSourceExternal {
		t.Fatalf("unexpected AtlasKind batch separation: %+v", plan.Batches)
	}
}

func TestPassExportGraphMirroredAndDetachedExportOnly(t *testing.T) {
	t.Parallel()
	s := NewScene(nil)

	// Layer 1: Mirrored export (ExportOnly=false) inside viewport.
	mirroredLayer, _ := s.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible | LayerExportTexture,
		Opacity:   0.8,
		Transform: IdentityTransform(),
		ExportID:  7,
	})
	p1 := RectPrimitive(mirroredLayer, 10, 12, 40, 24, [4]float32{}, 0, 0, 0).WithInlineColor(PackRGBA8(255, 0, 0, 255))
	s.AllocChunk(mirroredLayer, 0, []Primitive{p1})

	// Layer 2: Detached ExportOnly outside viewport (x=2000).
	detachedLayer, _ := s.Layers().Alloc(LayerDesc{
		Parent:    0,
		Flags:     LayerVisible | LayerExportTexture | LayerExportOnly,
		Opacity:   1,
		Transform: IdentityTransform(),
		ExportID:  9,
	})
	p2 := RectPrimitive(detachedLayer, 2000, 1500, 120, 80, [4]float32{}, 0, 0, 0).WithInlineColor(PackRGBA8(0, 255, 0, 255))
	s.AllocChunk(detachedLayer, 1, []Primitive{p2})

	plan := s.Compile(image.Rect(0, 0, 320, 240), 1, 0)
	if len(plan.Passes) != 3 {
		t.Fatalf("expected 3 passes (detached, mirrored, root), got %d: %+v", len(plan.Passes), plan.Passes)
	}
	root := plan.Passes[len(plan.Passes)-1]
	if root.Kind != PassRoot {
		t.Fatalf("expected PassRoot last, got %+v", root)
	}

	var detached, mirrored PassNode
	for _, p := range plan.Passes {
		switch p.ExportID {
		case 7:
			mirrored = p
		case 9:
			detached = p
		}
	}
	if mirrored.Kind != PassExport || mirrored.ExportOnly || mirrored.ParentPass != uint16(len(plan.Passes)-1) {
		t.Fatalf("unexpected mirrored PassExport: %+v", mirrored)
	}
	if detached.Kind != PassExport || !detached.ExportOnly || detached.ParentPass != PassNone {
		t.Fatalf("unexpected detached PassExport: %+v", detached)
	}
	if detached.BoundsPx != image.Rect(2000, 1500, 2120, 1580) {
		t.Fatalf("detached ExportOnly pass should keep off-viewport bounds, got %v", detached.BoundsPx)
	}

	// PassRoot should composite ONLY the mirrored pass (not detached).
	var comps int
	for _, op := range root.Ops(plan) {
		if op.Kind == OpCompositePass {
			comps++
			if plan.Passes[op.PassIndex].ExportID != 7 {
				t.Fatalf("unexpected composite of non-mirrored pass: %+v", plan.Passes[op.PassIndex])
			}
		}
	}
	if comps != 1 {
		t.Fatalf("expected 1 OpCompositePass on root, got %d", comps)
	}
}
