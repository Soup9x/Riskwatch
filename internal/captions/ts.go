// Package captions reads the closed captions broadcasters embed in a live
// MPEG-TS video stream (CEA-608 and CEA-708 carried as ATSC A/53 "GA94"
// user data in H.264 and HEVC SEI messages or MPEG-2 picture user data)
// and turns them into plain text. It is pure Go and needs no FFmpeg.
//
// The text is meant for word matching (which team is on screen), not for
// display: positioning, colours and timing are dropped, and pop-on, roll-up
// and paint-on captions all come out as running text.
package captions

const (
	tsPacket = 188
	// maxPES bounds a video PES being reassembled; a larger one is cut
	// (caption SEI messages sit at the start of an access unit).
	maxPES = 1 << 20
)

// Video stream types in a PMT that can carry captions.
const (
	typeMPEG2 = 0x02
	typeH264  = 0x1b
	typeHEVC  = 0x24
)

// section returns a PSI section from a payload that starts one (after its
// pointer field), cut to its section_length.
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
	if 3+l > len(sec) {
		return sec
	}
	return sec[:3+l]
}

// parsePAT returns the PMT PID of the first program, or -1.
func parsePAT(payload []byte) int {
	sec := section(payload)
	if len(sec) < 12 || sec[0] != 0x00 {
		return -1
	}
	end := len(sec) - 4
	for i := 8; i+4 <= end; i += 4 {
		prog := int(sec[i])<<8 | int(sec[i+1])
		if prog != 0 {
			return int(sec[i+2]&0x1f)<<8 | int(sec[i+3])
		}
	}
	return -1
}

// parsePMT returns the first video PID with a caption-capable stream type,
// or -1.
func parsePMT(payload []byte) (int, byte) {
	sec := section(payload)
	if len(sec) < 16 || sec[0] != 0x02 {
		return -1, 0
	}
	end := len(sec)
	if int(sec[1]&0x0f)<<8|int(sec[2]) == len(sec)-3 {
		end -= 4
	}
	i := 12 + (int(sec[10]&0x0f)<<8 | int(sec[11]))
	for i+5 <= end {
		st := sec[i]
		pid := int(sec[i+1]&0x1f)<<8 | int(sec[i+2])
		if st == typeMPEG2 || st == typeH264 || st == typeHEVC {
			return pid, st
		}
		i += 5 + (int(sec[i+3]&0x0f)<<8 | int(sec[i+4]))
	}
	return -1, 0
}

// parsePES returns a PES packet's PTS (-1 if none) and its payload.
func parsePES(p []byte) (int64, []byte, bool) {
	if len(p) < 9 || p[0] != 0 || p[1] != 0 || p[2] != 1 {
		return -1, nil, false
	}
	hl := int(p[8])
	if 9+hl > len(p) {
		return -1, nil, false
	}
	pts := int64(-1)
	if p[7]&0x80 != 0 && hl >= 5 {
		b := p[9:14]
		pts = int64(b[0]>>1&7)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
	}
	return pts, p[9+hl:], true
}
