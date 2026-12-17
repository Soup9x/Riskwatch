package captions

import (
	"bytes"
	"sort"
)

// Stats describes what an Extractor has seen so far.
type Stats struct {
	// Bytes is how much TS was written.
	Bytes int64 `json:"bytes"`
	// Video is the video codec found in the PMT ("h264", "hevc", "mpeg2"),
	// "" until one is seen.
	Video string `json:"video"`
	// CaptionPackets counts valid CEA-608/708 byte pairs.
	CaptionPackets int `json:"caption_packets"`
}

// reorderDepth is how many access units are held to put caption bytes
// back into presentation order: with B-frames they arrive in decode order,
// which would scramble the letters.
const reorderDepth = 12

type unit struct {
	pts int64
	seq int // arrival order, for units without a PTS
	cc  []byte
}

// Extractor is an io.Writer that takes MPEG-TS and collects caption text.
// Writes may split packets anywhere; data it can't use is skipped and
// Write never fails. It is not safe for concurrent use.
type Extractor struct {
	carry []byte

	pmtPID   int
	videoPID int
	vtype    byte

	pes    []byte
	inPES  bool
	units  []unit
	seq    int
	stats  Stats
	cea608 decoder608
	cea708 decoder708
}

// NewExtractor returns an Extractor.
func NewExtractor() *Extractor {
	return &Extractor{pmtPID: -1, videoPID: -1}
}

// Write consumes TS bytes.
func (e *Extractor) Write(p []byte) (int, error) {
	n := len(p)
	e.stats.Bytes += int64(n)
	if len(e.carry) > 0 {
		need := tsPacket - len(e.carry)
		if len(p) < need {
			e.carry = append(e.carry, p...)
			return n, nil
		}
		e.carry = append(e.carry, p[:need]...)
		p = p[need:]
		if e.carry[0] == 0x47 {
			e.packet(e.carry)
		}
		e.carry = e.carry[:0]
	}
	for len(p) >= tsPacket {
		if p[0] != 0x47 {
			// Lost sync: find the next sync byte.
			i := bytes.IndexByte(p[1:], 0x47)
			if i < 0 {
				return n, nil
			}
			p = p[i+1:]
			continue
		}
		e.packet(p[:tsPacket])
		p = p[tsPacket:]
	}
	e.carry = append(e.carry, p...)
	return n, nil
}

// Text returns the caption text seen so far: CEA-608 channel 1, or
// CEA-708 service 1 when that holds more.
func (e *Extractor) Text() string {
	e.flush(0)
	a, b := e.cea608.text(), e.cea708.text()
	if len(b) > len(a) {
		return b
	}
	return a
}

// Stats returns counters.
func (e *Extractor) Stats() Stats { return e.stats }

func (e *Extractor) packet(pkt []byte) {
	pid := int(pkt[1]&0x1f)<<8 | int(pkt[2])
	pusi := pkt[1]&0x40 != 0
	afc := pkt[3] >> 4 & 3
	off := 4
	if afc&2 != 0 {
		off += 1 + int(pkt[4])
	}
	if afc&1 == 0 || off >= tsPacket {
		return
	}
	payload := pkt[off:]
	switch pid {
	case 0:
		if pusi {
			if pmt := parsePAT(payload); pmt >= 0 {
				e.pmtPID = pmt
			}
		}
	case e.pmtPID:
		if pusi {
			if v, t := parsePMT(payload); v >= 0 {
				if v != e.videoPID {
					e.pes, e.inPES = e.pes[:0], false
				}
				e.videoPID, e.vtype = v, t
				e.stats.Video = map[byte]string{typeH264: "h264", typeHEVC: "hevc", typeMPEG2: "mpeg2"}[t]
			}
		}
	case e.videoPID:
		if pusi {
			e.endPES()
			e.inPES = true
		}
		if e.inPES {
			if len(e.pes)+len(payload) > maxPES {
				e.endPES()
				return
			}
			e.pes = append(e.pes, payload...)
		}
	}
}

// endPES handles a complete video PES: one access unit.
func (e *Extractor) endPES() {
	if !e.inPES || len(e.pes) == 0 {
		e.pes, e.inPES = e.pes[:0], false
		return
	}
	pts, es, ok := parsePES(e.pes)
	if ok {
		var cc []byte
		switch e.vtype {
		case typeH264, typeHEVC:
			cc = seiCaptions(es, e.vtype == typeHEVC)
		case typeMPEG2:
			cc = mpeg2Captions(es)
		}
		if len(cc) > 0 {
			e.seq++
			e.units = append(e.units, unit{pts: pts, seq: e.seq, cc: cc})
			e.flush(reorderDepth)
		}
	}
	e.pes, e.inPES = e.pes[:0], false
}

// flush decodes held units in presentation order until at most keep remain.
func (e *Extractor) flush(keep int) {
	if len(e.units) <= keep {
		return
	}
	sort.SliceStable(e.units, func(i, j int) bool {
		a, b := e.units[i], e.units[j]
		if a.pts < 0 || b.pts < 0 {
			return a.seq < b.seq
		}
		return a.pts < b.pts
	})
	n := len(e.units) - keep
	for _, u := range e.units[:n] {
		e.decode(u.cc)
	}
	e.units = append(e.units[:0], e.units[n:]...)
}

// decode feeds cc_data triplets (cc_type|valid, data1, data2) to the
// decoders.
func (e *Extractor) decode(cc []byte) {
	for i := 0; i+3 <= len(cc); i += 3 {
		valid := cc[i]&0x04 != 0
		typ := cc[i] & 0x03
		if !valid && typ != 3 {
			continue
		}
		e.stats.CaptionPackets++
		switch typ {
		case 0: // NTSC field 1: CC1/CC2
			e.cea608.pair(cc[i+1], cc[i+2])
		case 2, 3: // DTVCC (708)
			e.cea708.add(typ == 3, valid, cc[i+1], cc[i+2])
		}
	}
}

// ccData appends the triplets of an ATSC cc_data() structure.
func ccData(dst, b []byte) []byte {
	if len(b) < 2 || b[0]&0x40 == 0 { // process_cc_data_flag
		return dst
	}
	n := int(b[0] & 0x1f)
	b = b[2:] // flags/count, em_data
	for i := 0; i < n && len(b) >= 3; i++ {
		if b[0]>>3 == 0x1f { // marker bits
			dst = append(dst, b[0]&0x07, b[1], b[2])
		}
		b = b[3:]
	}
	return dst
}

// ga94 reads ATSC A/53 user data starting at the "GA94" identifier.
func ga94(dst, b []byte) []byte {
	if len(b) < 5 || string(b[:4]) != "GA94" || b[4] != 0x03 {
		return dst
	}
	return ccData(dst, b[5:])
}

// nextStart returns the index of the next 00 00 01 start code at or after
// i, or len(b).
func nextStart(b []byte, i int) int {
	if j := bytes.Index(b[i:], []byte{0, 0, 1}); j >= 0 {
		return i + j
	}
	return len(b)
}

// seiCaptions finds caption user data in the SEI NAL units of an H.264 or
// HEVC access unit.
func seiCaptions(es []byte, hevc bool) []byte {
	var out []byte
	i := nextStart(es, 0)
	for i+3 < len(es) {
		start := i + 3
		end := nextStart(es, start)
		nal := es[start:end]
		i = end
		if len(nal) < 2 {
			continue
		}
		var body []byte
		if hevc {
			t := nal[0] >> 1 & 0x3f
			if (t != 39 && t != 40) || len(nal) < 3 {
				continue
			}
			body = nal[2:]
		} else {
			if nal[0]&0x1f != 6 {
				continue
			}
			body = nal[1:]
		}
		out = seiMessages(out, unescape(body))
	}
	return out
}

// unescape removes emulation prevention bytes (00 00 03 -> 00 00).
func unescape(b []byte) []byte {
	if !bytes.Contains(b, []byte{0, 0, 3}) {
		return b
	}
	out := make([]byte, 0, len(b))
	zeros := 0
	for _, c := range b {
		if zeros >= 2 && c == 3 {
			zeros = 0
			continue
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

// seiMessages walks SEI messages, keeping registered ITU-T T.35 user data
// with the ATSC caption signature.
func seiMessages(dst, b []byte) []byte {
	for len(b) > 2 {
		typ := 0
		for len(b) > 0 && b[0] == 0xff {
			typ += 255
			b = b[1:]
		}
		if len(b) == 0 {
			return dst
		}
		typ += int(b[0])
		b = b[1:]
		size := 0
		for len(b) > 0 && b[0] == 0xff {
			size += 255
			b = b[1:]
		}
		if len(b) == 0 {
			return dst
		}
		size += int(b[0])
		b = b[1:]
		if size > len(b) {
			size = len(b)
		}
		msg := b[:size]
		b = b[size:]
		// user_data_registered_itu_t_t35: country US (0xB5), provider ATSC (0x0031).
		if typ == 4 && len(msg) >= 3 && msg[0] == 0xb5 && msg[1] == 0x00 && msg[2] == 0x31 {
			dst = ga94(dst, msg[3:])
		}
		if len(b) > 0 && b[0] == 0x80 { // rbsp trailing bits
			return dst
		}
	}
	return dst
}

// mpeg2Captions finds ATSC caption user data (start code 0xB2) in an
// MPEG-2 video access unit.
func mpeg2Captions(es []byte) []byte {
	var out []byte
	i := nextStart(es, 0)
	for i+4 <= len(es) {
		end := nextStart(es, i+3)
		if es[i+3] == 0xb2 {
			out = ga94(out, es[i+4:end])
		}
		i = end
	}
	return out
}
