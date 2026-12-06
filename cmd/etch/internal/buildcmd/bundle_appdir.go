package buildcmd

import (
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

func buildLinuxAppDir(opts Options, name, ldflags string) (string, error) {
	bundleDir := opts.Out
	if bundleDir == "" {
		bundleDir = filepath.Join(opts.WorkDir, name+".AppDir")
	} else if !strings.HasSuffix(bundleDir, ".AppDir") {
		bundleDir += ".AppDir"
	}
	if !filepath.IsAbs(bundleDir) {
		bundleDir = filepath.Join(opts.WorkDir, bundleDir)
	}

	usrBin := filepath.Join(bundleDir, "usr", "bin")
	if err := os.MkdirAll(usrBin, 0o755); err != nil {
		return "", err
	}
	binPath := filepath.Join(usrBin, name)
	if err := runGoBuild(opts.WorkDir, opts.Pkg, binPath, opts.Tags, ldflags, opts.TargetOS, opts.TargetArch); err != nil {
		return "", err
	}

	appRun := fmt.Sprintf("#!/bin/sh\nHERE=\"$(dirname \"$(readlink -f \"$0\")\")\"\nAPP_BIN=\"$HERE/usr/bin/\"%s\nexec \"$APP_BIN\" \"$@\"\n", posixSingleQuote(name))
	if err := os.WriteFile(filepath.Join(bundleDir, "AppRun"), []byte(appRun), 0o755); err != nil {
		return "", err
	}

	var iconExt string
	if opts.Icon != "" {
		ext := strings.ToLower(filepath.Ext(opts.Icon))
		var iconSubDir string
		switch ext {
		case ".svg":
			iconSubDir = filepath.Join(bundleDir, "usr", "share", "icons", "hicolor", "scalable", "apps")
		case ".png":
			iconSubDir = filepath.Join(bundleDir, "usr", "share", "icons", "hicolor", "256x256", "apps")
		default:
			return "", fmt.Errorf("linux AppDir icon %q must be .svg or .png", opts.Icon)
		}
		iconExt = ext
		if err := os.MkdirAll(iconSubDir, 0o755); err != nil {
			return "", err
		}
		if err := copyFile(opts.Icon, filepath.Join(iconSubDir, name+ext), 0o644); err != nil {
			return "", err
		}
		if err := copyFile(opts.Icon, filepath.Join(bundleDir, name+ext), 0o644); err != nil {
			return "", err
		}
	}

	desktop := buildLinuxDesktopFile(name, opts.BundleID, iconExt != "", opts.URLSchemes)
	if err := os.WriteFile(filepath.Join(bundleDir, name+".desktop"), []byte(desktop), 0o644); err != nil {
		return "", err
	}

	return bundleDir, nil
}

func posixSingleQuote(s string) string {
	return "'" + strings.ReplaceAll(s, "'", "'\\''") + "'"
}

func desktopExecArg(s string) string {
	const reserved = " \t\n\"'\\><~|&;$*?(#)`"
	if !strings.ContainsAny(s, reserved) {
		return s
	}
	var b strings.Builder
	b.WriteByte('"')
	for _, r := range s {
		switch r {
		case '"', '\\', '$', '`':
			b.WriteByte('\\')
		}
		b.WriteRune(r)
	}
	b.WriteByte('"')
	return b.String()
}

func buildLinuxDesktopFile(name, bundleID string, hasIcon bool, schemes []string) string {
	var b strings.Builder
	b.WriteString("[Desktop Entry]\n")
	b.WriteString("Type=Application\n")
	fmt.Fprintf(&b, "Name=%s\n", name)
	fmt.Fprintf(&b, "Exec=%s %%U\n", desktopExecArg(name))
	if hasIcon {
		fmt.Fprintf(&b, "Icon=%s\n", name)
	}
	if bundleID != "" {
		fmt.Fprintf(&b, "StartupWMClass=%s\n", bundleID)
	}
	b.WriteString("Categories=Utility;\n")
	if len(schemes) > 0 {
		b.WriteString("MimeType=")
		for _, s := range schemes {
			s = strings.TrimSpace(strings.TrimSuffix(s, "://"))
			if s != "" {
				fmt.Fprintf(&b, "x-scheme-handler/%s;", s)
			}
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func copyFile(src, dst string, mode os.FileMode) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, mode)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		return err
	}
	return out.Close()
}
