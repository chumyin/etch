package main

import (
	"fmt"
	"os"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/ui"
)

func main() {
	m := NewModel(nil)
	etch.App.SetName("Etch DnD, Gestures & Clipboard")
	etch.App.WhenReady(func() {
		view := ui.New(func(c *ui.Ctx) {
			Root(c, m)
		})
		_, err := etch.NewWindow(etch.WindowOptions{
			Title:     "Etch — DnD, Gestures & Clipboard",
			Width:     1080,
			Height:    760,
			MinWidth:  780,
			MinHeight: 560,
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
