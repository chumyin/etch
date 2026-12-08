package ui

import (
	"bytes"
	"image"
	"image/png"
	"sync"

	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/rt/engine"
	"github.com/ekesti/etch/sys/input"
	"github.com/ekesti/etch/sys/menu"
)

var menuIconRaster struct {
	mu   sync.Mutex
