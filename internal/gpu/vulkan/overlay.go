//go:build (linux || darwin) && !android && (amd64 || arm64)

package vulkan

import (
	"image"
	"time"
	"unsafe"


var (
	_ gpu.SessionResetter = (*Renderer)(nil)
	_ gpu.OverlayRenderer = (*Renderer)(nil)
)


func vkTransitionSrcForLayout(oldLayout uint32) (stage, access uint32) {
	switch oldLayout {
	case vkImageLayoutTransferSrcOptimal:
		return vkPipelineStageTransferBit, vkAccessTransferReadBit
	case vkImageLayoutColorAttachmentOptimal:
		return vkPipelineStageColorAttachmentOutputBit, vkAccessColorAttachmentWriteBit
	case vkImageLayoutPresentSrcKHR:
		return vkPipelineStageBottomOfPipeBit, 0
	case vkImageLayoutShaderReadOnlyOptimal:
		return vkPipelineStageFragmentShaderBit, vkAccessShaderReadBit
	default:
		return vkPipelineStageTopOfPipeBit, 0
	}
}
