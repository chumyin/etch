package main

import (
	"fmt"
	"os"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/ui"
)

func main() {
	m := NewModel()
	etch.App.SetName("Etch Overlays & Navigation")
	etch.App.WhenReady(func() {
		view := ui.New(func(c *ui.Ctx) {
			Root(c, m)
		})
		_, err := etch.NewWindow(etch.WindowOptions{
			Title:     "Etch — Overlays, Split Panes & Navigation",
			Width:     1080,
			Height:    720,
			MinWidth:  760,
			MinHeight: 520,
			Content:   view.Content(),
		})
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			os.Exit(1)
		}
	})
	if err := etch.App.Run(); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
