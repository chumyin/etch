//go:build unix

package bootstrap

import (
	"os"
	"os/signal"
	"syscall"
)

// WatchSignals makes SIGINT and SIGTERM invoke onQuit like Quit, so quit
// listeners run (and can cancel). A second signal exits right away.
func WatchSignals(onQuit func()) {
	ch := make(chan os.Signal, 1)
	for _, s := range []os.Signal{syscall.SIGINT, syscall.SIGTERM} {
		if !signal.Ignored(s) {
			signal.Notify(ch, s)
		}
	}
	go func() {
		<-ch
		if onQuit != nil {
			onQuit()
		}
		s := <-ch
		os.Exit(128 + int(s.(syscall.Signal)))
	}()
}
