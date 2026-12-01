package platform

import (
	"github.com/ekesti/etch/gfx/geom"
	"github.com/ekesti/etch/transfer"
)

const DragSessionFormat transfer.Format = geom.DragSessionFormat

type (
	DragRequest   = geom.DragRequest
	DataDragEvent = geom.DataDragEvent
)
