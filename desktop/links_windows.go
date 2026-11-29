//go:build windows && (amd64 || arm64)

package desktop

import win "github.com/ekesti/etch/internal/windows"

func enableNotificationSenders() {}
func linkNotificationImages()    { win.LinkNotificationImages() }
func linkThumbBars()             { win.LinkThumbBars() }
