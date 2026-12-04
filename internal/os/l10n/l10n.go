// Package l10n provides localized strings for Etch's built-in menu roles
// and native dialogs in English, Japanese, Simplified Chinese, and Traditional Chinese.
package l10n

import "strings"

// Messages holds localized strings for one language.
type Messages struct {
	table [numKeys]string
}

const (
	kMenuUndo = iota
	kMenuRedo
	kMenuCut
	kMenuCopy
	kMenuPaste
	kMenuPasteAndMatchStyle
	kMenuDelete
	kMenuSelectAll
	kMenuToggleFullScreen
	kMenuMinimize
	kMenuZoom
	kMenuBringAllToFront
	kMenuCloseWindow
	kMenuNew
	kMenuOpen
	kMenuOpenRecent
	kMenuSave
	kMenuSaveAs
	kMenuDuplicate
	kMenuRename
	kMenuMoveTo
	kMenuRevert
	kMenuRevertToSaved
	kMenuQuitApp
	kMenuAbout
	kMenuHide
	kMenuQuit
	kMenuExit
	kMenuHideOthers
	kMenuShowAll
	kMenuServices
	kMenuStartSpeaking
	kMenuStopSpeaking
	kMenuFile
	kMenuEdit
	kMenuView
	kMenuFormat
	kMenuWindow
	kMenuHelp
	kMenuBold
	kMenuItalic
	kMenuUnderline
	kMenuStrikethrough
	kMenuAlignLeft
	kMenuCenter
	kMenuAlignRight
	kMenuSpeech
	kMenuClearRecent
	kCancel
	kSave
	kOK
	kOpen
	kSelectFolder
	kNotAFolder
	numKeys
)

var (
	enMessages = Messages{table: [numKeys]string{
		kMenuUndo:               "Undo",
		kMenuRedo:               "Redo",
		kMenuCut:                "Cut",
		kMenuCopy:               "Copy",
		kMenuPaste:              "Paste",
		kMenuPasteAndMatchStyle: "Paste and Match Style",
		kMenuDelete:             "Delete",
		kMenuSelectAll:          "Select All",
		kMenuToggleFullScreen:   "Toggle Full Screen",
		kMenuMinimize:           "Minimize",
		kMenuZoom:               "Zoom",
		kMenuBringAllToFront:    "Bring All to Front",
		kMenuCloseWindow:        "Close Window",
		kMenuNew:                "New",
		kMenuOpen:               "Open…",
		kMenuOpenRecent:         "Open Recent",
		kMenuSave:               "Save",
		kMenuSaveAs:             "Save As…",
		kMenuDuplicate:          "Duplicate",
		kMenuRename:             "Rename…",
		kMenuMoveTo:             "Move To…",
		kMenuRevert:             "Revert",
		kMenuRevertToSaved:      "Revert to Saved",
		kMenuQuitApp:            "Quit {app}",
		kMenuAbout:              "About {app}",
		kMenuHide:               "Hide {app}",
		kMenuQuit:               "Quit",
		kMenuExit:               "Exit",
		kMenuHideOthers:         "Hide Others",
		kMenuShowAll:            "Show All",
		kMenuServices:           "Services",
		kMenuStartSpeaking:      "Start Speaking",
		kMenuStopSpeaking:       "Stop Speaking",
		kMenuFile:               "File",
		kMenuEdit:               "Edit",
		kMenuView:               "View",
		kMenuFormat:             "Format",
		kMenuWindow:             "Window",
		kMenuHelp:               "Help",
		kMenuBold:               "Bold",
		kMenuItalic:             "Italic",
		kMenuUnderline:          "Underline",
		kMenuStrikethrough:      "Strikethrough",
		kMenuAlignLeft:          "Align Left",
		kMenuCenter:             "Center",
		kMenuAlignRight:         "Align Right",
		kMenuSpeech:             "Speech",
		kMenuClearRecent:        "Clear Menu",
		kCancel:                 "Cancel",
		kSave:                   "Save",
		kOK:                     "OK",
		kOpen:                   "Open",
		kSelectFolder:           "Select Folder",
		kNotAFolder:             "This location can’t be chosen. Choose a folder instead.",
	}}

	jaMessages = Messages{table: [numKeys]string{
		kMenuUndo:               "取り消す",
		kMenuRedo:               "やり直す",
		kMenuCut:                "カット",
		kMenuCopy:               "コピー",
		kMenuPaste:              "ペースト",
		kMenuPasteAndMatchStyle: "ペーストしてスタイルを合わせる",
		kMenuDelete:             "削除",
		kMenuSelectAll:          "すべてを選択",
		kMenuToggleFullScreen:   "フルスクリーンの切り替え",
		kMenuMinimize:           "しまう",
		kMenuZoom:               "拡大/縮小",
		kMenuBringAllToFront:    "すべてを手前に移動",
		kMenuCloseWindow:        "ウインドウを閉じる",
		kMenuNew:                "新規",
		kMenuOpen:               "開く…",
		kMenuOpenRecent:         "最近使った項目を開く",
		kMenuSave:               "保存",
		kMenuSaveAs:             "別名で保存…",
		kMenuDuplicate:          "複製",
		kMenuRename:             "名称変更…",
		kMenuMoveTo:             "移動…",
		kMenuRevert:             "復帰",
		kMenuRevertToSaved:      "保存時の状態に戻す",
		kMenuQuitApp:            "{app}を終了",
		kMenuAbout:              "{app}について",
		kMenuHide:               "{app}を隠す",
		kMenuQuit:               "終了",
		kMenuExit:               "終了",
		kMenuHideOthers:         "ほかを隠す",
		kMenuShowAll:            "すべてを表示",
		kMenuServices:           "サービス",
		kMenuStartSpeaking:      "読み上げを開始",
		kMenuStopSpeaking:       "読み上げを停止",
		kMenuFile:               "ファイル",
		kMenuEdit:               "編集",
		kMenuView:               "表示",
		kMenuFormat:             "フォーマット",
		kMenuWindow:             "ウインドウ",
		kMenuHelp:               "ヘルプ",
		kMenuBold:               "太字",
		kMenuItalic:             "斜体",
		kMenuUnderline:          "下線",
		kMenuStrikethrough:      "取り消し線",
		kMenuAlignLeft:          "左揃え",
		kMenuCenter:             "中央揃え",
		kMenuAlignRight:         "右揃え",
		kMenuSpeech:             "スピーチ",
		kMenuClearRecent:        "メニューを消去",
		kCancel:                 "キャンセル",
		kSave:                   "保存",
		kOK:                     "OK",
		kOpen:                   "開く",
		kSelectFolder:           "フォルダを選択",
		kNotAFolder:             "この場所は選択できません。フォルダを選択してください。",
	}}

	zhHansMessages = Messages{table: [numKeys]string{
		kMenuUndo:               "撤销",
		kMenuRedo:               "重做",
		kMenuCut:                "剪切",
		kMenuCopy:               "复制",
		kMenuPaste:              "粘贴",
		kMenuPasteAndMatchStyle: "粘贴并匹配样式",
		kMenuDelete:             "删除",
		kMenuSelectAll:          "全选",
		kMenuToggleFullScreen:   "切换全屏幕",
		kMenuMinimize:           "最小化",
		kMenuZoom:               "缩放",
		kMenuBringAllToFront:    "前置全部窗口",
		kMenuCloseWindow:        "关闭窗口",
		kMenuNew:                "新建",
		kMenuOpen:               "打开…",
		kMenuOpenRecent:         "打开最近使用",
		kMenuSave:               "保存",
		kMenuSaveAs:             "另存为…",
		kMenuDuplicate:          "创建副本",
		kMenuRename:             "重新命名…",
		kMenuMoveTo:             "移到…",
		kMenuRevert:             "还原",
		kMenuRevertToSaved:      "还原到上次存储的版本",
		kMenuQuitApp:            "退出{app}",
		kMenuAbout:              "关于{app}",
		kMenuHide:               "隐藏{app}",
		kMenuQuit:               "退出",
		kMenuExit:               "退出",
		kMenuHideOthers:         "隐藏其他",
		kMenuShowAll:            "全部显示",
		kMenuServices:           "服务",
		kMenuStartSpeaking:      "开始讲话",
		kMenuStopSpeaking:       "停止讲话",
		kMenuFile:               "文件",
		kMenuEdit:               "编辑",
		kMenuView:               "显示",
		kMenuFormat:             "格式",
		kMenuWindow:             "窗口",
		kMenuHelp:               "帮助",
		kMenuBold:               "粗体",
		kMenuItalic:             "斜体",
		kMenuUnderline:          "下划线",
		kMenuStrikethrough:      "删除线",
		kMenuAlignLeft:          "左对齐",
		kMenuCenter:             "居中",
		kMenuAlignRight:         "右对齐",
		kMenuSpeech:             "语音",
		kMenuClearRecent:        "清除菜单",
		kCancel:                 "取消",
		kSave:                   "保存",
		kOK:                     "好",
		kOpen:                   "打开",
		kSelectFolder:           "选择文件夹",
		kNotAFolder:             "无法选择此位置。请改为选择文件夹。",
	}}

	zhHantMessages = Messages{table: [numKeys]string{
		kMenuUndo:               "復原",
		kMenuRedo:               "重做",
		kMenuCut:                "剪下",
		kMenuCopy:               "複製",
		kMenuPaste:              "貼上",
		kMenuPasteAndMatchStyle: "貼上並符合樣式",
		kMenuDelete:             "刪除",
		kMenuSelectAll:          "全選",
		kMenuToggleFullScreen:   "切換全螢幕",
		kMenuMinimize:           "最小化",
		kMenuZoom:               "縮放",
		kMenuBringAllToFront:    "將全部視窗移至最前",
		kMenuCloseWindow:        "關閉視窗",
		kMenuNew:                "新增",
		kMenuOpen:               "開啟…",
		kMenuOpenRecent:         "打開最近使用過的檔案",
		kMenuSave:               "儲存",
		kMenuSaveAs:             "另存新檔…",
		kMenuDuplicate:          "製作副本",
		kMenuRename:             "重新命名…",
		kMenuMoveTo:             "移至…",
		kMenuRevert:             "回復",
		kMenuRevertToSaved:      "回復至上次儲存的版本",
		kMenuQuitApp:            "結束{app}",
		kMenuAbout:              "關於{app}",
		kMenuHide:               "隱藏{app}",
		kMenuQuit:               "結束",
		kMenuExit:               "結束",
		kMenuHideOthers:         "隱藏其他",
		kMenuShowAll:            "顯示全部",
		kMenuServices:           "服務",
		kMenuStartSpeaking:      "開始朗讀",
		kMenuStopSpeaking:       "停止朗讀",
		kMenuFile:               "檔案",
		kMenuEdit:               "編輯",
		kMenuView:               "顯示方式",
		kMenuFormat:             "格式",
		kMenuWindow:             "視窗",
		kMenuHelp:               "輔助說明",
		kMenuBold:               "粗體",
		kMenuItalic:             "斜體",
		kMenuUnderline:          "底線",
		kMenuStrikethrough:      "刪除線",
		kMenuAlignLeft:          "靠左對齊",
		kMenuCenter:             "置中",
		kMenuAlignRight:         "靠右對齊",
		kMenuSpeech:             "語音",
		kMenuClearRecent:        "清除選單",
		kCancel:                 "取消",
		kSave:                   "儲存",
		kOK:                     "好",
		kOpen:                   "開啟",
		kSelectFolder:           "選擇檔案夾",
		kNotAFolder:             "無法選擇此位置。請改為選擇檔案夾。",
	}}
)

// In returns the localized message set best matching tag, falling back to English.
func In(tag string) Messages {
	t := strings.ToLower(strings.ReplaceAll(strings.TrimSpace(tag), "_", "-"))
	switch {
	case t == "ja" || strings.HasPrefix(t, "ja-"):
		return jaMessages
	case strings.HasPrefix(t, "zh-hant") || strings.HasPrefix(t, "zh-tw") ||
		strings.HasPrefix(t, "zh-hk") || strings.HasPrefix(t, "zh-mo"):
		return zhHantMessages
	case t == "zh" || strings.HasPrefix(t, "zh-"):
		return zhHansMessages
	default:
		return enMessages
	}
}

func (m Messages) withApp(k int, app string) string {
	return strings.ReplaceAll(m.table[k], "{app}", app)
}

func (m Messages) MenuUndo() string               { return m.table[kMenuUndo] }
func (m Messages) MenuRedo() string               { return m.table[kMenuRedo] }
func (m Messages) MenuCut() string                { return m.table[kMenuCut] }
func (m Messages) MenuCopy() string               { return m.table[kMenuCopy] }
func (m Messages) MenuPaste() string              { return m.table[kMenuPaste] }
func (m Messages) MenuPasteAndMatchStyle() string { return m.table[kMenuPasteAndMatchStyle] }
func (m Messages) MenuDelete() string             { return m.table[kMenuDelete] }
func (m Messages) MenuSelectAll() string          { return m.table[kMenuSelectAll] }
func (m Messages) MenuToggleFullScreen() string   { return m.table[kMenuToggleFullScreen] }
func (m Messages) MenuMinimize() string           { return m.table[kMenuMinimize] }
func (m Messages) MenuZoom() string               { return m.table[kMenuZoom] }
func (m Messages) MenuBringAllToFront() string    { return m.table[kMenuBringAllToFront] }
func (m Messages) MenuCloseWindow() string        { return m.table[kMenuCloseWindow] }
func (m Messages) MenuNew() string                { return m.table[kMenuNew] }
func (m Messages) MenuOpen() string               { return m.table[kMenuOpen] }
func (m Messages) MenuOpenRecent() string         { return m.table[kMenuOpenRecent] }
func (m Messages) MenuSave() string               { return m.table[kMenuSave] }
func (m Messages) MenuSaveAs() string             { return m.table[kMenuSaveAs] }
func (m Messages) MenuDuplicate() string          { return m.table[kMenuDuplicate] }
func (m Messages) MenuRename() string             { return m.table[kMenuRename] }
func (m Messages) MenuMoveTo() string             { return m.table[kMenuMoveTo] }
func (m Messages) MenuRevert() string             { return m.table[kMenuRevert] }
func (m Messages) MenuRevertToSaved() string      { return m.table[kMenuRevertToSaved] }
func (m Messages) MenuQuitApp(app string) string  { return m.withApp(kMenuQuitApp, app) }
func (m Messages) MenuAbout(app string) string    { return m.withApp(kMenuAbout, app) }
func (m Messages) MenuHide(app string) string     { return m.withApp(kMenuHide, app) }
func (m Messages) MenuQuit() string               { return m.table[kMenuQuit] }
func (m Messages) MenuExit() string               { return m.table[kMenuExit] }
func (m Messages) MenuHideOthers() string         { return m.table[kMenuHideOthers] }
func (m Messages) MenuShowAll() string            { return m.table[kMenuShowAll] }
func (m Messages) MenuServices() string           { return m.table[kMenuServices] }
func (m Messages) MenuStartSpeaking() string      { return m.table[kMenuStartSpeaking] }
func (m Messages) MenuStopSpeaking() string       { return m.table[kMenuStopSpeaking] }
func (m Messages) MenuFile() string               { return m.table[kMenuFile] }
func (m Messages) MenuEdit() string               { return m.table[kMenuEdit] }
func (m Messages) MenuView() string               { return m.table[kMenuView] }
func (m Messages) MenuFormat() string             { return m.table[kMenuFormat] }
func (m Messages) MenuWindow() string             { return m.table[kMenuWindow] }
func (m Messages) MenuHelp() string               { return m.table[kMenuHelp] }
func (m Messages) MenuBold() string               { return m.table[kMenuBold] }
func (m Messages) MenuItalic() string             { return m.table[kMenuItalic] }
func (m Messages) MenuUnderline() string          { return m.table[kMenuUnderline] }
func (m Messages) MenuStrikethrough() string      { return m.table[kMenuStrikethrough] }
func (m Messages) MenuAlignLeft() string          { return m.table[kMenuAlignLeft] }
func (m Messages) MenuCenter() string             { return m.table[kMenuCenter] }
func (m Messages) MenuAlignRight() string         { return m.table[kMenuAlignRight] }
func (m Messages) MenuSpeech() string             { return m.table[kMenuSpeech] }
func (m Messages) MenuClearRecent() string        { return m.table[kMenuClearRecent] }
func (m Messages) Cancel() string                 { return m.table[kCancel] }
func (m Messages) Save() string                   { return m.table[kSave] }
func (m Messages) Ok() string                     { return m.table[kOK] }
func (m Messages) Open() string                   { return m.table[kOpen] }
func (m Messages) SelectFolder() string           { return m.table[kSelectFolder] }
func (m Messages) NotAFolder() string             { return m.table[kNotAFolder] }
