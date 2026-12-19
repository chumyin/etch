package main

import (
	"log"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/i18n"
	"github.com/ekesti/etch/ui"
)

func main() {
	i18n.RegisterCatalog("workspace-app", "en", workspaceLocales, len(wsCatalog))
	m := NewModel()
	m.WireLiveWindows()

	etch.App.WhenReady(func() {
		view := ui.New(func(c *ui.Ctx) {
			Root(c, m)
		})
		if _, err := etch.NewWindow(etch.WindowOptions{
			Title:     "Etch Workspace",
			Width:     1120,
			Height:    720,
			MinWidth:  780,
			MinHeight: 500,
			StateKey:  "example-workspace-main",
			Content:   view.Content(),
		}); err != nil {
			log.Fatalf("NewWindow: %v", err)
		}
	})

	if err := etch.App.Run(); err != nil {
		log.Fatalf("App.Run: %v", err)
	}
}
