//go:build windows && (amd64 || arm64)

package d3d12

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"unsafe"
)

const (
	d3dCompileEnableStrictness = 1 << 11
	dxbcCacheFormatVersion     = "v1"
)

var dxbcCacheDirOverride string

func dxbcCacheDir() string {
	if dxbcCacheDirOverride != "" {
		return dxbcCacheDirOverride
	}
	dir, err := os.UserCacheDir()
	if err != nil || dir == "" {
		return ""
	}
	return filepath.Join(dir, "etch", "d3d12-dxbc")
}

func dxbcCacheKey(src, entry, profile string, flags uint32) string {
	h := sha256.New()
	h.Write([]byte(dxbcCacheFormatVersion))
	h.Write([]byte{0})
	h.Write([]byte(entry))
	h.Write([]byte{0})
	h.Write([]byte(profile))
	h.Write([]byte{0})
	h.Write([]byte(strconv.FormatUint(uint64(flags), 16)))
	h.Write([]byte{0})
	h.Write([]byte(src))
	return hex.EncodeToString(h.Sum(nil))
}

func loadCachedDXBC(dir, key string) ([]byte, bool) {
	if dir == "" || key == "" {
		return nil, false
	}
	b, err := os.ReadFile(filepath.Join(dir, key+".dxbc"))
	if err != nil || !isDXBCBytecode(b) {
		return nil, false
	}
	return b, true
}

func storeCachedDXBC(dir, key string, bc []byte) {
	if dir == "" || key == "" || !isDXBCBytecode(bc) {
		return
	}
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return
	}
	f, err := os.CreateTemp(dir, key+".*.tmp")
	if err != nil {
		return
	}
	tmpPath := f.Name()
	if _, err := f.Write(bc); err != nil {
		_ = f.Close()
		_ = os.Remove(tmpPath)
		return
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(tmpPath)
		return
	}
	finalPath := filepath.Join(dir, key+".dxbc")
	if err := os.Rename(tmpPath, finalPath); err != nil {
		_ = os.Remove(tmpPath)
	}
}

func compileHLSLCached(src, entry, profile string) ([]byte, error) {
	dir := dxbcCacheDir()
	key := dxbcCacheKey(src, entry, profile, d3dCompileEnableStrictness)
	if bc, ok := loadCachedDXBC(dir, key); ok {
		return bc, nil
	}
	bc, err := compileHLSL(src, entry, profile)
	if err != nil {
		return nil, err
	}
	storeCachedDXBC(dir, key, bc)
	return bc, nil
}

func cstrBytes(s string) []byte {
	b := make([]byte, len(s)+1)
	copy(b, s)
	return b
}

// compileHLSL compiles HLSL Shader Model 5.1 source to DXBC bytecode using the
// inbox Windows d3dcompiler_47.dll (D3DCompile) with zero external SDK DLLs.
func compileHLSL(src, entry, profile string) ([]byte, error) {
	if len(src) == 0 || procD3DCompile == nil || procD3DCompile.Find() != nil {
		return nil, fmt.Errorf("d3d12: d3dcompiler_47.dll D3DCompile unavailable or empty HLSL source")
	}
	srcBytes := []byte(src)
	srcName := cstrBytes("shaders.hlsl")
	entryBytes := cstrBytes(entry)
	profBytes := cstrBytes(profile)

	var codeBlob, errBlob uintptr
	hr, _, _ := procD3DCompile.Call(
		uintptr(unsafe.Pointer(&srcBytes[0])),
		uintptr(len(srcBytes)),
		uintptr(unsafe.Pointer(&srcName[0])),
		0,
		0,
		uintptr(unsafe.Pointer(&entryBytes[0])),
		uintptr(unsafe.Pointer(&profBytes[0])),
		d3dCompileEnableStrictness,
		0,
		uintptr(unsafe.Pointer(&codeBlob)),
		uintptr(unsafe.Pointer(&errBlob)),
	)
	runtime.KeepAlive(srcBytes)
	runtime.KeepAlive(srcName)
	runtime.KeepAlive(entryBytes)
	runtime.KeepAlive(profBytes)

	var errMsg string
	if errBlob != 0 {
		ptr := com1Ptr(errBlob, slotBlobGetPtr)
		sz := int(com1(errBlob, slotBlobGetSize))
		if ptr != nil && sz > 0 {
			errMsg = string(unsafe.Slice((*byte)(ptr), sz))
		}
		releaseCOM(errBlob)
	}
	if failed(hr) || codeBlob == 0 {
		if errMsg != "" {
			return nil, fmt.Errorf("d3d12: D3DCompile %s (%s) failed (%#08x): %s", entry, profile, uint32(hr), errMsg)
		}
		return nil, hrErr("D3DCompile("+entry+","+profile+")", hr)
	}
	defer releaseCOM(codeBlob)

	ptr := com1Ptr(codeBlob, slotBlobGetPtr)
	sz := int(com1(codeBlob, slotBlobGetSize))
	if ptr == nil || sz <= 0 {
		return nil, fmt.Errorf("d3d12: empty DXBC output for %s (%s)", entry, profile)
	}
	out := make([]byte, sz)
	copy(out, unsafe.Slice((*byte)(ptr), sz))
	return out, nil
}

func com1Ptr(obj uintptr, slot int) unsafe.Pointer {
	p := com1(obj, slot)
	return *(*unsafe.Pointer)(unsafe.Pointer(&p))
}
