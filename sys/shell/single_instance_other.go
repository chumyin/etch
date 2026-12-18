//go:build !unix && !windows

package shell

import "os"

func lockFile(*os.File) error { return nil }

func lockBusy(error) bool { return false }

func preparePrivateDir(string) error { return nil }
