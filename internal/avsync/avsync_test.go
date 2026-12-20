package avsync

import (
	"bytes"
	"sync/atomic"
	"testing"

	"github.com/Soup9x/Riskwatch/internal/cast/casttest"
)

const wrap = int64(1) << 33

// ts encodes a 5-byte PES timestamp with the given prefix nibble.
func ts(prefix byte, v int64) []byte {
	u := uint64(v) //nolint:gosec // 33-bit test values
	return []byte{prefix<<4 | byte(u>>29)&0x0e | 1, byte(u >> 22), byte(u>>14)&0xfe | 1, byte(u >> 7), byte(u<<1) | 1}
}

// pes is a PES header with a PTS and, if dts >= 0, a DTS.
func pes(streamID byte, pts, dts int64) []byte {
	if dts < 0 {
		return append([]byte{0, 0, 1, streamID, 0, 0, 0x80, 0x80, 5}, append(ts(2, pts), 0xaa, 0xbb)...)
	}
	h := []byte{0, 0, 1, streamID, 0, 0, 0x80, 0xc0, 10}
	h = append(h, ts(3, pts)...)
	h = append(h, ts(1, dts)...)
	return append(h, 0xaa, 0xbb)
}

// stream: PAT, PMT, then frames video (PTS+DTS) and audio (PTS) PES.
func stream(frames int, start int64) []byte {
	var b bytes.Buffer
	b.Write(casttest.PAT())
	b.Write(casttest.PMT(true))
	for i := range frames {
		t := (start + int64(i)*3000) % wrap
		b.Write(casttest.Packet(casttest.VideoPID, true, i%10 == 0, pes(0xe0, (t+6000)%wrap, t)))
		b.Write(casttest.Packet(casttest.VideoPID, false, false, bytes.Repeat([]byte{0x11}, 184)))
		b.Write(casttest.Packet(casttest.AudioPID, true, false, pes(0xc0, t, -1)))
	}
	return b.Bytes()
}

type stamp struct{ pts, dts int64 }

// stamps reads each PES timestamp per PID from whole packets.
func stamps(t *testing.T, b []byte) map[int][]stamp {
	t.Helper()
	if len(b)%188 != 0 {
		t.Fatalf("output is %d bytes, not whole packets", len(b))
	}
	out := map[int][]stamp{}
	read := func(p []byte) int64 {
		return int64(p[0]>>1&7)<<30 | int64(p[1])<<22 | int64(p[2]>>1)<<15 | int64(p[3])<<7 | int64(p[4]>>1)
	}
	for i := 0; i+188 <= len(b); i += 188 {
		p := b[i : i+188]
		if p[0] != 0x47 {
			t.Fatalf("lost sync at %d", i)
		}
		pid := int(p[1]&0x1f)<<8 | int(p[2])
		if p[1]&0x40 == 0 || (pid != casttest.VideoPID && pid != casttest.AudioPID) {
			continue
		}
		start := 4
		if p[3]&0x20 != 0 {
			start = 5 + int(p[4])
		}
		pl := p[start:]
		s := stamp{pts: read(pl[9:14]), dts: -1}
		if pl[7]>>6 == 3 {
			s.dts = read(pl[14:19])
			if pl[14]>>4 != 1 || pl[9]>>4 != 3 {
				t.Fatalf("timestamp prefixes changed: %x %x", pl[9], pl[14])
			}
		}
		for _, k := range []int{9, 11, 13} {
			if pl[k]&1 != 1 {
				t.Fatalf("marker bit cleared at %d", k)
			}
		}
		out[pid] = append(out[pid], s)
	}
	return out
}

func TestShift(t *testing.T) {
	near := wrap - 5*3000 // crosses the 33-bit wrap
	for _, tc := range []struct {
		name           string
		offset         int
		start          int64
		audioD, videoD int64
	}{
		{"none", 0, 900000, 0, 0},
		{"sound ahead: delay audio", 3000, 900000, 270000, 0},
		{"sound behind: delay video", -1500, 900000, 0, 135000},
		{"wrap", 2000, near, 180000, 0},
	} {
		t.Run(tc.name, func(t *testing.T) {
			in := stream(30, tc.start)
			want := stamps(t, in)
			var off atomic.Int64
			off.Store(int64(tc.offset))
			s := New(&off)
			// Feed in chunks that split packets anywhere.
			var out []byte
			for i, n := 0, 0; i < len(in); i += n {
				n = min(len(in)-i, 1+(i*7919)%3001)
				out = append(out, s.Process(append([]byte(nil), in[i:i+n]...))...)
			}
			if len(out) != len(in) {
				t.Fatalf("got %d bytes, want %d", len(out), len(in))
			}
			got := stamps(t, out)
			check := func(pid int, d int64) {
				if len(got[pid]) != len(want[pid]) {
					t.Fatalf("pid %x: %d PES, want %d", pid, len(got[pid]), len(want[pid]))
				}
				for i, w := range want[pid] {
					g := got[pid][i]
					if g.pts != (w.pts+d)%wrap {
						t.Fatalf("pid %x PES %d: pts %d, want %d", pid, i, g.pts, (w.pts+d)%wrap)
					}
					if w.dts >= 0 && g.dts != (w.dts+d)%wrap {
						t.Fatalf("pid %x PES %d: dts %d, want %d", pid, i, g.dts, (w.dts+d)%wrap)
					}
				}
			}
			check(casttest.AudioPID, tc.audioD)
			check(casttest.VideoPID, tc.videoD)
			if tc.offset == 0 && !bytes.Equal(out, in) {
				t.Fatal("no offset changed bytes")
			}
		})
	}
}

func TestLiveChangeAndJunk(t *testing.T) {
	var off atomic.Int64
	s := New(&off)
	junk := []byte{1, 2, 3}
	first := s.Process(append(append([]byte(nil), junk...), stream(5, 0)...))
	if !bytes.Equal(first[:3], junk) {
		t.Fatal("bytes before the first packet weren't passed on")
	}
	off.Store(1000)
	got := stamps(t, s.Process(stream(5, 450000)[2*188:])) // no PAT/PMT again
	if a := got[casttest.AudioPID]; len(a) != 5 || a[0].pts != 450000+90000 {
		t.Fatalf("audio after the change: %+v", a)
	}
	if v := got[casttest.VideoPID]; v[0].dts != 450000 {
		t.Fatalf("video changed: %+v", v)
	}
}
