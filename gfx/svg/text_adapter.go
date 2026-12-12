package svg

import "github.com/ekesti/etch/gfx/text"

type textSystemShaper struct {
	sys *text.System
}

// NewTextSystemShaper adapts a gfx/text.System to shape SVG <text> elements.
func NewTextSystemShaper(sys *text.System) TextShaper {
	if sys == nil {
		return nil
	}
	return textSystemShaper{sys: sys}
}

func (s textSystemShaper) Layout(content string, st TextStyle) *text.Layout {
	if s.sys == nil || content == "" {
		return nil
	}
	return s.sys.Layout(text.Params{
		Text:       content,
		NoWrap:     true,
		KeepSpaces: true,
		Style: text.Style{
			Family:        st.Family,
			Size:          st.Size,
			Weight:        st.Weight,
			Italic:        st.Italic,
			LetterSpacing: st.LetterSpacing,
		},
	})
}
