//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import "embed"

//go:generate go run gen_shaders.go

//go:embed shaders/*.spv shaders.sha256
var embeddedShaders embed.FS
