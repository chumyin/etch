package ui

var (
	envDisabledKey  = NewContext(false)
	envTextStyleKey = NewContext(TextStyle{})
	envFgKey        = NewContext(Color{})
)

func EnvDisabled() ContextKey[bool]       { return envDisabledKey }
func EnvTextStyle() ContextKey[TextStyle] { return envTextStyleKey }
func EnvFg() ContextKey[Color]            { return envFgKey }

func WithDisabled(c *Ctx, disabled bool, body func()) { Provide(c, envDisabledKey, disabled, body) }
func WithFg(c *Ctx, fg Color, body func())            { Provide(c, envFgKey, fg, body) }

// WithTextStyle provides default TextStyle fields to descendant Text, TextState,
// and RichText nodes; non-zero fields override inherited EnvTextStyle fields.
func WithTextStyle(c *Ctx, style TextStyle, body func()) {
	var base TextStyle
	if c != nil && c.v != nil {
		base = c.effectiveEnvTextStyle(false)
	}
	Provide(c, envTextStyleKey, mergeTextStyleOver(base, style), body)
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
	if over.TabSize != 0 {
		out.TabSize = over.TabSize
	}
	return out
}

func (c *Ctx) isBuiltinEnvKey(keyID uint32) bool {
	return keyID == envDisabledKey.id || keyID == envTextStyleKey.id || keyID == envFgKey.id
}
func (c *Ctx) hasEnvDisabled() bool { return c != nil && (c.envDisabled || c.envDisabledState != nil) }
func (c *Ctx) effectiveEnvDisabled(record bool) bool {
	if c == nil || c.v == nil {
		return false
	}
	if record && (c.envDisabled || c.envDisabledState != nil) {
		c.recordContextRead(envDisabledKey.id)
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
		c.recordContextRead(envTextStyleKey.id)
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
		c.recordContextRead(envFgKey.id)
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
	c.envDisabled, c.envDisabledState = false, nil
	c.hasEnvTextStyle, c.envTextStyle, c.envTextStyleState = false, TextStyle{}, nil
	c.hasEnvFg, c.envFg, c.envFgState = false, Color{}, nil
	var gotDis, gotTS, gotFg bool
	for i := len(c.ctxStack) - 1; i >= 0 && !(gotDis && gotTS && gotFg); i-- {
		e := c.ctxStack[i]
		switch e.keyID {
		case envDisabledKey.id:
			if !gotDis {
				gotDis = true
				if st, ok := e.state.(*State[bool]); ok {
					c.envDisabledState = st
				} else if v, ok := e.val.(bool); ok {
					c.envDisabled = v
				}
			}
		case envTextStyleKey.id:
			if !gotTS {
				gotTS = true
				if st, ok := e.state.(*State[TextStyle]); ok {
					c.envTextStyleState, c.hasEnvTextStyle = st, st != nil
				} else if v, ok := e.val.(TextStyle); ok {
					c.envTextStyle, c.hasEnvTextStyle = v, true
				}
			}
		case envFgKey.id:
			if !gotFg {
				gotFg = true
				if st, ok := e.state.(*State[Color]); ok {
					c.envFgState, c.hasEnvFg = st, st != nil
				} else if v, ok := e.val.(Color); ok {
					c.envFg, c.hasEnvFg = v, true
				}
			}
		}
	}
}
