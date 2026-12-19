package main

import (
	"log"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/ui"
)

func main() {
	etch.App.SetName("Hello Etch")
	m := NewModel()
	view := ui.New(func(c *ui.Ctx) { Root(c, m) })

	etch.App.WhenReady(func() {
		if _, err := etch.NewWindow(etch.WindowOptions{
			Title:           "Hello Etch",
			Width:           420,
			Height:          280,
			BackgroundColor: "light-dark(#f8fafc, #0f172a)",
			Content:         view.Content(),
		}); err != nil {
			log.Fatal(err)
		}
	})
	log.Fatal(etch.App.Run())
}
