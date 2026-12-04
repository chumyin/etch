//go:build darwin && !ios

package desktop

import "github.com/ekesti/etch/internal/os/darwin"

func enableNotificationSenders() { darwin.EnableNotificationSenders() }
