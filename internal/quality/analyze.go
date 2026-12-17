// Package quality measures the picture of a live MPEG-TS stream (codec,
// resolution, frame rate, interlacing, bitrate, audio codecs) from the
// bytes the proxy already relays, and labels it like "1080p60". It reads
// only headers (PAT, PMT, PES timestamps and the video sequence header), so
// it is cheap enough to run on every upstream connection, and it needs no
// FFmpeg.
package quality

import (
	"math"
	"sort"
	"strconv"
	"time"
)

const (
	tsPacket = 188
	// maxHead is how much of each video PES is kept to look for a
	// sequence header (it sits at the start of an access unit).
	maxHead = 16 << 10
	// enoughSpan and enoughFrames: timestamps needed for the frame rate
	// and bitrate.
	enoughSpan   = 4 * 90000
	enoughFrames = 40
	// maxFrames bounds the timestamps kept.
	maxFrames = 600
)

// Stream types in a PMT.
const (
	typeMPEG1Video = 0x01
	typeMPEG2Video = 0x02
	typeMPEG1Audio = 0x03
	typeMPEG2Audio = 0x04
	typePrivate    = 0x06
	typeAAC        = 0x0f
	typeLATM       = 0x11
	typeH264       = 0x1b
	typeHEVC       = 0x24
	typeAC3        = 0x81
	typeEAC3       = 0x87
)

// Analyzer reads an MPEG-TS stream (Write) and measures its picture. It is
// not safe for concurrent use.
type Analyzer struct {
	rest []byte // partial packet

	pmtPID    int
	videoPID  int
	videoType byte
	audio     []string

	head    []byte // start of the current video PES
	inPES   bool
	pic     picture
	havePic bool

	pts      []int64 // unwrapped video PTS, in arrival order
	lastPTS  int64
	wrap     int64
	bytes    int64 // TS bytes since the first video PTS
	firstAt  int64 // bytes counter at the first PTS
	total    int64
	finished bool
}

// NewAnalyzer returns an Analyzer.
func NewAnalyzer() *Analyzer { return &Analyzer{pmtPID: -1, videoPID: -1, lastPTS: -1} }

// Write feeds stream bytes. It never fails.
func (a *Analyzer) Write(p []byte) (int, error) {
	n := len(p)
	if a.finished {
		return n, nil
	}
	a.total += int64(n)
	if len(a.rest) > 0 {
		need := tsPacket - len(a.rest)
		if len(p) < need {
			a.rest = append(a.rest, p...)
			return n, nil
		}
		a.rest = append(a.rest, p[:need]...)
		p = p[need:]
		if a.rest[0] == 0x47 {
			a.packet(a.rest)
		}
		a.rest = a.rest[:0]
	}
	for len(p) >= tsPacket {
		if p[0] != 0x47 {
			// Resync on the next sync byte.
			i := 1
			for i < len(p) && p[i] != 0x47 {
				i++
			}
			p = p[i:]
			continue
		}
		a.packet(p[:tsPacket])
		p = p[tsPacket:]
	}
	a.rest = append(a.rest, p...)
	if a.havePic && len(a.pts) >= enoughFrames && a.span() >= enoughSpan {
		a.finished = true
	}
	return n, nil
}

// Done reports whether enough was read for a full result.
func (a *Analyzer) Done() bool { return a.finished }

// Bytes is how much was fed.
func (a *Analyzer) Bytes() int64 { return a.total }

func (a *Analyzer) packet(pk []byte) {
	pid := int(pk[1]&0x1f)<<8 | int(pk[2])
	pusi := pk[1]&0x40 != 0
	if a.lastPTS >= 0 {
		a.bytes += tsPacket
	}
	afc := pk[3] >> 4 & 3
	if afc&1 == 0 {
		return
	}
	payload := pk[4:]
	if afc == 3 {
		if len(payload) < 1 || int(payload[0])+1 > len(payload) {
			return
		}
		payload = payload[int(payload[0])+1:]
	}
	switch {
	case pid == 0 && pusi:
		if p := parsePAT(payload); p >= 0 {
			a.pmtPID = p
		}
	case pid == a.pmtPID && pusi:
		a.parsePMT(payload)
	case pid == a.videoPID:
		a.video(payload, pusi)
	}
}

func (a *Analyzer) video(payload []byte, pusi bool) {
	if pusi {
		a.flushHead()
		pts, body, ok := parsePES(payload)
		if !ok {
			a.inPES = false
			return
		}
		a.inPES = true
		if pts >= 0 {
			a.addPTS(pts)
		}
		a.head = append(a.head[:0], body...)
		return
	}
	if a.inPES && !a.havePic && len(a.head) < maxHead {
		a.head = append(a.head, payload...)
	}
}

// flushHead looks for a sequence header in the PES just finished.
func (a *Analyzer) flushHead() {
	if a.havePic || len(a.head) == 0 {
		return
	}
	p, ok := findPicture(a.videoType, a.head)
	if ok {
		a.pic, a.havePic = p, true
	}
	a.head = a.head[:0]
}

// findPicture looks for a sequence header in the start of an access unit.
func findPicture(videoType byte, head []byte) (picture, bool) {
	switch videoType {
	case typeH264:
		for _, nal := range nalUnits(head) {
			if len(nal) > 4 && nal[0]&0x1f == 7 {
				if p, ok := h264SPS(unescape(nal[1:])); ok {
					return p, true
				}
			}
		}
	case typeHEVC:
		for _, nal := range nalUnits(head) {
			if len(nal) > 4 && nal[0]>>1&0x3f == 33 {
				if p, ok := hevcSPS(unescape(nal[2:])); ok {
					return p, true
				}
			}
		}
	case typeMPEG1Video, typeMPEG2Video:
		for i := 0; i+8 <= len(head); i++ {
			if head[i] == 0 && head[i+1] == 0 && head[i+2] == 1 && head[i+3] == 0xb3 {
				return mpeg2Seq(head[i+4:], head[i+8:])
			}
		}
	}
	return picture{}, false
}

func (a *Analyzer) addPTS(pts int64) {
	switch {
	case a.lastPTS < 0:
		a.firstAt = a.bytes
	case pts-a.lastPTS < -(1 << 32):
		a.wrap += 1 << 33
	case pts-a.lastPTS > 1<<32:
		a.wrap -= 1 << 33
	}
	a.lastPTS = pts
	if len(a.pts) < maxFrames {
		a.pts = append(a.pts, pts+a.wrap)
	}
}

// span is the time covered by the timestamps, in 90 kHz ticks.
func (a *Analyzer) span() int64 {
	if len(a.pts) < 2 {
		return 0
	}
	lo, hi := a.pts[0], a.pts[0]
	for _, v := range a.pts {
		lo, hi = min(lo, v), max(hi, v)
	}
	return hi - lo
}

// frameRate is 90 kHz over the median distance between successive
// distinct timestamps (sorted, so B-frame reordering doesn't matter).
func (a *Analyzer) frameRate() float64 {
	if len(a.pts) < 8 {
		return 0
	}
	s := append([]int64(nil), a.pts...)
	sort.Slice(s, func(i, j int) bool { return s[i] < s[j] })
	var d []int64
	for i := 1; i < len(s); i++ {
		if g := s[i] - s[i-1]; g > 0 && g < 90000 {
			d = append(d, g)
		}
	}
	if len(d) < 4 {
		return 0
	}
	sort.Slice(d, func(i, j int) bool { return d[i] < d[j] })
	return 90000 / float64(d[len(d)/2])
}

// Result returns what was measured; ok is false until the video's size is
// known.
func (a *Analyzer) Result() (Info, bool) {
	a.flushHeadIfDone()
	if !a.havePic {
		return Info{}, false
	}
	in := Info{Codec: codecName(a.videoType), Width: a.pic.width, Height: a.pic.height, Interlaced: a.pic.interlaced,
		Audio: append([]string{}, a.audio...)}
	fps := a.frameRate()
	if fps == 0 {
		fps = a.pic.fps
	}
	if in.Interlaced && fps >= 48 {
		// One PES per field: frames come at half that rate.
		fps /= 2
	}
	in.FPS = math.Round(fps*100) / 100
	if sp := a.span(); sp >= 90000 {
		in.BitrateKbps = int(float64(a.bytes-a.firstAt) * 8 / (float64(sp) / 90000) / 1000)
	}
	in.Label = in.label()
	return in, true
}

func (a *Analyzer) flushHeadIfDone() {
	if !a.havePic {
		a.flushHead()
	}
}

func codecName(t byte) string {
	switch t {
	case typeH264:
		return "H.264"
	case typeHEVC:
		return "HEVC"
	case typeMPEG1Video:
		return "MPEG-1"
	case typeMPEG2Video:
		return "MPEG-2"
	}
	return ""
}

func (a *Analyzer) parsePMT(payload []byte) {
	sec := section(payload)
	if len(sec) < 16 || sec[0] != 0x02 {
		return
	}
	end := len(sec)
	if int(sec[1]&0x0f)<<8|int(sec[2]) == len(sec)-3 {
		end -= 4
	}
	vpid, vtype := -1, byte(0)
	var audio []string
	i := 12 + (int(sec[10]&0x0f)<<8 | int(sec[11]))
	for i+5 <= end {
		st := sec[i]
		pid := int(sec[i+1]&0x1f)<<8 | int(sec[i+2])
		il := int(sec[i+3]&0x0f)<<8 | int(sec[i+4])
		var desc []byte
		if i+5+il <= end {
			desc = sec[i+5 : i+5+il]
		}
		switch st {
		case typeMPEG1Video, typeMPEG2Video, typeH264, typeHEVC:
			if vpid < 0 {
				vpid, vtype = pid, st
			}
		default:
			if name := audioName(st, desc); name != "" {
				audio = append(audio, name)
			}
		}
		i += 5 + il
	}
	if vpid != a.videoPID || vtype != a.videoType {
		a.videoPID, a.videoType = vpid, vtype
		a.head, a.inPES, a.havePic = a.head[:0], false, false
	}
	a.audio = audio
}

func audioName(st byte, desc []byte) string {
	switch st {
	case typeMPEG1Audio, typeMPEG2Audio:
		return "MP2"
	case typeAAC, typeLATM:
		return "AAC"
	case typeAC3:
		return "AC-3"
	case typeEAC3:
		return "E-AC-3"
	case typePrivate:
		for j := 0; j+2 <= len(desc); j += 2 + int(desc[j+1]) {
			switch desc[j] {
			case 0x6a:
				return "AC-3"
			case 0x7a:
				return "E-AC-3"
			case 0x7c:
				return "AAC"
			}
		}
	}
	return ""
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

// Info is a stream's measured picture.
type Info struct {
	// Label is like "1080p60", "720p30" or "1080i" ("" if unknown).
	Label      string  `json:"label"`
	Codec      string  `json:"codec"`
	Width      int     `json:"width"`
	Height     int     `json:"height"`
	FPS        float64 `json:"fps"`
	Interlaced bool    `json:"interlaced"`
	// BitrateKbps is the whole stream's rate (video and audio), 0 if unknown.
	BitrateKbps int       `json:"bitrate_kbps"`
	Audio       []string  `json:"audio"`
	MeasuredAt  time.Time `json:"measured_at"`
}

// heights are the line counts labels use.
var heights = []int{4320, 2160, 1440, 1080, 720, 576, 540, 480, 360, 288, 240}

// lines is the standard height nearest below h (1088 coded is 1080).
func lines(h int) int {
	for _, s := range heights {
		if h+16 >= s && h >= s*9/10 {
			return s
		}
	}
	return h
}

// Name is the picture's label ("1080p60"), as Label holds once measured.
func (in Info) Name() string { return in.label() }

func (in Info) label() string {
	if in.Height <= 0 {
		return ""
	}
	l := lines(in.Height)
	if in.Interlaced {
		return strconv.Itoa(l) + "i"
	}
	if in.FPS <= 0 {
		return strconv.Itoa(l) + "p"
	}
	return strconv.Itoa(l) + "p" + strconv.Itoa(int(math.Round(in.FPS)))
}

// Unknown is the picture rank of a stream that hasn't been measured: like
// 720p30, so a measured 1080 stream goes ahead of it and SD behind.
const Unknown = 20

// Rank orders pictures for failover (higher is better): 10 per size class
// (SD 1, 720 2, 1080 3, 1440 4, 2160+ 5) plus 5 for 50 fps and up
// (progressive). 1080i ranks with 1080p30; 720p60 under 1080p30.
func (in Info) Rank() int {
	if in.Height <= 0 {
		return Unknown
	}
	l := lines(in.Height)
	c := 0
	switch {
	case l >= 2160:
		c = 5
	case l >= 1440:
		c = 4
	case l >= 1080:
		c = 3
	case l >= 720:
		c = 2
	case l >= 480:
		c = 1
	}
	r := 10 * c
	if !in.Interlaced && in.FPS >= 48 {
		r += 5
	}
	return r
}
