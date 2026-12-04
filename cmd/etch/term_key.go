package main

import (
	"bytes"
	"io"
)

type keyKind uint8

const (
	keyNone keyKind = iota
	keyRune
	keyEnter
	keyEsc
	keyBackspace
	keyUp
	keyDown
	keyLeft
	keyRight
	keyPgUp
	keyPgDn
	keyCtrlC
)

type keyEvent struct {
	kind keyKind
	r    rune
}

func readKey(r io.Reader) (keyEvent, error) {
	var buf [32]byte
	n, err := r.Read(buf[:])
	if err != nil {
		return keyEvent{}, err
	}
	if n == 0 {
		return keyEvent{}, io.EOF
	}
	return parseKeyBytes(buf[:n]), nil
}

func parseKeyBytes(b []byte) keyEvent {
	if len(b) == 0 {
		return keyEvent{}
	}
	if b[0] == 3 {
		return keyEvent{kind: keyCtrlC}
	}
	if b[0] == '\r' || b[0] == '\n' {
		return keyEvent{kind: keyEnter}
	}
	if b[0] == 127 || b[0] == 8 {
		return keyEvent{kind: keyBackspace}
	}
	if b[0] == 0x1b {
		if len(b) == 1 {
			return keyEvent{kind: keyEsc}
		}
		if len(b) >= 3 && (b[1] == '[' || b[1] == 'O') {
			switch b[2] {
			case 'A':
				return keyEvent{kind: keyUp}
			case 'B':
				return keyEvent{kind: keyDown}
			case 'C':
				return keyEvent{kind: keyRight}
			case 'D':
				return keyEvent{kind: keyLeft}
			case '5':
				if len(b) >= 4 && b[3] == '~' {
					return keyEvent{kind: keyPgUp}
				}
			case '6':
				if len(b) >= 4 && b[3] == '~' {
					return keyEvent{kind: keyPgDn}
				}
			}
		}
		return keyEvent{kind: keyEsc}
	}
	if bytes.HasPrefix(b, []byte("\x1b")) {
		return keyEvent{kind: keyEsc}
	}
	r := rune(b[0])
	if r < 128 {
		return keyEvent{kind: keyRune, r: r}
	}
	runes := bytes.Runes(b)
	if len(runes) > 0 {
		return keyEvent{kind: keyRune, r: runes[0]}
	}
	return keyEvent{}
}
