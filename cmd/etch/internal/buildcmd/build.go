package buildcmd

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
)

type Options struct {
	WorkDir    string
	Pkg        string
	Out        string
	Tags       string
	LDFlags    string
	Strip      bool
	Bundle     bool
	AppName    string
	BundleID   string
	Version    string
	TargetOS   string
	TargetArch string
	Icon       string
	Console    bool
	URLSchemes []string
}

func Run(args []string) int {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	out := fs.String("o", "", "output binary or bundle path (.app / .exe / .AppDir)")
	tags := fs.String("tags", "", "build tags forwarded to go build")
	ldflags := fs.String("ldflags", "", "additional ldflags")
	strip := fs.Bool("strip", true, "strip DWARF/symbol tables (-s -w)")
	bundle := fs.Bool("bundle", false, "package output for target OS (.app on macOS, .exe + resources on Windows, .AppDir on Linux)")
	appName := fs.String("name", "", "application display/bundle name (default inferred from directory/package)")
	bundleID := fs.String("id", "com.ekesti.etch.app", "bundle identifier (CFBundleIdentifier / EtchIdentifier / StartupWMClass)")
	version := fs.String("version", "0.1.0", "bundle short version string")
	icon := fs.String("icon", "", "application icon (.icns on macOS, .ico on Windows, .svg/.png on Linux)")
	console := fs.Bool("console", false, "keep Windows console subsystem instead of -H=windowsgui")
	schemes := fs.String("url-scheme", "", "comma-separated custom URL schemes to register in bundle metadata")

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

	var schemeList []string
	if raw := strings.TrimSpace(*schemes); raw != "" {
		for _, part := range strings.Split(raw, ",") {
			if s := strings.TrimSpace(part); s != "" {
				schemeList = append(schemeList, s)
			}
		}
	}

	opts := Options{
		WorkDir:    wd,
		Pkg:        pkg,
		Out:        strings.TrimSpace(*out),
		Tags:       strings.TrimSpace(*tags),
		LDFlags:    strings.TrimSpace(*ldflags),
		Strip:      *strip,
		Bundle:     *bundle,
		AppName:    strings.TrimSpace(*appName),
		BundleID:   strings.TrimSpace(*bundleID),
		Version:    strings.TrimSpace(*version),
		Icon:       strings.TrimSpace(*icon),
		Console:    *console,
		URLSchemes: schemeList,
	}
	target, err := Execute(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "etch build: %v\n", err)
		return 1
	}
	fmt.Printf("built %s\n", target)
	return 0
}

func inferAppName(opts Options) string {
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

func effectiveTarget(opts Options) (string, string) {
	goos := strings.TrimSpace(opts.TargetOS)
	if goos == "" {
		goos = strings.TrimSpace(os.Getenv("GOOS"))
	}
	if goos == "" {
		goos = runtime.GOOS
	}
	goarch := strings.TrimSpace(opts.TargetArch)
	if goarch == "" {
		goarch = strings.TrimSpace(os.Getenv("GOARCH"))
	}
	if goarch == "" {
		goarch = runtime.GOARCH
	}
	return goos, goarch
}

func Execute(opts Options) (string, error) {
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
	goos, goarch := effectiveTarget(opts)
	opts.TargetOS = goos
	opts.TargetArch = goarch
	name := inferAppName(opts)
	if err := validateBundleName(name); err != nil {
		return "", err
	}
	if opts.Icon != "" && !filepath.IsAbs(opts.Icon) {
		opts.Icon = filepath.Join(opts.WorkDir, opts.Icon)
	}

	ldflags := opts.LDFlags
	if opts.Strip {
		if ldflags != "" {
			ldflags = "-s -w " + ldflags
		} else {
			ldflags = "-s -w"
		}
	}

	if opts.Bundle {
		switch goos {
		case "darwin":
			return buildDarwinAppBundle(opts, name, ldflags)
		case "windows":
			return buildWindowsBundle(opts, name, ldflags)
		case "linux":
			return buildLinuxAppDir(opts, name, ldflags)
		default:
			return "", fmt.Errorf("etch build --bundle: unsupported target OS %q (supported: darwin, windows, linux)", goos)
		}
	}

	outPath := opts.Out
	if outPath == "" {
		outPath = filepath.Join(opts.WorkDir, name)
		if goos == "windows" && !strings.HasSuffix(strings.ToLower(outPath), ".exe") {
			outPath += ".exe"
		}
	} else if !filepath.IsAbs(outPath) {
		outPath = filepath.Join(opts.WorkDir, outPath)
	}
	if err := runGoBuild(opts.WorkDir, opts.Pkg, outPath, opts.Tags, ldflags, goos, goarch); err != nil {
		return "", err
	}
	return outPath, nil
}

func buildDarwinAppBundle(opts Options, name, ldflags string) (string, error) {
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
	if err := runGoBuild(opts.WorkDir, opts.Pkg, binPath, opts.Tags, ldflags, opts.TargetOS, opts.TargetArch); err != nil {
		return "", err
	}
	var iconName string
	if opts.Icon != "" {
		resDir := filepath.Join(contentsDir, "Resources")
		if err := os.MkdirAll(resDir, 0o755); err != nil {
			return "", err
		}
		iconName = filepath.Base(opts.Icon)
		if err := copyFile(opts.Icon, filepath.Join(resDir, iconName), 0o644); err != nil {
			return "", err
		}
	}
	plistPath := filepath.Join(contentsDir, "Info.plist")
	plist := buildInfoPlist(name, opts.BundleID, opts.Version, iconName, opts.URLSchemes)
	if err := os.WriteFile(plistPath, []byte(plist), 0o644); err != nil {
		return "", err
	}
	return bundleDir, nil
}

func buildWindowsBundle(opts Options, name, ldflags string) (string, error) {
	outPath := opts.Out
	if outPath == "" {
		outPath = filepath.Join(opts.WorkDir, name+".exe")
	} else {
		if !filepath.IsAbs(outPath) {
			outPath = filepath.Join(opts.WorkDir, outPath)
		}
		if !strings.HasSuffix(strings.ToLower(outPath), ".exe") {
			outPath += ".exe"
		}
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return "", err
	}
	if !opts.Console && !strings.Contains(ldflags, "-H=") && !strings.Contains(ldflags, "-H ") {
		if ldflags != "" {
			ldflags += " -H=windowsgui"
		} else {
			ldflags = "-H=windowsgui"
		}
	}

	pkgDir, err := resolvePackageDir(opts.WorkDir, opts.Pkg, opts.Tags, opts.TargetOS, opts.TargetArch)
	if err != nil {
		pkgDir = opts.WorkDir
		if opts.Pkg != "" && opts.Pkg != "." {
			cand := opts.Pkg
			if !filepath.IsAbs(cand) {
				cand = filepath.Join(opts.WorkDir, cand)
			}
			if st, serr := os.Stat(cand); serr == nil && st.IsDir() {
				pkgDir = cand
			}
		}
	}
	sysoPath, err := writeWindowsSyso(pkgDir, opts.TargetArch, name, opts.BundleID, opts.Version, opts.Icon)
	if err != nil {
		return "", err
	}
	defer os.Remove(sysoPath)

	if err := runGoBuild(opts.WorkDir, opts.Pkg, outPath, opts.Tags, ldflags, opts.TargetOS, opts.TargetArch); err != nil {
		return "", err
	}
	return outPath, nil
}

func runGoBuild(workDir, pkg, outPath, tags, ldflags, targetOS, targetArch string) error {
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
	if targetOS != "" || targetArch != "" {
		env := os.Environ()
		if targetOS != "" {
			env = append(env, "GOOS="+targetOS)
		}
		if targetArch != "" {
			env = append(env, "GOARCH="+targetArch)
		}
		cmd.Env = env
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("go build failed: %w\n%s", err, strings.TrimSpace(string(out)))
	}
	return nil
}

func validateBundleName(name string) error {
	if strings.TrimSpace(name) == "" {
		return fmt.Errorf("etch build: bundle name must not be empty")
	}
	for _, r := range name {
		if r == '/' || r == '\\' || r < 0x20 || r == 0x7f {
			return fmt.Errorf("etch build: invalid bundle name %q", name)
		}
	}
	return nil
}

func resolvePackageDir(workDir, pkg, tags, targetOS, targetArch string) (string, error) {
	if pkg == "" {
		pkg = "."
	}
	args := []string{"list"}
	if tags != "" {
		args = append(args, "-tags", tags)
	}
	args = append(args, "-f", "{{.Dir}}", pkg)
	cmd := exec.Command("go", args...)
	cmd.Dir = workDir
	cmd.Env = append(os.Environ(), "GOOS="+targetOS, "GOARCH="+targetArch)
	out, err := cmd.Output()
	if err != nil {
		return "", err
	}
	dir := strings.TrimSpace(string(out))
	if dir == "" {
		return "", fmt.Errorf("empty package dir for %q", pkg)
	}
	return dir, nil
}

func buildInfoPlist(name, bundleID, version, iconFile string, schemes []string) string {
	if bundleID == "" {
		bundleID = "com.ekesti.etch.app"
	}
	if version == "" {
		version = "0.1.0"
	}
	var extra strings.Builder
	if iconFile != "" {
		fmt.Fprintf(&extra, "\n\t<key>CFBundleIconFile</key>\n\t<string>%s</string>", xmlEscape(iconFile))
	}
	if len(schemes) > 0 {
		fmt.Fprintf(&extra, "\n\t<key>CFBundleURLTypes</key>\n\t<array>\n\t\t<dict>\n\t\t\t<key>CFBundleURLName</key>\n\t\t\t<string>%s</string>\n\t\t\t<key>CFBundleURLSchemes</key>\n\t\t\t<array>", xmlEscape(bundleID))
		for _, s := range schemes {
			s = strings.TrimSpace(strings.TrimSuffix(s, "://"))
			if s != "" {
				fmt.Fprintf(&extra, "\n\t\t\t\t<string>%s</string>", xmlEscape(s))
			}
		}
		extra.WriteString("\n\t\t\t</array>\n\t\t</dict>\n\t</array>")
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
	<key>LSMinimumSystemVersion</key>
	<string>13.0</string>
	<key>NSHighResolutionCapable</key>
	<true/>%s
</dict>
</plist>
`, xmlEscape(name), xmlEscape(bundleID), xmlEscape(name), xmlEscape(version), extra.String())
}

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}
