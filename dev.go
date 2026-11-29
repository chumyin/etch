package etch

import "os"

// production is set to "1" by `etch build` through
// -ldflags "-X github.com/ekesti/etch.production=1".
var production string

// IsDev reports whether the app runs in development: true unless built
// for production or ETCH_ENV=production is set.
func IsDev() bool {
	if production == "1" {
		return false
	}
	return os.Getenv("ETCH_ENV") != "production"
}
