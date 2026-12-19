package main

import (
	"log"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/ui"
)

func main() {
	etch.App.SetName("Etch Layout Gallery")
	m := NewModel()
	view := ui.New(func(c *ui.Ctx) { Root(c, m) })

	etch.App.WhenReady(func() {
		if _, err := etch.NewWindow(etch.WindowOptions{
			Title:           "Etch Layout Gallery",
			Width:           920,
			Height:          720,
			MinWidth:        360,
			MinHeight:       420,
			BackgroundColor: "light-dark(#f8fafc, #0b1120)",
			Content:         view.Content(),
		}); err != nil {
			log.Fatal(err)
		}
	})
	log.Fatal(etch.App.Run())
}
