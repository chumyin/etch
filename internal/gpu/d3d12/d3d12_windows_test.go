//go:build windows && (amd64 || arm64)

package d3d12

import (
	"testing"
	"unsafe"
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
	if got := unsafe.Sizeof(d3d12GraphicsPipelineStateDesc{}); got < 600 {
		t.Fatalf("sizeof(d3d12GraphicsPipelineStateDesc) = %d unexpectedly small", got)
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
