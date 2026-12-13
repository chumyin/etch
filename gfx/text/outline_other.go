//go:build !darwin && !(windows && (amd64 || arm64)) && !(linux && !android && (amd64 || arm64))

package text

// glyphPath gives no outline on platforms without a native outline reader.
func glyphPath(*Font, uint32) []PathSeg { return nil }
