package d3d12

import _ "embed"

//go:embed shaders.hlsl
var embeddedHLSL string

// EmbeddedHLSL returns the embedded HLSL SM 6.6 shader source.
func EmbeddedHLSL() string { return embeddedHLSL }
