//go:build windows && (amd64 || arm64)

package windows

import (
	"math"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"syscall"
	"time"
	"unsafe"

	"github.com/ekesti/etch/internal/platform"
)

// Assistive technology, such as Narrator, reads native UI through UI
// Automation. The surface's window answers WM_GETOBJECT with a fragment
// root whose fragments are the nodes of the content's tree: COM objects
// with the control patterns of their roles. Invoke presses buttons and
// links, Toggle check boxes and switches, SelectionItem radio buttons and
// the rows lists choose, in the Selection of their list; RangeValue gives
// sliders and progress bars, Value text fields and pop-up buttons, which
// ExpandCollapse opens; ScrollItem scrolls what is in scroll containers
// into view. Rows say which of all of their list's they are
// (PositionInSet, SizeOfSet), as a list builds only those in view. Tables
// and grids have the Grid and Table patterns, their cells and column
// headers GridItem and TableItem, which say where the cells are among all
// the rows and columns, built or not.
//
// Two methods take doubles, which Go callbacks cannot read: thunks in
// assembly move their bits to integer registers first (uia_*.s).

var (
	uiaCore  = systemDLL("uiautomationcore.dll")
	oleaut32 = systemDLL("oleaut32.dll")

	procUiaReturnRawElementProvider            = uiaCore.NewProc("UiaReturnRawElementProvider")
	procUiaHostProviderFromHwnd                = uiaCore.NewProc("UiaHostProviderFromHwnd")
	procUiaRaiseAutomationEvent                = uiaCore.NewProc("UiaRaiseAutomationEvent")
	procUiaRaiseAutomationPropertyChangedEvent = uiaCore.NewProc("UiaRaiseAutomationPropertyChangedEvent")
	procUiaRaiseStructureChangedEvent          = uiaCore.NewProc("UiaRaiseStructureChangedEvent")
	procUiaClientsAreListening                 = uiaCore.NewProc("UiaClientsAreListening")
	procUiaDisconnectProvider                  = uiaCore.NewProc("UiaDisconnectProvider")
	procSysAllocString                         = oleaut32.NewProc("SysAllocString")
	procSysFreeString                          = oleaut32.NewProc("SysFreeString")
	procSafeArrayCreateVector                  = oleaut32.NewProc("SafeArrayCreateVector")
	procSafeArrayPutElement                    = oleaut32.NewProc("SafeArrayPutElement")
	procVariantClear                           = oleaut32.NewProc("VariantClear")

	uiaOnce sync.Once
	// The vtables of the interfaces, by uiaIface index.
	uiaVtbls [uiaIfaces][]uintptr
	// uiaMu serializes tree/node state between the UI thread and COM threads.
	uiaMu sync.Mutex
	// uiaElementsMu guards uiaElements; refcounts are updated atomically.
	uiaElementsMu sync.Mutex
	// uiaElements keeps the elements COM holds alive.
	uiaElements = map[*uiaElement]bool{}

	// The callbacks of the methods that take doubles, which the thunks
	// call with their bits as integers.
	uiaFromPointCallback, uiaSetValueCallback uintptr
)

// uiaThunks returns the entries of the methods that take doubles.
func uiaThunks() (fromPoint, setValue uintptr)

// The thunks, in assembly, called by UI Automation only.
func uiaFromPointThunk()
func uiaSetValueThunk()

// The interfaces of elements.
const (
	ifaceSimple = iota
	ifaceFragment
	ifaceRoot
	ifaceInvoke
	ifaceToggle
	ifaceSelectionItem
	ifaceRangeValue
	ifaceValue
	ifaceExpandCollapse
	ifaceSelection
	ifaceScrollItem
	ifaceText
	ifaceGrid
	ifaceGridItem
	ifaceTable
	ifaceTableItem
	uiaIfaces
)

var uiaIIDs = [uiaIfaces]GUID{
	guid("d6dd68d1-86fd-4332-8666-9abedea2d24c"), // IRawElementProviderSimple
	guid("f7063da8-8359-439c-9297-bbc5299a7d87"), // IRawElementProviderFragment
	guid("620ce2a5-ab8f-40a9-86cb-de3c75599b58"), // IRawElementProviderFragmentRoot
	guid("54fcb24b-e18e-47a2-b4d3-eccbe77599a2"), // IInvokeProvider
	guid("56d00bd0-c4f4-433c-a836-1a52a57e0892"), // IToggleProvider
	guid("2acad808-b2d4-452d-a407-91ff1ad167b2"), // ISelectionItemProvider
	guid("36dc7aef-33e6-4691-afe1-2be7274b3d33"), // IRangeValueProvider
	guid("c7935180-6fb3-4201-b174-7df73adbf64a"), // IValueProvider
	guid("d847d3a5-cab0-4a98-8c32-ecb45c59ad24"), // IExpandCollapseProvider
	guid("fb8b03af-3bdf-48d4-bd36-1a65793be168"), // ISelectionProvider
	guid("2360c714-4bf1-4b26-ba65-9b21316127eb"), // IScrollItemProvider
	guid("3589c92c-63f3-4367-99bb-ada653b77cf2"), // ITextProvider
	guid("b17d6187-0907-464b-a168-0ef17a1572b1"), // IGridProvider
	guid("d02541f1-fb81-4d64-ae32-f520f8a6dbd1"), // IGridItemProvider
	guid("9c860395-97b3-490a-b52a-858cc22af166"), // ITableProvider
	guid("b9734fa6-771f-4d78-9c90-2517999349cd"), // ITableItemProvider
}

// Pattern identifiers of UI Automation, by interface.
var uiaPatterns = map[uintptr]int{10000: ifaceInvoke, 10001: ifaceSelection, 10002: ifaceValue, 10003: ifaceRangeValue,
	10005: ifaceExpandCollapse, 10006: ifaceGrid, 10007: ifaceGridItem, 10010: ifaceSelectionItem, 10012: ifaceTable,
	10013: ifaceTableItem, 10014: ifaceText, 10015: ifaceToggle, 10017: ifaceScrollItem}

const (
	uiaRootObjectID  = -25
	objidClient      = -4
	eventObjectFocus = 0x8005

	uiaRuntimeIDProperty        = 30000
	uiaControlTypeProperty      = 30003
	uiaLocalizedControlProperty = 30004
	uiaNameProperty             = 30005
	uiaAcceleratorKeyProperty   = 30006
	uiaHasKeyboardFocusProperty = 30008
	uiaIsFocusableProperty      = 30009
	uiaIsEnabledProperty        = 30010
	uiaAutomationIDProperty     = 30011
	uiaHelpTextProperty         = 30013
	uiaIsDataValidProperty      = 30103
	uiaItemStatusProperty       = 30026
	uiaLevelProperty            = 30154
	uiaFullDescriptionProperty  = 30159
	uiaIsPasswordProperty       = 30019
	uiaFrameworkIDProperty      = 30024
	uiaValueProperty            = 30045
	uiaRangeValueProperty       = 30047
	uiaExpandStateProperty      = 30070
	uiaIsSelectedProperty       = 30079
	uiaToggleStateProperty      = 30086
	uiaIsDialogProperty         = 30174
	uiaHeadingLevelProperty     = 30173
	uiaOrientationProperty      = 30023
	uiaIsOffscreenProperty      = 30022
	uiaPositionInSetProperty    = 30152
	uiaSizeOfSetProperty        = 30153
	uiaLiveSettingProperty      = 30135
	uiaAriaRoleProperty         = 30101
	uiaAriaPropertiesProperty   = 30102
	uiaLandmarkTypeProperty     = 30157
	uiaLocalizedLandmarkType    = 30158
	uiaControllerForProperty    = 30104
	uiaDescribedByProperty      = 30105

	uiaFocusChangedEvent                = 20005
	uiaElementAddedToSelectionEvent     = 20010
	uiaElementRemovedFromSelectionEvent = 20011
	uiaElementSelectedEvent             = 20012
	uiaLiveRegionChangedEvent           = 20024
	uiaTextSelectionChangedEvent        = 20014
	uiaTextChangedEvent                 = 20015

	// announcerID identifies the live region holding announcements, and
	// alerterID the assertive one holding alerts.
	announcerID = ^uint64(0)
	alerterID   = ^uint64(1)

	vtEmpty   = 0
	vtI4      = 3
	vtR8      = 5
	vtBSTR    = 8
	vtBool    = 11
	vtUnknown = 13
	vtArray   = 0x2000

	uiaElementNotEnabled   = 0x80040200
	uiaElementNotAvailable = 0x80040201
	uiaInvalidOperation    = 0x80131509
)

// Control types of roles.
var uiaControlTypes = map[platform.AccessRole]int32{
	platform.RoleGroup: 50026, platform.RoleText: 50020, platform.RoleButton: 50000, platform.RoleLink: 50005,
	platform.RoleCheckBox: 50002, platform.RoleRadio: 50013, platform.RoleSwitch: 50000, platform.RoleSlider: 50015,
	platform.RoleProgress: 50012, platform.RoleTextField: 50004, platform.RoleImage: 50006, platform.RoleList: 50008,
	platform.RoleScroll: 50033, platform.RoleDialog: 50033, platform.RolePopup: 50033, platform.RoleTooltip: 50022,
	platform.RolePopUpButton: 50003, platform.RoleTabList: 50018, platform.RoleTab: 50019, platform.RoleSplitter: 50038,
	platform.RoleStatus: 50017, platform.RoleTable: 50036, platform.RoleRow: 50029, platform.RoleCell: 50025,
	platform.RoleColumnHeader: 50035, platform.RoleTree: 50023, platform.RoleTreeItem: 50024,
	platform.RoleListItem: 50007, platform.RoleMenuButton: 50000, platform.RoleToolbar: 50021, platform.RoleRadioGroup: 50026,
	platform.RoleToggleButton: 50000, platform.RoleComboBox: 50003, platform.RoleDisclosure: 50000,
	platform.RoleMeter: 50012, platform.RoleStepper: 50016, platform.RoleColorWell: 50000, platform.RoleAlertDialog: 50033,
	platform.RoleMenu: 50009, platform.RoleMenuBar: 50010, platform.RoleMenuItem: 50011, platform.RoleMenuItemCheckBox: 50011,
	platform.RoleMenuItemRadio: 50011, platform.RoleHeading: 50020, platform.RoleNavigation: 50026,
	platform.RoleRegion: 50026, platform.RoleLog: 50026, platform.RoleTimer: 50026, platform.RoleAlert: 50026,
	platform.RoleSeparator: 50038, platform.RoleRowHeader: 50035, platform.RoleSearch: 50026,
	platform.RoleArticle: 50026, platform.RoleGrid: 50028, platform.RoleTreeGrid: 50028, // DataGrid
	platform.RoleDeletion: 50020, platform.RoleInsertion: 50020, platform.RoleTabPanel: 50033, // Pane
	// The other landmarks are groups.
	platform.RoleMain: 50026, platform.RoleBanner: 50026, platform.RoleContentInfo: 50026, platform.RoleComplementary: 50026,
	platform.RoleForm: 50026,
}

// ariaRoles are the ARIA roles of nodes whose control type does not say
// all, as landmarks' and live regions', in AriaRole, with what
// LocalizedControlType says of them.
var ariaRoles = map[platform.AccessRole]string{
	platform.RoleNavigation: "navigation", platform.RoleRegion: "region", platform.RoleLog: "log",
	platform.RoleTimer: "timer", platform.RoleAlert: "alert", platform.RoleSeparator: "separator",
	platform.RoleRowHeader: "rowheader", platform.RoleSearch: "search", platform.RoleArticle: "article",
	platform.RoleGrid: "grid", platform.RoleTreeGrid: "treegrid",
	platform.RoleDeletion: "deletion", platform.RoleInsertion: "insertion", platform.RoleTabPanel: "tabpanel",
	platform.RoleMain: "main", platform.RoleBanner: "banner", platform.RoleContentInfo: "contentinfo", platform.RoleComplementary: "complementary",
	platform.RoleForm: "form",
}

// landmarkNames are what landmarks without a UIA landmark type of their
// own are called.
var landmarkNames = map[platform.AccessRole]string{
	platform.RoleMain: "main", platform.RoleBanner: "banner",
	platform.RoleContentInfo: "content information", platform.RoleComplementary: "complementary",
}

// variant is VARIANT, with the value of the types used here.
type variant struct {
	VT  uint16
	_   [3]uint16
	Val uint64
	_   uintptr
}

// uiaRect is UiaRect.
type uiaRect struct{ Left, Top, Width, Height float64 }

// uiaIface is an interface pointer of an element: COM calls its methods
// with its address.
type uiaIface struct {
	vtbl *uintptr
	e    *uiaElement
}

// uiaElement is a node of the tree as UI Automation sees it, or the root.
type uiaElement struct {
	ifaces [uiaIfaces]uiaIface
	refs   atomic.Int32
	tree   *uiaTree
	root   bool
	dead   bool
	n      platform.AccessNode
	// textRunes are the runes of n.Value, runesOf the value they are of.
	textRunes []rune
	runesOf   string
	parent    *uiaElement
	children  []*uiaElement
	// oldChildren are the children of the last tree while update builds
	// the next one, which then reuses it for its children.
	oldChildren []*uiaElement
}

// uiaTree is what UI Automation sees of a surface.
type uiaTree struct {
	s     *surface
	root  *uiaElement
	nodes map[uint64]*uiaElement
	order []*uiaElement // in the order of the content's tree
	tree  *platform.AccessTree
	focus uint64
	quiet bool // building the tree a client asked for
	// announced is the text of the live region of announcements, and
	// alerted that of the alerts'.
	announced, alerted string

	// What update reuses from frame to frame, as the content describes
	// every frame once a client asked: the map and the order of the last
	// tree but one, the last tree's nodes and whether the elements are
	// new, the nodes with the announcer, and the children a parent gained
	// and lost.
	spareNodes     map[uint64]*uiaElement
	spareOrder     []*uiaElement
	prev           []platform.AccessNode
	fresh          []bool
	withAnnouncer  []platform.AccessNode
	announcerTree  platform.AccessTree
	added, removed []*uiaElement
}

func (e *uiaElement) ptr(i int) uintptr { return uintptr(unsafe.Pointer(&e.ifaces[i])) }

func uiaOf(this uintptr) *uiaElement { return (*uiaIface)(native(this)).e }

func newUIAElement(t *uiaTree) *uiaElement {
	e := &uiaElement{tree: t}
	e.refs.Store(1)
	for i := range e.ifaces {
		e.ifaces[i] = uiaIface{vtbl: &uiaVtbls[i][0], e: e}
	}
	uiaElementsMu.Lock()
	uiaElements[e] = true
	uiaElementsMu.Unlock()
	return e
}

func (e *uiaElement) addRef() int32 {
	return e.refs.Add(1)
}

func (e *uiaElement) release() int32 {
	n := e.refs.Add(-1)
	if n == 0 {
		uiaElementsMu.Lock()
		delete(uiaElements, e)
		uiaElementsMu.Unlock()
	}
	return n
}

// supports reports whether the element implements an interface.
func (e *uiaElement) supports(i int) bool {
	n := e.n
	switch i {
	case ifaceSimple, ifaceFragment:
		return true
	case ifaceRoot:
		return e.root
	}
	if e.root {
		return false
	}
	switch i {
	case ifaceInvoke:
		switch n.Role {
		case platform.RoleCheckBox, platform.RoleSwitch, platform.RoleRadio, platform.RolePopUpButton, platform.RoleTab, platform.RoleMenuButton,
			platform.RoleToggleButton, platform.RoleDisclosure:
			return false
		}
		return n.Actions&platform.ActionPress != 0
	case ifaceToggle:
		// Items of menus showing a choice toggle it, as WPF's checkable
		// items, and are invoked as well.
		return n.Role == platform.RoleCheckBox || n.Role == platform.RoleSwitch || n.Role == platform.RoleToggleButton ||
			n.Role == platform.RoleMenuItemCheckBox || n.Role == platform.RoleMenuItemRadio
	case ifaceSelectionItem:
		switch n.Role {
		case platform.RoleRadio, platform.RoleTab, platform.RoleTreeItem:
			return true
		case platform.RoleListItem, platform.RoleRow, platform.RoleCell, platform.RoleColumnHeader, platform.RoleRowHeader:
			// Rows a list chooses, and cells chosen or not, as ARIA's
			// gridcells with aria-selected.
			return n.States&platform.AccessSelectable != 0
		}
		return false
	case ifaceSelection:
		// A list, table or grid choosing its rows.
		return (n.Role == platform.RoleList || n.Role == platform.RoleTree || n.Role.Tabular()) && n.States&platform.AccessSelectable != 0
	case ifaceGrid, ifaceTable:
		return n.Role.Tabular()
	case ifaceGridItem, ifaceTableItem:
		return cellOf(n.Role) && e.grid() != nil
	case ifaceScrollItem:
		return n.Actions&platform.ActionScrollIntoView != 0
	case ifaceRangeValue:
		return n.Role.Ranged()
	case ifaceValue:
		// A range with a text for its value (aria-valuetext) gives it
		// as the Value pattern's beside RangeValue, as Core-AAM maps it.
		return n.Role == platform.RoleTextField || n.Role == platform.RolePopUpButton || n.Role == platform.RoleComboBox ||
			n.Role == platform.RoleColorWell || n.Role.Ranged() && n.Value != ""
	case ifaceText:
		// Text fields' text, by characters, formats, words and lines,
		// with the formats of a rich text's runs; a password's is not.
		return n.Role == platform.RoleTextField && n.States&platform.AccessPassword == 0
	case ifaceExpandCollapse:
		// A menu button expands into its menu, as WinUI's DropDownButton.
		// What opens a popup (aria-haspopup) expands into it too.
		return n.Role == platform.RolePopUpButton || n.Role == platform.RoleTreeItem || n.Role == platform.RoleMenuButton ||
			n.Role == platform.RoleComboBox || n.Role == platform.RoleDisclosure || n.HasPopup != platform.PopupNone
	}
	return false
}

// out stores an interface of an element, with a reference, at a pointer.
func out(p uintptr, e *uiaElement, i int) uintptr {
	if e == nil {
		*(*uintptr)(native(p)) = 0
		return sOK
	}
	e.addRef()
	*(*uintptr)(native(p)) = e.ptr(i)
	return sOK
}

func setBool(p uintptr, v bool) {
	*(*int32)(native(p)) = 0
	if v {
		*(*int32)(native(p)) = 1
	}
}

func setFloat(p uintptr, v float64) { *(*float64)(native(p)) = v }

func bstr(s string) uintptr {
	b, _, _ := procSysAllocString.Call(uintptr(unsafe.Pointer(u16(s))))
	return b
}

func boolVariant(v bool) variant {
	if v {
		return variant{VT: vtBool, Val: 0xFFFF} // VARIANT_TRUE
	}
	return variant{VT: vtBool}
}

const accessLeaseTTL = 5 * time.Second

func (s *surface) nowTime() time.Time {
	if s.accessNow != nil {
		return s.accessNow()
	}
	return time.Now()
}

func (s *surface) touchAccess() {
	s.accessLastQuery.Store(s.nowTime().UnixNano())
}

func (s *surface) lastQueryTime() time.Time {
	return time.Unix(0, s.accessLastQuery.Load())
}

func (s *surface) stopAccessTimer() {
	if s.accessTimer != nil {
		s.accessTimer.Stop()
		s.accessTimer = nil
	}
}

func (s *surface) scheduleAccessRetire(d time.Duration) {
	if s.accessDead || s.w == nil || s.w.closed || s.w.b == nil || !s.accessOn {
		return
	}
	s.stopAccessTimer()
	b := s.w.b
	s.accessTimer = time.AfterFunc(d, func() {
		b.post(func() {
			s.accessTimer = nil
			if !s.maybeRetireAccess() && s.accessOn && !s.accessDead && s.w != nil && !s.w.closed {
				rem := accessLeaseTTL - s.nowTime().Sub(s.lastQueryTime())
				if rem <= 0 {
					rem = accessLeaseTTL
				}
				s.scheduleAccessRetire(rem)
			}
		})
	})
}

func (s *surface) clearAccessTreeLocked() ([]*uiaElement, *uiaElement) {
	t := s.access
	if t == nil {
		return nil, nil
	}
	s.access = nil
	order, root := t.order, t.root
	for _, e := range order {
		e.dead = true
	}
	if root != nil {
		root.dead = true
	}
	t.nodes, t.order, t.tree = nil, nil, nil
	t.spareNodes, t.spareOrder, t.prev, t.fresh, t.withAnnouncer, t.added, t.removed = nil, nil, nil, nil, nil, nil, nil
	t.announcerTree = platform.AccessTree{}
	return order, root
}

func disconnectAccessTree(hwnd uintptr, order []*uiaElement, root *uiaElement) {
	if hwnd != 0 {
		procUiaReturnRawElementProvider.Call(hwnd, 0, 0, 0)
	}
	for _, e := range order {
		e.disconnect()
	}
	if root != nil {
		root.disconnect()
	}
}

func (s *surface) maybeRetireAccess() bool {
	if !s.accessOn || s.accessDead || (s.w != nil && s.w.closed) {
		return false
	}
	if listening() {
		s.touchAccess()
		return false
	}
	if s.nowTime().Sub(s.lastQueryTime()) < accessLeaseTTL {
		return false
	}
	s.accessOn = false
	s.stopAccessTimer()
	uiaMu.Lock()
	order, root := s.clearAccessTreeLocked()
	hwnd := s.hwnd
	uiaMu.Unlock()
	disconnectAccessTree(hwnd, order, root)
	s.send(platform.SurfaceEvent{Kind: platform.AccessibilityOff})
	return true
}

// accessRoot returns the root of the tree UI Automation sees, asking the
// content for the tree while it has none, as before its first frame.
func (s *surface) accessRoot() *uiaElement {
	uiaOnce.Do(initUIA)
	uiaMu.Lock()
	t := s.access
	if t == nil {
		t = &uiaTree{s: s, nodes: map[uint64]*uiaElement{}}
		t.root = newUIAElement(t)
		t.root.root = true
		s.access = t
	}
	root := t.root
	needNotify := !s.accessOn || len(t.order) == 0
	s.touchAccess()
	s.accessOn = true
	if needNotify {
		t.quiet = true
	}
	uiaMu.Unlock()
	if s.accessTimer == nil {
		s.scheduleAccessRetire(accessLeaseTTL)
	}
	if needNotify {
		s.send(platform.SurfaceEvent{Kind: platform.AccessibilityOn})
		uiaMu.Lock()
		if s.access == t {
			t.quiet = false
		}
		uiaMu.Unlock()
	}
	return root
}

// getObject answers WM_GETOBJECT for UI Automation.
func (s *surface) getObject(wp, lp uintptr) (uintptr, bool) {
	// UI Automation asks for the root (UiaRootObjectId), and, with object
	// IDs from 0 up, for the elements whose events its clients receive:
	// UiaReturnRawElementProvider answers both, and OBJID_CLIENT with the
	// MSAA view of the tree. Other MSAA objects (the title bar, the
	// scroll bars, …) are the window's.
	if id := int32(uint32(lp)); id < 0 && id != uiaRootObjectID && id != objidClient || s.w.closed {
		return 0, false
	}
	root := s.accessRoot()
	r, _, _ := procUiaReturnRawElementProvider.Call(s.hwnd, wp, lp, root.ptr(ifaceSimple))
	return r, true
}

var _ platform.DeltaAccessSurface = (*surface)(nil)

// ApplyAccessibilityDelta incrementally updates the UI Automation tree from
// delta while preserving existing COM element identities.
func (s *surface) ApplyAccessibilityDelta(delta *platform.AccessDelta) {
	if delta == nil || s.accessDead || !s.accessOn {
		return
	}
	uiaMu.Lock()
	t := s.access
	var prev *platform.AccessTree
	if t != nil {
		prev = t.tree
	}
	uiaMu.Unlock()
	if t == nil {
		return
	}
	t.update(delta.Apply(prev))
}

// UpdateAccessibility shows UI Automation the content's last frame, and
// tells its clients what changed.
func (s *surface) UpdateAccessibility(tree *platform.AccessTree) {
	if !s.accessOn || s.accessDead {
		return
	}
	if t := s.access; t != nil && tree != nil {
		t.update(tree)
	}
}

// destroyAccess disconnects the tree when the surface's window goes.
func (s *surface) destroyAccess() {
	s.accessDead = true
	s.accessOn = false
	s.stopAccessTimer()
	uiaMu.Lock()
	order, root := s.clearAccessTreeLocked()
	hwnd := s.hwnd
	uiaMu.Unlock()
	disconnectAccessTree(hwnd, order, root)
}

// disconnect lets go of an element that left the tree.
func (e *uiaElement) disconnect() {
	e.dead = true
	if has(procUiaDisconnectProvider) {
		procUiaDisconnectProvider.Call(e.ptr(ifaceSimple))
	}
	e.release()
}

// childChanges returns the children of now that were not in old, and
// those of old no longer in now, appended to added and removed emptied.
func childChanges(old, now, added, removed []*uiaElement) ([]*uiaElement, []*uiaElement) {
	added, removed = added[:0], removed[:0]
	if slices.Equal(old, now) {
		return added, removed // as on most frames, without comparing each with all
	}
	for _, k := range old {
		if !slices.Contains(now, k) {
			removed = append(removed, k)
		}
	}
	for _, k := range now {
		if !slices.Contains(old, k) {
			added = append(added, k)
		}
	}
	return added, removed
}

// clearSlice empties s, letting go of what it held, and returns it to
// fill again.
func clearSlice[T any](s []T) []T {
	clear(s)
	return s[:0]
}

// listening reports whether clients of UI Automation listen for its
// events; tests replace it.
var listening = func() bool {
	r, _, _ := procUiaClientsAreListening.Call()
	return r != 0
}

func (t *uiaTree) update(tree *platform.AccessTree) {
	notify := !t.quiet && listening()
	var (
		n                                   int
		order                               []*uiaElement
		prev                                []platform.AccessNode
		fresh                               []bool
		retired                             []*uiaElement
		focusChanged                        bool
		focusEl, announcerEl, alerterEl     *uiaElement
		announceCount, alertCount           int
		hwnd                                uintptr
	)
	uiaMu.Lock()
	t.tree = &platform.AccessTree{
		Nodes: slices.Clone(tree.Nodes),
		Focus: tree.Focus,
	}
	// Announcements go into a polite live region at the end of the tree,
	// whose LiveRegionChanged screen readers read, as Flutter's alerts:
	// notification events (UiaRaiseNotificationEvent), which a provider of
	// another process raises, reached no client in tests, unlike its other
	// events.
	// Alerts go into an assertive one beside it, which interrupts.
	if len(tree.Announcements) > 0 {
		t.announced = strings.Join(tree.Announcements, " ")
	}
	if len(tree.Alerts) > 0 {
		t.alerted = strings.Join(tree.Alerts, " ")
	}
	if t.announced != "" || t.alerted != "" {
		t.withAnnouncer = append(t.withAnnouncer[:0], tree.Nodes...)
		for _, a := range []struct {
			id   uint64
			text string
		}{{announcerID, t.announced}, {alerterID, t.alerted}} {
			if a.text != "" {
				t.withAnnouncer = append(t.withAnnouncer, platform.AccessNode{ID: a.id, Parent: -1, Role: platform.RoleText, Label: a.text, Bounds: platform.RectF{W: 1, H: 1}})
			}
		}
		t.announcerTree = platform.AccessTree{Nodes: t.withAnnouncer, Focus: tree.Focus, Announcements: tree.Announcements, Alerts: tree.Alerts}
		tree = &t.announcerTree
	}
	n = len(tree.Nodes)
	old := t.nodes
	t.nodes, t.spareNodes = t.spareNodes, nil
	if t.nodes == nil {
		t.nodes = make(map[uint64]*uiaElement, n)
	}
	order = slices.Grow(t.spareOrder[:0], n)[:n]
	if notify {
		prev, fresh = slices.Grow(t.prev[:0], n)[:n], slices.Grow(t.fresh[:0], n)[:n]
		clear(fresh)
		t.prev, t.fresh = prev, fresh
	}
	keepChildren := func(e *uiaElement) { e.oldChildren, e.children = e.children, e.oldChildren[:0] }
	keepChildren(t.root)
	for i, node := range tree.Nodes {
		e := old[node.ID]
		if e != nil {
			delete(old, node.ID)
			keepChildren(e)
			if notify {
				prev[i] = e.n
			}
		} else {
			e = newUIAElement(t)
			if notify {
				fresh[i] = true
			}
		}
		e.n = node
		t.nodes[node.ID] = e
		order[i] = e
	}
	for _, e := range order {
		e.parent = t.root
		if e.n.Parent >= 0 {
			e.parent = order[e.n.Parent]
		}
		e.parent.children = append(e.parent.children, e)
	}
	t.spareOrder, t.order = t.order, order
	clear(t.spareOrder) // the elements of the last tree but one
	if len(old) > 0 {
		retired = make([]*uiaElement, 0, len(old))
		for _, e := range old {
			e.dead = true
			retired = append(retired, e)
		}
	}
	clear(old)
	t.spareNodes = old
	if tree.Focus != t.focus {
		t.focus = tree.Focus
		focusChanged = true
		focusEl = t.nodes[t.focus]
	}
	announcerEl = t.nodes[announcerID]
	alerterEl = t.nodes[alerterID]
	announceCount = len(tree.Announcements)
	alertCount = len(tree.Alerts)
	if t.s != nil {
		hwnd = t.s.hwnd
	}
	t.withAnnouncer = clearSlice(t.withAnnouncer)
	t.announcerTree = platform.AccessTree{}
	uiaMu.Unlock()

	if notify {
		// The children elements gained and lost, of the root and of the
		// elements the last tree had too.
		structure := func(parent *uiaElement) {
			added, removed := childChanges(parent.oldChildren, parent.children, t.added, t.removed)
			defer func() { t.added, t.removed = clearSlice(added), clearSlice(removed) }()
			switch {
			case len(added)+len(removed) > 1:
				id := parent.runtimeID()
				procUiaRaiseStructureChangedEvent.Call(parent.ptr(ifaceSimple), 2, // StructureChangeType_ChildrenInvalidated
					uintptr(unsafe.Pointer(unsafe.SliceData(id))), uintptr(len(id)))
			case len(added) == 1:
				id := added[0].runtimeID()
				procUiaRaiseStructureChangedEvent.Call(added[0].ptr(ifaceSimple), 0, // StructureChangeType_ChildAdded
					uintptr(unsafe.Pointer(&id[0])), uintptr(len(id)))
			case len(removed) == 1:
				id := removed[0].runtimeID()
				procUiaRaiseStructureChangedEvent.Call(parent.ptr(ifaceSimple), 1, // StructureChangeType_ChildRemoved
					uintptr(unsafe.Pointer(&id[0])), uintptr(len(id)))
			}
		}
		structure(t.root)
		for i, e := range order {
			if !fresh[i] {
				structure(e)
			}
		}
		for i, e := range order {
			if !fresh[i] {
				e.notifyChanges(prev[i])
			}
		}
		clear(prev) // let go of the last tree's strings
	}
	// The children of the last tree are no longer needed, but their
	// slices are, for the next.
	t.root.oldChildren = clearSlice(t.root.oldChildren)
	for _, e := range order {
		e.oldChildren = clearSlice(e.oldChildren)
	}
	for _, e := range retired {
		e.disconnect()
	}
	if focusChanged && focusEl != nil && notify {
		procUiaRaiseAutomationEvent.Call(focusEl.ptr(ifaceSimple), uiaFocusChangedEvent)
		// Clients that follow the focus through WinEvents, as those of
		// System.Windows.Automation, then ask the window for it.
		procNotifyWinEvent.Call(eventObjectFocus, hwnd, uintptr(objidClient&0xffffffff), 0)
	}
	if announcerEl != nil && notify && announceCount > 0 {
		procUiaRaiseAutomationEvent.Call(announcerEl.ptr(ifaceSimple), uiaLiveRegionChangedEvent)
	}
	if alerterEl != nil && notify && alertCount > 0 {
		procUiaRaiseAutomationEvent.Call(alerterEl.ptr(ifaceSimple), uiaLiveRegionChangedEvent)
	}
}

// notifyChanges tells UI Automation's clients how an element changed since
// the last tree.
func (e *uiaElement) notifyChanges(prev platform.AccessNode) {
	n := e.n
	changed := func(property int, before, after variant) {
		procUiaRaiseAutomationPropertyChangedEvent.Call(e.ptr(ifaceSimple), uintptr(property),
			uintptr(unsafe.Pointer(&before)), uintptr(unsafe.Pointer(&after)))
	}
	str := func(property int, before, after string) {
		b, a := variant{VT: vtBSTR, Val: uint64(bstr(before))}, variant{VT: vtBSTR, Val: uint64(bstr(after))}
		changed(property, b, a)
		procVariantClear.Call(uintptr(unsafe.Pointer(&b)))
		procVariantClear.Call(uintptr(unsafe.Pointer(&a)))
	}
	if prev.Label != n.Label {
		str(uiaNameProperty, prev.Label, n.Label)
	}
	if prev.TestID != n.TestID {
		str(uiaAutomationIDProperty, prev.TestID, n.TestID)
	}
	if prev.States&platform.AccessDisabled != n.States&platform.AccessDisabled {
		changed(uiaIsEnabledProperty, boolVariant(prev.States&platform.AccessDisabled == 0), boolVariant(n.States&platform.AccessDisabled == 0))
	}
	// A field marked invalid as the user leaves it, and what describes
	// it, as its message showing.
	if prev.States&platform.AccessInvalid != n.States&platform.AccessInvalid {
		changed(uiaIsDataValidProperty, boolVariant(prev.States&platform.AccessInvalid == 0), boolVariant(n.States&platform.AccessInvalid == 0))
	}
	if prev.Description != n.Description {
		str(uiaFullDescriptionProperty, prev.Description, n.Description)
	}
	switch {
	case e.supports(ifaceToggle):
		if before, after := toggleState(prev), toggleState(n); before != after {
			changed(uiaToggleStateProperty, variant{VT: vtI4, Val: uint64(before)}, variant{VT: vtI4, Val: uint64(after)})
		}
	case e.supports(ifaceSelectionItem):
		if before, after := prev.States&platform.AccessChecked != 0, n.States&platform.AccessChecked != 0; before != after {
			changed(uiaIsSelectedProperty, boolVariant(before), boolVariant(after))
			// A row of a list choosing several joins the choice or leaves
			// it, unless it is now the only one.
			event := uintptr(uiaElementSelectedEvent)
			if c := e.container(); c != nil && c.n.States&platform.AccessMultiselectable != 0 {
				switch {
				case !after:
					event = uiaElementRemovedFromSelectionEvent
				case len(c.chosen()) > 1:
					event = uiaElementAddedToSelectionEvent
				}
			}
			if after || event != uiaElementSelectedEvent {
				procUiaRaiseAutomationEvent.Call(e.ptr(ifaceSimple), event)
			}
		}
	case e.supports(ifaceRangeValue):
		if prev.Now != n.Now {
			changed(uiaRangeValueProperty, variant{VT: vtR8, Val: math.Float64bits(rangeValue(prev))},
				variant{VT: vtR8, Val: math.Float64bits(rangeValue(n))})
		}
	}
	if e.supports(ifaceValue) && prev.Value != n.Value {
		str(uiaValueProperty, prev.Value, n.Value)
	}
	if e.supports(ifaceText) {
		if prev.Value != n.Value || !slices.Equal(prev.TextRuns, n.TextRuns) {
			procUiaRaiseAutomationEvent.Call(e.ptr(ifaceSimple), uiaTextChangedEvent)
		}
		if prev.SelStart != n.SelStart || prev.SelEnd != n.SelEnd {
			procUiaRaiseAutomationEvent.Call(e.ptr(ifaceSimple), uiaTextSelectionChangedEvent)
		}
	}
	if !sameAriaProperties(prev, n) {
		if before, after := ariaProperties(prev), ariaProperties(n); before != after {
			str(uiaAriaPropertiesProperty, before, after)
		}
	}
	if e.supports(ifaceExpandCollapse) && prev.States&platform.AccessExpanded != n.States&platform.AccessExpanded {
		changed(uiaExpandStateProperty, variant{VT: vtI4, Val: uint64(expandState(prev))}, variant{VT: vtI4, Val: uint64(expandState(n))})
	}
}

// smallChange returns how far the arrow keys move the value of a range:
// its step, else a hundredth of it.
func smallChange(n platform.AccessNode) float64 {
	if n.Step > 0 {
		return n.Step
	}
	return (n.Max - n.Min) / 100
}

func toggleState(n platform.AccessNode) int32 {
	switch {
	case n.States&platform.AccessMixed != 0:
		return 2 // ToggleState_Indeterminate
	case n.States&platform.AccessChecked != 0:
		return 1
	}
	return 0
}

func expandState(n platform.AccessNode) int32 {
	switch {
	case n.States&platform.AccessExpanded != 0:
		return 1 // ExpandCollapseState_Expanded
	case n.Role == platform.RoleTreeItem && n.States&platform.AccessExpandable == 0:
		return 3 // ExpandCollapseState_LeafNode
	}
	return 0
}

// rangeValue is the value of a slider or progress bar, the minimum for a
// progress of unknown length.
func rangeValue(n platform.AccessNode) float64 { return max(n.Now, n.Min) }

// runtimeID returns the element's runtime identifier: UiaAppendRuntimeId
// and its node's identifier, or nothing for the root, which its window
// identifies.
func (e *uiaElement) runtimeID() []int32 {
	if e.root {
		return nil
	}
	return []int32{3, int32(uint32(e.n.ID)), int32(uint32(e.n.ID >> 32))}
}

// act performs an action of assistive technology on the element. One
// disabled takes none, but the focus where it keeps it, as one that is
// only unavailable does (aria-disabled), as Chromium's.
func (e *uiaElement) prepareActLocked(action platform.AccessActionKind, text string) (uintptr, platform.SurfaceEvent, *surface) {
	switch {
	case e.dead:
		return uiaElementNotAvailable, platform.SurfaceEvent{}, nil
	case e.n.States&platform.AccessDisabled != 0 && (action != platform.AccessFocus || e.n.Actions&platform.ActionFocus == 0):
		return uiaElementNotEnabled, platform.SurfaceEvent{}, nil
	}
	var s *surface
	if e.tree != nil {
		s = e.tree.s
	}
	return sOK, platform.SurfaceEvent{Kind: platform.AccessAction, ID: e.n.ID, Action: action, Text: text}, s
}

func (s *surface) dispatchAccessEvent(ev platform.SurfaceEvent) {
	if s == nil {
		return
	}
	if s.w != nil && s.w.b != nil {
		s.w.b.post(func() {
			if !s.w.closed {
				s.send(ev)
			}
		})
		return
	}
	s.send(ev)
}

func (e *uiaElement) act(action platform.AccessActionKind, text string) uintptr {
	uiaMu.Lock()
	hr, ev, s := e.prepareActLocked(action, text)
	uiaMu.Unlock()
	if hr != sOK {
		return hr
	}
	s.dispatchAccessEvent(ev)
	return sOK
}

// screenRect returns the element's bounds in pixels of the screen.
func (e *uiaElement) screenRect() uiaRect {
	s := e.tree.s
	var origin point
	procClientToScreen.Call(s.hwnd, uintptr(unsafe.Pointer(&origin)))
	scale := float64(s.dpi()) / 96
	b := e.n.Bounds
	return uiaRect{float64(origin.X) + b.X*scale, float64(origin.Y) + b.Y*scale, b.W * scale, b.H * scale}
}

// at returns the deepest element at a point of the screen, in pixels,
// the topmost of those that overlap.
func (t *uiaTree) at(x, y float64) *uiaElement {
	if len(t.order) == 0 || t.s == nil {
		return nil
	}
	var origin point
	procClientToScreen.Call(t.s.hwnd, uintptr(unsafe.Pointer(&origin)))
	scale := float64(t.s.dpi()) / 96
	for i := len(t.order) - 1; i >= 0; i-- {
		b := t.order[i].n.Bounds
		left, top := float64(origin.X)+b.X*scale, float64(origin.Y)+b.Y*scale
		if x >= left && y >= top && x < left+b.W*scale && y < top+b.H*scale {
			return t.order[i]
		}
	}
	return nil
}

func initUIA() {
	cb := syscall.NewCallback
	unknown := []uintptr{
		cb(func(this, riid, p uintptr) uintptr {
			e := uiaOf(this)
			iid := *(*GUID)(native(riid))
			if iid == iidIUnknown {
				return out(p, e, ifaceSimple)
			}
			uiaMu.Lock()
			for i, id := range uiaIIDs {
				if id == iid && e.supports(i) {
					uiaMu.Unlock()
					return out(p, e, i)
				}
			}
			uiaMu.Unlock()
			*(*uintptr)(native(p)) = 0
			return eNoInterface
		}),
		cb(func(this uintptr) uintptr { return uintptr(uiaOf(this).addRef()) }),
		cb(func(this uintptr) uintptr { return uintptr(uiaOf(this).release()) }),
	}
	vtbl := func(methods ...uintptr) []uintptr { return append(slices.Clone(unknown), methods...) }
	live := func(this uintptr) (*uiaElement, uintptr) {
		e := uiaOf(this)
		if e.dead {
			return nil, uiaElementNotAvailable
		}
		if e.tree != nil && e.tree.s != nil {
			e.tree.s.touchAccess()
		}
		return e, sOK
	}

	uiaVtbls[ifaceSimple] = vtbl(
		cb(func(this, p uintptr) uintptr { // get_ProviderOptions
			*(*int32)(native(p)) = 0x2 | 0x20 // ServerSideProvider, UseComThreading
			return sOK
		}),
		cb(func(this, pattern, p uintptr) uintptr { // GetPatternProvider
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			if e == nil {
				return hr
			}
			if i, ok := uiaPatterns[pattern]; ok && e.supports(i) {
				return out(p, e, i)
			}
			return out(p, nil, 0)
		}),
		cb(func(this, property, p uintptr) uintptr { // GetPropertyValue
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			v := (*variant)(native(p))
			*v = variant{}
			if e == nil {
				return hr
			}
			e.property(int(property), v)
			return sOK
		}),
		cb(func(this, p uintptr) uintptr { // get_HostRawElementProvider
			uiaMu.Lock()
			e := uiaOf(this)
			ok := e.root && !e.dead && e.tree != nil && e.tree.s != nil
			var hwnd uintptr
			if ok {
				hwnd = e.tree.s.hwnd
			}
			uiaMu.Unlock()
			if ok {
				r, _, _ := procUiaHostProviderFromHwnd.Call(hwnd, p)
				return r
			}
			return out(p, nil, 0)
		}),
	)

	uiaVtbls[ifaceFragment] = vtbl(
		cb(func(this, direction, p uintptr) uintptr { // Navigate
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			if e == nil {
				return hr
			}
			var to *uiaElement
			siblings := func(d int) *uiaElement {
				if e.root {
					return nil
				}
				kids := e.parent.children
				if i := slices.Index(kids, e) + d; i >= 0 && i < len(kids) {
					return kids[i]
				}
				return nil
			}
			switch direction {
			case 0: // NavigateDirection_Parent
				if !e.root {
					to = e.parent
				}
			case 1: // NextSibling
				to = siblings(1)
			case 2: // PreviousSibling
				to = siblings(-1)
			case 3: // FirstChild
				if len(e.children) > 0 {
					to = e.children[0]
				}
			case 4: // LastChild
				if len(e.children) > 0 {
					to = e.children[len(e.children)-1]
				}
			}
			return out(p, to, ifaceFragment)
		}),
		cb(func(this, p uintptr) uintptr { // GetRuntimeId
			uiaMu.Lock()
			e, hr := live(this)
			var id []int32
			if e != nil {
				id = e.runtimeID()
			}
			uiaMu.Unlock()
			*(*uintptr)(native(p)) = 0
			if e == nil {
				return hr
			}
			if id == nil {
				return sOK
			}
			sa, _, _ := procSafeArrayCreateVector.Call(vtI4, 0, uintptr(len(id)))
			for i := range id {
				index := int32(i)
				procSafeArrayPutElement.Call(sa, uintptr(unsafe.Pointer(&index)), uintptr(unsafe.Pointer(&id[i])))
			}
			*(*uintptr)(native(p)) = sa
			return sOK
		}),
		cb(func(this, p uintptr) uintptr { // get_BoundingRectangle
			uiaMu.Lock()
			e, hr := live(this)
			if e == nil {
				uiaMu.Unlock()
				*(*uiaRect)(native(p)) = uiaRect{}
				return hr
			}
			root := e.root
			var b platform.RectF
			var s *surface
			if !root && e.tree != nil {
				s = e.tree.s
				b = e.n.Bounds
			}
			uiaMu.Unlock()
			if root || s == nil { // the root's window gives the root's
				*(*uiaRect)(native(p)) = uiaRect{}
				return sOK
			}
			var origin point
			procClientToScreen.Call(s.hwnd, uintptr(unsafe.Pointer(&origin)))
			scale := float64(s.dpi()) / 96
			*(*uiaRect)(native(p)) = uiaRect{float64(origin.X) + b.X*scale, float64(origin.Y) + b.Y*scale, b.W * scale, b.H * scale}
			return sOK
		}),
		cb(func(this, p uintptr) uintptr { // GetEmbeddedFragmentRoots
			*(*uintptr)(native(p)) = 0
			return sOK
		}),
		cb(func(this uintptr) uintptr { // SetFocus
			uiaMu.Lock()
			e, hr := live(this)
			if e == nil {
				uiaMu.Unlock()
				return hr
			}
			var hwnd uintptr
			if e.tree != nil && e.tree.s != nil {
				hwnd = e.tree.s.hwnd
			}
			actHR := uintptr(sOK)
			var ev platform.SurfaceEvent
			var s *surface
			if !e.root && e.n.Actions&platform.ActionFocus != 0 {
				actHR, ev, s = e.prepareActLocked(platform.AccessFocus, "")
			}
			uiaMu.Unlock()
			if hwnd != 0 {
				procSetFocus.Call(hwnd)
			}
			if s != nil {
				s.dispatchAccessEvent(ev)
			}
			return actHR
		}),
		cb(func(this, p uintptr) uintptr { // get_FragmentRoot
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			if e == nil {
				return hr
			}
			return out(p, e.tree.root, ifaceRoot)
		}),
	)

	uiaFromPointCallback = cb(func(this, x, y, p uintptr) uintptr { // ElementProviderFromPoint
		uiaMu.Lock()
		defer uiaMu.Unlock()
		out(p, nil, 0)
		e, hr := live(this)
		if e == nil {
			return hr
		}
		return out(p, e.tree.at(math.Float64frombits(uint64(x)), math.Float64frombits(uint64(y))), ifaceFragment)
	})
	uiaSetValueCallback = cb(func(this, v uintptr) uintptr { // IRangeValueProvider::SetValue
		uiaMu.Lock()
		e, hr := live(this)
		if e == nil {
			uiaMu.Unlock()
			return hr
		}
		hr, ev, s := e.prepareRangeValueLocked(math.Float64frombits(uint64(v)))
		uiaMu.Unlock()
		if hr == sOK && s != nil {
			s.dispatchAccessEvent(ev)
		}
		return hr
	})
	fromPoint, setValue := uiaThunks()

	uiaVtbls[ifaceText] = vtbl(textProviderMethods()...)
	initTextRanges()

	uiaVtbls[ifaceRoot] = vtbl(
		fromPoint,
		cb(func(this, p uintptr) uintptr { // GetFocus
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			if e == nil {
				return hr
			}
			return out(p, e.tree.nodes[e.tree.focus], ifaceFragment)
		}),
	)

	press := func(this uintptr) uintptr {
		uiaMu.Lock()
		e, hr := live(this)
		if e == nil {
			uiaMu.Unlock()
			return hr
		}
		hr, ev, s := e.prepareActLocked(platform.AccessPress, "")
		uiaMu.Unlock()
		if hr != sOK {
			return hr
		}
		s.dispatchAccessEvent(ev)
		return sOK
	}
	uiaVtbls[ifaceInvoke] = vtbl(cb(press))

	uiaVtbls[ifaceToggle] = vtbl(
		cb(press),
		cb(func(this, p uintptr) uintptr { // get_ToggleState
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			if e == nil {
				return hr
			}
			*(*int32)(native(p)) = toggleState(e.n)
			return sOK
		}),
	)

	selected := func(e *uiaElement) bool { return e.n.States&platform.AccessChecked != 0 }
	selectItem := func(this uintptr, add bool) uintptr {
		uiaMu.Lock()
		e, hr := live(this)
		if e == nil {
			uiaMu.Unlock()
			return hr
		}
		// What is selected is left as it is, but for Select on an
		// option of a list box, as a select's popup, whose selected
		// option is the one highlighted: Select chooses it, as a press
		// does, as Enter would.
		if selected(e) && (add || e.n.Role != platform.RoleListItem || e.n.Actions&platform.ActionFocus == 0) {
			uiaMu.Unlock()
			return sOK
		}
		hr, ev, s := e.prepareActLocked(platform.AccessPress, "")
		uiaMu.Unlock()
		if hr != sOK {
			return hr
		}
		s.dispatchAccessEvent(ev)
		return sOK
	}
	uiaVtbls[ifaceSelectionItem] = vtbl(
		cb(func(this uintptr) uintptr { return selectItem(this, false) }), // Select
		cb(func(this uintptr) uintptr { return selectItem(this, true) }),  // AddToSelection
		cb(func(this uintptr) uintptr { return uiaInvalidOperation }),     // RemoveFromSelection
		cb(func(this, p uintptr) uintptr { // get_IsSelected
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			if e == nil {
				setBool(p, false)
				return hr
			}
			setBool(p, selected(e))
			return sOK
		}),
		cb(func(this, p uintptr) uintptr { // get_SelectionContainer
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			if e == nil {
				return hr
			}
			return out(p, e.container(), ifaceSimple)
		}),
	)

	uiaVtbls[ifaceSelection] = vtbl(
		cb(func(this, p uintptr) uintptr { // GetSelection
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			*(*uintptr)(native(p)) = 0
			if e == nil {
				return hr
			}
			*(*uintptr)(native(p)) = elementArray(e.chosen())
			return sOK
		}),
		cb(func(this, p uintptr) uintptr { // get_CanSelectMultiple
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			if e == nil {
				setBool(p, false)
				return hr
			}
			setBool(p, e.n.States&platform.AccessMultiselectable != 0)
			return sOK
		}),
		cb(func(this, p uintptr) uintptr { // get_IsSelectionRequired
			setBool(p, false)
			return sOK
		}),
	)

	gridVtbls(vtbl, live)

	uiaVtbls[ifaceScrollItem] = vtbl(
		cb(func(this uintptr) uintptr { // ScrollIntoView
			uiaMu.Lock()
			e, hr := live(this)
			if e == nil {
				uiaMu.Unlock()
				return hr
			}
			hr, ev, s := e.prepareActLocked(platform.AccessScrollIntoView, "")
			uiaMu.Unlock()
			if hr != sOK {
				return hr
			}
			s.dispatchAccessEvent(ev)
			return sOK
		}),
	)

	rangeOf := func(get func(n platform.AccessNode) float64) uintptr {
		return cb(func(this, p uintptr) uintptr {
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			if e == nil {
				setFloat(p, 0)
				return hr
			}
			setFloat(p, get(e.n))
			return sOK
		})
	}
	uiaVtbls[ifaceRangeValue] = vtbl(
		setValue,
		rangeOf(rangeValue),
		cb(func(this, p uintptr) uintptr { // get_IsReadOnly
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			if e == nil {
				setBool(p, false)
				return hr
			}
			n := e.n
			setBool(p, n.Actions&platform.ActionIncrement == 0 || n.States&platform.AccessReadOnly != 0)
			return sOK
		}),
		rangeOf(func(n platform.AccessNode) float64 { return n.Max }),
		rangeOf(func(n platform.AccessNode) float64 { return n.Min }),
		rangeOf(func(n platform.AccessNode) float64 { return max(smallChange(n), (n.Max-n.Min)/10) }), // LargeChange, as Page Up and Down
		rangeOf(smallChange), // SmallChange, as the arrow keys
	)

	uiaVtbls[ifaceValue] = vtbl(
		cb(func(this, s uintptr) uintptr { // SetValue
			val := wstr(s)
			uiaMu.Lock()
			e, hr := live(this)
			if e == nil {
				uiaMu.Unlock()
				return hr
			}
			if e.n.Actions&platform.ActionSetValue == 0 {
				uiaMu.Unlock()
				return uiaInvalidOperation
			}
			hr, ev, surf := e.prepareActLocked(platform.AccessSetValue, val)
			uiaMu.Unlock()
			if hr != sOK {
				return hr
			}
			surf.dispatchAccessEvent(ev)
			return sOK
		}),
		cb(func(this, p uintptr) uintptr { // get_Value
			uiaMu.Lock()
			e, hr := live(this)
			var val string
			if e != nil {
				val = e.n.Value
			}
			uiaMu.Unlock()
			if e == nil {
				*(*uintptr)(native(p)) = 0
				return hr
			}
			*(*uintptr)(native(p)) = bstr(val)
			return sOK
		}),
		cb(func(this, p uintptr) uintptr { // get_IsReadOnly
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			if e == nil {
				setBool(p, false)
				return hr
			}
			n := e.n
			setBool(p, n.Actions&platform.ActionSetValue == 0 || n.States&platform.AccessReadOnly != 0)
			return sOK
		}),
	)

	expand := func(open bool) uintptr {
		return cb(func(this uintptr) uintptr {
			uiaMu.Lock()
			e, hr := live(this)
			if e == nil || (e.n.States&platform.AccessExpanded != 0) == open {
				uiaMu.Unlock()
				return hr
			}
			action := platform.AccessPress
			if e.n.Actions&platform.ActionExpand != 0 {
				action = platform.AccessExpand
				if !open {
					action = platform.AccessCollapse
				}
			}
			hr, ev, s := e.prepareActLocked(action, "")
			uiaMu.Unlock()
			if hr != sOK {
				return hr
			}
			s.dispatchAccessEvent(ev)
			return sOK
		})
	}
	uiaVtbls[ifaceExpandCollapse] = vtbl(
		expand(true),
		expand(false),
		cb(func(this, p uintptr) uintptr { // get_ExpandCollapseState
			uiaMu.Lock()
			defer uiaMu.Unlock()
			e, hr := live(this)
			if e == nil {
				return hr
			}
			*(*int32)(native(p)) = expandState(e.n)
			return sOK
		}),
	)
}

func (e *uiaElement) prepareRangeValueLocked(v float64) (uintptr, platform.SurfaceEvent, *surface) {
	switch {
	case e.dead:
		return uiaElementNotAvailable, platform.SurfaceEvent{}, nil
	case e.n.Actions&platform.ActionIncrement == 0:
		return uiaInvalidOperation, platform.SurfaceEvent{}, nil
	case v > e.n.Now:
		return e.prepareActLocked(platform.AccessIncrement, "")
	case v < e.n.Now:
		return e.prepareActLocked(platform.AccessDecrement, "")
	}
	return sOK, platform.SurfaceEvent{}, nil
}

// setRangeValue moves a slider toward a value, as the arrow keys do.
func (e *uiaElement) setRangeValue(v float64) uintptr {
	uiaMu.Lock()
	hr, ev, s := e.prepareRangeValueLocked(v)
	uiaMu.Unlock()
	if hr == sOK && s != nil {
		s.dispatchAccessEvent(ev)
	}
	return hr
}

// property fills in a property of the element, leaving the ones it has
// not empty for UI Automation's defaults.
func (e *uiaElement) property(id int, v *variant) {
	if e.root {
		return // the window's
	}
	n := e.n
	str := func(s string) {
		if s != "" {
			*v = variant{VT: vtBSTR, Val: uint64(bstr(s))}
		}
	}
	switch id {
	case uiaControlTypeProperty:
		*v = variant{VT: vtI4, Val: uint64(uiaControlTypes[n.Role])}
	case uiaLocalizedControlProperty:
		if n.RoleDescription != "" {
			// What the app calls its role (aria-roledescription).
			str(n.RoleDescription)
			break
		}
		switch n.Role {
		case platform.RoleSwitch:
			str("toggle switch")
		case platform.RoleMenuButton:
			str("menu button")
		case platform.RoleRadioGroup:
			str("radio group")
		case platform.RoleDialog:
			str("dialog")
		case platform.RoleAlertDialog:
			str("alert dialog")
		case platform.RolePopup:
			str("popup")
		case platform.RoleHeading:
			str("heading")
		case platform.RoleRegion, platform.RoleLog, platform.RoleTimer, platform.RoleAlert, platform.RoleArticle,
			platform.RoleDeletion, platform.RoleInsertion:
			str(ariaRoles[n.Role])
		case platform.RoleRowHeader:
			str("row header")
		case platform.RoleTabPanel:
			str("tab panel")
		case platform.RoleMain, platform.RoleBanner, platform.RoleContentInfo, platform.RoleComplementary:
			str(landmarkNames[n.Role])
		case platform.RoleTextField:
			if n.States&platform.AccessSearch != 0 {
				str("search box") // as Core-AAM's searchbox
			}
		}
	case uiaNameProperty:
		str(n.Label)
	case uiaAutomationIDProperty:
		str(n.TestID)
	case uiaHasKeyboardFocusProperty:
		*v = boolVariant(n.ID == e.tree.focus)
	case uiaIsFocusableProperty:
		*v = boolVariant(n.States&platform.AccessFocusable != 0)
	case uiaIsEnabledProperty:
		*v = boolVariant(n.States&platform.AccessDisabled == 0)
	case uiaHelpTextProperty:
		// The placeholder of a text field, else the description, as
		// Chromium's.
		if n.Placeholder != "" {
			str(n.Placeholder)
		} else {
			str(n.Description)
		}
	case uiaFullDescriptionProperty:
		str(n.Description)
	case uiaAcceleratorKeyProperty:
		// The keys that press or focus it (aria-keyshortcuts), as
		// Chromium's.
		str(n.KeyShortcuts)
	case uiaItemStatusProperty:
		// The order of the column a table is sorted by, as Chromium says.
		switch {
		case n.States&platform.AccessSortAscending != 0:
			str("ascending")
		case n.States&platform.AccessSortDescending != 0:
			str("descending")
		case n.States&platform.AccessSortOther != 0:
			str("other")
		}
	case uiaControllerForProperty, uiaDescribedByProperty:
		// What the element controls (aria-controls) and, while it is
		// invalid, the elements holding its error (aria-errormessage), as
		// Core-AAM maps both; or those describing it (aria-describedby).
		// Of this tree.
		ids := n.DescribedBy
		if id == uiaControllerForProperty {
			ids = n.Controls
			if n.States&platform.AccessInvalid != 0 {
				ids = append(slices.Clip(ids), n.ErrorMessage...)
			}
		}
		var targets []*uiaElement
		for _, id := range ids {
			if t := e.tree.nodes[id]; t != nil {
				targets = append(targets, t)
			}
		}
		if len(targets) > 0 {
			sa, _, _ := procSafeArrayCreateVector.Call(vtUnknown, 0, uintptr(len(targets)))
			for i, t := range targets {
				index := int32(i)
				procSafeArrayPutElement.Call(sa, uintptr(unsafe.Pointer(&index)), t.ptr(ifaceSimple))
			}
			*v = variant{VT: vtArray | vtUnknown, Val: uint64(sa)}
		}
	case uiaIsDataValidProperty:
		*v = boolVariant(n.States&platform.AccessInvalid == 0)
	case uiaIsPasswordProperty:
		*v = boolVariant(n.States&platform.AccessPassword != 0)
	case uiaFrameworkIDProperty:
		str("Etch")
	case uiaIsDialogProperty:
		*v = boolVariant(n.Role == platform.RoleDialog || n.Role == platform.RoleAlertDialog)
	case uiaIsOffscreenProperty:
		*v = boolVariant(n.States&platform.AccessOffscreen != 0)
	case uiaOrientationProperty:
		// OrientationType_Horizontal or Vertical (aria-orientation), a
		// slider and a rule across unless told.
		if o := orientation(n); o != 0 {
			*v = variant{VT: vtI4, Val: uint64(o)}
		}
	case uiaHeadingLevelProperty:
		// HeadingLevel1 to HeadingLevel9, as Chromium's headings.
		if n.Role == platform.RoleHeading && n.Level > 0 {
			*v = variant{VT: vtI4, Val: uint64(80050 + min(n.Level, 9))}
		}
	case uiaLevelProperty:
		if n.Level > 0 && n.Role != platform.RoleHeading {
			*v = variant{VT: vtI4, Val: uint64(n.Level)}
		}
	case uiaPositionInSetProperty:
		if n.PosInSet > 0 {
			*v = variant{VT: vtI4, Val: uint64(n.PosInSet)}
		}
	case uiaSizeOfSetProperty:
		if n.SetSize > 0 {
			*v = variant{VT: vtI4, Val: uint64(n.SetSize)}
		}
	case uiaLiveSettingProperty:
		// Statuses, as toasts, logs and announcements are polite live
		// regions, alerts and the alerts' region assertive ones.
		live, _ := n.Role.Live()
		switch {
		case live == "assertive" || n.ID == alerterID:
			*v = variant{VT: vtI4, Val: 2} // Assertive
		case live == "polite" || n.ID == announcerID:
			*v = variant{VT: vtI4, Val: 1} // Polite
		}
	case uiaLandmarkTypeProperty:
		switch n.Role {
		case platform.RoleNavigation:
			*v = variant{VT: vtI4, Val: 80003} // UIA_NavigationLandmarkTypeId
		case platform.RoleSearch:
			*v = variant{VT: vtI4, Val: 80004} // UIA_SearchLandmarkTypeId
		case platform.RoleMain:
			*v = variant{VT: vtI4, Val: 80002} // UIA_MainLandmarkTypeId
		case platform.RoleForm:
			*v = variant{VT: vtI4, Val: 80001} // UIA_FormLandmarkTypeId
		case platform.RoleRegion, platform.RoleBanner, platform.RoleContentInfo, platform.RoleComplementary:
			*v = variant{VT: vtI4, Val: 80000} // UIA_CustomLandmarkTypeId
		}
	case uiaLocalizedLandmarkType:
		if n.Role == platform.RoleRegion {
			str("region")
		} else if name, ok := landmarkNames[n.Role]; ok && n.Role != platform.RoleMain {
			str(name) // what the custom landmark type is called
		}
	case uiaAriaRoleProperty:
		if n.Role == platform.RoleTextField && n.States&platform.AccessSearch != 0 {
			str("searchbox")
			break
		}
		str(ariaRoles[n.Role])
	case uiaAriaPropertiesProperty:
		str(ariaProperties(n))
	}
}

// orientation returns the OrientationType of a node: Vertical (2) or
// Horizontal (1) where it says, else Horizontal for a slider or a rule,
// None (0) for others.
func orientation(n platform.AccessNode) int32 {
	switch {
	case n.States&platform.AccessVertical != 0:
		return 2
	case n.States&platform.AccessHorizontal != 0, n.Role == platform.RoleSlider || n.Role == platform.RoleSeparator:
		return 1
	}
	return 0
}

// ariaProperties returns the ARIA states of a node that UI Automation has
// no property of, as Chromium gives them in AriaProperties: busy=true for
// content about to change, current=page for the current item, the kind of
// popup the element opens (haspopup=menu), and the order a column sorts
// its table in (sort=ascending); and autocomplete=list for a field whose
// suggestions show in a popup, which Chromium gives IAccessible2 alone,
// as an object attribute.
func sameAriaProperties(a, b platform.AccessNode) bool {
	const mask = platform.AccessBusy | platform.AccessSortAscending | platform.AccessSortDescending | platform.AccessSortOther
	return a.States&mask == b.States&mask && a.Current == b.Current && a.AutoComplete == b.AutoComplete && a.HasPopup == b.HasPopup
}

func ariaProperties(n platform.AccessNode) string {
	var props []string
	if n.States&platform.AccessBusy != 0 {
		props = append(props, "busy=true")
	}
	if c := n.Current; c != platform.CurrentNone {
		props = append(props, "current="+c.String())
	}
	if a := n.AutoComplete; a != platform.AutoCompleteNone {
		props = append(props, "autocomplete="+a.String())
	}
	if p := n.HasPopup; p != platform.PopupNone {
		props = append(props, "haspopup="+p.String())
	}
	switch {
	case n.States&platform.AccessSortAscending != 0:
		props = append(props, "sort=ascending")
	case n.States&platform.AccessSortDescending != 0:
		props = append(props, "sort=descending")
	case n.States&platform.AccessSortOther != 0:
		props = append(props, "sort=other")
	}
	return strings.Join(props, ";")
}

// elementArray returns a SAFEARRAY of the providers of elements, as the
// patterns' methods return several.
func elementArray(es []*uiaElement) uintptr {
	sa, _, _ := procSafeArrayCreateVector.Call(vtUnknown, 0, uintptr(len(es)))
	for i, d := range es {
		index := int32(i)
		procSafeArrayPutElement.Call(sa, uintptr(unsafe.Pointer(&index)), d.ptr(ifaceSimple))
	}
	return sa
}

// chosen returns the elements chosen in the element's Selection.
func (e *uiaElement) chosen() []*uiaElement {
	var chosen []*uiaElement
	for _, d := range e.tree.order {
		if d.n.States&platform.AccessChecked != 0 && d.supports(ifaceSelectionItem) && d.container() == e {
			chosen = append(chosen, d)
		}
	}
	return chosen
}

// container returns the element whose Selection holds the element's, the
// list or table around it choosing it.
func (e *uiaElement) container() *uiaElement {
	for p := e.parent; p != nil && !p.root; p = p.parent {
		if p.supports(ifaceSelection) {
			return p
		}
	}
	return nil
}
