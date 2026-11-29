//go:build linux && !android && (amd64 || arm64)

package desktop

import "github.com/ekesti/etch/internal/linux"

func enableNotificationSenders() {}
func linkNotificationImages()    { linux.LinkNotificationImages() }
func linkThumbBars()             {}
