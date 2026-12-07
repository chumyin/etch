package ui

import (
	"testing"

	"github.com/ekesti/etch/rt/engine"
)

func TestInvariantReleaseNewViewDisablesDevState(t *testing.T) {
	t.Parallel()
	rt := engine.NewRuntime(engine.RuntimeOptions{})
	v := NewView(rt, func(c *Ctx) {
		Box(c).Size(Px(40), Px(20))
	}, ViewOptions{})
	if v.dev != nil {
		t.Fatalf("expected v.dev == nil in release NewView without EnableDev, got %+v", v.dev)
	}
}
