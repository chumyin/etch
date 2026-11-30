//go:build ignore

package main

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"os"
	"os/exec"
	"strings"
)

func xcrunCommand(args ...string) *exec.Cmd {
	bin := "xcrun"
	if _, err := os.Stat("/usr/bin/xcrun"); err == nil {
		bin = "/usr/bin/xcrun"
	}
	cmd := exec.Command(bin, args...)
	// Strip Nix/SDK overrides so macOS system MetalToolchain cryptexd lookup works under direnv.
	var cleanEnv []string
	for _, kv := range os.Environ() {
		if strings.HasPrefix(kv, "DEVELOPER_DIR=") || strings.HasPrefix(kv, "SDKROOT=") {
			continue
		}
		cleanEnv = append(cleanEnv, kv)
	}
	cmd.Env = cleanEnv
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	return cmd
}

func main() {
	src, err := os.ReadFile("shaders.metal")
	if err != nil {
		fmt.Fprintf(os.Stderr, "read shaders.metal: %v\n", err)
		os.Exit(1)
	}

	airPath := "shaders.air"
	defer os.Remove(airPath)

	if err := xcrunCommand("-sdk", "macosx", "metal", "-c", "-O2", "-std=metal3.0", "-mmacosx-version-min=13.0", "shaders.metal", "-o", airPath).Run(); err != nil {
		fmt.Fprintf(os.Stderr, "xcrun metal compile failed: %v\n", err)
		os.Exit(1)
	}

	if err := xcrunCommand("-sdk", "macosx", "metallib", airPath, "-o", "shaders.metallib").Run(); err != nil {
		fmt.Fprintf(os.Stderr, "xcrun metallib link failed: %v\n", err)
		os.Exit(1)
	}

	sum := sha256.Sum256(src)
	if err := os.WriteFile("shaders.sha256", []byte(hex.EncodeToString(sum[:])+"\n"), 0644); err != nil {
		fmt.Fprintf(os.Stderr, "write shaders.sha256: %v\n", err)
		os.Exit(1)
	}
}
