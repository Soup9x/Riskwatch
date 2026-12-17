// Package captest builds synthetic MPEG-TS streams with closed captions
// for tests: H.264 (or HEVC, or MPEG-2) video whose access units carry
// CEA-608 and/or CEA-708 text as ATSC A/53 user data.
package captest

import (
	"bytes"

	"github.com/Soup9x/Riskwatch/internal/cast/casttest"
)

// Options describe a synthetic stream.
type Options struct {
	// CC1 is CEA-608 channel 1 text (roll-up), CC2 channel 2 text.
	CC1, CC2 string
	// Service1 is CEA-708 service 1 text.
	Service1 string
	// Codec is "h264" (default), "hevc" or "mpeg2".
	Codec string
	// BFrames sends frames in decode order (I P B B ...), so caption bytes
	// arrive out of presentation order.
	BFrames bool
	// Frames is the number of frames (default: enough for the text).
	Frames int
	// FPS defaults to 30.
	FPS int
}

func parity(b byte) byte {
	n := 0
	for i := 0; i < 7; i++ {
		if b>>i&1 == 1 {
			n++
		}
	}
	if n%2 == 0 {
		return b | 0x80
	}
	return b
}

func pair(a, b byte) [2]byte { return [2]byte{parity(a), parity(b)} }

// pairs608 encodes roll-up text on a channel (0 or 1), controls doubled.
func pairs608(text string, ch byte) [][2]byte {
	if text == "" {
		return nil
	}
	c := 0x14 | ch<<3
	ctl := func(b byte) [][2]byte { return [][2]byte{pair(c, b), pair(c, b)} }
	out := ctl(0x25)                // RU2
	out = append(out, ctl(0x2d)...) // CR
	out = append(out, ctl(0x70)...) // PAC: row 15
	b := []byte(text)
	for i := 0; i < len(b); i += 2 {
		if i+1 < len(b) {
			out = append(out, pair(b[i], b[i+1]))
		} else {
			out = append(out, pair(b[i], 0))
		}
	}
	return append(out, ctl(0x2d)...)
}

// packets708 encodes service 1 text as DTVCC packets, each split into the
// byte pairs of cc_data (first pair is a packet start).
func packets708(text string) [][3]byte {
	var out [][3]byte
	b := []byte(text)
	seq := byte(0)
	for len(b) > 0 {
		n := min(len(b), 28)
		block := append([]byte{1<<5 | byte(n)}, b[:n]...) //nolint:gosec // n <= 28
		b = b[n:]
		pkt := append([]byte{0}, block...)
		if len(pkt)%2 == 1 {
			pkt = append(pkt, 0)
		}
		pkt[0] = seq<<6 | byte(len(pkt)/2) //nolint:gosec // short packets
		seq = (seq + 1) & 3
		for i := 0; i < len(pkt); i += 2 {
			typ := byte(0xfe)
			if i == 0 {
				typ = 0xff
			}
			out = append(out, [3]byte{typ, pkt[i], pkt[i+1]})
		}
	}
	return out
}

// escape inserts emulation prevention bytes.
func escape(b []byte) []byte {
	out := make([]byte, 0, len(b)+8)
	zeros := 0
	for _, c := range b {
		if zeros >= 2 && c <= 3 {
			out = append(out, 3)
			zeros = 0
		}
		if c == 0 {
			zeros++
		} else {
			zeros = 0
		}
		out = append(out, c)
	}
	return out
}

// userData builds "GA94" cc_data for a frame's triplets.
func userData(triples [][3]byte) []byte {
	b := []byte{'G', 'A', '9', '4', 0x03, 0x40 | byte(len(triples)), 0xff} //nolint:gosec // <= 31 triplets
	for _, t := range triples {
		b = append(b, t[:]...)
	}
	return append(b, 0xff)
}

func accessUnit(codec string, triples [][3]byte) []byte {
	ud := userData(triples)
	switch codec {
	case "mpeg2":
		b := []byte{0, 0, 1, 0x00, 0x00, 0x08} // picture start
		b = append(b, 0, 0, 1, 0xb2)
		return append(b, ud...)
	case "hevc":
		t35 := append([]byte{0xb5, 0x00, 0x31}, ud...)
		sei := append([]byte{4, byte(len(t35))}, t35...) //nolint:gosec // < 255
		sei = append(sei, 0x80)
		b := []byte{0, 0, 0, 1, 39 << 1, 1}
		b = append(b, escape(sei)...)
		return append(b, 0, 0, 0, 1, 1<<1, 1, 0xaf, 0x88)
	default:
		t35 := append([]byte{0xb5, 0x00, 0x31}, ud...)
		sei := append([]byte{4, byte(len(t35))}, t35...) //nolint:gosec // < 255
		sei = append(sei, 0x80)
		b := []byte{0, 0, 0, 1, 0x09, 0xf0, 0, 0, 0, 1, 0x06}
		b = append(b, escape(sei)...)
		return append(b, 0, 0, 0, 1, 0x01, 0x88)
	}
}

func pmt(codec string) []byte {
	st := byte(0x1b)
	switch codec {
	case "hevc":
		st = 0x24
	case "mpeg2":
		st = 0x02
	}
	p := casttest.PMT(true)
	// The stream type of the video entry follows the 12-byte section
	// header after the 5 bytes of packet header and pointer field.
	i := bytes.Index(p, []byte{0x1b, 0xe0 | casttest.VideoPID>>8, casttest.VideoPID & 0xff})
	p[i] = st
	return p
}

// pes splits one PES into TS packets on the video PID.
func pes(b *bytes.Buffer, data []byte) {
	first := true
	for len(data) > 0 {
		n := min(len(data), 184)
		b.Write(casttest.Packet(casttest.VideoPID, first, false, data[:n]))
		data = data[n:]
		first = false
	}
}

// Stream builds the TS.
func Stream(o Options) []byte {
	if o.FPS <= 0 {
		o.FPS = 30
	}
	cc1, cc2 := pairs608(o.CC1, 0), pairs608(o.CC2, 1)
	dtv := packets708(o.Service1)
	frames := o.Frames
	if need := max(len(cc1)+len(cc2), (len(dtv)+3)/4) + 8; frames < need {
		frames = need
	}
	// Per presentation frame: one field-1 pair (CC1 first, then CC2) and
	// up to four DTVCC pairs.
	field1 := append(append([][2]byte{}, cc1...), cc2...)
	perFrame := make([][][3]byte, frames)
	for i := range frames {
		var t [][3]byte
		if i < len(field1) {
			t = append(t, [3]byte{0xfc, field1[i][0], field1[i][1]})
		} else {
			t = append(t, [3]byte{0xfc, 0x80, 0x80})
		}
		t = append(t, [3]byte{0xfd, 0x80, 0x80})
		for k := 0; k < 4 && len(dtv) > 0; k++ {
			t = append(t, dtv[0])
			dtv = dtv[1:]
		}
		perFrame[i] = t
	}
	order := make([]int, frames)
	for i := range order {
		order[i] = i
	}
	if o.BFrames {
		// Decode order I0 P3 B1 B2 P6 B4 B5 ...
		order = order[:1]
		for g := 1; g < frames; g += 3 {
			p := min(g+2, frames-1)
			order = append(order, p)
			for k := g; k < p; k++ {
				order = append(order, k)
			}
		}
	}
	var b bytes.Buffer
	b.Write(casttest.PAT())
	b.Write(pmt(o.Codec))
	for n, i := range order {
		pts := 90000 + int64(i)*90000/int64(o.FPS)
		pes(&b, casttest.PES(pts, accessUnit(o.Codec, perFrame[i])))
		if n%30 == 29 {
			b.Write(casttest.PAT())
			b.Write(pmt(o.Codec))
		}
	}
	return b.Bytes()
}
