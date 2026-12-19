package main

import (
	"fmt"
	"os"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/ui"
)

func main() {
	m := NewModel()
	etch.App.SetName("Etch Controls & Forms")
	etch.App.WhenReady(func() {
		view := ui.New(func(c *ui.Ctx) {
			Root(c, m)
		})
		_, err := etch.NewWindow(etch.WindowOptions{
			Title:     "Etch — Controls & Forms Showcase",
			Width:     1040,
			Height:    780,
			MinWidth:  760,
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
