package ui

// Built-in cascading environment keys for subtree propagation of Disabled,
// default text styling/foreground color, and UI density scaling.
var (
	EnvDisabled  = NewContext(false)
	EnvTextStyle = NewContext(TextStyle{})
	EnvFg        = NewContext(Color{})
	EnvDensity   = NewContext(float32(1))
)

// WithTextStyle provides default TextStyle fields to descendant Text, TextState,
// and RichText nodes. Any non-zero field on style overrides the inherited parent
// EnvTextStyle field; zero fields continue to inherit.
func WithTextStyle(c *Ctx, style TextStyle, body func()) {
	var base TextStyle
	if c != nil && c.v != nil {
		base = c.effectiveEnvTextStyle(false)
	}
	merged := mergeTextStyleOver(base, style)
	Provide(c, EnvTextStyle, merged, body)
}

func mergeTextStyleOver(base, over TextStyle) TextStyle {
	out := base
	if over.Family != "" {
		out.Family = over.Family
	}
	if over.Size != 0 {
		out.Size = over.Size
	}
	if over.Weight != 0 {
		out.Weight = over.Weight
	}
	if over.Italic {
		out.Italic = true
	}
	if over.LineHeight != 0 {
		out.LineHeight = over.LineHeight
	}
	if over.LetterSpacing != 0 {
		out.LetterSpacing = over.LetterSpacing
	}
	if over.Features != "" {
		out.Features = over.Features
	}
	if over.Lang != "" {
		out.Lang = over.Lang
	}
	return out
}

func (c *Ctx) isBuiltinEnvKey(keyID uint32) bool {
	return keyID == EnvDisabled.id || keyID == EnvTextStyle.id || keyID == EnvFg.id || keyID == EnvDensity.id
}

func (c *Ctx) hasEnvDisabled() bool {
	return c != nil && (c.envDisabled || c.envDisabledState != nil)
}

func (c *Ctx) effectiveEnvDisabled(record bool) bool {
	if c == nil || c.v == nil {
		return false
	}
	if record && (c.envDisabled || c.envDisabledState != nil) {
		c.recordContextRead(EnvDisabled.id)
	}
	if c.envDisabledState != nil {
		return c.envDisabledState.Get(c)
	}
	return c.envDisabled
}

func (c *Ctx) effectiveEnvTextStyle(record bool) TextStyle {
	if c == nil || c.v == nil {
		return TextStyle{}
	}
	if record && (c.hasEnvTextStyle || c.envTextStyleState != nil) {
		c.recordContextRead(EnvTextStyle.id)
	}
	if c.envTextStyleState != nil {
		return c.envTextStyleState.Get(c)
	}
	if c.hasEnvTextStyle {
		return c.envTextStyle
	}
	return TextStyle{}
}

func (c *Ctx) effectiveEnvFg(record bool) (Color, bool) {
	if c == nil || c.v == nil {
		return Color{}, false
	}
	if record && (c.hasEnvFg || c.envFgState != nil) {
		c.recordContextRead(EnvFg.id)
	}
	if c.envFgState != nil {
		return c.envFgState.Get(c), true
	}
	if c.hasEnvFg {
		return c.envFg, true
	}
	return Color{}, false
}

func (c *Ctx) syncEnvCache() {
	c.envDisabled = false
	c.envDisabledState = nil
	c.hasEnvTextStyle = false
	c.envTextStyle = TextStyle{}
	c.envTextStyleState = nil
	c.hasEnvFg = false
	c.envFg = Color{}
	c.envFgState = nil
	if len(c.ctxStack) == 0 {
		return
	}
	var gotDis, gotTS, gotFg bool
	for i := len(c.ctxStack) - 1; i >= 0; i-- {
		e := c.ctxStack[i]
		switch e.keyID {
		case EnvDisabled.id:
			if !gotDis {
				gotDis = true
				if e.state != nil {
					if st, ok := e.state.(*State[bool]); ok {
						c.envDisabledState = st
					}
				} else if v, ok := e.val.(bool); ok {
					c.envDisabled = v
				}
			}
		case EnvTextStyle.id:
			if !gotTS {
				gotTS = true
				if e.state != nil {
					if st, ok := e.state.(*State[TextStyle]); ok {
						c.envTextStyleState = st
						c.hasEnvTextStyle = st != nil
					}
				} else if v, ok := e.val.(TextStyle); ok {
					c.envTextStyle = v
					c.hasEnvTextStyle = true
				}
			}
		case EnvFg.id:
			if !gotFg {
				gotFg = true
				if e.state != nil {
					if st, ok := e.state.(*State[Color]); ok {
						c.envFgState = st
						c.hasEnvFg = st != nil
					}
				} else if v, ok := e.val.(Color); ok {
					c.envFg = v
					c.hasEnvFg = true
				}
			}
		}
		if gotDis && gotTS && gotFg {
			break
		}
	}
}
