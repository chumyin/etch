//go:build darwin

package metal

//go:generate go run gen_shaders.go

import (
	"crypto/sha256"
	_ "embed"
	"encoding/hex"
	"fmt"
	"os"
	"runtime"
	"strings"
	"unsafe"
)

//go:embed shaders.metallib
var embeddedMetallib []byte

//go:embed shaders.sha256
var embeddedShaderDigest string

//go:embed shaders.metal
var embeddedShaderSource string

type librarySourceMode uint8

const (
	libraryPrecompiled librarySourceMode = iota
	libraryCompiledFromSource
)

func loadShaderLibrary(mtlDev id) (lib id, mode librarySourceMode, err error) {
	runtime.LockOSThread()
	pool := poolPush()
	defer runtime.UnlockOSThread()
	defer poolPop(pool)

	forceSource := os.Getenv("ETCH_SHADER_SOURCE") == "1"
	if !forceSource && len(embeddedMetallib) > 0 {
		sum := sha256.Sum256([]byte(embeddedShaderSource))
		expected := strings.TrimSpace(embeddedShaderDigest)
		if hex.EncodeToString(sum[:]) == expected {
			if lib, err = compileLibraryFromData(mtlDev, embeddedMetallib); err == nil && lib != 0 {
				return lib, libraryPrecompiled, nil
			}
		}
	}
	lib, err = compileLibraryFromSource(mtlDev, embeddedShaderSource)
	if err != nil {
		return 0, libraryCompiledFromSource, err
	}
	return lib, libraryCompiledFromSource, nil
}

func compileLibraryFromData(mtlDev id, data []byte) (id, error) {
	if len(data) == 0 {
		return 0, fmt.Errorf("metal: empty precompiled metallib")
	}
	dispData := fnDispatchDataCreate(unsafe.Pointer(&data[0]), uintptr(len(data)), 0, 0)
	if dispData == 0 {
		return 0, fmt.Errorf("metal: dispatch_data_create failed")
	}
	defer fnDispatchRelease(dispData)

	var errObj id
	lib := msg2(mtlDev, selNewLibraryWithDataError, dispData, uintptr(unsafe.Pointer(&errObj)))
	if lib == 0 {
		return 0, fmt.Errorf("metal: newLibraryWithData failed: %s", nsErrorMessage(errObj))
	}
	return lib, nil
}

func compileLibraryFromSource(mtlDev id, source string) (id, error) {
	srcNS := nsString(source)
	var errObj id
	lib := msg3(mtlDev, selNewLibraryWithSourceOptionsError, uintptr(srcNS), 0, uintptr(unsafe.Pointer(&errObj)))
	if lib == 0 {
		return 0, fmt.Errorf("metal: newLibraryWithSource failed: %s", nsErrorMessage(errObj))
	}
	return lib, nil
}
