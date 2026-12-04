//go:build darwin && !ios

package shell

import "github.com/ekesti/etch/internal/os/darwin"

func enableNotificationSenders() { darwin.EnableNotificationSenders() }
