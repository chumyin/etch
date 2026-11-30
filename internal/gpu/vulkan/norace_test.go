//go:build (linux || darwin) && !android && (amd64 || arm64) && !race

package vulkan

const raceDetectorEnabled = false
