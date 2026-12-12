// Package kit organizes Etch's optional L3 headless UI primitives into cohesive
// packages built only on the public ui and sys APIs, without importing any
// internal/* package or imposing visual styles or themes:
//
//   - kit/focus: roving focus controllers, WAI-ARIA typeahead, selection models,
//     dismiss reasons, and shared hover-delay groups.
//   - kit/control: Button, ToggleButton, Link, Checkbox, Toggle, Switch,
//     CheckboxGroup, RadioGroup, Slider, RangeSlider, Progress, Meter,
//     Disclosure, Accordion, FormField, and ColorPicker.
//   - kit/nav: Tabs, Toolbar, Breadcrumb, and Segmented.
//   - kit/collection: Listbox, Select, Combobox, Table (and interactive Grid),
//     and TreeView.
//   - kit/edit: gfx/text-backed TextBuffer (UTF-16/IME, undo/redo, word boundaries),
//     TextInput, TextArea, and NumberInput.
//   - kit/overlay: Popover, Tooltip, TooltipGroup, Menu, ContextMenu, MenuBar,
//     Dialog, AlertDialog, Sheet, and Toast/Toaster.
//   - kit/pane: SplitPane and ScrollArea.
package kit
