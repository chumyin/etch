//go:build windows && (amd64 || arm64)

package windows

import (
	"unicode/utf16"
	"unsafe"

	"github.com/ekesti/etch/internal/os/driver"
)

// Input methods ask for the text around the caret with WM_IME_REQUEST:
// IMR_DOCUMENTFEED to convert in context, and IMR_RECONVERTSTRING to
// convert again what was typed, whose range IMR_CONFIRMRECONVERTSTRING
// then settles. The composition that follows replaces that range.

const (
	wmImeRequest              = 0x0288
	imrReconvertString        = 0x0004
	imrConfirmReconvertString = 0x0005
	imrDocumentFeed           = 0x0007
)

// reconvertString is RECONVERTSTRING, which the string follows in memory.
// Lengths count UTF-16 units; offsets, bytes from the string's start.
type reconvertString struct {
	Size, Version, StrLen, StrOffset, CompStrLen, CompStrOffset, TargetStrLen, TargetStrOffset uint32
}

// imeRequest answers WM_IME_REQUEST.
func (s *surface) imeRequest(wp, lp uintptr) uintptr {
	if !s.input.Active {
		return 0
	}
	units := utf16Units(s.input.Text)
	var context driver.TextContext
	start, end := unitOffset(s.input.Text, s.input.Start), unitOffset(s.input.Text, s.input.End)
	if c := s.input.Client; c != nil {
		context = driver.ClientTextContext(c)
		units = utf16Units(context.Text)
		start, end = context.Start, context.End
	}
	switch wp {
	case imrDocumentFeed, imrReconvertString:
		head := uint32(unsafe.Sizeof(reconvertString{}))
		size := head + uint32(len(units))*2
		if lp == 0 {
			return uintptr(size)
		}
		rs := (*reconvertString)(native(lp))
		if rs.Size < size {
			return 0
		}
		*rs = reconvertString{Size: size, StrLen: uint32(len(units)), StrOffset: head,
			CompStrLen: uint32(end - start), CompStrOffset: uint32(start) * 2,
			TargetStrLen: uint32(end - start), TargetStrOffset: uint32(start) * 2}
		copy(unsafe.Slice((*uint16)(unsafe.Add(native(lp), head)), len(units)), units)
		return uintptr(size)
	case imrConfirmReconvertString:
		rs := (*reconvertString)(native(lp))
		from := int(rs.CompStrOffset / 2)
		to := from + int(rs.CompStrLen)
		if from < 0 || to > len(units) {
			return 0
		}
		if s.input.Client != nil {
			r := context.Range(driver.TextRange{Start: from, End: to})
			s.reconvert = &[2]int{r.Start, r.End}
		} else {
			s.reconvert = &[2]int{runeOffset(units, from), runeOffset(units, to)}
		}
		return 1
	}
	return 0
}

// composed sends what an input method composed or committed, in place of
// the text it reconverts, if any.
func (s *surface) composed(ev driver.SurfaceEvent) {
	if r := s.reconvert; r != nil {
		ev.Replace, ev.From, ev.To = true, r[0], r[1]
		s.reconvert = nil
	}
	if c := s.input.Client; c != nil {
		var r *driver.TextRange
		if ev.Replace {
			rangeWanted := driver.TextRange{Start: ev.From, End: ev.To}
			r = &rangeWanted
		}
		if ev.Kind == driver.TextInput {
			s.clientComposition.Replace(c, r, ev.Text)
		} else {
			s.clientComposition.Reset()
			runes := []rune(ev.Text)
			var sel driver.TextRange
			if ev.CompositionSelEnd > ev.CompositionSelStart {
				s0 := min(max(ev.CompositionSelStart, 0), len(runes))
				s1 := min(max(ev.CompositionSelEnd, s0), len(runes))
				sel = driver.TextRange{
					Start: driver.UTF16Len(string(runes[:s0])),
					End:   driver.UTF16Len(string(runes[:s1])),
				}
			} else {
				caret := driver.UTF16Len(string(runes[:min(max(ev.Caret, 0), len(runes))]))
				sel = driver.TextRange{Start: caret, End: caret}
			}
			c.SetMarkedText(r, ev.Text, sel)
		}
		return
	}
	s.send(ev)
}

// unitOffset returns the UTF-16 offset of rune i of s.
func unitOffset(s string, i int) int {
	n := 0
	for _, r := range s {
		if i == 0 {
			break
		}
		n += utf16.RuneLen(r)
		i--
	}
	return n
}

// runeOffset returns the rune offset of UTF-16 unit i.
func runeOffset(units []uint16, i int) int {
	return len(utf16.Decode(units[:i]))
}
