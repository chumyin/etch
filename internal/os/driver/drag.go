package driver

import (
	"github.com/ekesti/etch/internal/os/input"
	"github.com/ekesti/etch/sys/transfer"
)

const DragSessionFormat transfer.Format = input.DragSessionFormat

type (
	DragRequest   = input.DragRequest
	DataDragEvent = input.DataDragEvent
)
