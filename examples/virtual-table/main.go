package main

import (
	"log"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/ui"
)

func main() {
	m := NewModel(DefaultRowCount)

	etch.App.WhenReady(func() {
		view := ui.New(func(c *ui.Ctx) {
			Root(c, m)
		})
		if _, err := etch.NewWindow(etch.WindowOptions{
			Title:     "Etch Virtualized Data Table (50,000 Rows)",
			Width:     1080,
			Height:    680,
			MinWidth:  720,
			MinHeight: 420,
			StateKey:  "example-virtual-table",
			Content:   view.Content(),
		}); err != nil {
			log.Fatalf("NewWindow: %v", err)
		}
	})

	if err := etch.App.Run(); err != nil {
		log.Fatalf("App.Run: %v", err)
	}
}
