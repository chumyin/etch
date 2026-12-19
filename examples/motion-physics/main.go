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
			Title:     "Etch — Motion & Physics",
			Width:     860,
			Height:    620,
			MinWidth:  640,
			MinHeight: 460,
			Content:   view.Content(),
		}); err != nil {
			log.Fatal(err)
		}
	})
	log.Fatal(etch.App.Run())
}
