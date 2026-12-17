package quality

import (
	"hash/fnv"
	"math"
	"strconv"
)

// Waiting screens ("slates"): while an event feed isn't live, providers
// loop a still picture ("Channel temporarily unavailable, waiting for the
// live signal") on its stream. To the proxy that is a healthy stream, so a
// Watcher reads the video the relay passes on and tells when it is such a
// picture:
//
//   - a keyframe whose coded picture is a learned waiting screen (the same
//     looped picture shows up on many streams, see package slate), at once;
//   - a still picture (almost no data between keyframes) whose shape, the
//     Signature, is a learned waiting screen's, after StillWindow;
//   - any still picture that lasts LongStill.
//
// It reads only frame sizes and keyframe bytes, never decodes a picture.
const (
	// StillWindow is the stretch of video judged at a time.
	StillWindow = 3 * 90000
	// stillFrames is the fewest frames between keyframes a judgement needs.
	stillFrames = 20
	// stillPerMP: frames between keyframes smaller than this, per megapixel
	// on average, are a still picture. A looped slate's are a few dozen
	// bytes; live sport's are thousands even at low bitrates.
	stillPerMP = 1500
	// LongStill: a still picture this long is a waiting screen even when
	// nobody has seen it before. Live sport is never still for this long.
	LongStill = 30 * 90000
	// maxFrame bounds how much of one access unit is kept for hashing.
	maxFrame = 2 << 20
	// reportEvery: how often (stream time) a watcher reports.
	reportEvery = 10 * 90000
	// keepHashes bounds the keyframe hashes in one report.
	keepHashes = 8
)

// Signature is the coarse shape of a stream's picture.
type Signature struct {
	Codec  string `json:"codec"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
	FPS    int    `json:"fps"`
	Audio  bool   `json:"audio"`
	Kbps   int    `json:"kbps"`
}

// Key is the signature without its bitrate.
func (s Signature) Key() string {
	a := "-"
	if s.Audio {
		a = "a"
	}
	return s.Codec + " " + strconv.Itoa(s.Width) + "x" + strconv.Itoa(s.Height) + " " + strconv.Itoa(s.FPS) + " " + a
}

// Matches reports the same codec, size, frame rate and audio, with bitrates
// within 15%.
func (s Signature) Matches(o Signature) bool {
	if s.Width == 0 || s.Key() != o.Key() || s.Kbps <= 0 || o.Kbps <= 0 {
		return false
	}
	return math.Abs(float64(s.Kbps-o.Kbps)) <= 0.15*float64(max(s.Kbps, o.Kbps))
}

// Slate reasons.
const (
	ReasonPicture   = "picture"   // a learned waiting screen's keyframe
	ReasonSignature = "signature" // a still picture shaped like a learned one
	ReasonStill     = "still"     // a long still picture
)

// SlateReport is what a Watcher tells its book.
type SlateReport struct {
	// Waiting: the stream shows a waiting screen now; Reason says why.
	Waiting bool
	Reason  string
	// Still: the last window was a still picture.
	Still bool
	// Hashes are keyframes seen since the last report (at most 8).
	Hashes []uint64
	// Sig is the picture's shape over the last window (zero if unknown).
	Sig Signature
	// Ended: the connection closed.
	Ended bool
}

// SlateBook knows the waiting screens learned so far and hears what each
// watcher sees. Its methods are called on the relay's goroutine: they must
// be cheap and never block.
type SlateBook interface {
	KnownPicture(hash uint64) bool
	KnownSignature(sig Signature) bool
	Report(streamID int64, r SlateReport)
}

type frameStat struct {
	pts  int64
	size int
	key  bool
	ts   int64 // TS bytes read when the frame began
}

// Watcher follows one upstream connection's video. Not safe for
// concurrent use; Waiting may be read by the same goroutine only.
type Watcher struct {
	book     SlateBook
	streamID int64

	rest      []byte
	pmtPID    int
	videoPID  int
	videoType byte
	audio     bool
	tsBytes   int64

	pes     []byte
	pesSize int
	pesPTS  int64
	pesTS   int64
	inPES   bool

	pic     picture
	havePic bool

	lastPTS int64
	lastU   int64
	wrap    int64
	shift   int64
	maxPTS  int64
	frames  []frameStat

	stillFrom  int64 // first PTS of the current still stretch, -1 if moving
	still      bool
	waiting    bool
	reason     string
	lastKnown  bool // the latest keyframe was a learned picture
	hashes     []uint64
	lastReport int64
	sig        Signature
}

// NewWatcher returns a Watcher reporting to book.
func NewWatcher(book SlateBook, streamID int64) *Watcher {
	return &Watcher{book: book, streamID: streamID, pmtPID: -1, videoPID: -1, lastPTS: -1, maxPTS: -1,
		stillFrom: -1, lastReport: -1}
}

// Waiting reports whether the stream shows a waiting screen now.
func (w *Watcher) Waiting() bool { return w.waiting }

// Reason says why Waiting is true.
func (w *Watcher) Reason() string { return w.reason }

// Close reports the end of the connection.
func (w *Watcher) Close() {
	if w.book != nil {
		w.book.Report(w.streamID, SlateReport{Waiting: w.waiting, Reason: w.reason, Still: w.still,
			Hashes: w.takeHashes(), Sig: w.sig, Ended: true})
	}
}

// Write feeds stream bytes. It never fails.
func (w *Watcher) Write(p []byte) (int, error) {
	n := len(p)
	if len(w.rest) > 0 {
		need := tsPacket - len(w.rest)
		if len(p) < need {
			w.rest = append(w.rest, p...)
			return n, nil
		}
		w.rest = append(w.rest, p[:need]...)
		p = p[need:]
		if w.rest[0] == 0x47 {
			w.packet(w.rest)
		}
		w.rest = w.rest[:0]
	}
	for len(p) >= tsPacket {
		if p[0] != 0x47 {
			i := 1
			for i < len(p) && p[i] != 0x47 {
				i++
			}
			p = p[i:]
			continue
		}
		w.packet(p[:tsPacket])
		p = p[tsPacket:]
	}
	w.rest = append(w.rest, p...)
	return n, nil
}

func (w *Watcher) packet(pk []byte) {
	w.tsBytes += tsPacket
	pid := int(pk[1]&0x1f)<<8 | int(pk[2])
	pusi := pk[1]&0x40 != 0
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
			w.pmtPID = p
		}
	case pid == w.pmtPID && pusi:
		w.parsePMT(payload)
	case pid == w.videoPID:
		w.video(payload, pusi)
	}
}

func (w *Watcher) parsePMT(payload []byte) {
	// Reuse the analyzer's PMT reading.
	a := Analyzer{videoPID: w.videoPID, videoType: w.videoType}
	a.parsePMT(payload)
	if a.videoPID != w.videoPID || a.videoType != w.videoType {
		w.videoPID, w.videoType = a.videoPID, a.videoType
		w.pes, w.inPES, w.havePic = w.pes[:0], false, false
	}
	w.audio = len(a.audio) > 0
}

func (w *Watcher) video(payload []byte, pusi bool) {
	if pusi {
		if w.inPES {
			w.frame()
		}
		pts, body, ok := parsePES(payload)
		w.inPES = ok
		if !ok {
			return
		}
		w.pesPTS, w.pesTS, w.pesSize = pts, w.tsBytes, len(body)
		w.pes = append(w.pes[:0], body...)
		return
	}
	if w.inPES {
		w.pesSize += len(payload)
		if len(w.pes) < maxFrame {
			w.pes = append(w.pes, payload...)
		}
	}
}

// frame handles the access unit just completed.
func (w *Watcher) frame() {
	w.inPES = false
	if w.pesPTS < 0 {
		return
	}
	pts := w.unwrap(w.pesPTS)
	if !w.havePic {
		if p, ok := findPicture(w.videoType, w.pes); ok {
			w.pic, w.havePic = p, true
		}
	}
	key, hash := keyframe(w.videoType, w.pes)
	w.frames = append(w.frames, frameStat{pts: pts, size: w.pesSize, key: key, ts: w.pesTS})
	if pts > w.maxPTS {
		w.maxPTS = pts
	}
	// Keep a little more than one window.
	cut := 0
	for cut < len(w.frames) && w.frames[cut].pts < w.maxPTS-StillWindow-90000/2 {
		cut++
	}
	if cut > 0 {
		w.frames = append(w.frames[:0], w.frames[cut:]...)
	}
	if key {
		if len(w.hashes) < keepHashes {
			w.hashes = append(w.hashes, hash)
		}
		w.lastKnown = w.book != nil && w.book.KnownPicture(hash)
		if w.lastKnown {
			w.set(true, ReasonPicture)
		}
	}
	w.judge()
	if w.lastReport < 0 {
		w.lastReport = pts
	}
	if pts-w.lastReport >= reportEvery {
		w.lastReport = pts
		if w.book != nil {
			w.book.Report(w.streamID, SlateReport{Waiting: w.waiting, Reason: w.reason, Still: w.still,
				Hashes: w.takeHashes(), Sig: w.sig})
		}
	}
}

// unwrap turns PTS into one continuous timeline: across the 33-bit wrap,
// and across jumps (a looped file starting over, an upstream switch), which
// continue one frame after the last timestamp.
func (w *Watcher) unwrap(pts int64) int64 {
	switch {
	case w.lastPTS < 0:
	case pts-w.lastPTS < -(1 << 32):
		w.wrap += 1 << 33
	case pts-w.lastPTS > 1<<32:
		w.wrap -= 1 << 33
	}
	u := pts + w.wrap + w.shift
	if w.lastPTS >= 0 && (u < w.lastU-90000 || u > w.lastU+10*90000) {
		w.shift += w.lastU + 3000 - u
		u = w.lastU + 3000
	}
	w.lastPTS, w.lastU = pts, u
	return u
}

// judge looks at the last window.
func (w *Watcher) judge() {
	if !w.havePic || len(w.frames) < 2 {
		return
	}
	first := w.frames[0]
	span := w.maxPTS - first.pts
	if span < StillWindow {
		return
	}
	var inter, n int
	for _, f := range w.frames {
		if !f.key {
			inter += f.size
			n++
		}
	}
	if n < stillFrames {
		return // intra-only or too few frames: can't tell
	}
	mp := float64(w.pic.width*w.pic.height) / 1e6
	if mp <= 0 {
		return
	}
	last := w.frames[len(w.frames)-1]
	secs := float64(span) / 90000
	w.sig = Signature{Codec: codecName(w.videoType), Width: w.pic.width, Height: w.pic.height,
		FPS: int(math.Round(w.fps())), Audio: w.audio,
		Kbps: int(float64(last.ts-first.ts) * 8 / secs / 1000)}
	w.still = float64(inter)/float64(n)/mp < stillPerMP
	if !w.still {
		w.stillFrom = -1
		if w.waiting && !w.lastKnown {
			w.set(false, "")
		}
		return
	}
	if w.stillFrom < 0 {
		w.stillFrom = first.pts
	}
	switch {
	case w.waiting:
	case w.book != nil && w.book.KnownSignature(w.sig):
		w.set(true, ReasonSignature)
	case w.maxPTS-w.stillFrom >= LongStill:
		w.set(true, ReasonStill)
	}
}

// fps is 90 kHz over the median gap between the window's sorted timestamps.
func (w *Watcher) fps() float64 {
	a := Analyzer{}
	for _, f := range w.frames {
		a.pts = append(a.pts, f.pts)
	}
	return a.frameRate()
}

func (w *Watcher) set(waiting bool, reason string) {
	if w.waiting == waiting {
		return
	}
	w.waiting, w.reason = waiting, reason
	if w.book != nil {
		w.book.Report(w.streamID, SlateReport{Waiting: waiting, Reason: reason, Still: w.still,
			Hashes: w.takeHashes(), Sig: w.sig})
	}
}

func (w *Watcher) takeHashes() []uint64 {
	if len(w.hashes) == 0 {
		return nil
	}
	h := append([]uint64(nil), w.hashes...)
	w.hashes = w.hashes[:0]
	return h
}

// keyframe reports whether an access unit is a keyframe and, if so, a hash
// of its coded picture: the slice data without the first bytes of each
// slice, whose header carries counters that change from loop to loop.
func keyframe(videoType byte, au []byte) (bool, uint64) {
	const skip = 16
	h := fnv.New64a()
	key := false
	switch videoType {
	case typeH264:
		for _, nal := range nalUnits(au) {
			if len(nal) == 0 {
				continue
			}
			t := nal[0] & 0x1f
			if t == 5 {
				key = true
			}
			if t >= 1 && t <= 5 && len(nal) > skip {
				_, _ = h.Write(nal[skip:])
			}
		}
	case typeHEVC:
		for _, nal := range nalUnits(au) {
			if len(nal) < 2 {
				continue
			}
			t := nal[0] >> 1 & 0x3f
			if t >= 16 && t <= 21 {
				key = true
			}
			if t <= 21 && len(nal) > skip {
				_, _ = h.Write(nal[skip:])
			}
		}
	case typeMPEG1Video, typeMPEG2Video:
		for _, u := range nalUnits(au) {
			if len(u) == 0 {
				continue
			}
			switch {
			case u[0] == 0x00 && len(u) >= 3:
				// Picture header: picture_coding_type 1 is an I picture.
				key = u[2]>>3&7 == 1
			case u[0] >= 0x01 && u[0] <= 0xaf && len(u) > 4:
				_, _ = h.Write(u[4:])
			}
		}
	}
	if !key {
		return false, 0
	}
	return true, h.Sum64()
}
