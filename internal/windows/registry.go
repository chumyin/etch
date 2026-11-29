//go:build windows && (amd64 || arm64)

package windows

import (
	"fmt"
	"syscall"
	"unsafe"

	"golang.org/x/sys/windows/registry"
)

// Registry access for the settings of the current user and system.

const (
	hkeyCurrentUser  = registry.CURRENT_USER
	hkeyLocalMachine = registry.LOCAL_MACHINE
)

// regDWORD reads a DWORD value, reporting whether it exists.
func regDWORD(root registry.Key, path, name string) (uint32, bool) {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return 0, false
	}
	defer k.Close()
	v, _, err := k.GetIntegerValue(name)
	if err != nil {
		return 0, false
	}
	return uint32(v), true
}

// regGet reads a string value, reporting whether it exists.
func regGet(root registry.Key, path, name string) (string, bool) {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return "", false
	}
	defer k.Close()
	s, _, err := k.GetStringValue(name)
	if err != nil {
		return "", false
	}
	return s, true
}

// regGetBytes reads a value as raw bytes, reporting whether it exists.
func regGetBytes(root registry.Key, path, name string) ([]byte, bool) {
	k, err := registry.OpenKey(root, path, registry.QUERY_VALUE)
	if err != nil {
		return nil, false
	}
	defer k.Close()
	n, _, err := k.GetValue(name, nil)
	if err != nil {
		return nil, false
	}
	data := make([]byte, n)
	if n > 0 {
		n, _, err = k.GetValue(name, data)
		if err != nil {
			return nil, false
		}
	}
	return data[:n], true
}

// regSet writes a string value, creating the key.
func regSet(root registry.Key, path, name, value string) error {
	k, _, err := registry.CreateKey(root, path, registry.SET_VALUE)
	if err != nil {
		return fmt.Errorf("etch: cannot create registry key %s: %w", path, err)
	}
	defer k.Close()
	if err := k.SetStringValue(name, value); err != nil {
		return fmt.Errorf("etch: cannot write registry value %s\\%s: %w", path, name, err)
	}
	return nil
}

// regDeleteValue removes a value; a missing one is not an error.
func regDeleteValue(root registry.Key, path, name string) error {
	k, err := registry.OpenKey(root, path, registry.SET_VALUE)
	if err != nil {
		return nil
	}
	defer k.Close()
	if err := k.DeleteValue(name); err != nil && err != registry.ErrNotExist {
		return fmt.Errorf("etch: cannot delete registry value %s\\%s: %w", path, name, err)
	}
	return nil
}

// regDeleteTree removes a key and everything in it.
func regDeleteTree(root registry.Key, path string) error {
	if r, _, _ := procRegDeleteTreeW.Call(uintptr(root), uintptr(unsafe.Pointer(u16(path)))); r != 0 && syscall.Errno(r) != syscall.ERROR_FILE_NOT_FOUND {
		return fmt.Errorf("etch: cannot delete registry key %s: %w", path, syscall.Errno(r))
	}
	return nil
}
