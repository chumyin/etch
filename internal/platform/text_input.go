package platform

import "github.com/ekesti/etch/gfx/geom"

type (
	TextRange        = geom.TextRange
	TextSelection    = geom.TextSelection
	TextInputClient  = geom.TextInputClient
	InputComposition = geom.InputComposition
	TextContext      = geom.TextContext
)

func UTF16Len(s string) int                                { return geom.UTF16Len(s) }
func UTF16ByteOffset(s string, offset int) int             { return geom.UTF16ByteOffset(s, offset) }
func NormalizeTextRange(r TextRange) TextRange             { return geom.NormalizeTextRange(r) }
func ClientTextContext(client TextInputClient) TextContext { return geom.ClientTextContext(client) }
func clientTextContext(client TextInputClient, before, after int) TextContext {
	return geom.ClientTextContextWindow(client, before, after)
}
func ClientDeleteRange(client TextInputClient, offset, count int) TextRange {
	return geom.ClientDeleteRange(client, offset, count)
}
