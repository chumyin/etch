//go:build linux && !android && (amd64 || arm64)

package gl

import "unsafe"

const (
	glScissorTest        = 0x0C11
	glColorBufferBit     = 0x4000
	glUnsignedByte       = 0x1401
	glTexture2D          = 0x0DE1
	glTexture0           = 0x84C0
	glTextureMinFilter   = 0x2801
	glTextureMagFilter   = 0x2800
	glTextureWrapS       = 0x2802
	glTextureWrapT       = 0x2803
	glLinear             = 0x2601
	glNearest            = 0x2600
	glClampToEdge        = 0x812F
	glR8                 = 0x8229
	glRG8                = 0x822B
	glRGBA8              = 0x8058
	glRGBA               = 0x1908
	glUnpackAlignment    = 0x0CF5
	glUnpackRowLength    = 0x0CF2
	glPackAlignment      = 0x0D05
	glInfoLogLength      = 0x8B84
	glVersion            = 0x1F02
	glRenderer           = 0x1F01
	glFramebuffer        = 0x8D40
	glColorAttachment0   = 0x8CE0
	glFramebufferBinding = 0x8CA6
	glReadFramebuffer    = 0x8CA8
	glDrawFramebuffer    = 0x8CA9
	glNoError            = 0
)

func newTexture(internal int32, format uint32, w, h int, pix []byte, stride int) uint32 {
	var tex uint32
	glGenTextures(1, &tex)
	glBindTexture(glTexture2D, tex)
	glTexParameteri(glTexture2D, glTextureMinFilter, glLinear)
	glTexParameteri(glTexture2D, glTextureMagFilter, glLinear)
	glTexParameteri(glTexture2D, glTextureWrapS, glClampToEdge)
	glTexParameteri(glTexture2D, glTextureWrapT, glClampToEdge)
	var data unsafe.Pointer
	if len(pix) > 0 {
		data = unsafe.Pointer(&pix[0])
		unpack(stride, internal)
	}
	glTexImage2D(glTexture2D, 0, internal, int32(w), int32(h), 0, format, glUnsignedByte, data)
	unpackReset()
	return tex
}

func unpack(stride int, internal int32) {
	bpp := 4
	switch internal {
	case glR8:
		bpp = 1
	case glRG8:
		bpp = 2
	}
	glPixelStorei(glUnpackAlignment, 1)
	glPixelStorei(glUnpackRowLength, int32(stride/bpp))
}

func unpackReset() {
	glPixelStorei(glUnpackAlignment, 4)
	glPixelStorei(glUnpackRowLength, 0)
}
