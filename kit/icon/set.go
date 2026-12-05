package icon

import "github.com/ekesti/etch/gfx/paint"

const defaultStrokeWidth float32 = 1.85

// Hand-crafted 24x24 Lucide-style DevTools and UI vector icon definitions.
var (
	Crosshair = StrokeDef("crosshair", 24, defaultStrokeWidth,
		"M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0Z",
		"M22 12H18",
		"M6 12H2",
		"M12 6V2",
		"M12 22V18",
	)

	Layers = StrokeDef("layers", 24, defaultStrokeWidth,
		"M12 2 2 7l10 5 10-5-10-5Z",
		"M2 12l10 5 10-5",
		"M2 17l10 5 10-5",
	)

	Cpu = StrokeDef("cpu", 24, defaultStrokeWidth,
		"M6 4h12a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H6a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Z",
		"M10 9h4a1 1 0 0 1 1 1v4a1 1 0 0 1-1 1h-4a1 1 0 0 1-1-1v-4a1 1 0 0 1 1-1Z",
		"M9 2v2",
		"M15 2v2",
		"M9 20v2",
		"M15 20v2",
		"M2 9h2",
		"M2 15h2",
		"M20 9h2",
		"M20 15h2",
	)

	Activity = StrokeDef("activity", 24, defaultStrokeWidth,
		"M22 12h-4l-3 9L9 3l-3 9H2",
	)

	Sliders = StrokeDef("sliders", 24, defaultStrokeWidth,
		"M21 4h-7",
		"M10 4H3",
		"M21 12h-9",
		"M8 12H3",
		"M21 20h-5",
		"M12 20H3",
		"M14 2v4",
		"M8 10v4",
		"M16 18v4",
	)

	Database = StrokeDef("database", 24, defaultStrokeWidth,
		"M21 5a9 3 0 1 1-18 0 9 3 0 0 1 18 0Z",
		"M3 5v14a9 3 0 0 0 18 0V5",
		"M3 12a9 3 0 0 0 18 0",
	)

	Refresh = StrokeDef("refresh", 24, defaultStrokeWidth,
		"M3 12a9 9 0 0 1 15.36-6.36L21 8",
		"M21 3v5h-5",
		"M21 12a9 9 0 0 1-15.36 6.36L3 16",
		"M8 16H3v5",
	)

	Close = StrokeDef("close", 24, defaultStrokeWidth,
		"M18 6 6 18",
		"M6 6l12 12",
	)

	ChevronRight = StrokeDef("chevron-right", 24, defaultStrokeWidth,
		"M9 18l6-6-6-6",
	)

	ChevronDown = StrokeDef("chevron-down", 24, defaultStrokeWidth,
		"M6 9l6 6 6-6",
	)

	Play = StrokeDef("play", 24, defaultStrokeWidth,
		"M6 4l14 8-14 8V4Z",
	)

	Pause = StrokeDef("pause", 24, defaultStrokeWidth,
		"M6 4h4v16H6Z",
		"M14 4h4v16h-4Z",
	)

	Record = CompileDef(Def{
		Name:          "record",
		ViewBoxW:      24,
		ViewBoxH:      24,
		DefaultStroke: defaultStrokeWidth,
		Paths: []Path{
			{
				Cmds:   MustParsePath("M21 12a9 9 0 1 1-18 0 9 9 0 0 1 18 0Z"),
				Stroke: true,
			},
			{
				Cmds:     MustParsePath("M16 12a4 4 0 1 1-8 0 4 4 0 0 1 8 0Z"),
				Fill:     true,
				FillRule: paint.FillNonZero,
			},
		},
	})

	StepForward = StrokeDef("step-forward", 24, defaultStrokeWidth,
		"M5 4l10 8-10 8V4Z",
		"M19 5v14",
	)

	Trash = StrokeDef("trash", 24, defaultStrokeWidth,
		"M3 6h18",
		"M19 6v14a2 2 0 0 1-2 2H7a2 2 0 0 1-2-2V6",
		"M8 6V4a2 2 0 0 1 2-2h4a2 2 0 0 1 2 2v2",
		"M10 11v6",
		"M14 11v6",
	)

	Camera = StrokeDef("camera", 24, defaultStrokeWidth,
		"M14.5 4h-5L7 7H4a2 2 0 0 0-2 2v9a2 2 0 0 0 2 2h16a2 2 0 0 0 2-2V9a2 2 0 0 0-2-2h-3l-2.5-3Z",
		"M15 13a3 3 0 1 1-6 0 3 3 0 0 1 6 0Z",
	)

	ZoomIn = StrokeDef("zoom-in", 24, defaultStrokeWidth,
		"M19 11a8 8 0 1 1-16 0 8 8 0 0 1 16 0Z",
		"M21 21l-4.35-4.35",
		"M11 8v6",
		"M8 11h6",
	)

	ZoomOut = StrokeDef("zoom-out", 24, defaultStrokeWidth,
		"M19 11a8 8 0 1 1-16 0 8 8 0 0 1 16 0Z",
		"M21 21l-4.35-4.35",
		"M8 11h6",
	)

	Maximize = StrokeDef("maximize", 24, defaultStrokeWidth,
		"M15 3h6v6",
		"M9 21H3v-6",
		"M21 3l-7 7",
		"M3 21l7-7",
	)

	Zap = StrokeDef("zap", 24, defaultStrokeWidth,
		"M13 2L3 14h9l-1 8 10-12h-9l1-8Z",
	)

	AlertTriangle = StrokeDef("alert-triangle", 24, defaultStrokeWidth,
		"M10.29 3.86 1.82 18a2 2 0 0 0 1.71 3h16.94a2 2 0 0 0 1.71-3L13.71 3.86a2 2 0 0 0-3.42 0Z",
		"M12 9v4",
		"M12 17h0.01",
	)

	Flame = StrokeDef("flame", 24, defaultStrokeWidth,
		"M8.5 14.5A2.5 2.5 0 0 0 11 12c0-1.38-.5-2-1-3-1.072-2.143-.224-4.054 2-6 .5 2.5 2 4.9 4 6.5 2 1.6 3 3.5 3 5.5a7 7 0 1 1-14 0c0-1.153.433-2.294 1-3a2.5 2.5 0 0 0 2.5 2.5Z",
	)

	Search = StrokeDef("search", 24, defaultStrokeWidth,
		"M19 11a8 8 0 1 1-16 0 8 8 0 0 1 16 0Z",
		"M21 21l-4.35-4.35",
	)

	Pin = StrokeDef("pin", 24, defaultStrokeWidth,
		"M12 17v5",
		"M9 10.76a2 2 0 0 1-1.11 1.79l-1.78.9A2 2 0 0 0 5 15.24V16a1 1 0 0 0 1 1h12a1 1 0 0 0 1-1v-.76a2 2 0 0 0-1.11-1.79l-1.78-.9A2 2 0 0 1 15 10.76V7a1 1 0 0 1 1-1 2 2 0 0 0 0-4H8a2 2 0 0 0 0 4 1 1 0 0 1 1 1Z",
	)

	ExternalLink = StrokeDef("external-link", 24, defaultStrokeWidth,
		"M18 13v6a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V8a2 2 0 0 1 2-2h6",
		"M15 3h6v6",
		"M10 14L21 3",
	)

	Copy = StrokeDef("copy", 24, defaultStrokeWidth,
		"M11 9h9a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2h-9a2 2 0 0 1-2-2v-9a2 2 0 0 1 2-2Z",
		"M5 15H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2h9a2 2 0 0 1 2 2v1",
	)

	Check = StrokeDef("check", 24, defaultStrokeWidth,
		"M20 6L9 17l-5-5",
	)

	RotateCcw = StrokeDef("rotate-ccw", 24, defaultStrokeWidth,
		"M3 12a9 9 0 1 0 3-6.7L3 8",
		"M3 3v5h5",
	)

	PanelRight = StrokeDef("panel-right", 24, defaultStrokeWidth,
		"M5 3h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2Z",
		"M15 3v18",
	)

	AppWindow = StrokeDef("app-window", 24, defaultStrokeWidth,
		"M4 4h16a2 2 0 0 1 2 2v12a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V6a2 2 0 0 1 2-2Z",
		"M2 8h20",
		"M6 4v4",
		"M10 4v4",
	)

	LayoutGrid = StrokeDef("layout-grid", 24, defaultStrokeWidth,
		"M4 3h5a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1Z",
		"M15 3h5a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1h-5a1 1 0 0 1-1-1V4a1 1 0 0 1 1-1Z",
		"M15 14h5a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1h-5a1 1 0 0 1-1-1v-5a1 1 0 0 1 1-1Z",
		"M4 14h5a1 1 0 0 1 1 1v5a1 1 0 0 1-1 1H4a1 1 0 0 1-1-1v-5a1 1 0 0 1 1-1Z",
	)

	Eye = StrokeDef("eye", 24, defaultStrokeWidth,
		"M2 12s3-7 10-7 10 7 10 7-3 7-10 7-10-7-10-7Z",
		"M15 12a3 3 0 1 1-6 0 3 3 0 0 1 6 0Z",
	)

	EyeOff = StrokeDef("eye-off", 24, defaultStrokeWidth,
		"M9.88 9.88a3 3 0 1 0 4.24 4.24",
		"M10.73 5.08A10.43 10.43 0 0 1 12 5c7 0 10 7 10 7a13.16 13.16 0 0 1-1.67 2.68",
		"M6.61 6.61A13.526 13.526 0 0 0 2 12s3 7 10 7a9.74 9.74 0 0 0 5.39-1.61",
		"M2 2l20 20",
	)

	Film = StrokeDef("film", 24, defaultStrokeWidth,
		"M4 2h16a2 2 0 0 1 2 2v16a2 2 0 0 1-2 2H4a2 2 0 0 1-2-2V4a2 2 0 0 1 2-2Z",
		"M7 2v20",
		"M17 2v20",
		"M2 12h20",
		"M2 7h5",
		"M2 17h5",
		"M17 17h5",
		"M17 7h5",
	)

	Grid = StrokeDef("grid", 24, defaultStrokeWidth,
		"M5 3h14a2 2 0 0 1 2 2v14a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V5a2 2 0 0 1 2-2Z",
		"M3 9h18",
		"M3 15h18",
		"M9 3v18",
		"M15 3v18",
	)

	ArrowRight = StrokeDef("arrow-right", 24, defaultStrokeWidth,
		"M5 12h14",
		"M12 5l7 7-7 7",
	)

	Target = StrokeDef("target", 24, defaultStrokeWidth,
		"M22 12a10 10 0 1 1-20 0 10 10 0 0 1 20 0Z",
		"M18 12a6 6 0 1 1-12 0 6 6 0 0 1 12 0Z",
		"M14 12a2 2 0 1 1-4 0 2 2 0 0 1 4 0Z",
	)

	Radio = StrokeDef("radio", 24, defaultStrokeWidth,
		"M14 12a2 2 0 1 1-4 0 2 2 0 0 1 4 0Z",
		"M16.24 7.76a6 6 0 0 1 0 8.49",
		"M7.76 16.24a6 6 0 0 1 0-8.49",
		"M19.07 4.93a10 10 0 0 1 0 14.14",
		"M4.93 19.07a10 10 0 0 1 0-14.14",
	)
)
