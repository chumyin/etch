package driver

import (
	"ekesti.dev/etch/internal/os/input"
	"ekesti.dev/etch/sys/transfer"
)

const DragSessionFormat transfer.Format = input.DragSessionFormat

type (
	DragRequest   = input.DragRequest
	DataDragEvent = input.DataDragEvent
)
