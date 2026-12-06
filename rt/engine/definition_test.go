package engine_test

import (
	"testing"

	"github.com/ekesti/etch/gfx/text"
	"github.com/ekesti/etch/internal/os/content"
	"github.com/ekesti/etch/internal/os/driver"
	"github.com/ekesti/etch/rt/engine"
)

type defSurfaceStub struct {
	driver.Surface
	gotText string
	gotX    float64
	gotY    float64
	gotFont driver.DefinitionFont
}

func (d *defSurfaceStub) ShowDefinition(word string, x, y float64, font driver.DefinitionFont) bool {
	d.gotText, d.gotX, d.gotY, d.gotFont = word, x, y, font
	return true
}

func TestSurfaceShowDefinitionForwarding(t *testing.T) {
	t.Parallel()
	rt := engine.NewRuntime(engine.RuntimeOptions{Backend: "software"})
	defer rt.Close()
	s := engine.NewSurface(engine.SurfaceOptions{Runtime: rt})
	defer s.Detach()

	if s.CanShowDefinition() {
		t.Fatal("expected CanShowDefinition=false before attaching DefinitionSurface")
	}

	stub := &defSurfaceStub{}
	s.AttachContent(&content.Conn{Surface: stub})
	if !s.CanShowDefinition() {
		t.Fatal("expected CanShowDefinition=true after attaching DefinitionSurface")
	}
	ok := s.ShowDefinition("lexicon", 42, 84, text.Style{Family: "Charter", Size: 17, Weight: 500, Italic: true})
	if !ok {
		t.Fatal("ShowDefinition returned false")
	}
	if stub.gotText != "lexicon" || stub.gotX != 42 || stub.gotY != 84 ||
		stub.gotFont.Family != "Charter" || stub.gotFont.Size != 17 || stub.gotFont.Weight != 500 || !stub.gotFont.Italic {
		t.Fatalf("unexpected ShowDefinition payload: text=%q x=%v y=%v font=%+v",
			stub.gotText, stub.gotX, stub.gotY, stub.gotFont)
	}
}
