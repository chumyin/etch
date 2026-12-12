package driver

import (
	"github.com/ekesti/etch/internal/os/input"
)

type (
	TextRange        = input.TextRange
	TextSelection    = input.TextSelection
	TextInputClient  = input.TextInputClient
	InputComposition = input.InputComposition
	TextContext      = input.TextContext
)

func UTF16Len(s string) int                                { return input.UTF16Len(s) }
func UTF16ByteOffset(s string, offset int) int             { return input.UTF16ByteOffset(s, offset) }
func NormalizeTextRange(r TextRange) TextRange             { return input.NormalizeTextRange(r) }
func ClientTextContext(client TextInputClient) TextContext { return input.ClientTextContext(client) }
func clientTextContext(client TextInputClient, before, after int) TextContext {
	return input.ClientTextContextWindow(client, before, after)
}
func ClientDeleteRange(client TextInputClient, offset, count int) TextRange {
	return input.ClientDeleteRange(client, offset, count)
}
