//go:build windows && (amd64 || arm64)

package d3d12

import (
	"testing"
	"unsafe"
)

// Compile-time Windows/amd64 & arm64 C++ D3D12 ABI layout proofs.
var (
	_ [656]byte = [unsafe.Sizeof(d3d12GraphicsPipelineStateDesc{})]byte{}
	_ [552]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.InputElementDescs)]byte{}
	_ [568]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.IBStripCutValue)]byte{}
	_ [572]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.PrimitiveTopologyType)]byte{}
	_ [576]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.NumRenderTargets)]byte{}
	_ [580]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.RTVFormats)]byte{}
	_ [612]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.DSVFormat)]byte{}
	_ [616]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.SampleCount)]byte{}
	_ [624]byte = [unsafe.Offsetof(d3d12GraphicsPipelineStateDesc{}.NodeMask)]byte{}
	_ [56]byte  = [unsafe.Sizeof(d3d12ComputePipelineStateDesc{})]byte{}
	_ [32]byte  = [unsafe.Sizeof(d3d12ResourceBarrier{})]byte{}
	_ [24]byte  = [unsafe.Sizeof(d3d12RenderPassBeginningAccess{})]byte{}
	_ [56]byte  = [unsafe.Sizeof(d3d12RenderPassEndingAccess{})]byte{}
	_ [88]byte  = [unsafe.Sizeof(d3d12RenderPassRenderTargetDesc{})]byte{}
	_ [168]byte = [unsafe.Sizeof(d3d12RenderPassDepthStencilDesc{})]byte{}
)

func TestWindowsCOMStructSizes(t *testing.T) {
	if got := unsafe.Sizeof(d3d12ResourceDesc{}); got != 56 {
		t.Fatalf("sizeof(d3d12ResourceDesc) = %d, want 56", got)
	}
	if got := unsafe.Sizeof(d3d12ClearValue{}); got != 20 {
		t.Fatalf("sizeof(d3d12ClearValue) = %d, want 20", got)
	}
	if got := unsafe.Sizeof(d3d12SRVDesc{}); got != 40 {
		t.Fatalf("sizeof(d3d12SRVDesc) = %d, want 40", got)
	}
	if got := unsafe.Sizeof(d3d12UAVDesc{}); got != 40 {
		t.Fatalf("sizeof(d3d12UAVDesc) = %d, want 40", got)
	}
	if got := unsafe.Sizeof(d3d12TextureCopyLocation{}); got != 48 {
		t.Fatalf("sizeof(d3d12TextureCopyLocation) = %d, want 48", got)
	}
	if got := unsafe.Sizeof(dxgiSwapChainDesc1{}); got != 48 {
		t.Fatalf("sizeof(dxgiSwapChainDesc1) = %d, want 48", got)
	}
	if got := unsafe.Sizeof(d3d12GraphicsPipelineStateDesc{}); got != 656 {
		t.Fatalf("sizeof(d3d12GraphicsPipelineStateDesc) = %d, want 656", got)
	}
	var pso d3d12GraphicsPipelineStateDesc
	if off := unsafe.Offsetof(pso.InputElementDescs); off != 552 {
		t.Fatalf("offsetof(PSO.InputElementDescs) = %d, want 552", off)
	}
	if off := unsafe.Offsetof(pso.IBStripCutValue); off != 568 {
		t.Fatalf("offsetof(PSO.IBStripCutValue) = %d, want 568", off)
	}
	if off := unsafe.Offsetof(pso.PrimitiveTopologyType); off != 572 {
		t.Fatalf("offsetof(PSO.PrimitiveTopologyType) = %d, want 572", off)
	}
	if off := unsafe.Offsetof(pso.NumRenderTargets); off != 576 {
		t.Fatalf("offsetof(PSO.NumRenderTargets) = %d, want 576", off)
	}
	if off := unsafe.Offsetof(pso.RTVFormats); off != 580 {
		t.Fatalf("offsetof(PSO.RTVFormats) = %d, want 580", off)
	}
	if off := unsafe.Offsetof(pso.DSVFormat); off != 612 {
		t.Fatalf("offsetof(PSO.DSVFormat) = %d, want 612", off)
	}
	if off := unsafe.Offsetof(pso.SampleCount); off != 616 {
		t.Fatalf("offsetof(PSO.SampleCount) = %d, want 616", off)
	}
	if off := unsafe.Offsetof(pso.NodeMask); off != 624 {
		t.Fatalf("offsetof(PSO.NodeMask) = %d, want 624", off)
	}
	if got := unsafe.Sizeof(d3d12ComputePipelineStateDesc{}); got != 56 {
		t.Fatalf("sizeof(d3d12ComputePipelineStateDesc) = %d, want 56", got)
	}
	if got := unsafe.Sizeof(d3d12ResourceBarrier{}); got != 32 {
		t.Fatalf("sizeof(d3d12ResourceBarrier) = %d, want 32", got)
	}
	if got := unsafe.Sizeof(d3d12RenderPassBeginningAccess{}); got != 24 {
		t.Fatalf("sizeof(d3d12RenderPassBeginningAccess) = %d, want 24", got)
	}
	if got := unsafe.Sizeof(d3d12RenderPassEndingAccess{}); got != 56 {
		t.Fatalf("sizeof(d3d12RenderPassEndingAccess) = %d, want 56", got)
	}
	if got := unsafe.Sizeof(d3d12RenderPassRenderTargetDesc{}); got != 88 {
		t.Fatalf("sizeof(d3d12RenderPassRenderTargetDesc) = %d, want 88", got)
	}
	if got := unsafe.Sizeof(d3d12RenderPassDepthStencilDesc{}); got != 168 {
		t.Fatalf("sizeof(d3d12RenderPassDepthStencilDesc) = %d, want 168", got)
	}
	if slotSwapSetMaxFrameLatency != 31 || slotSwapGetFrameLatencyWaitableObj != 33 || slotSwapGetCurrentBackBufferIndex != 36 {
		t.Fatalf("unexpected IDXGISwapChain2/3 slots: maxLat=%d waitObj=%d curIdx=%d",
			slotSwapSetMaxFrameLatency, slotSwapGetFrameLatencyWaitableObj, slotSwapGetCurrentBackBufferIndex)
	}
	if d3d12BarrierSyncCopy != 0x200 || d3d12BarrierAccessCopySource != 0x1000 || d3d12BarrierLayoutRenderTarget != 2 || d3d12BarrierLayoutShaderResource != 6 {
		t.Fatalf("unexpected Enhanced Barrier constants")
	}
	if got := unsafe.Sizeof(d3d12RootSigDesc1{}); got != 40 {
		t.Fatalf("sizeof(d3d12RootSigDesc1) = %d, want 40", got)
	}
	if got := unsafe.Sizeof(d3d12IndirectArgDesc{}); got != 16 {
		t.Fatalf("sizeof(d3d12IndirectArgDesc) = %d, want 16", got)
	}
	if got := unsafe.Sizeof(d3d12CommandSignatureDesc{}); got != 24 {
		t.Fatalf("sizeof(d3d12CommandSignatureDesc) = %d, want 24", got)
	}
}

func TestDescPoolStaticExhaustionReturnsInvalidSentinel(t *testing.T) {
	p := &descPool{staticStart: 128, staticEnd: 130, staticNext: 128}
	if a := p.allocStatic(); a != 128 {
		t.Fatalf("first alloc = %d, want 128", a)
	}
	if b := p.allocStatic(); b != 129 {
		t.Fatalf("second alloc = %d, want 129", b)
	}
	if c := p.allocStatic(); c != invalidDescIdx {
		t.Fatalf("exhausted alloc = %d, want invalidDescIdx (%d)", c, invalidDescIdx)
	}
	// Freeing invalidDescIdx or out-of-range indices must be a no-op.
	p.freeStatic(invalidDescIdx)
	p.freeStatic(0)
	if c := p.allocStatic(); c != invalidDescIdx {
		t.Fatalf("alloc after invalid free = %d, want invalidDescIdx", c)
	}
	p.freeStatic(128)
	if a := p.allocStatic(); a != 128 {
		t.Fatalf("realloc after free(128) = %d, want 128", a)
	}
}
