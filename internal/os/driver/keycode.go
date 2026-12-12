package driver

import (
	"github.com/ekesti/etch/internal/os/input"
)

type (
	KeyCode = input.KeyCode
)

const (
	CodeUnknown         = input.CodeUnknown
	CodeKeyA            = input.CodeKeyA
	CodeKeyB            = input.CodeKeyB
	CodeKeyC            = input.CodeKeyC
	CodeKeyD            = input.CodeKeyD
	CodeKeyE            = input.CodeKeyE
	CodeKeyF            = input.CodeKeyF
	CodeKeyG            = input.CodeKeyG
	CodeKeyH            = input.CodeKeyH
	CodeKeyI            = input.CodeKeyI
	CodeKeyJ            = input.CodeKeyJ
	CodeKeyK            = input.CodeKeyK
	CodeKeyL            = input.CodeKeyL
	CodeKeyM            = input.CodeKeyM
	CodeKeyN            = input.CodeKeyN
	CodeKeyO            = input.CodeKeyO
	CodeKeyP            = input.CodeKeyP
	CodeKeyQ            = input.CodeKeyQ
	CodeKeyR            = input.CodeKeyR
	CodeKeyS            = input.CodeKeyS
	CodeKeyT            = input.CodeKeyT
	CodeKeyU            = input.CodeKeyU
	CodeKeyV            = input.CodeKeyV
	CodeKeyW            = input.CodeKeyW
	CodeKeyX            = input.CodeKeyX
	CodeKeyY            = input.CodeKeyY
	CodeKeyZ            = input.CodeKeyZ
	CodeDigit1          = input.CodeDigit1
	CodeDigit2          = input.CodeDigit2
	CodeDigit3          = input.CodeDigit3
	CodeDigit4          = input.CodeDigit4
	CodeDigit5          = input.CodeDigit5
	CodeDigit6          = input.CodeDigit6
	CodeDigit7          = input.CodeDigit7
	CodeDigit8          = input.CodeDigit8
	CodeDigit9          = input.CodeDigit9
	CodeDigit0          = input.CodeDigit0
	CodeEnter           = input.CodeEnter
	CodeEscape          = input.CodeEscape
	CodeBackspace       = input.CodeBackspace
	CodeTab             = input.CodeTab
	CodeSpace           = input.CodeSpace
	CodeMinus           = input.CodeMinus
	CodeEqual           = input.CodeEqual
	CodeBracketLeft     = input.CodeBracketLeft
	CodeBracketRight    = input.CodeBracketRight
	CodeBackslash       = input.CodeBackslash
	CodeSemicolon       = input.CodeSemicolon
	CodeQuote           = input.CodeQuote
	CodeBackquote       = input.CodeBackquote
	CodeComma           = input.CodeComma
	CodePeriod          = input.CodePeriod
	CodeSlash           = input.CodeSlash
	CodeCapsLock        = input.CodeCapsLock
	CodeF1              = input.CodeF1
	CodeF2              = input.CodeF2
	CodeF3              = input.CodeF3
	CodeF4              = input.CodeF4
	CodeF5              = input.CodeF5
	CodeF6              = input.CodeF6
	CodeF7              = input.CodeF7
	CodeF8              = input.CodeF8
	CodeF9              = input.CodeF9
	CodeF10             = input.CodeF10
	CodeF11             = input.CodeF11
	CodeF12             = input.CodeF12
	CodePrintScreen     = input.CodePrintScreen
	CodeScrollLock      = input.CodeScrollLock
	CodePause           = input.CodePause
	CodeInsert          = input.CodeInsert
	CodeHome            = input.CodeHome
	CodePageUp          = input.CodePageUp
	CodeDelete          = input.CodeDelete
	CodeEnd             = input.CodeEnd
	CodePageDown        = input.CodePageDown
	CodeArrowRight      = input.CodeArrowRight
	CodeArrowLeft       = input.CodeArrowLeft
	CodeArrowDown       = input.CodeArrowDown
	CodeArrowUp         = input.CodeArrowUp
	CodeNumLock         = input.CodeNumLock
	CodeNumpadDivide    = input.CodeNumpadDivide
	CodeNumpadMultiply  = input.CodeNumpadMultiply
	CodeNumpadSubtract  = input.CodeNumpadSubtract
	CodeNumpadAdd       = input.CodeNumpadAdd
	CodeNumpadEnter     = input.CodeNumpadEnter
	CodeNumpad1         = input.CodeNumpad1
	CodeNumpad2         = input.CodeNumpad2
	CodeNumpad3         = input.CodeNumpad3
	CodeNumpad4         = input.CodeNumpad4
	CodeNumpad5         = input.CodeNumpad5
	CodeNumpad6         = input.CodeNumpad6
	CodeNumpad7         = input.CodeNumpad7
	CodeNumpad8         = input.CodeNumpad8
	CodeNumpad9         = input.CodeNumpad9
	CodeNumpad0         = input.CodeNumpad0
	CodeNumpadDecimal   = input.CodeNumpadDecimal
	CodeIntlBackslash   = input.CodeIntlBackslash
	CodeContextMenu     = input.CodeContextMenu
	CodePower           = input.CodePower
	CodeNumpadEqual     = input.CodeNumpadEqual
	CodeF13             = input.CodeF13
	CodeF14             = input.CodeF14
	CodeF15             = input.CodeF15
	CodeF16             = input.CodeF16
	CodeF17             = input.CodeF17
	CodeF18             = input.CodeF18
	CodeF19             = input.CodeF19
	CodeF20             = input.CodeF20
	CodeF21             = input.CodeF21
	CodeF22             = input.CodeF22
	CodeF23             = input.CodeF23
	CodeF24             = input.CodeF24
	CodeAudioVolumeMute = input.CodeAudioVolumeMute
	CodeAudioVolumeUp   = input.CodeAudioVolumeUp
	CodeAudioVolumeDown = input.CodeAudioVolumeDown
	CodeNumpadComma     = input.CodeNumpadComma
	CodeIntlRo          = input.CodeIntlRo
	CodeKanaMode        = input.CodeKanaMode
	CodeIntlYen         = input.CodeIntlYen
	CodeConvert         = input.CodeConvert
	CodeNonConvert      = input.CodeNonConvert
	CodeLang1           = input.CodeLang1
	CodeLang2           = input.CodeLang2
	CodeLang3           = input.CodeLang3
	CodeLang4           = input.CodeLang4
	CodeControlLeft     = input.CodeControlLeft
	CodeShiftLeft       = input.CodeShiftLeft
	CodeAltLeft         = input.CodeAltLeft
	CodeSuperLeft       = input.CodeSuperLeft
	CodeControlRight    = input.CodeControlRight
	CodeShiftRight      = input.CodeShiftRight
	CodeAltRight        = input.CodeAltRight
	CodeSuperRight      = input.CodeSuperRight
)

func KeyCodeForEvdev(code uint16) KeyCode            { return input.KeyCodeForEvdev(code) }
func KeyCodeForXT(scan uint8, extended bool) KeyCode { return input.KeyCodeForXT(scan, extended) }
func KeyCodeForMac(code uint16) KeyCode              { return input.KeyCodeForMac(code) }
func MacFlagsChanged(keyCode uint16, flags uint) (KeyCode, bool) {
	return input.MacFlagsChanged(keyCode, flags)
}
func KeyCodeForDOM(code string) KeyCode { return input.KeyCodeForDOM(code) }
