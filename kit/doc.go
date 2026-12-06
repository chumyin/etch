// Package kit organizes Etch's optional L3 headless UI primitives across cohesive
// domain subpackages built strictly on public L2 (ui), sys/*, gfx/*, and rt/motion
// APIs without importing any internal/* package or imposing visual styles/themes:
//
//   - kit/focus: roving focus controllers, WAI-ARIA typeahead, selection models,
//     dismiss reasons, and shared hover-delay groups.
//   - kit/control: Button, ToggleButton, Link, Checkbox, Toggle, Switch,
//     CheckboxGroup, RadioGroup, Slider, RangeSlider, Progress, Meter,
//     Disclosure, Accordion, ColorPicker, StackedBarChart, and TimelineChart.
//   - kit/nav: Tabs, Toolbar, Breadcrumb, and Segmented.
//   - kit/edit: gfx/text-backed TextBuffer (UTF-16/IME, undo/redo, word boundaries),
//     TextInput, TextArea, and NumberInput.
//   - kit/overlay: Popover, Tooltip, TooltipGroup, Menu, ContextMenu, MenuBar,
//     Dialog, AlertDialog, Sheet, Toast/Toaster, and EdgeDock.
//   - kit/collection: VirtualList, VirtualGrid, Listbox, Select, Combobox, Table,
//     and TreeView.
//   - kit/icon: Icon and Image helpers wrapping gfx/svg and ui.Image.
//   - kit/pane: SplitPane and ScrollArea.
package kit
