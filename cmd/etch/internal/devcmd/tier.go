package devcmd

import (
	"path/filepath"
	"strings"

	"github.com/ekesti/etch/cmd/etch/internal/tier0"
	"github.com/ekesti/etch/internal/devparam"
)

type reloadTier uint8

const (
	tier0Noop reloadTier = iota
	tier0ParamPatch
	tier1ProcessSwap
	tier3HostRestart
)

func (t reloadTier) String() string {
	switch t {
	case tier0Noop:
		return "tier0-noop"
	case tier0ParamPatch:
		return "tier0-patch"
	case tier1ProcessSwap:
		return "tier1-swap"
	case tier3HostRestart:
		return "tier3-host"
	default:
		return "unknown"
	}
}

type reloadDecision struct {
	Tier       reloadTier
	Reason     string
	Patches    []devparam.Patch
	TokenFiles []string
}

func isHostShellFile(workDir, filePath string) bool {
	if strings.HasSuffix(strings.ToLower(filepath.Base(filePath)), ".etch.wgsl") {
		return false
	}
	ext := strings.ToLower(filepath.Ext(filePath))
	switch ext {
	case ".m", ".mm", ".c", ".h", ".metal", ".wgsl", ".hlsl":
		return true
	}

	slash := filepath.ToSlash(filepath.Clean(filePath))
	if workDir != "" {
		if rel, err := filepath.Rel(workDir, filePath); err == nil && !strings.HasPrefix(rel, "..") {
			slash = filepath.ToSlash(rel)
		}
	}
	slash = strings.TrimPrefix(slash, "./")
	for _, prefix := range []string{"internal/devhost/", "internal/gpu/", "internal/os/", "gfx/"} {
		if strings.HasPrefix(slash, prefix) || strings.Contains(slash, "/"+prefix) {
			return true
		}
	}
	return false
}

func classifyReloadEvent(ev watchEvent, workDir string, t0 *tier0.Engine) reloadDecision {
	if ev.Kind&changeNative != 0 {
		return reloadDecision{
			Tier:   tier3HostRestart,
			Reason: shortFileList(workDir, ev.NativeFiles),
		}
	}
	for _, f := range ev.GoFiles {
		if isHostShellFile(workDir, f) {
			return reloadDecision{
				Tier:   tier3HostRestart,
				Reason: shortFileList(workDir, []string{f}),
			}
		}
	}

	if ev.Kind&changeLocale != 0 {
		return reloadDecision{
			Tier:       tier1ProcessSwap,
			Reason:     "i18n · " + shortFileList(workDir, ev.LocaleFiles),
			TokenFiles: ev.TokenFiles,
		}
	}

	if ev.Kind&changeShader != 0 {
		return reloadDecision{
			Tier:       tier1ProcessSwap,
			Reason:     "shader · " + shortFileList(workDir, ev.ShaderFiles),
			TokenFiles: ev.TokenFiles,
		}
	}

	if ev.Kind&changeToken != 0 && ev.Kind&changeGo == 0 {
		return reloadDecision{
			Tier:       tier0ParamPatch,
			Reason:     "tokens",
			TokenFiles: ev.TokenFiles,
		}
	}

	if ev.Kind&changeGo != 0 {
		for _, f := range ev.GoFiles {
			base := filepath.Base(f)
			if base == "go.mod" || base == "go.sum" {
				return reloadDecision{
					Tier:       tier1ProcessSwap,
					Reason:     base,
					TokenFiles: ev.TokenFiles,
				}
			}
		}
		if t0 != nil {
			patches, canTier0, reason := t0.DiffFiles(ev.GoFiles)
			if canTier0 {
				if len(patches) == 0 && len(ev.TokenFiles) == 0 {
					return reloadDecision{
						Tier:   tier0Noop,
						Reason: "comments/formatting",
					}
				}
				return reloadDecision{
					Tier:       tier0ParamPatch,
					Reason:     "literals",
					Patches:    patches,
					TokenFiles: ev.TokenFiles,
				}
			}
			return reloadDecision{
				Tier:       tier1ProcessSwap,
				Reason:     reason,
				TokenFiles: ev.TokenFiles,
			}
		}
		return reloadDecision{
			Tier:       tier1ProcessSwap,
			Reason:     "go source",
			TokenFiles: ev.TokenFiles,
		}
	}

	return reloadDecision{
		Tier:   tier0Noop,
		Reason: "no matching changes",
	}
}
