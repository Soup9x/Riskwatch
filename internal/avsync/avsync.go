// Package avsync moves a stream's sound against its picture. Some provider
// feeds carry commentary seconds ahead of (or behind) the picture while their
// timestamps say the two belong together, so every player plays them out of
// step. A Shifter rewrites the MPEG-TS on its way through the proxy: it only
// ever adds to timestamps, so the delayed track arrives early rather than
// late and players buffer it instead of dropping it. A positive offset delays
// the audio PES timestamps (sound was ahead), a negative one delays the video
// (sound was behind). PCR and everything else pass unchanged.
package avsync

import "sync/atomic"

const (
	packetSize = 188
	syncByte   = 0x47
	// Limit is the largest offset in milliseconds either way.
	Limit = 10000
	// ptsWrap is where 33-bit PES timestamps wrap.
	ptsWrap = 1 << 33
)

var (
	videoTypes = map[byte]bool{0x01: true, 0x02: true, 0x10: true, 0x1b: true, 0x24: true, 0x42: true}
	audioTypes = map[byte]bool{0x03: true, 0x04: true, 0x0f: true, 0x11: true, 0x81: true, 0x87: true}
)

// Shifter rewrites one connection's stream. It keeps a partial packet
// between writes, so its output can lag its input by up to 187 bytes. It is
// not safe for concurrent use, but its offset may be changed from anywhere.
type Shifter struct {
	offset *atomic.Int64 // milliseconds
	carry  []byte
	pmts   map[int]bool
	audio  map[int]bool
	video  map[int]bool
}

// New returns a Shifter that reads its offset (milliseconds) from offset on
// every timestamp, so a change applies at once.
func New(offset *atomic.Int64) *Shifter {
	return &Shifter{offset: offset, pmts: map[int]bool{}, audio: map[int]bool{}, video: map[int]bool{}}
}

// Process takes the next bytes of the stream and returns what can be sent:
// whole packets (timestamps shifted) and any bytes that aren't packets,
// unchanged. It may modify and return p itself.
func (s *Shifter) Process(p []byte) []byte {
	data := p
	if len(s.carry) > 0 {
		data = make([]byte, 0, len(s.carry)+len(p))
		data = append(data, s.carry...)
		data = append(data, p...)
		s.carry = nil
	}
	i := 0
	for i < len(data) {
		if data[i] != syncByte {
			i++ // not a packet: pass the byte on unchanged
			continue
		}
		if len(data)-i < packetSize {
			break
		}
		s.packet(data[i : i+packetSize])
		i += packetSize
	}
	if i < len(data) {
		s.carry = append([]byte(nil), data[i:]...)
	}
	return data[:i]
}

func (s *Shifter) packet(pkt []byte) {
	pid := int(pkt[1]&0x1f)<<8 | int(pkt[2])
	pusi := pkt[1]&0x40 != 0
	if !pusi {
		return
	}
	start := 4
	afc := pkt[3] >> 4 & 3
	if afc&2 != 0 {
		start = 5 + int(pkt[4])
	}
	if afc&1 == 0 || start >= packetSize {
		return
	}
	payload := pkt[start:]
	switch {
	case pid == 0:
		s.parsePAT(payload)
	case s.pmts[pid]:
		s.parsePMT(payload)
	case s.audio[pid] || s.video[pid]:
		off := s.offset.Load()
		var shift int64
		if off > 0 && s.audio[pid] {
			shift = off
		} else if off < 0 && s.video[pid] {
			shift = -off
		}
		if shift != 0 {
			shiftPES(payload, shift*90)
		}
	}
}

// shiftPES adds ticks (90 kHz) to a PES header's PTS and DTS.
func shiftPES(p []byte, ticks int64) {
	if len(p) < 14 || p[0] != 0 || p[1] != 0 || p[2] != 1 {
		return
	}
	flags := p[7] >> 6
	if flags&2 == 0 {
		return
	}
	addTimestamp(p[9:14], ticks)
	if flags == 3 && len(p) >= 19 {
		addTimestamp(p[14:19], ticks)
	}
}

// addTimestamp adds ticks to a 5-byte PES timestamp, keeping its prefix
// bits and markers.
func addTimestamp(b []byte, ticks int64) {
	v := int64(b[0]>>1&7)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
	v = ((v+ticks)%ptsWrap + ptsWrap) % ptsWrap
	u := uint64(v)                          //nolint:gosec // G115: v is in [0, 2^33)
	b[0] = b[0]&0xf0 | byte(u>>29)&0x0e | 1 //nolint:gosec // G115: packing timestamp bits
	b[1] = byte(u >> 22)                    //nolint:gosec // G115: packing timestamp bits
	b[2] = byte(u>>14)&0xfe | 1             //nolint:gosec // G115: packing timestamp bits
	b[3] = byte(u >> 7)                     //nolint:gosec // G115: packing timestamp bits
	b[4] = byte(u<<1) | 1                   //nolint:gosec // G115: packing timestamp bits
}

// section returns the PSI section a payload starts, without its CRC.
func section(payload []byte) []byte {
	if len(payload) < 1 {
		return nil
	}
	p := int(payload[0]) + 1
	if p+3 > len(payload) {
		return nil
	}
	sec := payload[p:]
	l := int(sec[1]&0x0f)<<8 | int(sec[2])
	if 3+l > len(sec) || l < 4 {
		return nil // split across packets: rare for PAT/PMT, picked up next time
	}
	return sec[:3+l-4]
}

func (s *Shifter) parsePAT(payload []byte) {
	sec := section(payload)
	if len(sec) < 8 || sec[0] != 0x00 {
		return
	}
	pmts := map[int]bool{}
	for i := 8; i+4 <= len(sec); i += 4 {
		if prog := int(sec[i])<<8 | int(sec[i+1]); prog != 0 {
			pmts[int(sec[i+2]&0x1f)<<8|int(sec[i+3])] = true
		}
	}
	if len(pmts) > 0 {
		s.pmts = pmts
	}
}

func (s *Shifter) parsePMT(payload []byte) {
	sec := section(payload)
	if len(sec) < 12 || sec[0] != 0x02 {
		return
	}
	audio, video := map[int]bool{}, map[int]bool{}
	info := int(sec[10]&0x0f)<<8 | int(sec[11])
	for i := 12 + info; i+5 <= len(sec); {
		st := sec[i]
		pid := int(sec[i+1]&0x1f)<<8 | int(sec[i+2])
		esl := int(sec[i+3]&0x0f)<<8 | int(sec[i+4])
		if i+5+esl > len(sec) {
			break
		}
		switch {
		case videoTypes[st]:
			video[pid] = true
		case audioTypes[st] || (st == 0x06 && ac3Desc(sec[i+5:i+5+esl])):
			audio[pid] = true
		}
		i += 5 + esl
	}
	s.audio, s.video = audio, video
}

// ac3Desc reports whether private-data descriptors mark AC-3 or E-AC-3
// audio (DVB carries them as stream type 0x06).
func ac3Desc(d []byte) bool {
	for i := 0; i+2 <= len(d); i += 2 + int(d[i+1]) {
		switch d[i] {
		case 0x6a, 0x7a:
			return true
		case 0x05:
			if i+6 <= len(d) && (string(d[i+2:i+6]) == "AC-3" || string(d[i+2:i+6]) == "EAC3") {
				return true
			}
		}
	}
	return false
}
