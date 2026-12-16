// Package cast serves one live channel as HLS to a TV on the local network
// (Chromecast's Default Media Receiver, AirPlay). Cast devices fetch the
// stream themselves, without the browser's cookies, so each cast gets a
// short-lived secret URL. The stream comes from the shared-connection proxy
// as MPEG-TS and is cut into HLS segments here, in memory, without FFmpeg.
package cast

import (
	"time"
)

const (
	tsPacket = 188
	ptsHz    = 90000
	ptsWrap  = int64(1) << 33
)

// Segment is one finished piece of the stream.
type Segment struct {
	Seq      int64
	Duration time.Duration
	Data     []byte
}

// SegmenterOptions tune a Segmenter. Zero values get defaults.
type SegmenterOptions struct {
	// Target is the shortest segment; cuts happen at the first keyframe
	// after it.
	Target time.Duration
	// MaxBytes forces a cut so one segment never holds too much memory.
	MaxBytes int
	// Now measures segments whose timestamps jump (tests replace it).
	Now func() time.Time
	// OnSegment receives each finished segment.
	OnSegment func(Segment)
}

// Segmenter is an io.Writer that cuts an MPEG-TS stream into segments
// that each start at a keyframe with the stream's PAT and PMT in front, so
// every segment decodes on its own. Writes may split packets anywhere.
type Segmenter struct {
	opt SegmenterOptions

	carry []byte // an incomplete packet from the last write

	pat, pmt []byte // the latest PAT and PMT packets
	pmtPID   int
	videoPID int // -1: none (audio only)
	timePID  int // the PID whose PES timestamps measure segments
	video    byte

	cur      []byte
	curStart int64 // PTS of the current segment's first frame, -1 when unknown
	curWall  time.Time
	seq      int64
	lastPTS  int64
}

// NewSegmenter returns a Segmenter.
func NewSegmenter(opt SegmenterOptions) *Segmenter {
	if opt.Target <= 0 {
		opt.Target = 3 * time.Second
	}
	if opt.MaxBytes <= 0 {
		opt.MaxBytes = 24 << 20
	}
	if opt.Now == nil {
		opt.Now = time.Now
	}
	return &Segmenter{opt: opt, pmtPID: -1, videoPID: -1, timePID: -1, curStart: -1, lastPTS: -1}
}

// Write consumes TS bytes. It never fails: data it can't use is skipped.
func (s *Segmenter) Write(p []byte) (int, error) {
	n := len(p)
	if len(s.carry) > 0 {
		need := tsPacket - len(s.carry)
		if len(p) < need {
			s.carry = append(s.carry, p...)
			return n, nil
		}
		s.carry = append(s.carry, p[:need]...)
		p = p[need:]
		if s.carry[0] == 0x47 {
			s.packet(s.carry)
		}
		s.carry = s.carry[:0]
	}
	for len(p) >= tsPacket {
		if p[0] != 0x47 {
			// Lost sync: look for the next packet start.
			i := 1
			for i < len(p) && p[i] != 0x47 {
				i++
			}
			p = p[i:]
			continue
		}
		s.packet(p[:tsPacket])
		p = p[tsPacket:]
	}
	if len(p) > 0 {
		if p[0] == 0x47 {
			s.carry = append(s.carry[:0], p...)
		}
	}
	return n, nil
}

// Flush finishes the current segment (when the stream ends).
func (s *Segmenter) Flush() {
	if len(s.cur) > 0 && s.curStart >= 0 {
		s.finish(-1)
	}
}

func (s *Segmenter) packet(pkt []byte) {
	pid := int(pkt[1]&0x1f)<<8 | int(pkt[2])
	pusi := pkt[1]&0x40 != 0
	afc := (pkt[3] >> 4) & 3
	off := 4
	rai := false
	if afc&2 != 0 {
		l := int(pkt[4])
		if l > 0 {
			rai = pkt[5]&0x40 != 0
		}
		off = 5 + l
	}
	var payload []byte
	if afc&1 != 0 && off < tsPacket {
		payload = pkt[off:]
	}

	switch pid {
	case 0:
		if pusi && payload != nil {
			if pmt := parsePAT(payload); pmt >= 0 {
				s.pat = append(s.pat[:0], pkt...)
				if pmt != s.pmtPID {
					s.pmtPID, s.pmt = pmt, nil
				}
			}
		}
	case s.pmtPID:
		if pusi && payload != nil {
			if v, vt, a, ok := parsePMT(payload); ok {
				s.pmt = append(s.pmt[:0], pkt...)
				s.videoPID, s.video = v, vt
				if v >= 0 {
					s.timePID = v
				} else {
					s.timePID = a
				}
			}
		}
	}
	if s.pat == nil || s.pmt == nil {
		return // nothing decodes before the tables
	}

	if pid == s.timePID && pusi && payload != nil {
		if pts, body, ok := parsePES(payload); ok {
			key := pid != s.videoPID || rai || isKeyframe(s.video, body)
			s.frame(pts, key)
		}
	}
	if s.curStart < 0 {
		return // waiting for the first keyframe
	}
	s.cur = append(s.cur, pkt...)
	if len(s.cur) >= s.opt.MaxBytes {
		s.finish(s.lastPTS)
		s.begin(s.lastPTS)
	}
}

// frame sees the start of a frame on the timing PID and decides whether a
// new segment starts with it.
func (s *Segmenter) frame(pts int64, key bool) {
	s.lastPTS = pts
	if s.curStart < 0 {
		if key {
			s.begin(pts)
		}
		return
	}
	el := ptsDiff(s.curStart, pts)
	target := int64(s.opt.Target.Seconds() * ptsHz)
	// A cut at a keyframe once the segment is long enough; if no keyframe
	// can be recognised, cut anyway after four targets so segments stay
	// bounded. A timestamp jump (new upstream after failover) cuts at once.
	jump := el < 0 || el > 60*ptsHz
	if (key && el >= target) || el >= 4*target || jump {
		s.finish(pts)
		s.begin(pts)
	}
}

func (s *Segmenter) begin(pts int64) {
	s.cur = make([]byte, 0, 1<<20)
	s.cur = append(s.cur, s.pat...)
	s.cur = append(s.cur, s.pmt...)
	s.curStart = pts
	s.curWall = s.opt.Now()
}

func (s *Segmenter) finish(next int64) {
	d := time.Duration(-1)
	if next >= 0 && s.curStart >= 0 {
		if el := ptsDiff(s.curStart, next); el > 0 && el <= 60*ptsHz {
			d = time.Duration(el) * time.Second / ptsHz
		}
	}
	if d <= 0 {
		d = s.opt.Now().Sub(s.curWall)
	}
	if d <= 0 {
		d = time.Millisecond
	}
	seg := Segment{Seq: s.seq, Duration: d, Data: s.cur}
	s.seq++
	s.cur = nil
	if s.opt.OnSegment != nil {
		s.opt.OnSegment(seg)
	}
}

// ptsDiff is b-a on the 33-bit PTS clock, wrapping forward.
func ptsDiff(a, b int64) int64 {
	d := b - a
	if d < -ptsWrap/2 {
		d += ptsWrap
	} else if d > ptsWrap/2 {
		d -= ptsWrap
	}
	return d
}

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
		return sec // longer than one packet: use what this packet holds
	}
	return sec[:3+l]
}

// parsePAT returns the PMT PID of the first program, or -1.
func parsePAT(payload []byte) int {
	sec := section(payload)
	if len(sec) < 12 || sec[0] != 0x00 {
		return -1
	}
	end := len(sec) - 4 // CRC
	for i := 8; i+4 <= end; i += 4 {
		prog := int(sec[i])<<8 | int(sec[i+1])
		if prog != 0 {
			return int(sec[i+2]&0x1f)<<8 | int(sec[i+3])
		}
	}
	return -1
}

// Video and audio stream types found in a PMT.
var (
	videoTypes = map[byte]bool{0x01: true, 0x02: true, 0x10: true, 0x1b: true, 0x24: true, 0x42: true}
	audioTypes = map[byte]bool{0x03: true, 0x04: true, 0x0f: true, 0x11: true, 0x81: true, 0x87: true}
)

// parsePMT finds the first video PID (and its stream type) and the first
// audio PID; either is -1 when absent. ok is false for a PMT with neither.
func parsePMT(payload []byte) (video int, vtype byte, audio int, ok bool) {
	video, audio = -1, -1
	sec := section(payload)
	if len(sec) < 16 || sec[0] != 0x02 {
		return video, 0, audio, false
	}
	end := len(sec)
	if int(sec[1]&0x0f)<<8|int(sec[2]) == len(sec)-3 {
		end -= 4 // CRC
	}
	info := int(sec[10]&0x0f)<<8 | int(sec[11])
	for i := 12 + info; i+5 <= end; {
		st := sec[i]
		pid := int(sec[i+1]&0x1f)<<8 | int(sec[i+2])
		esl := int(sec[i+3]&0x0f)<<8 | int(sec[i+4])
		switch {
		case videoTypes[st] && video < 0:
			video, vtype = pid, st
		case audioTypes[st] && audio < 0:
			audio = pid
		}
		i += 5 + esl
	}
	return video, vtype, audio, video >= 0 || audio >= 0
}

// parsePES reads the PTS of a PES packet start and returns the elementary
// stream bytes that follow its header in this packet.
func parsePES(p []byte) (int64, []byte, bool) {
	if len(p) < 14 || p[0] != 0 || p[1] != 0 || p[2] != 1 {
		return 0, nil, false
	}
	if p[7]&0x80 == 0 {
		return 0, nil, false // no PTS
	}
	hl := int(p[8])
	b := p[9:14]
	pts := int64(b[0]>>1&7)<<30 | int64(b[1])<<22 | int64(b[2]>>1)<<15 | int64(b[3])<<7 | int64(b[4]>>1)
	body := []byte(nil)
	if 9+hl < len(p) {
		body = p[9+hl:]
	}
	return pts, body, true
}

// isKeyframe looks at the start of a video frame for an IDR picture or the
// parameter sets that come before one (H.264, HEVC), or an MPEG-2 sequence
// header. Providers rarely set the random access flag, so this is the main
// way to find where a segment can start.
func isKeyframe(vtype byte, b []byte) bool {
	for i := 0; i+3 < len(b); i++ {
		if b[i] != 0 || b[i+1] != 0 || b[i+2] != 1 {
			continue
		}
		n := b[i+3]
		switch vtype {
		case 0x1b: // H.264
			switch n & 0x1f {
			case 5, 7:
				return true
			}
		case 0x24: // HEVC
			switch t := n >> 1 & 0x3f; {
			case t >= 16 && t <= 21, t == 32, t == 33:
				return true
			}
		case 0x01, 0x02: // MPEG-1/2
			if n == 0xb3 {
				return true
			}
		default:
			return true
		}
	}
	return false
}
