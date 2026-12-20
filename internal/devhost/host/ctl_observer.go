package host

import (
	"encoding/json/jsontext"
	"encoding/json/v2"
	"fmt"
	"strconv"
	"strings"

	"ekesti.dev/etch/gfx/geom"
	"ekesti.dev/etch/internal/devhost/devtools"
	"ekesti.dev/etch/internal/rt/probe/ctl"
)

func shouldIgnoreExternalCtlCommand(ev ctl.CommandEvent) bool {
	switch ev.Command {
	case "", "ping", "commands", ctl.CmdCapabilities, ctl.CmdComplete:
		return true
	case ctl.CmdSession:
		if len(ev.Args) > 0 {
			sub := strings.ToLower(ev.Args[0])
			if sub == "reload-prepare" || sub == "reload-clear" {
				return true
			}
		}
	}
	return false
}

func (b *ctlBridge) onExternalCommand(ev ctl.CommandEvent) {
	if b == nil || b.h == nil || b.closed.Load() || shouldIgnoreExternalCtlCommand(ev) {
		return
	}
	var st *devtools.Store
	if b.h.mount != nil {
		st = b.h.mount.Store()
	}
	act := buildCtlActivityEvent(ev, st)
	if st != nil {
		act = st.RecordCtlActivity(act)
	}
	if b.h.overlay != nil {
		b.h.overlay.PushCtlHint(act)
	}
	if b.h.mount != nil {
		b.h.mount.NotifyCtlActivity()
		if ev.Command == ctl.CmdProbe && len(ev.Args) >= 2 && strings.EqualFold(ev.Args[0], "overlay") && ev.Response.OK {
			b.h.mount.ScheduleRefresh(devtools.RefreshMaskControls)
		}
	}
}

func buildCtlActivityEvent(ev ctl.CommandEvent, st *devtools.Store) devtools.CtlActivityEvent {
	act := devtools.CtlActivityEvent{
		Timestamp: ev.Started,
		Command:   ev.Command,
		RawLine:   ev.RawLine,
		Category:  devtools.CtlCatControl,
		OK:        ev.Response.OK,
		Error:     ev.Response.Error,
		Duration:  ev.Duration,
		HintKind:  devtools.CtlHintBanner,
	}

	switch ev.Command {
	case ctl.CmdScreenshot:
		populateScreenshotActivity(&act, ev)
	case ctl.CmdCapture:
		populateCaptureActivity(&act, ev)
	case ctl.CmdXray:
		populateXrayActivity(&act, ev)
	case ctl.CmdInput:
		populateInputActivity(&act, ev, st)
	case ctl.CmdPixel:
		populatePixelActivity(&act, ev)
	case "pick":
		populatePickActivity(&act, ev, st)
	case ctl.CmdNode, "highlight":
		populateNodeActivity(&act, ev, st)
	case "tree":
		populateTreeActivity(&act, ev)
	case ctl.CmdAudit:
		populateAuditActivity(&act, ev)
	case ctl.CmdL1, ctl.CmdJank, "frames", "status", "summary", "buckets", "scopes", "spans",
		ctl.CmdFocus, "windows", ctl.CmdTasks, ctl.CmdWarnings, ctl.CmdDiag, ctl.CmdCallsites:
		act.Category = devtools.CtlCatInspect
		if len(ev.Args) > 0 && !strings.HasPrefix(ev.Args[0], "-") {
			act.Subcommand = strings.ToLower(ev.Args[0])
		}
		act.Summary = truncateCtlText(strings.TrimSpace(ev.RawArgs), 64)
	default:
		act.Category = devtools.CtlCatControl
		if len(ev.Args) > 0 && !strings.HasPrefix(ev.Args[0], "-") {
			act.Subcommand = strings.ToLower(ev.Args[0])
		}
		act.Summary = truncateCtlText(strings.TrimSpace(ev.RawArgs), 64)
	}

	if !act.OK && act.Summary == "" {
		act.Summary = truncateCtlText(act.Error, 64)
	}
	if act.Summary == "" {
		if s := strings.TrimSpace(ev.RawArgs); s != "" {
			act.Summary = truncateCtlText(s, 64)
		} else {
			act.Summary = act.VerbLabel()
		}
	}
	return act
}

func populateScreenshotActivity(act *devtools.CtlActivityEvent, ev ctl.CommandEvent) {
	act.Category = devtools.CtlCatCapture
	act.HintKind = devtools.CtlHintViewport
	if ev.Response.OK && len(ev.Response.Data) > 0 {
		var res ctl.ScreenshotResult
		if json.Unmarshal(ev.Response.Data, &res) == nil {
			if res.Crop != nil && res.Crop.W > 0 && res.Crop.H > 0 {
				act.HintKind = devtools.CtlHintRect
				act.HasRect = true
				act.Rect = rectFromCtl(*res.Crop)
				act.NodeID = res.NodeID
				if res.NodeID != 0 {
					act.Subcommand = "node"
					act.Summary = fmt.Sprintf("#%d · %d×%d (%s)", res.NodeID, res.Width, res.Height, res.Backend)
				} else {
					act.Subcommand = "crop"
					act.Summary = fmt.Sprintf("(%.0f,%.0f %.0f×%.0f) · %d×%d", res.Crop.X, res.Crop.Y, res.Crop.W, res.Crop.H, res.Width, res.Height)
				}
				return
			}
			if res.Width > 0 && res.Height > 0 {
				if res.Backend != "" {
					act.Summary = fmt.Sprintf("%d×%d (%s)", res.Width, res.Height, res.Backend)
				} else {
					act.Summary = fmt.Sprintf("%d×%d", res.Width, res.Height)
				}
				return
			}
		}
	}
	act.Summary = truncateCtlText(strings.TrimSpace(ev.RawArgs), 64)
}

func populateCaptureActivity(act *devtools.CtlActivityEvent, ev ctl.CommandEvent) {
	act.Category = devtools.CtlCatCapture
	sub := "list"
	if len(ev.Args) > 0 {
		sub = strings.ToLower(ev.Args[0])
	}
	act.Subcommand = sub
	switch sub {
	case "snap", "export":
		act.HintKind = devtools.CtlHintViewport
	case "scrub":
		if len(ev.Args) > 1 && ev.Args[1] != "exit" && ev.Args[1] != "off" {
			act.HintKind = devtools.CtlHintViewport
		}
	}
	if len(ev.Args) > 1 {
		act.Summary = truncateCtlText(strings.Join(ev.Args[1:], " "), 64)
	} else {
		act.Summary = sub
	}
}

func populateXrayActivity(act *devtools.CtlActivityEvent, ev ctl.CommandEvent) {
	act.Category = devtools.CtlCatCapture
	if len(ev.Args) == 0 {
		act.HintKind = devtools.CtlHintViewport
		act.Summary = "inspect pipeline"
		return
	}
	sub := strings.ToLower(ev.Args[0])
	act.Subcommand = sub
	if sub == "now" {
		act.HintKind = devtools.CtlHintViewport
		act.Summary = "capture frame"
		return
	}
	if len(ev.Args) > 1 {
		act.Summary = truncateCtlText(strings.Join(ev.Args[1:], " "), 64)
	} else {
		act.Summary = sub
	}
}

func populateInputActivity(act *devtools.CtlActivityEvent, ev ctl.CommandEvent, st *devtools.Store) {
	if len(ev.Args) == 0 || strings.EqualFold(ev.Args[0], "log") || strings.HasPrefix(ev.Args[0], "--limit") {
		act.Category = devtools.CtlCatInspect
		act.Subcommand = "log"
		act.HintKind = devtools.CtlHintBanner
		act.Summary = "recent input log"
		return
	}
	if _, err := strconv.Atoi(ev.Args[0]); err == nil {
		act.Category = devtools.CtlCatInspect
		act.Subcommand = "log"
		act.HintKind = devtools.CtlHintBanner
		act.Summary = "recent input log"
		return
	}

	act.Category = devtools.CtlCatInput
	op := strings.ToLower(ev.Args[0])
	act.Subcommand = op

	var res ctl.InputActionResult
	hasRes := ev.Response.OK && len(ev.Response.Data) > 0 && json.Unmarshal(ev.Response.Data, &res) == nil

	switch op {
	case "click", "rclick", "dblclick", "hover", "scroll":
		act.HintKind = devtools.CtlHintPoint
		if hasRes {
			act.HasPoint = true
			act.X, act.Y = res.X, res.Y
			act.NodeID = res.NodeID
			act.NodeLabel = res.TestID
		} else if x, y, ok := parseTwoFloats(ev.Args[1:]); ok {
			act.HasPoint = true
			act.X, act.Y = x, y
		}
		if act.NodeID != 0 && st != nil {
			if r, lbl, ok := st.LookupNodeRect(act.NodeID); ok {
				act.HasRect = true
				act.Rect = r
				if act.NodeLabel == "" {
					act.NodeLabel = lbl
				}
			}
		}
		if op == "scroll" && hasRes {
			act.Summary = fmt.Sprintf("(%.0f, %.0f) @ %.0f,%.0f", res.DX, res.DY, res.X, res.Y)
		} else if act.HasPoint {
			s := fmt.Sprintf("(%.0f, %.0f)", act.X, act.Y)
			if act.NodeLabel != "" {
				s += " · " + act.NodeLabel
			} else if act.NodeID != 0 {
				s += fmt.Sprintf(" · #%d", act.NodeID)
			}
			act.Summary = s
		} else {
			act.Summary = truncateCtlText(strings.Join(ev.Args[1:], " "), 64)
		}

	case "drag":
		act.HintKind = devtools.CtlHintDrag
		if x1, y1, x2, y2, ok := parseFourFloats(ev.Args[1:]); ok {
			act.HasPoint, act.X, act.Y = true, x1, y1
			act.HasPoint2, act.X2, act.Y2 = true, x2, y2
		} else if hasRes {
			act.HasPoint, act.X, act.Y = true, res.X, res.Y
			act.HasPoint2, act.X2, act.Y2 = true, res.X+res.DX, res.Y+res.DY
		}
		if act.HasPoint && act.HasPoint2 {
			act.Summary = fmt.Sprintf("(%.0f,%.0f) → (%.0f,%.0f)", act.X, act.Y, act.X2, act.Y2)
		} else {
			act.Summary = truncateCtlText(strings.Join(ev.Args[1:], " "), 64)
		}

	case "key":
		act.HintKind = devtools.CtlHintBanner
		if hasRes && res.Key != "" {
			act.Summary = res.Key
		} else {
			act.Summary = truncateCtlText(strings.Join(ev.Args[1:], " "), 64)
		}

	case "type":
		act.HintKind = devtools.CtlHintBanner
		if hasRes && res.Text != "" {
			act.Summary = fmt.Sprintf("%q", truncateCtlText(res.Text, 32))
		} else {
			act.Summary = truncateCtlText(strings.Join(ev.Args[1:], " "), 64)
		}

	default:
		act.HintKind = devtools.CtlHintBanner
		act.Summary = truncateCtlText(strings.Join(ev.Args[1:], " "), 64)
	}
}

func populatePixelActivity(act *devtools.CtlActivityEvent, ev ctl.CommandEvent) {
	act.Category = devtools.CtlCatInspect
	act.HintKind = devtools.CtlHintPoint
	if ev.Response.OK && len(ev.Response.Data) > 0 {
		var res ctl.ExplainPixelResult
		if json.Unmarshal(ev.Response.Data, &res) == nil {
			act.HasPoint = true
			act.X, act.Y = res.X, res.Y
			if len(res.Primitives) > 0 && res.Primitives[0].Bounds.W > 0 && res.Primitives[0].Bounds.H > 0 {
				act.HasRect = true
				act.Rect = rectFromCtl(res.Primitives[0].Bounds)
			}
			if len(res.L2HitIDs) > 0 {
				act.NodeID = res.L2HitIDs[0]
			}
			act.NodeLabel = res.Hex
			s := fmt.Sprintf("(%.0f, %.0f)", res.X, res.Y)
			if res.Hex != "" {
				s += " · " + res.Hex
			}
			if res.L2TopTestID != "" {
				s += " · " + res.L2TopTestID
			}
			act.Summary = s
			return
		}
	}
	if x, y, ok := parseTwoFloats(ev.Args); ok {
		act.HasPoint = true
		act.X, act.Y = x, y
		act.Summary = fmt.Sprintf("(%.0f, %.0f)", x, y)
	}
}

type pickNodePayload struct {
	ID           uint64   `json:"id"`
	TestID       string   `json:"test_id"`
	Label        string   `json:"label"`
	Bounds       ctl.Rect `json:"bounds"`
	ScreenBounds ctl.Rect `json:"screen_bounds"`
}

func resolvePickNodeRect(n pickNodePayload, st *devtools.Store) (geom.RectF, bool) {
	if n.ScreenBounds.W > 0 && n.ScreenBounds.H > 0 {
		return rectFromCtl(n.ScreenBounds), true
	}
	if n.Bounds.W > 0 && n.Bounds.H > 0 {
		return rectFromCtl(n.Bounds), true
	}
	if n.ID != 0 && st != nil {
		if r, _, ok := st.LookupNodeRect(n.ID); ok {
			return r, true
		}
	}
	return geom.RectF{}, false
}

func populatePickActivity(act *devtools.CtlActivityEvent, ev ctl.CommandEvent, st *devtools.Store) {
	act.Category = devtools.CtlCatInspect
	act.HintKind = devtools.CtlHintPoint
	if x, y, ok := parseTwoFloats(ev.Args); ok {
		act.HasPoint = true
		act.X, act.Y = x, y
	}
	if ev.Response.OK && len(ev.Response.Data) > 0 {
		var obj struct {
			Hit    bool             `json:"hit"`
			NodeID uint64           `json:"node_id"`
			Node   *pickNodePayload `json:"node"`
		}
		var arr []pickNodePayload
		if json.Unmarshal(ev.Response.Data, &obj) == nil && (obj.Hit || obj.NodeID != 0 || obj.Node != nil) {
			act.NodeID = obj.NodeID
			if obj.Node != nil {
				if obj.Node.ID != 0 {
					act.NodeID = obj.Node.ID
				}
				act.NodeLabel = firstNonEmpty(obj.Node.TestID, obj.Node.Label)
				if r, ok := resolvePickNodeRect(*obj.Node, st); ok {
					act.HasRect = true
					act.Rect = r
				}
			} else if act.NodeID != 0 && st != nil {
				if r, lbl, ok := st.LookupNodeRect(act.NodeID); ok {
					act.HasRect = true
					act.Rect = r
					act.NodeLabel = lbl
				}
			}
		} else if json.Unmarshal(ev.Response.Data, &arr) == nil && len(arr) > 0 {
			act.NodeID = arr[0].ID
			act.NodeLabel = firstNonEmpty(arr[0].TestID, arr[0].Label)
			if r, ok := resolvePickNodeRect(arr[0], st); ok {
				act.HasRect = true
				act.Rect = r
			}
		}
	}
	if act.HasPoint {
		s := fmt.Sprintf("(%.0f, %.0f)", act.X, act.Y)
		if act.NodeID != 0 {
			s += fmt.Sprintf(" → #%d", act.NodeID)
			if act.NodeLabel != "" {
				s += " " + act.NodeLabel
			}
		}
		act.Summary = s
	}
}

func populateNodeActivity(act *devtools.CtlActivityEvent, ev ctl.CommandEvent, st *devtools.Store) {
	act.Category = devtools.CtlCatInspect
	if len(ev.Args) > 0 && (strings.EqualFold(ev.Args[0], "off") || strings.EqualFold(ev.Args[0], "clear")) {
		act.Subcommand = strings.ToLower(ev.Args[0])
		act.HintKind = devtools.CtlHintBanner
		act.Summary = "cleared"
		return
	}
	if len(ev.Args) > 0 {
		if id, err := strconv.ParseUint(ev.Args[0], 10, 64); err == nil && id != 0 {
			act.NodeID = id
		}
	}
	if ev.Response.OK && len(ev.Response.Data) > 0 {
		var n pickNodePayload
		if json.Unmarshal(ev.Response.Data, &n) == nil {
			if n.ID != 0 {
				act.NodeID = n.ID
			}
			if lbl := firstNonEmpty(n.TestID, n.Label); lbl != "" {
				act.NodeLabel = lbl
			}
			if r, ok := resolvePickNodeRect(n, st); ok {
				act.HintKind = devtools.CtlHintRect
				act.HasRect = true
				act.Rect = r
			}
		}
	}
	if !act.HasRect && act.NodeID != 0 && st != nil {
		if r, lbl, ok := st.LookupNodeRect(act.NodeID); ok {
			act.HintKind = devtools.CtlHintRect
			act.HasRect = true
			act.Rect = r
			if act.NodeLabel == "" {
				act.NodeLabel = lbl
			}
		}
	}
	if act.NodeID != 0 {
		s := fmt.Sprintf("#%d", act.NodeID)
		if act.NodeLabel != "" {
			s += " · " + act.NodeLabel
		}
		act.Summary = s
	} else {
		act.Summary = truncateCtlText(strings.TrimSpace(ev.RawArgs), 64)
	}
}

func populateTreeActivity(act *devtools.CtlActivityEvent, ev ctl.CommandEvent) {
	act.Category = devtools.CtlCatInspect
	act.HintKind = devtools.CtlHintViewport
	if ev.Response.OK && len(ev.Response.Data) > 0 {
		var nodes []jsontext.Value
		if json.Unmarshal(ev.Response.Data, &nodes) == nil {
			s := fmt.Sprintf("%d nodes", len(nodes))
			if raw := strings.TrimSpace(ev.RawArgs); raw != "" {
				s += " · " + truncateCtlText(raw, 40)
			}
			act.Summary = s
			return
		}
	}
	act.Summary = truncateCtlText(strings.TrimSpace(ev.RawArgs), 64)
}

func populateAuditActivity(act *devtools.CtlActivityEvent, ev ctl.CommandEvent) {
	act.Category = devtools.CtlCatInspect
	act.HintKind = devtools.CtlHintViewport
	if len(ev.Args) > 0 {
		act.Subcommand = strings.ToLower(ev.Args[0])
		if len(ev.Args) > 1 {
			act.Summary = truncateCtlText(strings.Join(ev.Args[1:], " "), 64)
		} else {
			act.Summary = act.Subcommand
		}
	} else {
		act.Subcommand = "all"
		act.Summary = "layout + idle + parity"
	}
}

func rectFromCtl(r ctl.Rect) geom.RectF {
	return geom.RectF{X: float64(r.X), Y: float64(r.Y), W: float64(r.W), H: float64(r.H)}
}

func parseTwoFloats(args []string) (float32, float32, bool) {
	if len(args) < 2 {
		return 0, 0, false
	}
	x, err1 := strconv.ParseFloat(args[0], 64)
	y, err2 := strconv.ParseFloat(args[1], 64)
	if err1 != nil || err2 != nil {
		return 0, 0, false
	}
	return float32(x), float32(y), true
}

func parseFourFloats(args []string) (float32, float32, float32, float32, bool) {
	if len(args) < 4 {
		return 0, 0, 0, 0, false
	}
	x1, e1 := strconv.ParseFloat(args[0], 64)
	y1, e2 := strconv.ParseFloat(args[1], 64)
	x2, e3 := strconv.ParseFloat(args[2], 64)
	y2, e4 := strconv.ParseFloat(args[3], 64)
	if e1 != nil || e2 != nil || e3 != nil || e4 != nil {
		return 0, 0, 0, 0, false
	}
	return float32(x1), float32(y1), float32(x2), float32(y2), true
}

func truncateCtlText(s string, maxRunes int) string {
	s = strings.TrimSpace(s)
	if maxRunes <= 0 || len(s) <= maxRunes {
		return s
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	return string(runes[:maxRunes-1]) + "…"
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if strings.TrimSpace(v) != "" {
			return v
		}
	}
	return ""
}
