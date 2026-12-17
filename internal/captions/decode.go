package captions

import "strings"

// maxText bounds the text a decoder keeps; older text is dropped.
const maxText = 64 << 10

// textBuf collects decoded characters, collapsing breaks into one space.
type textBuf struct {
	b strings.Builder
}

func (t *textBuf) char(r rune) {
	if t.b.Len() >= maxText {
		s := t.b.String()[maxText/2:]
		t.b.Reset()
		t.b.WriteString(s)
	}
	t.b.WriteRune(r)
}

// brk marks a line or caption break.
func (t *textBuf) brk() {
	s := t.b.String()
	if s != "" && !strings.HasSuffix(s, " ") {
		t.char(' ')
	}
}

// backspace removes the last character.
func (t *textBuf) backspace() {
	s := []rune(t.b.String())
	if len(s) == 0 {
		return
	}
	t.b.Reset()
	t.b.WriteString(string(s[:len(s)-1]))
}

func (t *textBuf) text() string { return strings.TrimSpace(t.b.String()) }

// decoder608 decodes CEA-608 caption channel 1 (CC1) from field 1 byte
// pairs. Channel 2 (often a second language) and text mode are skipped.
type decoder608 struct {
	out     textBuf
	ch2     bool // the last control code was for channel 2
	textMod bool // text mode (TR/RTD) rather than captions
	last    [2]byte
	lastOK  bool
}

// basic608 maps the few basic character codes that differ from ASCII.
var basic608 = map[byte]rune{0x2a: 'á', 0x5c: 'é', 0x5e: 'í', 0x5f: 'ó', 0x60: 'ú', 0x7b: 'ç', 0x7c: '÷', 0x7d: 'Ñ', 0x7e: 'ñ', 0x7f: '█'}

// special608 is the special character set (0x11/0x19, 0x30-0x3F).
var special608 = []rune("®°½¿™¢£♪à èâêîôû")

// extended608 is the extended Spanish/French (0x12) and
// Portuguese/German (0x13) sets, 0x20-0x3F.
var extended608 = [2][]rune{
	[]rune("ÁÉÓÚÜü'¡*'—©℠•\"\"ÀÂÇÈÊËëÎÏïÔÙùÛ«»"),
	[]rune("ÃãÍÌìÒòÕõ{}\\^_|~ÄäÖöß¥¤|ÅåØø┌┐└┘"),
}

func (d *decoder608) pair(a, b byte) {
	a, b = a&0x7f, b&0x7f
	if a == 0 && b == 0 {
		return
	}
	if a >= 0x10 && a <= 0x1f {
		// Control codes are sent twice; skip the repeat.
		if d.lastOK && d.last == [2]byte{a, b} {
			d.lastOK = false
			return
		}
		d.last, d.lastOK = [2]byte{a, b}, true
		d.ch2 = a&0x08 != 0
		d.control(a&^0x08, b)
		return
	}
	d.lastOK = false
	if a < 0x10 { // XDS (field 2) or junk
		return
	}
	if d.ch2 || d.textMod {
		return
	}
	d.basic(a)
	if b >= 0x20 {
		d.basic(b)
	}
}

func (d *decoder608) basic(c byte) {
	if r, ok := basic608[c]; ok {
		d.out.char(r)
		return
	}
	d.out.char(rune(c))
}

func (d *decoder608) control(c, b byte) {
	switch {
	case (c == 0x14 || c == 0x15) && b >= 0x20 && b <= 0x2f: // miscellaneous control
		switch b {
		case 0x2a, 0x2b: // text restart, resume text display
			d.textMod = true
			return
		case 0x20, 0x25, 0x26, 0x27, 0x29: // RCL, RU2-4, RDC: back to captions
			d.textMod = false
		}
		if d.ch2 || d.textMod {
			return
		}
		switch b {
		case 0x21: // backspace
			d.out.backspace()
		default: // EOC, CR, EDM, ENM, ...: a break
			d.out.brk()
		}
	case d.ch2 || d.textMod:
	case c == 0x11 && b >= 0x30 && b <= 0x3f: // special character
		d.out.char(special608[b-0x30])
	case (c == 0x12 || c == 0x13) && b >= 0x20 && b <= 0x3f: // extended: replaces the previous character
		d.out.backspace()
		d.out.char(extended608[c-0x12][b-0x20])
	case c == 0x11 && b >= 0x20 && b <= 0x2f: // mid-row code: shows as a space
		d.out.char(' ')
	case b >= 0x40: // preamble address code: a new row
		d.out.brk()
	}
}

func (d *decoder608) text() string { return d.out.text() }

// decoder708 decodes CEA-708 (DTVCC) service 1.
type decoder708 struct {
	out  textBuf
	pkt  []byte
	want int // packet size, 0 when no packet is open
}

func (d *decoder708) add(start, valid bool, a, b byte) {
	if start {
		d.finish()
		if !valid {
			return
		}
		size := int(a&0x3f) * 2
		if size == 0 {
			size = 128
		}
		d.pkt, d.want = append(d.pkt[:0], a, b), size
	} else if d.want > 0 {
		d.pkt = append(d.pkt, a, b)
	}
	if d.want > 0 && len(d.pkt) >= d.want {
		d.finish()
	}
}

// finish decodes the open packet's service blocks.
func (d *decoder708) finish() {
	if d.want == 0 {
		return
	}
	p := d.pkt
	if len(p) > d.want {
		p = p[:d.want]
	}
	d.want = 0
	p = p[1:]
	for len(p) > 0 {
		svc, size := int(p[0]>>5), int(p[0]&0x1f)
		p = p[1:]
		if svc == 0 && size == 0 {
			return // null block: padding
		}
		if svc == 7 && size != 0 {
			if len(p) == 0 {
				return
			}
			svc = int(p[0] & 0x3f)
			p = p[1:]
		}
		if size > len(p) {
			size = len(p)
		}
		if svc == 1 {
			d.service(p[:size])
		}
		p = p[size:]
	}
}

// c1Params is how many parameter bytes follow each C1 command (0x80-0x9F).
var c1Params = [32]int{
	0, 0, 0, 0, 0, 0, 0, 0, // CW0-7
	1, 1, 1, 1, 1, 1, 0, 0, // CLW DSW HDW TGW DLW DLY DLC RST
	2, 3, 2, 0, 0, 0, 0, 4, // SPA SPC SPL - - - - SWA
	6, 6, 6, 6, 6, 6, 6, 6, // DF0-7
}

func (d *decoder708) service(b []byte) {
	for i := 0; i < len(b); i++ {
		c := b[i]
		switch {
		case c == 0x10: // EXT1
			i++
			if i >= len(b) {
				return
			}
			e := b[i]
			switch {
			case e < 0x08:
			case e < 0x10:
				i++
			case e < 0x18:
				i += 2
			case e < 0x20:
				i += 3
			case e < 0x80: // G2: punctuation and a few letters
				switch e {
				case 0x20, 0x21:
					d.out.char(' ')
				case 0x31, 0x32:
					d.out.char('\'')
				case 0x33, 0x34:
					d.out.char('"')
				}
			case e < 0x88:
				i += 4
			case e < 0x90:
				i += 5
			case e < 0xa0:
				return // variable-length extended command: skip the rest
			}
		case c == 0x08: // backspace
			d.out.backspace()
		case c == 0x03 || c == 0x0c || c == 0x0d || c == 0x0e: // ETX, FF, CR, HCR
			d.out.brk()
		case c >= 0x11 && c <= 0x17:
			i++
		case c >= 0x18 && c <= 0x1f:
			i += 2
		case c < 0x20:
		case c < 0x7f:
			d.out.char(rune(c))
		case c == 0x7f:
			d.out.char('♪')
		case c < 0xa0: // C1 commands
			i += c1Params[c-0x80]
			switch {
			case c <= 0x8c, c == 0x8f, c == 0x92: // window changes, reset, pen location
				d.out.brk()
			}
		default: // G1: Latin-1
			d.out.char(rune(c))
		}
	}
}

func (d *decoder708) text() string { return d.out.text() }
