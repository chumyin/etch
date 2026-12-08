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

func must(err error, msg string) {
	if err != nil {
		fmt.Fprintf(os.Stderr, "%s: %v\n", msg, err)
		os.Exit(1)
	}
}
func main() {
	src, err := os.ReadFile("shaders.metal")
	must(err, "read shaders.metal")
	airPath := "shaders.air"
	defer os.Remove(airPath)
	must(xcrunCommand("-sdk", "macosx", "metal", "-c", "-O2", "-std=metal3.0", "-mmacosx-version-min=13.0", "shaders.metal", "-o", airPath).Run(), "xcrun metal compile failed")
	must(xcrunCommand("-sdk", "macosx", "metallib", airPath, "-o", "shaders.metallib").Run(), "xcrun metallib link failed")
	sum := sha256.Sum256(src)
	must(os.WriteFile("shaders.sha256", []byte(hex.EncodeToString(sum[:])+"\n"), 0644), "write shaders.sha256")
}
