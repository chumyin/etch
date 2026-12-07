// Package designsystem demonstrates an external themed component library built
// strictly atop Etch's public ui, kit/*, gfx/*, rt/motion, and sys/* APIs.
package designsystem

import "github.com/ekesti/etch/ui"

// Tokens holds visual design tokens propagated via ui.Context.
type Tokens struct {
	Dark      bool
	Surface   ui.Color
	Card      ui.Color
	Elevated  ui.Color
	Border    ui.Color
	Accent    ui.Color
	AccentDim ui.Color
	Text      ui.Color
	Muted     ui.Color
	Danger    ui.Color
	HoverBg   ui.Color
	PressBg   ui.Color
	Radius    float32
}

// LightTokens returns the default light color palette.
func LightTokens() Tokens {
	return Tokens{
		Dark:      false,
		Surface:   ui.Hex(0xF8FAFC),
		Card:      ui.Hex(0xFFFFFF),
		Elevated:  ui.Hex(0xF1F5F9),
		Border:    ui.Hex(0xE2E8F0),
		Accent:    ui.Hex(0x2563EB),
		AccentDim: ui.Hex(0xDBEAFE),
		Text:      ui.Hex(0x0F172A),
		Muted:     ui.Hex(0x64748B),
		Danger:    ui.Hex(0xDC2626),
		HoverBg:   ui.Hex(0xF1F5F9),
		PressBg:   ui.Hex(0xE2E8F0),
		Radius:    8,
	}
}

// DarkTokens returns the dark theme color palette.
func DarkTokens() Tokens {
	return Tokens{
		Dark:      true,
		Surface:   ui.Hex(0x0F172A),
		Card:      ui.Hex(0x1E293B),
		Elevated:  ui.Hex(0x334155),
		Border:    ui.Hex(0x475569),
		Accent:    ui.Hex(0x60A5FA),
		AccentDim: ui.Hex(0x1E3A8A),
		Text:      ui.Hex(0xF8FAFC),
		Muted:     ui.Hex(0x94A3B8),
		Danger:    ui.Hex(0xF87171),
		HoverBg:   ui.Hex(0x334155),
		PressBg:   ui.Hex(0x475569),
		Radius:    8,
	}
}

// ThemeCtx provides dependency-tracked design tokens across subtrees.
var ThemeCtx = ui.NewContext(LightTokens())

// ProvideTheme supplies reactive light or dark design tokens and default foreground color to body.
func ProvideTheme(c *ui.Ctx, tokens *ui.State[Tokens], body func()) {
	if tokens == nil {
		tok := LightTokens()
		ui.Provide(c, ThemeCtx, tok, func() {
			ui.Provide(c, ui.EnvFg, tok.Text, body)
		})
		return
	}
	ui.ProvideState(c, ThemeCtx, tokens, func() {
		ui.Provide(c, ui.EnvFg, tokens.Get(c).Text, body)
	})
}

// TokensOf subscribes the active scope to design tokens from ThemeCtx.
func TokensOf(c *ui.Ctx) Tokens {
	return ui.Read(c, ThemeCtx)
}
