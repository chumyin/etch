package main

import (
	"log"

	"github.com/ekesti/etch"
	"github.com/ekesti/etch/i18n"
	"github.com/ekesti/etch/sys/menu"
	"github.com/ekesti/etch/ui"
)

func main() {
	i18n.RegisterCatalog("system-desktop", "en", supportedLocales, len(stringCatalog))
	m := NewModel(nil)
	defer m.Close()

	etch.App.WhenReady(func() {
		menu.SetAppMenu(BuildAppMenu(m))
		view := ui.New(func(c *ui.Ctx) {
			Root(c, m)
		})
		win, err := etch.NewWindow(etch.WindowOptions{
			Title:         "Etch System & Desktop Integration",
			Width:         960,
			Height:        640,
			MinWidth:      640,
			MinHeight:     460,
			TitleBarStyle: etch.TitleBarDefault,
			StateKey:      "example-system-desktop",
			Content:       view.Content(),
		})
		if err != nil {
			log.Fatalf("NewWindow: %v", err)
		}
		m.AttachWindow(win)
	})

	if err := etch.App.Run(); err != nil {
		log.Fatalf("App.Run: %v", err)
	}
}
