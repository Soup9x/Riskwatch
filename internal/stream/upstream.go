package stream

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/Soup9x/Riskwatch/internal/fetch"
)

// NewClient returns the HTTP client used for upstream streams: quick to give
// up on a dead server, but with no overall timeout (streams are endless).
func NewClient() *http.Client {
	return &http.Client{
		Transport: &http.Transport{
			Proxy:                 http.ProxyFromEnvironment,
			DialContext:           (&net.Dialer{Timeout: 10 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
			TLSHandshakeTimeout:   10 * time.Second,
			ResponseHeaderTimeout: 15 * time.Second,
			MaxIdleConnsPerHost:   4,
			IdleConnTimeout:       60 * time.Second,
		},
		CheckRedirect: func(_ *http.Request, via []*http.Request) error {
			if len(via) >= 5 {
				return errors.New("too many redirects")
			}
			return nil
		},
	}
}

// get issues a GET and returns the response of a 2xx answer. Errors never
// contain the URL.
func get(ctx context.Context, c *http.Client, rawURL, ua string) (*http.Response, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, errors.New("invalid stream URL")
	}
	if ua == "" {
		ua = fetch.DefaultUserAgent
	}
	req.Header.Set("User-Agent", ua)
	req.Header.Set("Accept", "*/*")
	resp, err := c.Do(req)
	if err != nil {
		return nil, fetch.Redact(err)
	}
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64*1024))
		_ = resp.Body.Close()
		return nil, &fetch.StatusError{Code: resp.StatusCode}
	}
	return resp, nil
}

// openUpstream connects to a source. HLS playlists are turned into a
// continuous MPEG-TS byte stream by fetching their segments in order.
func (m *Manager) openUpstream(ctx context.Context, src Source) (io.ReadCloser, error) {
	resp, err := get(ctx, m.opt.HTTP, src.URL, src.UserAgent)
	if err != nil {
		return nil, err
	}
	if isPlaylist(resp) {
		return newHLSReader(ctx, m.opt.HTTP, src.UserAgent, resp)
	}
	return resp.Body, nil
}

func isPlaylist(resp *http.Response) bool {
	ct := strings.ToLower(resp.Header.Get("Content-Type"))
	if strings.Contains(ct, "mpegurl") {
		return true
	}
	return strings.HasSuffix(strings.ToLower(resp.Request.URL.Path), ".m3u8") && !strings.Contains(ct, "video/")
}

// maxPlaylist bounds a playlist download.
const maxPlaylist = 1 << 20

// ErrUnsupportedHLS is returned for encrypted or fMP4 HLS, which can't be
// passed through as plain MPEG-TS.
var ErrUnsupportedHLS = errors.New("unsupported HLS stream (encrypted or fMP4); a transcoding preset is needed")

type segment struct {
	seq int64
	uri *url.URL
}

type mediaPlaylist struct {
	target   time.Duration
	segments []segment
	ended    bool
}

// parsePlaylist reads an HLS playlist. For a master playlist it returns the
// URI of the highest-bandwidth variant instead, preferring variants whose
// audio is in the same stream: a variant that takes its sound from a
// separate audio playlist (#EXT-X-MEDIA TYPE=AUDIO with a URI) would play
// silently, since the proxy relays one playlist.
func parsePlaylist(r io.Reader, base *url.URL) (*mediaPlaylist, *url.URL, error) {
	sc := bufio.NewScanner(io.LimitReader(r, maxPlaylist))
	sc.Buffer(make([]byte, 64*1024), 64*1024)
	var (
		pl                = &mediaPlaylist{target: 6 * time.Second}
		seq               int64
		sawHeader, inf    bool
		variant           *url.URL
		bestBW, pendingBW int64
		pendingVariant    bool
		// audio groups whose tracks are separate playlists
		separateAudio            = map[string]bool{}
		pendingAudio, bestSepAud bool
		pendingGroup             string
	)
	for sc.Scan() {
		line := strings.TrimSpace(sc.Text())
		if line == "" {
			continue
		}
		if !sawHeader {
			if !strings.HasPrefix(line, "#EXTM3U") {
				return nil, nil, errors.New("not an HLS playlist")
			}
			sawHeader = true
			continue
		}
		switch {
		case strings.HasPrefix(line, "#EXT-X-MEDIA:"):
			if attr(line, "TYPE") == "AUDIO" && attr(line, "URI") != "" {
				separateAudio[attr(line, "GROUP-ID")] = true
			}
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF:"):
			pendingVariant = true
			pendingBW, _ = strconv.ParseInt(attr(line, "BANDWIDTH"), 10, 64)
			pendingGroup = attr(line, "AUDIO")
		case strings.HasPrefix(line, "#EXT-X-TARGETDURATION:"):
			if n, err := strconv.Atoi(strings.TrimPrefix(line, "#EXT-X-TARGETDURATION:")); err == nil && n > 0 {
				pl.target = time.Duration(n) * time.Second
			}
		case strings.HasPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"):
			seq, _ = strconv.ParseInt(strings.TrimPrefix(line, "#EXT-X-MEDIA-SEQUENCE:"), 10, 64)
		case strings.HasPrefix(line, "#EXT-X-KEY:"):
			if m := attr(line, "METHOD"); m != "" && m != "NONE" {
				return nil, nil, ErrUnsupportedHLS
			}
		case strings.HasPrefix(line, "#EXT-X-MAP:"):
			return nil, nil, ErrUnsupportedHLS
		case strings.HasPrefix(line, "#EXT-X-ENDLIST"):
			pl.ended = true
		case strings.HasPrefix(line, "#EXTINF"):
			inf = true
		case strings.HasPrefix(line, "#"):
		default:
			u, err := base.Parse(line)
			if err != nil {
				continue
			}
			if pendingVariant {
				pendingAudio = pendingGroup != "" && separateAudio[pendingGroup]
				better := variant == nil || (bestSepAud && !pendingAudio) || (bestSepAud == pendingAudio && pendingBW > bestBW)
				if better {
					variant, bestBW, bestSepAud = u, pendingBW, pendingAudio
				}
				pendingVariant = false
				continue
			}
			if inf {
				pl.segments = append(pl.segments, segment{seq: seq, uri: u})
				seq++
				inf = false
			}
		}
	}
	if err := sc.Err(); err != nil {
		return nil, nil, err
	}
	if !sawHeader {
		return nil, nil, errors.New("empty HLS playlist")
	}
	if variant != nil {
		return nil, variant, nil
	}
	return pl, nil, nil
}

// attr reads an attribute from an HLS tag line.
func attr(line, name string) string {
	i := strings.Index(line, ":")
	if i < 0 {
		return ""
	}
	rest := line[i+1:]
	for rest != "" {
		eq := strings.IndexByte(rest, '=')
		if eq < 0 {
			return ""
		}
		key := strings.TrimSpace(rest[:eq])
		rest = rest[eq+1:]
		var val string
		if strings.HasPrefix(rest, `"`) {
			end := strings.IndexByte(rest[1:], '"')
			if end < 0 {
				return ""
			}
			val, rest = rest[1:end+1], rest[end+2:]
		} else {
			end := strings.IndexByte(rest, ',')
			if end < 0 {
				val, rest = rest, ""
			} else {
				val, rest = rest[:end], rest[end:]
			}
		}
		rest = strings.TrimPrefix(rest, ",")
		if key == name {
			return val
		}
	}
	return ""
}

// liveEdge is how many segments from the end of a live playlist we start at.
const liveEdge = 3

// hlsReader concatenates the segments of a live HLS media playlist.
type hlsReader struct {
	ctx      context.Context
	cancel   context.CancelFunc
	client   *http.Client
	ua       string
	playlist *url.URL
	queue    []segment
	lastSeq  int64
	target   time.Duration
	ended    bool
	reloaded time.Time
	idleFrom time.Time
	cur      io.ReadCloser
}

func newHLSReader(ctx context.Context, c *http.Client, ua string, resp *http.Response) (io.ReadCloser, error) {
	ctx, cancel := context.WithCancel(ctx)
	h := &hlsReader{ctx: ctx, cancel: cancel, client: c, ua: ua, playlist: resp.Request.URL, lastSeq: -1}
	pl, variant, err := parsePlaylist(resp.Body, resp.Request.URL)
	_ = resp.Body.Close()
	if err == nil && variant != nil {
		h.playlist = variant
		pl, err = h.fetchPlaylist()
	}
	if err != nil {
		cancel()
		return nil, err
	}
	segs := pl.segments
	if !pl.ended && len(segs) > liveEdge {
		segs = segs[len(segs)-liveEdge:]
	}
	h.accept(pl, segs)
	return h, nil
}

func (h *hlsReader) fetchPlaylist() (*mediaPlaylist, error) {
	resp, err := get(h.ctx, h.client, h.playlist.String(), h.ua)
	if err != nil {
		return nil, err
	}
	defer func() { _ = resp.Body.Close() }()
	pl, variant, err := parsePlaylist(resp.Body, resp.Request.URL)
	if err != nil {
		return nil, err
	}
	if variant != nil {
		return nil, errors.New("nested HLS master playlists are not supported")
	}
	return pl, nil
}

func (h *hlsReader) accept(pl *mediaPlaylist, segs []segment) {
	h.target, h.ended, h.reloaded = pl.target, pl.ended, time.Now()
	for _, s := range segs {
		if s.seq > h.lastSeq {
			h.queue = append(h.queue, s)
			h.lastSeq = s.seq
		}
	}
}

func (h *hlsReader) Read(p []byte) (int, error) {
	for {
		if err := h.ctx.Err(); err != nil {
			if h.cur != nil {
				_ = h.cur.Close()
				h.cur = nil
			}
			return 0, err
		}
		if h.cur != nil {
			n, err := h.cur.Read(p)
			if errors.Is(err, io.EOF) {
				_ = h.cur.Close()
				h.cur = nil
				err = nil
			}
			if n > 0 || err != nil {
				return n, err
			}
			continue
		}
		if len(h.queue) > 0 {
			seg := h.queue[0]
			h.queue = h.queue[1:]
			resp, err := get(h.ctx, h.client, seg.uri.String(), h.ua) //nolint:bodyclose // closed when the segment is done or on Close
			if err != nil {
				return 0, fmt.Errorf("HLS segment: %w", err)
			}
			h.cur, h.idleFrom = resp.Body, time.Time{}
			continue
		}
		if h.ended {
			return 0, io.EOF
		}
		if err := h.reload(); err != nil {
			return 0, err
		}
	}
}

// reload waits half a target duration since the last load, then fetches
// the playlist again. A playlist that stops growing is an error.
func (h *hlsReader) reload() error {
	wait := time.Until(h.reloaded.Add(max(h.target/2, 500*time.Millisecond)))
	if wait > 0 {
		t := time.NewTimer(wait)
		select {
		case <-t.C:
		case <-h.ctx.Done():
			t.Stop()
			return h.ctx.Err()
		}
	}
	pl, err := h.fetchPlaylist()
	if err != nil {
		return fmt.Errorf("HLS playlist: %w", err)
	}
	before := len(h.queue)
	h.accept(pl, pl.segments)
	if len(h.queue) == before {
		if h.idleFrom.IsZero() {
			h.idleFrom = time.Now()
		} else if time.Since(h.idleFrom) > 3*h.target {
			return errors.New("HLS playlist stopped updating")
		}
	}
	return nil
}

// Close may be called from another goroutine (stall or stop) while Read is
// blocked: cancelling the context aborts the in-flight request, and Read
// closes the current segment.
func (h *hlsReader) Close() error {
	h.cancel()
	return nil
}
