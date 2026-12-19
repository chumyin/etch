package main

import (
	"log"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/ui"
)

func main() {
	m := NewModel()
	view := ui.New(func(c *ui.Ctx) {
		Root(c, m)
	})
	etch.App.WhenReady(func() {
		if _, err := etch.NewWindow(etch.WindowOptions{
			Title:     "Etch — Canvas, SVG & Images",
			Width:     900,
			Height:    640,
			MinWidth:  680,
			MinHeight: 480,
			Content:   view.Content(),
		}); err != nil {
			log.Fatal(err)
		}
	})
	log.Fatal(etch.App.Run())
}
