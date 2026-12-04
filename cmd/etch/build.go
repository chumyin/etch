package main

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type buildOptions struct {
	WorkDir  string
	Pkg      string
	Out      string
	Tags     string
	LDFlags  string
	Strip    bool
	Bundle   bool
	AppName  string
	BundleID string
	Version  string
}

func runBuildCmd(args []string) int {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	out := fs.String("o", "", "output binary or .app bundle path")
	tags := fs.String("tags", "", "build tags forwarded to go build")
	ldflags := fs.String("ldflags", "", "additional ldflags")
	strip := fs.Bool("strip", true, "strip DWARF/symbol tables (-s -w)")
	bundle := fs.Bool("bundle", false, "package output as a macOS .app bundle")
	appName := fs.String("name", "", "application display/bundle name (default inferred from directory/package)")
	bundleID := fs.String("id", "com.ekesti.etch.app", "bundle identifier for Info.plist")
	version := fs.String("version", "0.1.0", "bundle short version string")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	pkg := "."
	if fs.NArg() > 0 {
		pkg = fs.Arg(0)
	}
	wd, err := os.Getwd()
	if err != nil {
		fmt.Fprintf(os.Stderr, "etch build: getwd: %v\n", err)
		return 1
	}

	opts := buildOptions{
		WorkDir:  wd,
		Pkg:      pkg,
		Out:      strings.TrimSpace(*out),
		Tags:     strings.TrimSpace(*tags),
		LDFlags:  strings.TrimSpace(*ldflags),
		Strip:    *strip,
		Bundle:   *bundle,
		AppName:  strings.TrimSpace(*appName),
		BundleID: strings.TrimSpace(*bundleID),
		Version:  strings.TrimSpace(*version),
	}
	target, err := executeBuild(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "etch build: %v\n", err)
		return 1
	}
	fmt.Printf("built %s\n", target)
	return 0
}

func inferAppName(opts buildOptions) string {
	if opts.AppName != "" {
		return opts.AppName
	}
	if opts.Pkg != "" && opts.Pkg != "." {
		base := filepath.Base(strings.TrimSuffix(opts.Pkg, "/"))
		if base != "." && base != ".." && base != "" {
			return base
		}
	}
	return filepath.Base(opts.WorkDir)
}

func executeBuild(opts buildOptions) (string, error) {
	if opts.WorkDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		opts.WorkDir = wd
	}
	if opts.Pkg == "" {
		opts.Pkg = "."
	}
	name := inferAppName(opts)

	ldflags := opts.LDFlags
	if opts.Strip {
		if ldflags != "" {
			ldflags = "-s -w " + ldflags
		} else {
			ldflags = "-s -w"
		}
	}

	if opts.Bundle {
		bundleDir := opts.Out
		if bundleDir == "" {
			bundleDir = filepath.Join(opts.WorkDir, name+".app")
		} else if !strings.HasSuffix(bundleDir, ".app") {
			bundleDir += ".app"
		}
		if !filepath.IsAbs(bundleDir) {
			bundleDir = filepath.Join(opts.WorkDir, bundleDir)
		}
		contentsDir := filepath.Join(bundleDir, "Contents")
		macOSDir := filepath.Join(contentsDir, "MacOS")
		if err := os.MkdirAll(macOSDir, 0o755); err != nil {
			return "", err
		}
		binPath := filepath.Join(macOSDir, name)
		if err := runGoBuild(opts.WorkDir, opts.Pkg, binPath, opts.Tags, ldflags); err != nil {
			return "", err
		}
		plistPath := filepath.Join(contentsDir, "Info.plist")
		plist := buildInfoPlist(name, opts.BundleID, opts.Version)
		if err := os.WriteFile(plistPath, []byte(plist), 0o644); err != nil {
			return "", err
		}
		return bundleDir, nil
	}

	outPath := opts.Out
	if outPath == "" {
		outPath = filepath.Join(opts.WorkDir, name)
		if runtime.GOOS == "windows" && !strings.HasSuffix(strings.ToLower(outPath), ".exe") {
			outPath += ".exe"
		}
	} else if !filepath.IsAbs(outPath) {
		outPath = filepath.Join(opts.WorkDir, outPath)
	}
	if err := runGoBuild(opts.WorkDir, opts.Pkg, outPath, opts.Tags, ldflags); err != nil {
		return "", err
	}
	return outPath, nil
}

func runGoBuild(workDir, pkg, outPath, tags, ldflags string) error {
	args := []string{"build"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	if ldflags != "" {
		args = append(args, "-ldflags", ldflags)
	}
	args = append(args, "-o", outPath, pkg)

	cmd := exec.Command("go", args...)
	cmd.Dir = workDir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build failed: %w\n%s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func buildInfoPlist(name, bundleID, version string) string {
	if bundleID == "" {
		bundleID = "com.ekesti.etch.app"
	}
	if version == "" {
		version = "0.1.0"
	}
	return fmt.Sprintf(`<?xml version="1.0" encoding="UTF-8"?>
<!DOCTYPE plist PUBLIC "-//Apple//DTD PLIST 1.0//EN" "http://www.apple.com/DTDs/PropertyList-1.0.dtd">
<plist version="1.0">
<dict>
	<key>CFBundleDevelopmentRegion</key>
	<string>en</string>
	<key>CFBundleExecutable</key>
	<string>%s</string>
	<key>CFBundleIdentifier</key>
	<string>%s</string>
	<key>CFBundleName</key>
	<string>%s</string>
	<key>CFBundlePackageType</key>
	<string>APPL</string>
	<key>CFBundleShortVersionString</key>
	<string>%s</string>
	<key>NSHighResolutionCapable</key>
	<true/>
</dict>
</plist>
`, xmlEscape(name), xmlEscape(bundleID), xmlEscape(name), xmlEscape(version))
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}
