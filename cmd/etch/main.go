// Command etch is the pure-Go CLI toolchain for Etch desktop applications.
//
// Add it as a project-scoped Go tool so every developer and CI runner shares
// the exact CLI version pinned in go.mod:
//
//	go get -tool github.com/ekesti/etch/cmd/etch
//	go tool etch dev --live
//	go tool etch build --bundle
package main

import "os"

func main() {
	os.Exit(executeCLI(os.Args[1:], os.Stdout, os.Stderr))
}
