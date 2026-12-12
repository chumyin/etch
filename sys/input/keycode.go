package input

// KeyCode is a key by its position on the keyboard, whatever the layout
// types and whichever system reports it: a USB HID usage ID of the keyboard
// page (0x07), named after the code of UI Events' KeyboardEvent. Unlike Key
// it tells the sides of the modifiers and every key of a full keyboard.
type KeyCode uint16

// The keys by position.
const (
	CodeUnknown KeyCode = 0

	CodeKeyA KeyCode = iota + 3
	CodeKeyB
	CodeKeyC
	CodeKeyD
	CodeKeyE
	CodeKeyF
	CodeKeyG
	CodeKeyH
	CodeKeyI
	CodeKeyJ
	CodeKeyK
	CodeKeyL
	CodeKeyM
	CodeKeyN
	CodeKeyO
	CodeKeyP
	CodeKeyQ
	CodeKeyR
	CodeKeyS
	CodeKeyT
	CodeKeyU
	CodeKeyV
	CodeKeyW
	CodeKeyX
	CodeKeyY
	CodeKeyZ
	CodeDigit1
	CodeDigit2
	CodeDigit3
	CodeDigit4
	CodeDigit5
	CodeDigit6
	CodeDigit7
	CodeDigit8
	CodeDigit9
	CodeDigit0
	CodeEnter
	CodeEscape
	CodeBackspace
	CodeTab
	CodeSpace
	CodeMinus
	CodeEqual
	CodeBracketLeft
	CodeBracketRight
	CodeBackslash
)

const (
	CodeSemicolon KeyCode = iota + 0x33
	CodeQuote
	CodeBackquote
	CodeComma
	CodePeriod
	CodeSlash
	CodeCapsLock
	CodeF1
	CodeF2
	CodeF3
	CodeF4
	CodeF5
	CodeF6
	CodeF7
	CodeF8
	CodeF9
	CodeF10
	CodeF11
	CodeF12
	CodePrintScreen
	CodeScrollLock
	CodePause
	CodeInsert
	CodeHome
	CodePageUp
	CodeDelete
	CodeEnd
	CodePageDown
	CodeArrowRight
	CodeArrowLeft
	CodeArrowDown
	CodeArrowUp
	CodeNumLock
	CodeNumpadDivide
	CodeNumpadMultiply
	CodeNumpadSubtract
	CodeNumpadAdd
	CodeNumpadEnter
	CodeNumpad1
	CodeNumpad2
	CodeNumpad3
	CodeNumpad4
	CodeNumpad5
	CodeNumpad6
	CodeNumpad7
	CodeNumpad8
	CodeNumpad9
	CodeNumpad0
	CodeNumpadDecimal
	CodeIntlBackslash
	CodeContextMenu
	CodePower
	CodeNumpadEqual
	CodeF13
	CodeF14
	CodeF15
	CodeF16
	CodeF17
	CodeF18
	CodeF19
	CodeF20
	CodeF21
	CodeF22
	CodeF23
	CodeF24
)

const (
	CodeAudioVolumeMute KeyCode = iota + 0x7F
	CodeAudioVolumeUp
	CodeAudioVolumeDown
)

const (
	CodeNumpadComma KeyCode = 0x85
	CodeIntlRo      KeyCode = 0x87
	CodeKanaMode    KeyCode = 0x88
	CodeIntlYen     KeyCode = 0x89
	CodeConvert     KeyCode = 0x8A
	CodeNonConvert  KeyCode = 0x8B
	CodeLang1       KeyCode = 0x90
	CodeLang2       KeyCode = 0x91
	CodeLang3       KeyCode = 0x92
	CodeLang4       KeyCode = 0x93
)

const (
	CodeControlLeft KeyCode = iota + 0xE0
	CodeShiftLeft
	CodeAltLeft
	CodeSuperLeft
	CodeControlRight
	CodeShiftRight
	CodeAltRight
	CodeSuperRight
)

