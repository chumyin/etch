package svg

import (
	"fmt"
	"math"
	"strconv"

)


type svgParser struct {
	s   string
	pos int
}

func (p *svgParser) skipWSP() {
	for p.pos < len(p.s) {
		switch p.s[p.pos] {
		case ' ', '\t', '\r', '\n', '\f', '\v':
			p.pos++
		default:
			return
		}
	}
}

func (p *svgParser) skipArgSep(allowComma bool) {
	p.skipWSP()
	if allowComma && p.pos < len(p.s) && p.s[p.pos] == ',' {
		p.pos++
		p.skipWSP()
	}
}

func (p *svgParser) moreNumbers() (bool, error) {
	p.skipWSP()
	if p.pos >= len(p.s) {
		return false, nil
	}
	if p.s[p.pos] == ',' {
		p.pos++
		p.skipWSP()
		if p.pos >= len(p.s) || !isNumberStart(p.s[p.pos]) {
			return false, fmt.Errorf("svg path: expected number after ',' at offset %d", p.pos)
		}
		return true, nil
	}
	return isNumberStart(p.s[p.pos]), nil
}

func (p *svgParser) readFlag(allowComma bool) (bool, error) {
	p.skipArgSep(allowComma)
	if p.pos >= len(p.s) {
		return false, fmt.Errorf("svg path: unexpected end of input expecting arc flag at offset %d", p.pos)
	}
	switch p.s[p.pos] {
	case '0':
		p.pos++
		return false, nil
	case '1':
		p.pos++
		return true, nil
	default:
		return false, fmt.Errorf("svg path: invalid arc flag %q at offset %d", p.s[p.pos], p.pos)
	}
}

func (p *svgParser) readFloat(allowComma bool) (float64, error) {
	p.skipArgSep(allowComma)
	if p.pos >= len(p.s) {
		return 0, fmt.Errorf("svg path: unexpected end of input expecting number at offset %d", p.pos)
	}
	start := p.pos
	if p.s[p.pos] == '+' || p.s[p.pos] == '-' {
		p.pos++
	}
	hasDigits := false
	for p.pos < len(p.s) && p.s[p.pos] >= '0' && p.s[p.pos] <= '9' {
		p.pos++
		hasDigits = true
	}
	if p.pos < len(p.s) && p.s[p.pos] == '.' {
		p.pos++
		for p.pos < len(p.s) && p.s[p.pos] >= '0' && p.s[p.pos] <= '9' {
			p.pos++
			hasDigits = true
		}
	}
	if !hasDigits {
		return 0, fmt.Errorf("svg path: expected number at offset %d", start)
	}
	if p.pos < len(p.s) && (p.s[p.pos] == 'e' || p.s[p.pos] == 'E') {
		p.pos++
		if p.pos < len(p.s) && (p.s[p.pos] == '+' || p.s[p.pos] == '-') {
			p.pos++
		}
		expStart := p.pos
		for p.pos < len(p.s) && p.s[p.pos] >= '0' && p.s[p.pos] <= '9' {
			p.pos++
		}
		if p.pos == expStart {
			return 0, fmt.Errorf("svg path: invalid exponent in number at offset %d", start)
		}
	}
	v, err := strconv.ParseFloat(p.s[start:p.pos], 64)
	if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
		return 0, fmt.Errorf("svg path: invalid number %q at offset %d", p.s[start:p.pos], start)
	}
	return v, nil
}

func isNumberStart(b byte) bool {
	return (b >= '0' && b <= '9') || b == '+' || b == '-' || b == '.'
}

func isSVGCommand(b byte) bool {
	switch b {
	case 'M', 'm', 'L', 'l', 'H', 'h', 'V', 'v',
		'C', 'c', 'S', 's', 'Q', 'q', 'T', 't',
		'A', 'a', 'Z', 'z':
		return true
	default:
		return false
	}
}

