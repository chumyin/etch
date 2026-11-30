//go:build linux && !android && (amd64 || arm64)

package linux

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"unsafe"

	"github.com/ekesti/etch/internal/platform"
)

type dialogs struct{ b *Backend }

const (
	gtkResponseAccept = -3
	fileChooserPortal = "org.freedesktop.portal.FileChooser"
)

type portalDialog struct{ abort func() }

type portalFileReq struct {
	defaultPath string
	buttonLabel string
	filters     []platform.FileFilter
	multiple    bool
	directory   bool
	save        bool
}

func portalDefaultPath(defaultPath string, save bool) (folder, name string) {
	if defaultPath == "" {
		return "", ""
	}
	isDir := strings.HasSuffix(defaultPath, string(filepath.Separator))
	if !isDir {
		if st, err := os.Stat(defaultPath); err == nil && st.IsDir() {
			isDir = true
		}
	}
	dir := defaultPath
	if !isDir {
		if save {
			name = filepath.Base(defaultPath)
		}
		if !strings.ContainsRune(defaultPath, filepath.Separator) {
			return "", name
		}
		dir = filepath.Dir(defaultPath)
	}
	if abs, err := filepath.Abs(dir); err == nil {
		return abs, name
	}
	return dir, name
}

func portalFilters(filters []platform.FileFilter) ptr {
	var items []ptr
	for _, f := range filters {
		var rules []ptr
		for _, e := range f.Extensions {
			e = strings.TrimPrefix(e, ".")
			if e == "" {
				continue
			}
			if e == "*" {
				rules = append(rules, tuple(gVariantNewUint32(0), gVariantNewString(cs("*"))))
				continue
			}
			rules = append(rules, tuple(gVariantNewUint32(0), gVariantNewString(cs("*."+e))))
			if up := strings.ToUpper(e); up != e {
				rules = append(rules, tuple(gVariantNewUint32(0), gVariantNewString(cs("*."+up))))
			}
		}
		for _, m := range f.MIMETypes {
			if m != "" {
				rules = append(rules, tuple(gVariantNewUint32(1), gVariantNewString(cs(m))))
			}
		}
		if len(rules) == 0 {
			continue
		}
		name := f.Name
		if name == "" {
			name = strings.Join(append(slices.Clip(f.Extensions), f.MIMETypes...), ", ")
		}
		items = append(items, tuple(
			gVariantNewString(cs(name)),
			gVariantNewArray(0, unsafe.Pointer(&rules[0]), uintptr(len(rules))),
		))
	}
	if len(items) == 0 {
		return 0
	}
	return gVariantNewArray(0, unsafe.Pointer(&items[0]), uintptr(len(items)))
}

func (r portalFileReq) options(modal bool) []ptr {
	opts := []ptr{vardictEntry("modal", gVariantNewBoolean(modal))}
	if r.buttonLabel != "" {
		opts = append(opts, vardictEntry("accept_label", gVariantNewString(cs(r.buttonLabel))))
	}
	if r.multiple {
		opts = append(opts, vardictEntry("multiple", gVariantNewBoolean(true)))
	}
	if r.directory {
		opts = append(opts, vardictEntry("directory", gVariantNewBoolean(true)))
	} else if f := portalFilters(r.filters); f != 0 {
		opts = append(opts, vardictEntry("filters", f))
	}
	folder, name := portalDefaultPath(r.defaultPath, r.save)
	if name != "" {
		opts = append(opts, vardictEntry("current_name", gVariantNewString(cs(name))))
	}
	if folder != "" {
		opts = append(opts, vardictEntry("current_folder", gVariantNewBytestring(cs(folder))))
	}
	return opts
}

func portalURIs(results ptr) []string {
	uris := gVariantLookupValue(results, cs("uris"), 0)
	if uris == 0 {
		return nil
	}
	defer gVariantUnref(uris)
	if goStr(gVariantGetTypeString(uris)) != "as" {
		return nil
	}
	n := gVariantNChildren(uris)
	paths := make([]string, 0, n)
	for i := uintptr(0); i < n; i++ {
		child := gVariantGetChildValue(uris, i)
		uri := goStr(gVariantGetString(child, nil))
		gVariantUnref(child)
		if p := takeStr(gFilenameFromURI(cs(uri), 0, 0)); p != "" {
			paths = append(paths, p)
		}
	}
	return paths
}

func (d dialogs) portalFileChooser(parent platform.Window, method, title string, req portalFileReq, onPaths func([]string), fallback func()) {
	var (
		done     bool
		handle   string
		unexport func()
	)
	dlg := &portalDialog{}
	release := func() {
		if unexport != nil {
			unexport()
			unexport = nil
		}
		d.b.portalDialogs = slices.DeleteFunc(d.b.portalDialogs, func(x *portalDialog) bool { return x == dlg })
	}
	dlg.abort = func() {
		if done {
			return
		}
		done = true
		release()
		portalCloseRequest(handle)
		onPaths(nil)
	}
	d.b.portalDialogs = append(d.b.portalDialogs, dlg)
	d.b.exportPortalParent(parent, func(parentID string, cleanup func()) {
		if done {
			if cleanup != nil {
				cleanup()
			}
			return
		}
		unexport = cleanup
		args := []ptr{gVariantNewString(cs(parentID)), gVariantNewString(cs(title))}
		h, err := portalRequest(fileChooserPortal, method, args, req.options(parentID != ""), func(code uint32, results ptr) {
			if done {
				return
			}
			done = true
			release()
			if code != 0 {
				onPaths(nil)
				return
			}
			onPaths(portalURIs(results))
		})
		if err != nil {
			done = true
			release()
			fallback()
			return
		}
		handle = h
	})
}

func parentWindow(pw platform.Window) ptr {
	if w, ok := pw.(*window); ok && w != nil && !w.closed {
		return w.win
	}
	return 0
}

// slistStrings reads and frees a GSList of GLib allocated strings.
func slistStrings(list ptr) []string {
	var out []string
	for node := list; node != 0; node = field[ptr](node, 8) {
		out = append(out, takeStr(field[ptr](node, 0)))
	}
	if list != 0 {
		gSlistFree(list)
	}
	return out
}

func setupChooser(fc ptr, defaultPath string, filters []platform.FileFilter, hidden, save bool) {
	gtkFileChooserSetShowHidden(fc, hidden)
	if defaultPath != "" {
		if st, err := os.Stat(defaultPath); err == nil && st.IsDir() {
			gtkFileChooserSetCurrentFolder(fc, cs(defaultPath))
		} else {
			gtkFileChooserSetCurrentFolder(fc, cs(filepath.Dir(defaultPath)))
			if save {
				gtkFileChooserSetCurrentName(fc, cs(filepath.Base(defaultPath)))
			}
		}
	}
	for _, f := range filters {
		filter := gtkFileFilterNew()
		name := f.Name
		if name == "" {
			name = strings.Join(append(slices.Clip(f.Extensions), f.MIMETypes...), ", ")
		}
		gtkFileFilterSetName(filter, cs(name))
		for _, e := range f.Extensions {
			e = strings.TrimPrefix(e, ".")
			if e == "*" {
				gtkFileFilterAddPattern(filter, cs("*"))
				continue
			}
			gtkFileFilterAddPattern(filter, cs("*."+e))
			if up := strings.ToUpper(e); up != e {
				gtkFileFilterAddPattern(filter, cs("*."+up))
			}
		}
		// GTK matches "kind/*" itself, and the portal's file chooser
		// takes the types as they are.
		for _, m := range f.MIMETypes {
			gtkFileFilterAddMimeType(filter, cs(m))
		}
		gtkFileChooserAddFilter(fc, filter)
	}
}

func (d dialogs) ShowOpenDialog(parent platform.Window, o *platform.OpenDialogOptions, cb func([]string, error)) {
	tx := platform.CurrentTexts()
	action, title := int32(0), tx.Open // GTK_FILE_CHOOSER_ACTION_OPEN
	if o.OpenDirectories {
		action, title = 2, tx.SelectFolder // SELECT_FOLDER
	}
	if o.Title != "" {
		title = o.Title
	}
	gtk := func() {
		accept := "_" + tx.Open
		if o.ButtonLabel != "" {
			accept = o.ButtonLabel
		}
		fc := gtkFileChooserNativeNew(cs(title), parentWindow(parent), action, cs(accept), cs("_"+tx.Cancel))
		gtkFileChooserSetSelectMultiple(fc, o.Multiple)
		setupChooser(fc, o.DefaultPath, o.Filters, o.ShowHiddenFiles, false)
		var paths []string
		if d.b.runDialog(fc, true) == gtkResponseAccept {
			paths = slistStrings(gtkFileChooserGetFilenames(fc))
		}
		gObjectUnref(fc)
		cb(paths, nil)
	}
	minVer := uint32(1)
	if o.OpenDirectories {
		minVer = 3
	}
	if portalVersion(fileChooserPortal) < minVer {
		gtk()
		return
	}
	d.portalFileChooser(parent, "OpenFile", title, portalFileReq{
		defaultPath: o.DefaultPath,
		buttonLabel: o.ButtonLabel,
		filters:     o.Filters,
		multiple:    o.Multiple,
		directory:   o.OpenDirectories,
	}, func(paths []string) { cb(paths, nil) }, gtk)
}

func (d dialogs) ShowSaveDialog(parent platform.Window, o *platform.SaveDialogOptions, cb func(string, error)) {
	tx := platform.CurrentTexts()
	title := o.Title
	if title == "" {
		title = tx.Save
	}
	gtk := func() {
		accept := "_" + tx.Save
		if o.ButtonLabel != "" {
			accept = o.ButtonLabel
		}
		fc := gtkFileChooserNativeNew(cs(title), parentWindow(parent), 1, cs(accept), cs("_"+tx.Cancel)) // SAVE
		gtkFileChooserSetDoOverwriteConfirm(fc, true)
		setupChooser(fc, o.DefaultPath, o.Filters, o.ShowHiddenFiles, true)
		path := ""
		if d.b.runDialog(fc, true) == gtkResponseAccept {
			path = takeStr(gtkFileChooserGetFilename(fc))
		}
		gObjectUnref(fc)
		cb(path, nil)
	}
	if portalVersion(fileChooserPortal) == 0 {
		gtk()
		return
	}
	d.portalFileChooser(parent, "SaveFile", title, portalFileReq{
		defaultPath: o.DefaultPath,
		buttonLabel: o.ButtonLabel,
		filters:     o.Filters,
		save:        true,
	}, func(paths []string) {
		if len(paths) > 0 {
			cb(paths[0], nil)
			return
		}
		cb("", nil)
	}, gtk)
}

func (d dialogs) ShowMessageBox(parent platform.Window, o *platform.MessageBoxOptions, cb func(platform.MessageBoxResult, error)) {
	kind := int32(4) // GTK_MESSAGE_OTHER
	switch o.Type {
	case "info":
		kind = 0
	case "warning":
		kind = 1
	case "question":
		kind = 2
	case "error":
		kind = 3
	}
	message := o.Message
	if message == "" {
		message = o.Title
	}
	namesRaw := [4]*byte{cs("message-type"), cs("buttons"), cs("text"), cs("secondary-text")}
	var names [4]ptr
	for i, p := range namesRaw {
		names[i] = ptr(unsafe.Pointer(p))
	}
	var vals [4]gValue
	gValueInit(vals[0].ptr(), gtkMessageTypeGetType())
	gValueSetEnum(&vals[0], kind)
	defer gValueUnset(&vals[0])

	gValueInit(vals[1].ptr(), gtkButtonsTypeGetType())
	gValueSetEnum(&vals[1], 0) // GTK_BUTTONS_NONE
	defer gValueUnset(&vals[1])

	msgStr := cs(message)
	gValueInit(vals[2].ptr(), gTypeString)
	gValueSetString(&vals[2], msgStr)
	defer gValueUnset(&vals[2])

	propCount := uint32(3)
	var detailStr *byte
	if o.Detail != "" {
		detailStr = cs(o.Detail)
		gValueInit(vals[3].ptr(), gTypeString)
		gValueSetString(&vals[3], detailStr)
		defer gValueUnset(&vals[3])
		propCount = 4
	}

	dlg := gObjectNewWithProperties(gtkMessageDialogGetType(), propCount, &names[0], &vals[0])
	runtime.KeepAlive(namesRaw)
	runtime.KeepAlive(msgStr)
	runtime.KeepAlive(detailStr)
	if p := parentWindow(parent); p != 0 {
		gtkWindowSetTransientFor(dlg, p)
		gtkWindowSetDestroyWithParent(dlg, true)
	}
	gtkWindowSetModal(dlg, true)
	if o.Title != "" {
		gtkWindowSetTitle(dlg, cs(o.Title))
	}
	for i, label := range o.Buttons {
		btn := gtkDialogAddButton(dlg, cs(label), int32(i))
		if slices.Contains(o.DestructiveIDs, i) {
			gtkStyleContextAddClass(gtkWidgetGetStyleContext(btn), cs("destructive-action"))
		}
	}
	gtkDialogSetDefaultResponse(dlg, int32(o.DefaultID))
	var check ptr
	if o.CheckboxLabel != "" {
		check = gtkCheckButtonNewWithLabel(cs(o.CheckboxLabel))
		gtkToggleButtonSetActive(check, o.CheckboxChecked)
		gtkContainerAdd(gtkMessageDialogGetMessageArea(dlg), check)
		gtkWidgetShow(check)
	}
	resp := d.b.runDialog(dlg, false)
	res := platform.MessageBoxResult{Response: int(resp)}
	if resp < 0 {
		// Escape or the window's close button.
		res.Response = o.CancelID
	}
	if check != 0 {
		res.CheckboxChecked = gtkToggleButtonGetActive(check)
	}
	gtkWidgetDestroy(dlg)
	cb(res, nil)
}
