package update

import (
	"path/filepath"
	"strings"
	"syscall"
	"unsafe"
)

// Windows apps installed by the user installer register their entry in
// Settings > Apps under HKCU\<uninstallKeys><identifier>, recording
// DisplayVersion and InstallLocation. RefreshUninstallEntry updates
// DisplayVersion after an in-place update.

const uninstallKeys = `Software\Microsoft\Windows\CurrentVersion\Uninstall\`

// RefreshUninstallEntry sets the version of the entry of the app whose
// identifier is identifier in Settings > Apps to version, when the user's
// entry records the app as installed in dir. Other installs, such as a
// portable unzipped folder or a machine-wide install, are left untouched.
func RefreshUninstallEntry(dir, identifier, version string) error {
	if identifier == "" || strings.ContainsAny(identifier, `\/`) || version == "" {
		return nil
	}
	regPath, err := syscall.UTF16PtrFromString(uninstallKeys + identifier)
	if err != nil {
		return nil
	}
	var key syscall.Handle
	if err := syscall.RegOpenKeyEx(syscall.HKEY_CURRENT_USER, regPath, 0, syscall.KEY_QUERY_VALUE|syscall.KEY_SET_VALUE, &key); err != nil {
		if err == syscall.ERROR_FILE_NOT_FOUND {
			return nil
		}
		return err
	}
	defer syscall.RegCloseKey(key)
	if location, ok := regString(key, "InstallLocation"); !ok || !sameDir(location, dir) {
		return nil
	}
	if old, ok := regString(key, "DisplayVersion"); ok && old == version {
		return nil
	}
	return regSetString(key, "DisplayVersion", version)
}

// sameDir reports whether location, an InstallLocation, refers to dir:
// Windows compares paths case-insensitively, and either may traverse a short
// name or junction.
func sameDir(location, dir string) bool {
	location = strings.Trim(strings.TrimSpace(location), `"`)
	if !filepath.IsAbs(location) || !filepath.IsAbs(dir) {
		return false
	}
	location, dir = filepath.Clean(location), filepath.Clean(dir)
	return strings.EqualFold(location, dir) || sameFile(location, dir)
}

// regString reads a REG_SZ string value from key, reporting whether it exists.
func regString(key syscall.Handle, name string) (string, bool) {
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return "", false
	}
	var typ, size uint32
	if syscall.RegQueryValueEx(key, n, nil, &typ, nil, &size) != nil || typ != syscall.REG_SZ {
		return "", false
	}
	if size < 2 {
		return "", true
	}
	buf := make([]uint16, (size+1)/2)
	if syscall.RegQueryValueEx(key, n, nil, &typ, (*byte)(unsafe.Pointer(&buf[0])), &size) != nil || typ != syscall.REG_SZ {
		return "", false
	}
	return syscall.UTF16ToString(buf), true
}

// regSetString writes a REG_SZ string value to key.
func regSetString(key syscall.Handle, name, value string) error {
	n, err := syscall.UTF16PtrFromString(name)
	if err != nil {
		return err
	}
	v, err := syscall.UTF16FromString(value)
	if err != nil {
		return err
	}
	// Resolved lazily so apps that never update pay no startup cost.
	set := syscall.NewLazyDLL("advapi32.dll").NewProc("RegSetValueExW") // KnownDLL
	if r, _, _ := set.Call(uintptr(key), uintptr(unsafe.Pointer(n)), 0, syscall.REG_SZ, uintptr(unsafe.Pointer(&v[0])), uintptr(len(v)*2)); r != 0 {
		return syscall.Errno(r)
	}
	return nil
}
