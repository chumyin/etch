package buildcmd

import (
	"flag"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"

	"github.com/ekesti/etch/cmd/etch/internal/appconfig"
	"github.com/ekesti/etch/cmd/etch/internal/i18ncmd"
	"github.com/ekesti/etch/cmd/etch/internal/iconcmd"
)

// Options configures `etch build`. Zero values fall back to etch.json and
// project conventions.
type Options struct {
	WorkDir     string
	ConfigPath  string
	Pkg         string
	Out         string
	Tags        string
	LDFlags     string
	Strip       bool
	Bundle      bool
	AppName     string
	BundleID    string
	Version     string
	TargetOS    string
	TargetArch  string
	Platform    string
	Icon        string
	MacOSIcon   string
	Console     bool
	URLSchemes  []string
	NoI18n      bool
	NoMaterials bool
	SkipSign    bool
}

// Run executes the `etch build` CLI subcommand.
func Run(args []string) int {
	fs := flag.NewFlagSet("build", flag.ContinueOnError)
	out := fs.String("o", "", "output binary, bundle path, or directory")
	tags := fs.String("tags", "", "build tags forwarded to go build")
	ldflags := fs.String("ldflags", "", "additional ldflags")
	strip := fs.Bool("strip", true, "strip DWARF/symbol tables (-s -w)")
	bundle := fs.Bool("bundle", false, "package output for target OS (.app on macOS, .exe + resources on Windows, .AppDir on Linux)")
	appName := fs.String("name", "", "application display/bundle name (default from etch.json or directory)")
	bundleID := fs.String("id", "", "bundle identifier (default from etch.json or com.ekesti.etch.app)")
	version := fs.String("version", "", "bundle short version string (default from etch.json or 0.1.0)")
	icon := fs.String("icon", "", "application icon (.png, .icns, .ico, .svg, or .icon)")
	console := fs.Bool("console", false, "keep Windows console subsystem instead of -H=windowsgui")
	schemes := fs.String("url-scheme", "", "comma-separated custom URL schemes to register in bundle metadata")
	platform := fs.String("platform", "", "target platform GOOS/GOARCH (e.g. darwin/universal, darwin/arm64, linux/amd64, windows/amd64)")
	cfgPath := fs.String("config", "", "path to etch.json (default <workdir>/etch.json)")
	noI18n := fs.Bool("no-i18n", false, "skip automatic i18n catalog compilation before building")
	noMaterials := fs.Bool("no-materials", false, "skip automatic *.etch.mat shader AOT compilation before building")
	skipSign := fs.Bool("skip-sign", false, "skip automatic ad-hoc codesign on macOS bundles")

	if err := fs.Parse(args); err != nil {
		return 2
	}
	pkg := ""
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
		WorkDir:     wd,
		ConfigPath:  strings.TrimSpace(*cfgPath),
		Pkg:         pkg,
		Out:         strings.TrimSpace(*out),
		Tags:        strings.TrimSpace(*tags),
		LDFlags:     strings.TrimSpace(*ldflags),
		Strip:       *strip,
		Bundle:      *bundle,
		AppName:     strings.TrimSpace(*appName),
		BundleID:    strings.TrimSpace(*bundleID),
		Version:     strings.TrimSpace(*version),
		Platform:    strings.TrimSpace(*platform),
		Icon:        strings.TrimSpace(*icon),
		Console:     *console,
		URLSchemes:  schemeList,
		NoI18n:      *noI18n,
		NoMaterials: *noMaterials,
		SkipSign:    *skipSign,
	}
	target, err := Execute(opts)
	if err != nil {
		fmt.Fprintf(os.Stderr, "etch build: %v\n", err)
		return 1
	}
	fmt.Printf("built %s\n", target)
	return 0
}

func loadManifest(opts Options) (*appconfig.Config, error) {
	if opts.ConfigPath != "" {
		p := opts.ConfigPath
		if !filepath.IsAbs(p) {
			p = filepath.Join(opts.WorkDir, p)
		}
		return appconfig.LoadFile(p)
	}
	return appconfig.Load(opts.WorkDir)
}

func inferAppName(opts Options, cfg *appconfig.Config) string {
	if opts.AppName != "" {
		return opts.AppName
	}
	if cfg != nil && cfg.HasFile() && cfg.Name != "" {
		return cfg.Name
	}
	if opts.Pkg != "" && opts.Pkg != "." {
		base := filepath.Base(strings.TrimSuffix(opts.Pkg, "/"))
		if base != "." && base != ".." && base != "" {
			return base
		}
	}
	return filepath.Base(opts.WorkDir)
}

func effectiveTarget(opts Options) (string, string, error) {
	if opts.Platform != "" {
		goos, goarch, ok := strings.Cut(opts.Platform, "/")
		if !ok || goos == "" || goarch == "" || strings.Contains(goarch, "/") {
			return "", "", fmt.Errorf("invalid -platform %q, want GOOS/GOARCH (or darwin/universal)", opts.Platform)
		}
		return goos, goarch, nil
	}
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
	return goos, goarch, nil
}

// Execute runs a configured Etch build and returns the built binary or bundle path.
func Execute(opts Options) (string, error) {
	if opts.WorkDir == "" {
		wd, err := os.Getwd()
		if err != nil {
			return "", err
		}
		opts.WorkDir = wd
	}
	cfg, err := loadManifest(opts)
	if err != nil {
		return "", err
	}

	if opts.Pkg == "" {
		if cfg.HasFile() && cfg.Main != "" {
			opts.Pkg = cfg.Main
		} else {
			opts.Pkg = "."
		}
	}
	if opts.BundleID == "" {
		if cfg.HasFile() && cfg.ID != "" {
			opts.BundleID = cfg.ID
		} else {
			opts.BundleID = "com.ekesti.etch.app"
		}
	}
	if opts.Version == "" {
		if cfg.HasFile() && cfg.Version != "" {
			opts.Version = cfg.Version
		} else {
			opts.Version = "0.1.0"
		}
	}
	if opts.Icon == "" && cfg.HasFile() && cfg.Icon != "" {
		opts.Icon = cfg.ResolvePath(cfg.Icon)
	}
	if opts.MacOSIcon == "" && cfg.HasFile() && cfg.MacOS.Icon != "" {
		opts.MacOSIcon = cfg.ResolvePath(cfg.MacOS.Icon)
	}
	if !opts.Console && cfg.HasFile() && cfg.Windows.Console {
		opts.Console = true
	}
	if len(opts.URLSchemes) == 0 && cfg.HasFile() && len(cfg.URLSchemes) > 0 {
		opts.URLSchemes = append([]string(nil), cfg.URLSchemes...)
	}

	if opts.Icon != "" && !filepath.IsAbs(opts.Icon) {
		opts.Icon = filepath.Join(opts.WorkDir, opts.Icon)
	}
	if opts.MacOSIcon != "" && !filepath.IsAbs(opts.MacOSIcon) {
		opts.MacOSIcon = filepath.Join(opts.WorkDir, opts.MacOSIcon)
	}

	goos, goarch, err := effectiveTarget(opts)
	if err != nil {
		return "", err
	}
	opts.TargetOS = goos
	opts.TargetArch = goarch

	name := inferAppName(opts, cfg)
	if err := validateBundleName(name); err != nil {
		return "", err
	}

	// Auto-compile i18n catalogs before go build when configured.
	var langs []string
	if cfg != nil && cfg.I18n != nil && !opts.NoI18n {
		dir := cfg.Path(cfg.I18n.Dir)
		srcFile := filepath.Join(dir, cfg.I18n.Source+".json")
		if _, serr := os.Stat(srcFile); serr == nil {
			res, gerr := i18ncmd.Generate(i18ncmd.GenOptions{
				Dir:    dir,
				Source: cfg.I18n.Source,
				Lookup: cfg.I18n.Lookup,
			})
			if gerr != nil {
				return "", fmt.Errorf("i18n gen: %w", gerr)
			}
			langs = res.Languages
		}
	}
	if len(langs) == 0 && cfg != nil && cfg.I18n != nil {
		langs, _ = cfg.DiscoverLanguages()
	}

	// Auto-compile portable *.etch.mat custom shaders before go build.
	if !opts.NoMaterials {
		if _, merr := CompileMaterials(MaterialOptions{
			WorkDir:  opts.WorkDir,
			TargetOS: goos,
		}); merr != nil {
			return "", fmt.Errorf("materials gen: %w", merr)
		}
	}

	if opts.Out == "" && cfg.HasFile() && cfg.Out != "" {
		// Inside etch.json ("out": "dist"), write into dist/<os>-<arch>/...
		opts.Out = filepath.Join(cfg.Path(cfg.Out), goos+"-"+goarch)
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
			return buildDarwinAppBundle(opts, cfg, name, ldflags, langs)
		case "windows":
			return buildWindowsBundle(opts, cfg, name, ldflags)
		case "linux":
			return buildLinuxAppDir(opts, cfg, name, ldflags)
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
	} else {
		if !filepath.IsAbs(outPath) {
			outPath = filepath.Join(opts.WorkDir, outPath)
		}
		if st, err := os.Stat(outPath); err == nil && st.IsDir() {
			outPath = filepath.Join(outPath, name)
			if goos == "windows" && !strings.HasSuffix(strings.ToLower(outPath), ".exe") {
				outPath += ".exe"
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(outPath), 0o755); err != nil {
		return "", err
	}
	if goos == "darwin" && goarch == "universal" {
		if err := buildDarwinUniversalBinary(opts, outPath, ldflags); err != nil {
			return "", err
		}
		return outPath, nil
	}
	if err := runGoBuild(opts.WorkDir, opts.Pkg, outPath, opts.Tags, ldflags, goos, goarch); err != nil {
		return "", err
	}
	return outPath, nil
}

func buildDarwinUniversalBinary(opts Options, outPath, ldflags string) error {
	armOut := outPath + ".arm64.tmp"
	amdOut := outPath + ".amd64.tmp"
	defer os.Remove(armOut)
	defer os.Remove(amdOut)
	if err := runGoBuild(opts.WorkDir, opts.Pkg, armOut, opts.Tags, ldflags, "darwin", "arm64"); err != nil {
		return err
	}
	if err := runGoBuild(opts.WorkDir, opts.Pkg, amdOut, opts.Tags, ldflags, "darwin", "amd64"); err != nil {
		return err
	}
	return WriteUniversal(outPath, armOut, amdOut)
}

func buildDarwinAppBundle(opts Options, cfg *appconfig.Config, name, ldflags string, langs []string) (string, error) {
	finalDir := opts.Out
	if finalDir == "" {
		finalDir = filepath.Join(opts.WorkDir, name+".app")
	} else {
		if !filepath.IsAbs(finalDir) {
			finalDir = filepath.Join(opts.WorkDir, finalDir)
		}
		if st, err := os.Stat(finalDir); err == nil && st.IsDir() && !strings.HasSuffix(finalDir, ".app") {
			finalDir = filepath.Join(finalDir, name+".app")
		} else if !strings.HasSuffix(finalDir, ".app") {
			// If cfg.HasFile() used Out/<goos>-<goarch>, put <name>.app inside that directory.
			if cfg != nil && cfg.HasFile() && opts.Out == filepath.Join(cfg.Path(cfg.Out), opts.TargetOS+"-"+opts.TargetArch) {
				finalDir = filepath.Join(finalDir, name+".app")
			} else {
				finalDir += ".app"
			}
		}
	}
	if err := os.MkdirAll(filepath.Dir(finalDir), 0o755); err != nil {
		return "", err
	}

	stageDir, err := os.MkdirTemp(filepath.Dir(finalDir), ".staging-app-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stageDir)

	contentsDir := filepath.Join(stageDir, "Contents")
	macOSDir := filepath.Join(contentsDir, "MacOS")
	resDir := filepath.Join(contentsDir, "Resources")
	for _, d := range []string{macOSDir, resDir} {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return "", err
		}
	}

	binPath := filepath.Join(macOSDir, name)
	if opts.TargetArch == "universal" {
		if err := buildDarwinUniversalBinary(opts, binPath, ldflags); err != nil {
			return "", err
		}
	} else {
		if err := runGoBuild(opts.WorkDir, opts.Pkg, binPath, opts.Tags, ldflags, opts.TargetOS, opts.TargetArch); err != nil {
			return "", err
		}
	}

	var iconFile, iconName string
	if opts.Icon != "" || opts.MacOSIcon != "" {
		minVer := "13.0"
		if cfg != nil && cfg.MacOS.MinVersion != "" {
			minVer = cfg.MacOS.MinVersion
		}
		resIcon, ierr := iconcmd.Resolve(iconcmd.ResolveOptions{
			TargetOS:         "darwin",
			Icon:             opts.Icon,
			MacOSIcon:        opts.MacOSIcon,
			MinSystemVersion: minVer,
			Warn:             func(m string) { fmt.Fprintf(os.Stderr, "etch build: warning: %s\n", m) },
		})
		if ierr != nil {
			return "", ierr
		}
		if len(resIcon.AssetsCar) > 0 {
			if err := os.WriteFile(filepath.Join(resDir, "Assets.car"), resIcon.AssetsCar, 0o644); err != nil {
				return "", err
			}
			iconName = resIcon.IconName
		}
		if len(resIcon.ICNS) > 0 {
			iconFile = resIcon.ICNSName
			if iconFile == "" {
				iconFile = "AppIcon.icns"
			}
			if err := os.WriteFile(filepath.Join(resDir, iconFile), resIcon.ICNS, 0o644); err != nil {
				return "", err
			}
		}
	}

	if cfg != nil {
		resFiles, err := cfg.CollectResources(opts.TargetOS, opts.TargetArch)
		if err != nil {
			return "", err
		}
		if err := copyResources(resFiles, resDir); err != nil {
			return "", err
		}
	}

	if len(langs) > 0 {
		if err := WriteLocalizations(resDir, langs); err != nil {
			return "", err
		}
	}

	plistBytes := BuildInfoPlist(opts, cfg, name, iconFile, iconName, langs)
	if err := os.WriteFile(filepath.Join(contentsDir, "Info.plist"), plistBytes, 0o644); err != nil {
		return "", err
	}
	if err := os.WriteFile(filepath.Join(contentsDir, "PkgInfo"), []byte("APPL????"), 0o644); err != nil {
		return "", err
	}

	if runtime.GOOS == "darwin" && !opts.SkipSign {
		if out, serr := exec.Command("codesign", "--force", "--sign", "-", stageDir).CombinedOutput(); serr != nil {
			return "", fmt.Errorf("ad-hoc codesign failed: %w\n%s", serr, strings.TrimSpace(string(out)))
		}
	}

	if err := replacePath(stageDir, finalDir); err != nil {
		return "", err
	}
	return finalDir, nil
}

func buildWindowsBundle(opts Options, cfg *appconfig.Config, name, ldflags string) (string, error) {
	outPath := opts.Out
	if outPath == "" {
		outPath = filepath.Join(opts.WorkDir, name+".exe")
	} else {
		if !filepath.IsAbs(outPath) {
			outPath = filepath.Join(opts.WorkDir, outPath)
		}
		if st, err := os.Stat(outPath); err == nil && st.IsDir() {
			outPath = filepath.Join(outPath, name+".exe")
		} else if cfg != nil && cfg.HasFile() && opts.Out == filepath.Join(cfg.Path(cfg.Out), opts.TargetOS+"-"+opts.TargetArch) {
			outPath = filepath.Join(outPath, name+".exe")
		} else if !strings.HasSuffix(strings.ToLower(outPath), ".exe") {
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

	var icoBytes []byte
	if opts.Icon != "" || opts.MacOSIcon != "" {
		resIcon, err := iconcmd.Resolve(iconcmd.ResolveOptions{
			TargetOS:  "windows",
			Icon:      opts.Icon,
			MacOSIcon: opts.MacOSIcon,
		})
		if err != nil {
			return "", err
		}
		icoBytes = resIcon.ICO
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

	var displayName, copyright string
	if cfg != nil {
		displayName = cfg.Windows.DisplayName
		copyright = cfg.Copyright
	}
	sysoPath, err := writeWindowsSyso(pkgDir, opts.TargetArch, name, displayName, opts.BundleID, opts.Version, copyright, icoBytes)
	if err != nil {
		return "", err
	}
	defer os.Remove(sysoPath)

	stageDir, err := os.MkdirTemp(filepath.Dir(outPath), ".staging-win-*")
	if err != nil {
		return "", err
	}
	defer os.RemoveAll(stageDir)

	stagedExe := filepath.Join(stageDir, filepath.Base(outPath))
	if err := runGoBuild(opts.WorkDir, opts.Pkg, stagedExe, opts.Tags, ldflags, opts.TargetOS, opts.TargetArch); err != nil {
		return "", err
	}
	if cfg != nil {
		resFiles, err := cfg.CollectResources(opts.TargetOS, opts.TargetArch)
		if err != nil {
			return "", err
		}
		if err := copyResources(resFiles, stageDir); err != nil {
			return "", err
		}
	}
	if err := replacePath(stagedExe, outPath); err != nil {
		return "", err
	}
	// Copy collected resources beside outPath as well.
	if cfg != nil {
		resFiles, _ := cfg.CollectResources(opts.TargetOS, opts.TargetArch)
		_ = copyResources(resFiles, filepath.Dir(outPath))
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

func replacePath(src, dst string) error {
	old := ""
	if _, err := os.Lstat(dst); err == nil {
		old = filepath.Join(filepath.Dir(dst), fmt.Sprintf(".old-%d-%s", os.Getpid(), filepath.Base(dst)))
		_ = os.RemoveAll(old)
		if err := os.Rename(dst, old); err != nil {
			return err
		}
	}
	if err := os.Rename(src, dst); err != nil {
		if old != "" {
			_ = os.Rename(old, dst)
		}
		return err
	}
	if old != "" {
		_ = os.RemoveAll(old)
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

func xmlEscape(s string) string {
	r := strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")
	return r.Replace(s)
}
