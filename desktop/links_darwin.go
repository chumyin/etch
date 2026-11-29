//go:build darwin && !ios

package desktop

import "github.com/ekesti/etch/internal/darwin"

func enableNotificationSenders() { darwin.EnableNotificationSenders() }
