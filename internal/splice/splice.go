// Package splice joins MPEG-TS streams from different sources into one
// continuous stream, so a channel can cut between games (Auto-RedZone)
// without the client seeing a new stream: every input is re-mapped onto
// fixed PIDs with Riskwatch's own PAT and PMT, continuity counters run on
// without a break, and PCR/PTS/DTS are shifted so time keeps moving forward
// across a cut. A new input joins at a keyframe. Jumps inside one input
// (an upstream failover) are smoothed the same way.
//
// Plex, Jellyfin and most TS players handle a PMT version change (another
// codec or audio layout after a cut) but stall on timestamps that jump back
// or far ahead, which raw byte splicing produces.
package splice

const (
	pktSize = 188
	wrap    = int64(1) << 33
	// frameGap is the space left after the last frame before a cut
	// (one frame at 29.97 fps, in 90 kHz units).
	frameGap = 3003
	// jump is how far an input's timestamps may move between two
	// readings before it counts as a jump (a failover inside the input).
	jump = 10 * 90000
	// maxPending bounds what an input buffers while it waits to be
	// switched in (from its latest keyframe): about 4.5 MB.
	maxPending = 24000
)

// Output PIDs.
const (
	outPMT   = 0x1000
	outVideo = 0x100
	outAudio = 0x101 // first audio; more follow
	outPCR   = 0x1fe // a PCR carried on a PID of its own
	maxAudio = 4
)

// Splicer writes one continuous MPEG-TS stream made from its inputs. It is
// not safe for concurrent use: feed inputs from one goroutine.
type Splicer struct {
	emit func([]byte)
	out  []byte

	cc map[uint16]byte
	// held is the PES each output PID is in the middle of: it goes out
	// once the next one starts, so a cut never sends half a frame.
	held       map[uint16][]byte
	pmtVersion byte
	lastPMT    string // the last PMT sent, without its version
	sentPSI    bool

	cur *Input
	// Highest output timestamps (unwrapped 90 kHz), -1 when none yet.
	outMax, videoMax, pcrMax int64
	// Cuts counts switches after the first input.
	Cuts int
}

// New returns a Splicer that passes output to emit in batches of whole
// packets. emit owns each slice it gets.
func New(emit func([]byte)) *Splicer {
	return &Splicer{emit: emit, cc: map[uint16]byte{}, held: map[uint16][]byte{}, outMax: -1, videoMax: -1, pcrMax: -1}
}

type esInfo struct {
	pid  int
	typ  byte
	desc []byte
	out  uint16
}

// Input is one source stream. Write its bytes as they arrive; until it is
// switched in, it keeps the packets from its latest keyframe.
type Input struct {
	s     *Splicer
	carry []byte

	pmtPID   int
	pcrPID   int
	videoPID int
	vtype    byte
	es       []esInfo
	pidMap   map[int]uint16

	pending [][]byte
	ready   bool

	based  bool
	last33 int64 // last input timestamp as read (33 bits)
	lastU  int64 // the same, unwrapped
	offset int64 // output = unwrapped input + offset
}

// NewInput returns an input for s.
func (s *Splicer) NewInput() *Input {
	return &Input{s: s, pmtPID: -1, pcrPID: -1, videoPID: -1}
}

// Current is the input being sent, or nil.
func (s *Splicer) Current() *Input { return s.cur }

// Ready reports whether the input holds a keyframe to start from.
func (in *Input) Ready() bool { return in.ready }

// Write feeds the input's bytes; writes may split packets anywhere. It
// never fails. Output of the current input is passed to emit before Write
// returns.
func (in *Input) Write(p []byte) (int, error) {
	n := len(p)
	if len(in.carry) > 0 {
		p = append(in.carry, p...)
		in.carry = nil
	}
	for len(p) >= pktSize {
		if p[0] != 0x47 {
			// Lost sync: find the next packet start.
			i := 1
			for i < len(p) && p[i] != 0x47 {
				i++
			}
			p = p[i:]
			continue
		}
		in.packet(p[:pktSize])
		p = p[pktSize:]
	}
	if len(p) > 0 {
		in.carry = append([]byte(nil), p...) //nolint:gosec // G115: packing header fields
	}
	in.s.flush()
	return n, nil
}

func (in *Input) packet(pkt []byte) {
	pid := int(pkt[1]&0x1f)<<8 | int(pkt[2])
	pusi := pkt[1]&0x40 != 0
	payload := payloadOf(pkt)
	switch pid {
	case 0:
		if pusi {
			if p := parsePAT(payload); p >= 0 {
				in.pmtPID = p
			}
		}
		if in.s.cur == in {
			in.s.writePSI(in)
		}
		return
	case in.pmtPID:
		if pusi && in.parsePMT(payload) && in.s.cur == in {
			in.s.writePSI(in)
		}
		return
	}
	if _, ok := in.pidMap[pid]; !ok {
		return
	}
	if in.s.cur == in {
		in.s.forward(in, pkt)
		return
	}
	// Waiting to be switched in: keep everything from the latest keyframe.
	if pusi && in.keyframeStart(pid, payload) {
		in.pending = in.pending[:0]
		in.ready = true
	}
	if !in.ready {
		return
	}
	if len(in.pending) >= maxPending {
		in.pending, in.ready = nil, false
		return
	}
	in.pending = append(in.pending, append([]byte(nil), pkt...)) //nolint:gosec // G115: packing header fields
}

// keyframeStart reports whether a PES starting in this packet can begin
// the stream: a video keyframe, or any audio frame of an audio-only input.
func (in *Input) keyframeStart(pid int, payload []byte) bool {
	if in.videoPID < 0 {
		return true
	}
	if pid != in.videoPID || len(payload) < 9 || payload[0] != 0 || payload[1] != 0 || payload[2] != 1 {
		return false
	}
	hl := 9 + int(payload[8])
	if hl > len(payload) {
		return false
	}
	return isKeyframe(in.vtype, payload[hl:])
}

// parsePMT reads the input's streams. It reports whether anything changed.
func (in *Input) parsePMT(payload []byte) bool {
	sec := section(payload)
	if len(sec) < 16 || sec[0] != 0x02 {
		return false
	}
	end := len(sec)
	if int(sec[1]&0x0f)<<8|int(sec[2]) == len(sec)-3 {
		end -= 4 // CRC
	}
	pcr := int(sec[8]&0x1f)<<8 | int(sec[9])
	info := int(sec[10]&0x0f)<<8 | int(sec[11])
	var es []esInfo
	video, vtype, audios := -1, byte(0), 0 //nolint:gosec // G115: packing header fields
	for i := 12 + info; i+5 <= end; {
		st := sec[i]
		pid := int(sec[i+1]&0x1f)<<8 | int(sec[i+2])
		esl := int(sec[i+3]&0x0f)<<8 | int(sec[i+4])
		if i+5+esl > end {
			break
		}
		desc := sec[i+5 : i+5+esl]
		switch {
		case videoTypes[st] && video < 0:
			video, vtype = pid, st
			es = append(es, esInfo{pid: pid, typ: st, desc: append([]byte(nil), desc...), out: outVideo}) //nolint:gosec // G115: packing header fields
		case (audioTypes[st] || (st == 0x06 && ac3Desc(desc))) && audios < maxAudio:
			es = append(es, esInfo{pid: pid, typ: st, desc: append([]byte(nil), desc...), out: uint16(outAudio + audios)}) //nolint:gosec // G115: packing header fields
			audios++
		}
		i += 5 + esl
	}
	if len(es) == 0 {
		return false
	}
	m := make(map[int]uint16, len(es)+1)
	for _, e := range es {
		m[e.pid] = e.out
	}
	if _, ok := m[pcr]; !ok && pcr != 0x1fff {
		m[pcr] = outPCR
	}
	changed := pcr != in.pcrPID || video != in.videoPID || len(es) != len(in.es)
	if !changed {
		for i := range es {
			if es[i].pid != in.es[i].pid || es[i].typ != in.es[i].typ || string(es[i].desc) != string(in.es[i].desc) {
				changed = true
				break
			}
		}
	}
	in.pcrPID, in.videoPID, in.vtype, in.es, in.pidMap = pcr, video, vtype, es, m
	return changed
}

// Switch makes in the input being sent, from its latest keyframe. The
// previous input stops at once; stop writing to it.
func (s *Splicer) Switch(in *Input) bool {
	if !in.ready || in.pidMap == nil {
		return false
	}
	if s.cur != nil {
		s.Cuts++
	}
	clear(s.held) // the old input's unfinished frames
	s.cur = in
	s.anchor(in)
	s.writePSI(in)
	for _, pkt := range in.pending {
		s.forward(in, pkt)
	}
	in.pending, in.ready = nil, false
	s.flush()
	return true
}

// anchor sets in's offset so that its first frame follows the last one
// sent and its clock never runs backwards.
func (s *Splicer) anchor(in *Input) {
	var (
		first, pts, pcr int64
		haveFirst       bool
		havePTS         bool
		havePCR         bool
	)
	unwrap := func(v int64) int64 {
		if !haveFirst {
			haveFirst, first = true, v
			return v
		}
		return first + signed33(v-first)
	}
	for _, pkt := range in.pending {
		pid := int(pkt[1]&0x1f)<<8 | int(pkt[2])
		if v, ok := readPCR(pkt); ok {
			u := unwrap(v)
			if !havePCR {
				havePCR, pcr = true, u
			}
		}
		if pkt[1]&0x40 != 0 && (pid == in.videoPID || in.videoPID < 0) {
			if v, ok := readPTS(payloadOf(pkt)); ok {
				u := unwrap(v)
				if !havePTS {
					havePTS, pts = true, u
				}
			}
		}
		if havePTS && havePCR {
			break
		}
	}
	if !haveFirst {
		in.based = false
		return
	}
	in.based, in.last33, in.lastU = true, first, first
	if s.outMax < 0 {
		in.offset = 0 // the first input keeps its own times
		return
	}
	offset := s.outMax + frameGap - first
	if havePTS && s.videoMax >= 0 {
		offset = s.videoMax + frameGap - pts
	}
	if havePCR && s.pcrMax >= 0 && pcr+offset <= s.pcrMax {
		offset = s.pcrMax + 1 - pcr
	}
	in.offset = offset
}

// time maps an input timestamp to the output (unwrapped).
func (in *Input) time(v int64) int64 {
	s := in.s
	if !in.based {
		in.based, in.last33, in.lastU = true, v, v
		in.offset = 0
		if s.outMax >= 0 {
			in.offset = s.outMax + frameGap - v
		}
		return v + in.offset
	}
	d := signed33(v - in.last33)
	u := in.lastU + d
	if d > jump || d < -jump {
		// The input jumped (its upstream failed over): carry on from the
		// last time sent.
		in.offset = s.outMax + frameGap - u
	}
	in.last33, in.lastU = v, u
	out := u + in.offset
	if out > s.outMax {
		s.outMax = out
	}
	return out
}

// forward sends one packet of the current input on its output PID with
// its timestamps shifted.
func (s *Splicer) forward(in *Input, src []byte) {
	pid := int(src[1]&0x1f)<<8 | int(src[2])
	opid, ok := in.pidMap[pid]
	if !ok {
		return
	}
	pkt := append([]byte(nil), src...)   //nolint:gosec // G115: packing header fields
	pkt[1] = pkt[1]&0xe0 | byte(opid>>8) //nolint:gosec // G115: packing header fields
	pkt[2] = byte(opid)                  //nolint:gosec // G115: packing header fields
	afc := pkt[3] >> 4 & 3
	if afc&2 != 0 && pkt[4] > 0 && 5+int(pkt[4]) <= pktSize {
		pkt[5] &^= 0x80 // discontinuity: the output has none
		if v, ok := readPCR(pkt); ok {
			o := in.time(v)
			if o > s.pcrMax {
				s.pcrMax = o
			}
			writePCR(pkt, o)
		}
	}
	if afc&1 == 0 {
		// No payload: its continuity counter repeats the last one.
		pkt[3] = pkt[3]&0xf0 | (s.cc[opid]-1)&0x0f
		s.out = append(s.out, pkt...)
		return
	}
	if pkt[1]&0x40 != 0 {
		if p := payloadAt(pkt); p > 0 {
			s.retimePES(in, pkt[p:], opid == outVideo)
		}
		s.release(opid)
		s.held[opid] = pkt
		return
	}
	if h, ok := s.held[opid]; ok {
		s.held[opid] = append(h, pkt...)
	}
	// Else the rest of a PES whose start was never sent: dropped.
}

// release sends the PES held for opid, numbering its packets.
func (s *Splicer) release(opid uint16) {
	h := s.held[opid]
	for i := 0; i+pktSize <= len(h); i += pktSize {
		h[i+3] = h[i+3]&0xf0 | s.cc[opid]&0x0f
		s.cc[opid]++
	}
	s.out = append(s.out, h...)
	delete(s.held, opid)
}

// retimePES shifts the PTS and DTS of a PES header at the start of b.
func (s *Splicer) retimePES(in *Input, b []byte, video bool) {
	if len(b) < 14 || b[0] != 0 || b[1] != 0 || b[2] != 1 {
		return
	}
	flags := b[7] >> 6
	if flags&2 == 0 {
		return
	}
	pts := in.time(readTS(b[9:14]))
	writeTS(b[9:14], pts, flags<<4|1)
	if video && pts > s.videoMax {
		s.videoMax = pts
	}
	if flags == 3 && len(b) >= 19 {
		dts := in.time(readTS(b[14:19]))
		writeTS(b[14:19], dts, 0x11)
	}
}

// writePSI sends the PAT and the PMT for in: whenever the input sends its
// PAT (so the output repeats them as often), when its streams change and at
// a cut. The PMT version moves on whenever its content changes.
func (s *Splicer) writePSI(in *Input) {
	if in.pidMap == nil {
		return
	}
	if key := string(buildPMT(in, 0)); key != s.lastPMT {
		if s.sentPSI {
			s.pmtVersion = (s.pmtVersion + 1) & 0x1f
		}
		s.lastPMT = key
	}
	s.sentPSI = true
	s.out = append(s.out, s.psiPacket(0, patSection())...)
	s.out = append(s.out, s.psiPacket(outPMT, buildPMT(in, s.pmtVersion))...)
}

func (s *Splicer) psiPacket(pid uint16, sec []byte) []byte {
	pkt := make([]byte, pktSize)
	pkt[0] = 0x47
	pkt[1] = 0x40 | byte(pid>>8) //nolint:gosec // G115: packing header fields
	pkt[2] = byte(pid)           //nolint:gosec // G115: packing header fields
	pkt[3] = 0x10 | s.cc[pid]&0x0f
	s.cc[pid]++
	pkt[4] = 0 // pointer field
	n := copy(pkt[5:], sec)
	for i := 5 + n; i < pktSize; i++ {
		pkt[i] = 0xff
	}
	return pkt
}

func (s *Splicer) flush() {
	if len(s.out) == 0 {
		return
	}
	b := s.out
	s.out = nil
	s.emit(b)
}

func patSection() []byte {
	sec := []byte{0x00, 0xb0, 13, 0x00, 0x01, 0xc1, 0x00, 0x00, 0x00, 0x01, 0xe0 | outPMT>>8, outPMT & 0xff}
	return appendCRC(sec)
}

// buildPMT writes the PMT section for in's streams on the output PIDs.
func buildPMT(in *Input, version byte) []byte {
	pcr := uint16(outVideo)
	if o, ok := in.pidMap[in.pcrPID]; ok {
		pcr = o
	} else if len(in.es) > 0 {
		pcr = in.es[0].out
	}
	sec := []byte{0x02, 0xb0, 0, 0x00, 0x01, 0xc1 | version<<1, 0x00, 0x00, 0xe0 | byte(pcr>>8), byte(pcr), 0xf0, 0x00} //nolint:gosec // G115: packing header fields
	for _, e := range in.es {
		sec = append(sec, e.typ, 0xe0|byte(e.out>>8), byte(e.out), 0xf0|byte(len(e.desc)>>8), byte(len(e.desc))) //nolint:gosec // G115: packing header fields
		sec = append(sec, e.desc...)
	}
	l := len(sec) - 3 + 4
	sec[1] = 0xb0 | byte(l>>8) //nolint:gosec // G115: packing header fields
	sec[2] = byte(l)           //nolint:gosec // G115: packing header fields
	return appendCRC(sec)
}

// Video and audio stream types kept from a PMT.
var (
	videoTypes = map[byte]bool{0x01: true, 0x02: true, 0x10: true, 0x1b: true, 0x24: true, 0x42: true}
	audioTypes = map[byte]bool{0x03: true, 0x04: true, 0x0f: true, 0x11: true, 0x81: true, 0x87: true}
)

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

// payloadAt returns where a packet's payload starts, or 0 if it has none.
func payloadAt(pkt []byte) int {
	afc := pkt[3] >> 4 & 3
	if afc&1 == 0 {
		return 0
	}
	p := 4
	if afc&2 != 0 {
		p += 1 + int(pkt[4])
	}
	if p >= pktSize {
		return 0
	}
	return p
}

func payloadOf(pkt []byte) []byte {
	if p := payloadAt(pkt); p > 0 {
		return pkt[p:]
	}
	return nil
}

// section returns a PSI section from a payload that starts one.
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
		if prog := int(sec[i])<<8 | int(sec[i+1]); prog != 0 {
			return int(sec[i+2]&0x1f)<<8 | int(sec[i+3])
		}
	}
	return -1
}

func readPCR(pkt []byte) (int64, bool) {
	if pkt[3]>>4&2 == 0 || pkt[4] < 7 || pkt[5]&0x10 == 0 {
		return 0, false
	}
	b := pkt[6:12]
	return int64(b[0])<<25 | int64(b[1])<<17 | int64(b[2])<<9 | int64(b[3])<<1 | int64(b[4]>>7), true
}

// writePCR replaces the PCR base, keeping its 27 MHz extension.
func writePCR(pkt []byte, v int64) {
	v = mod33(v)
	b := pkt[6:12]
	b[0] = byte(v >> 25)            //nolint:gosec // G115: packing header fields
	b[1] = byte(v >> 17)            //nolint:gosec // G115: packing header fields
	b[2] = byte(v >> 9)             //nolint:gosec // G115: packing header fields
	b[3] = byte(v >> 1)             //nolint:gosec // G115: packing header fields
	b[4] = byte(v&1)<<7 | b[4]&0x7f //nolint:gosec // G115: packing header fields
}

// readPTS reads the PTS of a PES header at the start of b.
func readPTS(b []byte) (int64, bool) {
	if len(b) < 14 || b[0] != 0 || b[1] != 0 || b[2] != 1 || b[7]&0x80 == 0 {
		return 0, false
	}
	return readTS(b[9:14]), true
}

func readTS(b []byte) int64 {
	return int64(b[0]>>1&7)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
}

func writeTS(b []byte, v int64, prefix byte) {
	v = mod33(v)
	b[0] = prefix&0xf0 | byte(v>>29)&0x0e | 1 //nolint:gosec // G115: packing header fields
	b[1] = byte(v >> 22)                      //nolint:gosec // G115: packing header fields
	b[2] = byte(v>>14) | 1                    //nolint:gosec // G115: packing header fields
	b[3] = byte(v >> 7)                       //nolint:gosec // G115: packing header fields
	b[4] = byte(v<<1) | 1                     //nolint:gosec // G115: packing header fields
}

func mod33(v int64) int64 { return ((v % wrap) + wrap) % wrap }

// signed33 maps a 33-bit difference to -2^32..2^32.
func signed33(d int64) int64 {
	d = mod33(d)
	if d >= wrap/2 {
		d -= wrap
	}
	return d
}

// isKeyframe looks at the start of a video frame for an IDR picture or the
// parameter sets in front of one (H.264, HEVC), or an MPEG-2 sequence
// header.
func isKeyframe(vtype byte, b []byte) bool {
	for i := 0; i+3 < len(b); i++ {
		if b[i] != 0 || b[i+1] != 0 || b[i+2] != 1 {
			continue
		}
		n := b[i+3]
		switch vtype {
		case 0x1b:
			switch n & 0x1f {
			case 5, 7:
				return true
			}
		case 0x24:
			switch t := n >> 1 & 0x3f; {
			case t >= 16 && t <= 21, t == 32, t == 33:
				return true
			}
		case 0x01, 0x02:
			if n == 0xb3 {
				return true
			}
		default:
			return true
		}
	}
	return false
}

var crcTable = func() [256]uint32 {
	var t [256]uint32
	for i := range t {
		c := uint32(i) << 24
		for range 8 {
			if c&0x80000000 != 0 {
				c = c<<1 ^ 0x04c11db7
			} else {
				c <<= 1
			}
		}
		t[i] = c
	}
	return t
}()

// crc32 is MPEG-2's CRC (no reflection, no final xor).
func crc32(b []byte) uint32 {
	c := uint32(0xffffffff)
	for _, x := range b {
		c = c<<8 ^ crcTable[byte(c>>24)^x] //nolint:gosec // G115: packing header fields
	}
	return c
}

func appendCRC(sec []byte) []byte {
	c := crc32(sec)
	return append(sec, byte(c>>24), byte(c>>16), byte(c>>8), byte(c)) //nolint:gosec // G115: packing header fields
}
