package windows

import (
	"runtime"
	"testing"

	"ekesti.dev/etch/gfx/gpu"
)

func TestWindowsGPUInteropDescriptors(t *testing.T) {
	t.Parallel()

	var zero SharedTexture
	if zero.Valid() {
		t.Fatal("zero SharedTexture must not be Valid")
	}
	if desc := zero.ExternalTextureDesc(); desc.Kind != gpu.ExternalHandleNone || desc.Handle != 0 || desc.Width != 0 || desc.Height != 0 {
		t.Fatalf("zero SharedTexture.ExternalTextureDesc() = %+v, want zero", desc)
	}
	ReleaseSharedTexture(zero)

	sample := SharedTexture{
		Resource:     0x1000,
		SharedHandle: 0x2000,
		AuxHandle:    42,
		Width:        320,
		Height:       180,
		Format:       gpu.TexFormatBGRA8Premul,
	}
	if !sample.Valid() {
		t.Fatal("populated SharedTexture must be Valid")
	}
	desc := sample.ExternalTextureDesc()
	if desc.Kind != gpu.ExternalHandleDXGIShared ||
		desc.BackendHint != gpu.BackendD3D12 ||
		desc.Handle != sample.SharedHandle ||
		desc.AuxHandle != sample.AuxHandle ||
		desc.Width != 320 || desc.Height != 180 ||
		desc.Format != gpu.TexFormatBGRA8Premul {
		t.Fatalf("unexpected ExternalTextureDesc: %+v", desc)
	}

	if runtime.GOOS != "windows" {
		if D3D12Device() != 0 {
			t.Fatal("expected D3D12Device() == 0 off Windows")
		}
		if D3D12CommandQueue() != 0 {
			t.Fatal("expected D3D12CommandQueue() == 0 off Windows")
		}
		if ctx, ok := D3D12Handles(); ok || ctx != (D3D12Context{}) {
			t.Fatalf("expected zero D3D12Handles off Windows, got (%+v, %v)", ctx, ok)
		}
		if tex := CreateSharedTextureBGRA(16, 16); tex.Valid() {
			t.Fatalf("expected invalid CreateSharedTextureBGRA off Windows, got %+v", tex)
		}
		if tex := CreateSharedTextureRGBA(16, 16); tex.Valid() {
			t.Fatalf("expected invalid CreateSharedTextureRGBA off Windows, got %+v", tex)
		}
		return
	}

	if runtime.GOARCH == "amd64" || runtime.GOARCH == "arm64" {
		if D3D12Device() == 0 || D3D12CommandQueue() == 0 {
			t.Skip("D3D12 device unavailable in this Windows environment")
		}
		ctx, ok := D3D12Handles()
		if !ok || ctx.Device == 0 || ctx.CommandQueue == 0 || ctx.Factory == 0 {
			t.Fatalf("D3D12Handles() = (%+v, %v), want non-zero handles", ctx, ok)
		}
		bgra := CreateSharedTextureBGRA(16, 16)
		if !bgra.Valid() || bgra.Format != gpu.TexFormatBGRA8Premul {
			t.Fatalf("CreateSharedTextureBGRA(16, 16) = %+v", bgra)
		}
		ReleaseSharedTexture(bgra)

		rgba := CreateSharedTextureRGBA(16, 16)
		if !rgba.Valid() || rgba.Format != gpu.TexFormatRGBA8Premul {
			t.Fatalf("CreateSharedTextureRGBA(16, 16) = %+v", rgba)
		}
		ReleaseSharedTexture(rgba)

		if bad := CreateSharedTextureBGRA(0, 16); bad.Valid() {
			ReleaseSharedTexture(bad)
			t.Fatalf("expected invalid texture for zero width, got %+v", bad)
		}
	}
}
