// Package casttest builds synthetic MPEG-TS streams for tests: an H.264
// video PID with timestamps and keyframes, and an AAC audio PID.
package casttest

import "bytes"

// PIDs of the synthetic streams.
const (
	VideoPID = 0x100
	AudioPID = 0x101
)

// Packet builds one TS packet: header, optional adaptation field with the
// random access flag, payload padded with stuffing.
func Packet(pid int, pusi bool, rai bool, payload []byte) []byte {
	p := make([]byte, 0, 188)
	b1 := byte(pid >> 8 & 0x1f)
	if pusi {
		b1 |= 0x40
	}
	p = append(p, 0x47, b1, byte(pid)) //nolint:gosec // low byte of the PID
	room := 188 - 4
	if len(payload) > room {
		payload = payload[:room]
	}
	stuff := room - len(payload)
	if stuff == 0 && !rai {
		p = append(p, 0x10)
		return append(p, payload...)
	}
	p = append(p, 0x30)
	if stuff == 0 {
		// Make room for the adaptation field.
		payload = payload[:len(payload)-2]
		stuff = 2
	}
	afl := stuff - 1
	p = append(p, byte(afl))
	if afl > 0 {
		flags := byte(0)
		if rai {
			flags = 0x40
		}
		p = append(p, flags)
		for i := 1; i < afl; i++ {
			p = append(p, 0xff)
		}
	}
	return append(p, payload...)
}

// PAT is a program association table naming PMT PID 0x1000.
func PAT() []byte {
	sec := []byte{0x00, 0xb0, 13, 0x00, 0x01, 0xc1, 0x00, 0x00, 0x00, 0x01, 0xe0 | 0x10, 0x00, 0, 0, 0, 0}
	return Packet(0, true, false, append([]byte{0}, sec...))
}

// PMT is the program map: H.264 video (unless video is false) and AAC audio.
func PMT(video bool) []byte {
	streams := []byte{}
	if video {
		streams = append(streams, 0x1b, 0xe0|VideoPID>>8, VideoPID&0xff, 0xf0, 0x00)
	}
	streams = append(streams, 0x0f, 0xe0|AudioPID>>8, AudioPID&0xff, 0xf0, 0x00)
	l := byte(9 + len(streams) + 4) //nolint:gosec // at most 27
	sec := []byte{0x02, 0xb0, l, 0x00, 0x01, 0xc1, 0x00, 0x00, 0xe0 | VideoPID>>8, VideoPID & 0xff, 0xf0, 0x00}
	sec = append(sec, streams...)
	sec = append(sec, 0, 0, 0, 0)
	return Packet(0x1000, true, false, append([]byte{0}, sec...))
}

// PES starts a video PES packet with a timestamp, followed by es.
func PES(pts int64, es []byte) []byte {
	u := uint64(pts) //nolint:gosec // PTS values are 33-bit
	h := []byte{0, 0, 1, 0xe0, 0, 0, 0x80, 0x80, 5,
		byte(0x21 | (u>>30&7)<<1), byte(u >> 22), byte(u>>15)<<1 | 1, byte(u >> 7), byte(u)<<1 | 1} //nolint:gosec // PTS bytes
	return append(h, es...)
}

// Stream makes a TS stream with an H.264 frame every 1/fps second and a
// keyframe every gop frames, starting at PTS start.
func Stream(frames, fps, gop int, start int64) []byte {
	var b bytes.Buffer
	b.Write(PAT())
	b.Write(PMT(true))
	for i := range frames {
		pts := (start + int64(i)*90000/int64(fps)) % (int64(1) << 33)
		nal := byte(0x01) // non-IDR slice
		if i%gop == 0 {
			nal = 0x65 // IDR
		}
		b.Write(Packet(VideoPID, true, false, PES(pts, []byte{0, 0, 0, 1, 0x09, 0xf0, 0, 0, 0, 1, nal, 0x88})))
		b.Write(Packet(VideoPID, false, false, bytes.Repeat([]byte{0xab}, 184)))
		if i%25 == 0 {
			b.Write(PAT())
			b.Write(PMT(true))
		}
	}
	return b.Bytes()
}
