package main

import "os"

func main() {
	os.Exit(executeCLI(os.Args[1:], os.Stdout, os.Stderr))
}
