package splice

import (
	"bytes"
	"testing"
)

// tsOpts describes a synthetic input.
type tsOpts struct {
	pmtPID, videoPID, audioPID int
	vtype                      byte
	start                      int64 // first video PTS
	frames, gop                int
	pcrDelay                   int64
	jumpAt                     int   // frame index where timestamps jump (0: none)
	jumpBy                     int64 // how far
}

func psi(pid int, sec []byte) []byte {
	pkt := make([]byte, pktSize)
	pkt[0], pkt[1], pkt[2], pkt[3] = 0x47, 0x40|byte(pid>>8), byte(pid), 0x10
	n := copy(pkt[5:], sec)
	for i := 5 + n; i < pktSize; i++ {
		pkt[i] = 0xff
	}
	return pkt
}

func inPAT(pmtPID int) []byte {
	return psi(0, appendCRC([]byte{0x00, 0xb0, 13, 0, 7, 0xc1, 0, 0, 0, 1, 0xe0 | byte(pmtPID>>8), byte(pmtPID)}))
}

func inPMT(o tsOpts) []byte {
	sec := []byte{0x02, 0xb0, 0, 0, 1, 0xc1, 0, 0, 0xe0 | byte(o.videoPID>>8), byte(o.videoPID), 0xf0, 0,
		o.vtype, 0xe0 | byte(o.videoPID>>8), byte(o.videoPID), 0xf0, 0,
		0x0f, 0xe0 | byte(o.audioPID>>8), byte(o.audioPID), 0xf0, 0,
		0x86, 0xe0, 0x50, 0xf0, 0} // SCTE-35: dropped
	l := len(sec) - 3 + 4
	sec[2] = byte(l)
	return psi(o.pmtPID, appendCRC(sec))
}

// pesPackets splits a PES (with PTS and maybe DTS) into packets, with a
// PCR in the first one when pcr >= 0.
func pesPackets(pid int, pts, dts, pcr int64, es []byte, cc *int) []byte {
	hdr := []byte{0, 0, 1, 0xe0, 0, 0, 0x80, 0x80, 5, 0, 0, 0, 0, 0}
	writeTS(hdr[9:14], pts, 0x21)
	if dts >= 0 {
		hdr = []byte{0, 0, 1, 0xe0, 0, 0, 0x80, 0xc0, 10, 0, 0, 0, 0, 0, 0, 0, 0, 0, 0}
		writeTS(hdr[9:14], pts, 0x31)
		writeTS(hdr[14:19], dts, 0x11)
	}
	data := append(append([]byte{}, hdr...), es...)
	var out bytes.Buffer
	first := true
	for len(data) > 0 {
		pkt := make([]byte, pktSize)
		pkt[0], pkt[1], pkt[2] = 0x47, byte(pid>>8), byte(pid)
		if first {
			pkt[1] |= 0x40
		}
		room := 184
		af := 0
		if first && pcr >= 0 {
			af = 8
		}
		if len(data) < room-af {
			af = room - len(data)
		}
		pkt[3] = 0x10 | byte(*cc&0x0f)
		*cc++
		p := 4
		if af > 0 {
			pkt[3] |= 0x20
			pkt[4] = byte(af - 1)
			if af > 1 {
				pkt[5] = 0
				for i := 6; i < 4+af; i++ {
					pkt[i] = 0xff
				}
				if first && pcr >= 0 && af >= 8 {
					pkt[5] = 0x10
					pkt[6], pkt[7], pkt[8], pkt[9], pkt[10], pkt[11] = 0, 0, 0, 0, 0x7e, 0
					writePCR(pkt, pcr)
				}
			}
			p += af
		}
		n := copy(pkt[p:], data)
		data = data[n:]
		first = false
		out.Write(pkt)
	}
	return out.Bytes()
}

func makeTS(o tsOpts) []byte {
	var b bytes.Buffer
	vcc, acc := 0, 0
	off := int64(0)
	for i := range o.frames {
		if o.jumpAt > 0 && i == o.jumpAt {
			off = o.jumpBy
		}
		if i%10 == 0 {
			b.Write(inPAT(o.pmtPID))
			b.Write(inPMT(o))
		}
		pts := mod33(o.start + int64(i)*frameGap + off)
		nal := []byte{0, 0, 0, 1, 0x41, 1, 2, 3}
		if i%o.gop == 0 {
			nal = []byte{0, 0, 0, 1, 0x67, 1, 0, 0, 0, 1, 0x65, 9, 9}
		}
		es := append(append([]byte{}, nal...), bytes.Repeat([]byte{0xaa}, 400)...)
		b.Write(pesPackets(o.videoPID, pts, mod33(pts-frameGap), mod33(pts-o.pcrDelay), es, &vcc))
		b.Write(pesPackets(o.audioPID, mod33(pts+100), -1, -1, bytes.Repeat([]byte{0xbb}, 100), &acc))
	}
	return b.Bytes()
}

// parsed is the output as a player would read it.
type parsed struct {
	pids      map[int]int
	videoPTS  []int64
	videoDTS  []int64
	pcr       []int64
	versions  []byte
	pmtTypes  [][]byte
	ccErrors  int
	crcErrors int
	keyAfter  []bool // whether each video PES is a keyframe
}

func parse(t *testing.T, out []byte) parsed {
	t.Helper()
	if len(out)%pktSize != 0 {
		t.Fatalf("output is %d bytes, not whole packets", len(out))
	}
	p := parsed{pids: map[int]int{}}
	last := map[int]int{}
	for i := 0; i < len(out); i += pktSize {
		pkt := out[i : i+pktSize]
		if pkt[0] != 0x47 {
			t.Fatalf("packet %d: no sync byte", i/pktSize)
		}
		pid := int(pkt[1]&0x1f)<<8 | int(pkt[2])
		p.pids[pid]++
		if pkt[3]&0x10 != 0 {
			cc := int(pkt[3] & 0x0f)
			if l, ok := last[pid]; ok && cc != (l+1)&0x0f {
				p.ccErrors++
			}
			last[pid] = cc
		}
		if v, ok := readPCR(pkt); ok {
			p.pcr = append(p.pcr, v)
		}
		pl := payloadOf(pkt)
		switch {
		case pid == 0 || pid == outPMT:
			sec := section(pl)
			if crc32(sec) != 0 {
				p.crcErrors++
			}
			if pid == outPMT {
				p.versions = append(p.versions, sec[5]>>1&0x1f)
				var types []byte
				for j := 12; j+5 <= len(sec)-4; j += 5 + int(sec[j+3]&0x0f)<<8 + int(sec[j+4]) {
					types = append(types, sec[j])
				}
				p.pmtTypes = append(p.pmtTypes, types)
			}
		case pid == outVideo && pkt[1]&0x40 != 0:
			p.videoPTS = append(p.videoPTS, readTS(pl[9:14]))
			p.videoDTS = append(p.videoDTS, readTS(pl[14:19]))
			p.keyAfter = append(p.keyAfter, isKeyframe(0x1b, pl[19:]))
		}
	}
	return p
}

func feed(in *Input, b []byte, chunk int) {
	for len(b) > 0 {
		n := min(chunk, len(b))
		_, _ = in.Write(b[:n])
		b = b[n:]
	}
}

func TestSpliceCutIsContinuous(t *testing.T) {
	var out bytes.Buffer
	s := New(func(b []byte) { out.Write(b) })
	a := s.NewInput()
	b := s.NewInput()
	tsA := makeTS(tsOpts{pmtPID: 0x20, videoPID: 0x21, audioPID: 0x22, vtype: 0x1b, start: 900000, frames: 60, gop: 15, pcrDelay: 45000})
	// The second source: other PIDs, timestamps far away and near the wrap.
	tsB := makeTS(tsOpts{pmtPID: 0x100, videoPID: 0x101, audioPID: 0x102, vtype: 0x1b, start: wrap - 30*frameGap, frames: 60, gop: 15, pcrDelay: 90000})

	// a joins mid-GOP (no PMT yet either): nothing goes out before Switch,
	// and the output starts at its next keyframe.
	tsA = tsA[20*pktSize:]
	feed(a, tsA[:5*pktSize], 1000)
	if out.Len() != 0 || a.Ready() {
		t.Fatalf("ready before a PMT and keyframe")
	}
	feed(a, tsA[5*pktSize:], 777)
	if !a.Ready() || !s.Switch(a) {
		t.Fatal("a never became ready")
	}
	feed(a, tsA[len(tsA)-2*pktSize:], 777) // current input: passes through
	// b arrives while a plays; it waits for its keyframe, then cuts in.
	feed(b, tsB[:len(tsB)/2], 500)
	if !b.Ready() {
		t.Fatal("b not ready")
	}
	if !s.Switch(b) {
		t.Fatal("switch to b failed")
	}
	feed(b, tsB[len(tsB)/2:], 500)
	if s.Cuts != 1 {
		t.Errorf("cuts = %d", s.Cuts)
	}

	p := parse(t, out.Bytes())
	for pid := range p.pids {
		switch pid {
		case 0, outPMT, outVideo, outAudio:
		default:
			t.Errorf("unexpected output PID %#x", pid)
		}
	}
	if p.ccErrors != 0 || p.crcErrors != 0 {
		t.Errorf("cc errors %d, crc errors %d", p.ccErrors, p.crcErrors)
	}
	if !p.keyAfter[0] {
		t.Error("output does not start at a keyframe")
	}
	// b's PCR runs further behind its PTS than a's, so the cut leaves a
	// pause of the difference (half a second) rather than let PCR go back.
	pauses := 0
	for i := 1; i < len(p.videoPTS); i++ {
		d := signed33(p.videoPTS[i] - p.videoPTS[i-1])
		if d > 2*frameGap && d <= 2*frameGap+45000 { // (plus the unfinished frame dropped at the cut)
			pauses++
		} else if d <= 0 || d > 2*frameGap {
			t.Fatalf("video PTS step %d at frame %d (want one frame forward)", d, i)
		}
		if dd := signed33(p.videoDTS[i] - p.videoDTS[i-1]); dd <= 0 {
			t.Fatalf("video DTS went back at frame %d", i)
		}
	}
	if pauses != 1 {
		t.Errorf("%d pauses, want 1 at the cut", pauses)
	}
	for i := 1; i < len(p.pcr); i++ {
		if signed33(p.pcr[i]-p.pcr[i-1]) <= 0 {
			t.Fatalf("PCR went back at %d", i)
		}
	}
	if len(p.versions) == 0 || p.versions[0] != 0 {
		t.Errorf("PMT versions %v", p.versions)
	}
	for _, v := range p.versions {
		if v != 0 {
			t.Errorf("PMT version changed without a change in streams: %v", p.versions)
			break
		}
	}
	for _, ty := range p.pmtTypes {
		if !bytes.Equal(ty, []byte{0x1b, 0x0f}) {
			t.Fatalf("PMT streams %x, want video + audio only", ty)
		}
	}
}

func TestSpliceCodecChangeBumpsVersion(t *testing.T) {
	var out bytes.Buffer
	s := New(func(b []byte) { out.Write(b) })
	a, b := s.NewInput(), s.NewInput()
	feed(a, makeTS(tsOpts{pmtPID: 0x20, videoPID: 0x21, audioPID: 0x22, vtype: 0x1b, start: 1000, frames: 20, gop: 10}), 4096)
	s.Switch(a)
	feed(a, makeTS(tsOpts{pmtPID: 0x20, videoPID: 0x21, audioPID: 0x22, vtype: 0x1b, start: 1000 + 20*frameGap, frames: 5, gop: 10}), 4096)
	hevc := makeTS(tsOpts{pmtPID: 0x30, videoPID: 0x31, audioPID: 0x32, vtype: 0x24, start: 5, frames: 20, gop: 10})
	// An HEVC keyframe NAL: type 19 (IDR_W_RADL) = 0x26.
	hevc = bytes.ReplaceAll(hevc, []byte{0, 0, 0, 1, 0x67, 1, 0, 0, 0, 1, 0x65}, []byte{0, 0, 0, 1, 0x26, 1, 0, 0, 0, 1, 0x26})
	feed(b, hevc, 4096)
	if !s.Switch(b) {
		t.Fatal("switch failed")
	}
	p := parse(t, out.Bytes())
	if v := p.versions[len(p.versions)-1]; v != 1 {
		t.Errorf("last PMT version %d, want 1", v)
	}
	if ty := p.pmtTypes[len(p.pmtTypes)-1]; ty[0] != 0x24 {
		t.Errorf("last PMT video type %#x", ty[0])
	}
}

func TestSpliceSmoothsJumpInsideInput(t *testing.T) {
	var out bytes.Buffer
	s := New(func(b []byte) { out.Write(b) })
	a := s.NewInput()
	ts := makeTS(tsOpts{pmtPID: 0x20, videoPID: 0x21, audioPID: 0x22, vtype: 0x1b, start: 50000, frames: 60, gop: 15,
		jumpAt: 30, jumpBy: -40 * 90000})
	feed(a, ts[:pktSize*40], 2048)
	s.Switch(a)
	feed(a, ts[pktSize*40:], 2048)
	p := parse(t, out.Bytes())
	for i := 1; i < len(p.videoPTS); i++ {
		if d := signed33(p.videoPTS[i] - p.videoPTS[i-1]); d <= 0 || d > 2*frameGap {
			t.Fatalf("video PTS step %d at frame %d", d, i)
		}
	}
}

func TestSpliceResyncs(t *testing.T) {
	var out bytes.Buffer
	s := New(func(b []byte) { out.Write(b) })
	a := s.NewInput()
	ts := makeTS(tsOpts{pmtPID: 0x20, videoPID: 0x21, audioPID: 0x22, vtype: 0x1b, start: 0, frames: 20, gop: 10})
	feed(a, append([]byte{1, 2, 3}, ts...), 1500)
	if !s.Switch(a) {
		t.Fatal("switch failed after garbage")
	}
	parse(t, out.Bytes())
}

func TestCRC(t *testing.T) {
	if got := crc32(patSection()); got != 0 {
		t.Errorf("PAT CRC check = %#x", got)
	}
}
