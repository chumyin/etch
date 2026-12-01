package platform

import "github.com/ekesti/etch/gfx/geom"

type (
	KeyCode = geom.KeyCode
)

const (
	CodeUnknown         = geom.CodeUnknown
	CodeKeyA            = geom.CodeKeyA
	CodeKeyB            = geom.CodeKeyB
	CodeKeyC            = geom.CodeKeyC
	CodeKeyD            = geom.CodeKeyD
	CodeKeyE            = geom.CodeKeyE
	CodeKeyF            = geom.CodeKeyF
	CodeKeyG            = geom.CodeKeyG
	CodeKeyH            = geom.CodeKeyH
	CodeKeyI            = geom.CodeKeyI
	CodeKeyJ            = geom.CodeKeyJ
	CodeKeyK            = geom.CodeKeyK
	CodeKeyL            = geom.CodeKeyL
	CodeKeyM            = geom.CodeKeyM
	CodeKeyN            = geom.CodeKeyN
	CodeKeyO            = geom.CodeKeyO
	CodeKeyP            = geom.CodeKeyP
	CodeKeyQ            = geom.CodeKeyQ
	CodeKeyR            = geom.CodeKeyR
	CodeKeyS            = geom.CodeKeyS
	CodeKeyT            = geom.CodeKeyT
	CodeKeyU            = geom.CodeKeyU
	CodeKeyV            = geom.CodeKeyV
	CodeKeyW            = geom.CodeKeyW
	CodeKeyX            = geom.CodeKeyX
	CodeKeyY            = geom.CodeKeyY
	CodeKeyZ            = geom.CodeKeyZ
	CodeDigit1          = geom.CodeDigit1
	CodeDigit2          = geom.CodeDigit2
	CodeDigit3          = geom.CodeDigit3
	CodeDigit4          = geom.CodeDigit4
	CodeDigit5          = geom.CodeDigit5
	CodeDigit6          = geom.CodeDigit6
	CodeDigit7          = geom.CodeDigit7
	CodeDigit8          = geom.CodeDigit8
	CodeDigit9          = geom.CodeDigit9
	CodeDigit0          = geom.CodeDigit0
	CodeEnter           = geom.CodeEnter
	CodeEscape          = geom.CodeEscape
	CodeBackspace       = geom.CodeBackspace
	CodeTab             = geom.CodeTab
	CodeSpace           = geom.CodeSpace
	CodeMinus           = geom.CodeMinus
	CodeEqual           = geom.CodeEqual
	CodeBracketLeft     = geom.CodeBracketLeft
	CodeBracketRight    = geom.CodeBracketRight
	CodeBackslash       = geom.CodeBackslash
	CodeSemicolon       = geom.CodeSemicolon
	CodeQuote           = geom.CodeQuote
	CodeBackquote       = geom.CodeBackquote
	CodeComma           = geom.CodeComma
	CodePeriod          = geom.CodePeriod
	CodeSlash           = geom.CodeSlash
	CodeCapsLock        = geom.CodeCapsLock
	CodeF1              = geom.CodeF1
	CodeF2              = geom.CodeF2
	CodeF3              = geom.CodeF3
	CodeF4              = geom.CodeF4
	CodeF5              = geom.CodeF5
	CodeF6              = geom.CodeF6
	CodeF7              = geom.CodeF7
	CodeF8              = geom.CodeF8
	CodeF9              = geom.CodeF9
	CodeF10             = geom.CodeF10
	CodeF11             = geom.CodeF11
	CodeF12             = geom.CodeF12
	CodePrintScreen     = geom.CodePrintScreen
	CodeScrollLock      = geom.CodeScrollLock
	CodePause           = geom.CodePause
	CodeInsert          = geom.CodeInsert
	CodeHome            = geom.CodeHome
	CodePageUp          = geom.CodePageUp
	CodeDelete          = geom.CodeDelete
	CodeEnd             = geom.CodeEnd
	CodePageDown        = geom.CodePageDown
	CodeArrowRight      = geom.CodeArrowRight
	CodeArrowLeft       = geom.CodeArrowLeft
	CodeArrowDown       = geom.CodeArrowDown
	CodeArrowUp         = geom.CodeArrowUp
	CodeNumLock         = geom.CodeNumLock
	CodeNumpadDivide    = geom.CodeNumpadDivide
	CodeNumpadMultiply  = geom.CodeNumpadMultiply
	CodeNumpadSubtract  = geom.CodeNumpadSubtract
	CodeNumpadAdd       = geom.CodeNumpadAdd
	CodeNumpadEnter     = geom.CodeNumpadEnter
	CodeNumpad1         = geom.CodeNumpad1
	CodeNumpad2         = geom.CodeNumpad2
	CodeNumpad3         = geom.CodeNumpad3
	CodeNumpad4         = geom.CodeNumpad4
	CodeNumpad5         = geom.CodeNumpad5
	CodeNumpad6         = geom.CodeNumpad6
	CodeNumpad7         = geom.CodeNumpad7
	CodeNumpad8         = geom.CodeNumpad8
	CodeNumpad9         = geom.CodeNumpad9
	CodeNumpad0         = geom.CodeNumpad0
	CodeNumpadDecimal   = geom.CodeNumpadDecimal
	CodeIntlBackslash   = geom.CodeIntlBackslash
	CodeContextMenu     = geom.CodeContextMenu
	CodePower           = geom.CodePower
	CodeNumpadEqual     = geom.CodeNumpadEqual
	CodeF13             = geom.CodeF13
	CodeF14             = geom.CodeF14
	CodeF15             = geom.CodeF15
	CodeF16             = geom.CodeF16
	CodeF17             = geom.CodeF17
	CodeF18             = geom.CodeF18
	CodeF19             = geom.CodeF19
	CodeF20             = geom.CodeF20
	CodeF21             = geom.CodeF21
	CodeF22             = geom.CodeF22
	CodeF23             = geom.CodeF23
	CodeF24             = geom.CodeF24
	CodeAudioVolumeMute = geom.CodeAudioVolumeMute
	CodeAudioVolumeUp   = geom.CodeAudioVolumeUp
	CodeAudioVolumeDown = geom.CodeAudioVolumeDown
	CodeNumpadComma     = geom.CodeNumpadComma
	CodeIntlRo          = geom.CodeIntlRo
	CodeKanaMode        = geom.CodeKanaMode
	CodeIntlYen         = geom.CodeIntlYen
	CodeConvert         = geom.CodeConvert
	CodeNonConvert      = geom.CodeNonConvert
	CodeLang1           = geom.CodeLang1
	CodeLang2           = geom.CodeLang2
	CodeLang3           = geom.CodeLang3
	CodeLang4           = geom.CodeLang4
	CodeControlLeft     = geom.CodeControlLeft
	CodeShiftLeft       = geom.CodeShiftLeft
	CodeAltLeft         = geom.CodeAltLeft
	CodeSuperLeft       = geom.CodeSuperLeft
	CodeControlRight    = geom.CodeControlRight
	CodeShiftRight      = geom.CodeShiftRight
	CodeAltRight        = geom.CodeAltRight
	CodeSuperRight      = geom.CodeSuperRight
)

func KeyCodeForEvdev(code uint16) KeyCode            { return geom.KeyCodeForEvdev(code) }
func KeyCodeForXT(scan uint8, extended bool) KeyCode { return geom.KeyCodeForXT(scan, extended) }
func KeyCodeForMac(code uint16) KeyCode              { return geom.KeyCodeForMac(code) }
func MacFlagsChanged(keyCode uint16, flags uint) (KeyCode, bool) {
	return geom.MacFlagsChanged(keyCode, flags)
}
func KeyCodeForDOM(code string) KeyCode { return geom.KeyCodeForDOM(code) }
