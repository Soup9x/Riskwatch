package stream

import (
	"context"
	"errors"
	"fmt"
	"io"
	"strings"
	"sync"

	"github.com/Soup9x/Riskwatch/internal/events"
	"github.com/Soup9x/Riskwatch/internal/transcode"
)

// runTranscode feeds a transcoded relay: it reads the channel's original
// relay (as an internal viewer, so the upstream connection, failover and
// provider limits are shared with everyone watching the original) through
// FFmpeg. FFmpeg only ever sees MPEG-TS on stdin, never a URL. If FFmpeg
// exits while the original keeps playing it is restarted, up to three times
// in a failing streak.
func (r *relay) runTranscode(sources []Source) error {
	m := r.m
	p, ok := transcode.Get(r.preset)
	if !ok {
		return ErrUnknownPreset
	}
	failures := 0
	var lastErr error
	for {
		if r.ctx.Err() != nil {
			return ErrStopped
		}
		if failures >= 3 {
			m.publish(events.Event{Type: events.StreamFailed, Level: events.Error,
				Message: fmt.Sprintf("%s: transcoding (%s) failed", r.name, p.Label),
				Data:    map[string]any{"channel_id": r.channelID, "channel": r.name, "preset": r.preset, "error": errString(lastErr)}})
			return fmt.Errorf("%w: %w", ErrUnavailable, lastErr)
		}
		vw, err := m.join(r.ctx, relayKey{r.channelID, ""}, Viewer{Username: "transcoder", Output: "transcode"}, r)
		if err != nil {
			return err
		}
		sub, err := m.subscribe(r.ctx, vw)
		if err != nil {
			return err
		}
		m.mu.Lock()
		r.current = sub.r.current
		m.mu.Unlock()
		began := m.opt.Now()
		n, err := r.transcodeOnce(p, sub)
		sub.Close()
		if r.ctx.Err() != nil {
			return ErrStopped
		}
		lastErr = err
		if n > 0 && m.opt.Now().Sub(began) >= healthyAfter {
			failures = 0
		} else {
			failures++
		}
		m.log.Warn("transcoder ended; restarting", "channel_id", r.channelID, "preset", r.preset, "err", errString(err))
	}
}

// transcodeOnce runs one FFmpeg process until it, the original relay or this
// relay stops. It returns the bytes FFmpeg produced.
func (r *relay) transcodeOnce(p transcode.Preset, sub *Subscription) (int64, error) {
	m := r.m
	cmd := m.opt.Command(r.ctx, m.opt.FFmpeg.Path(), p.Args())
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return 0, err
	}
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return 0, err
	}
	stderr := &tailBuffer{max: 2048}
	cmd.Stderr = stderr
	if err := cmd.Start(); err != nil {
		return 0, fmt.Errorf("start ffmpeg: %w", err)
	}
	feedErr := make(chan error, 1)
	go func() {
		err := sub.Copy(r.ctx, feedWriter{stdin}, nil)
		_ = stdin.Close()
		feedErr <- err
	}()
	pp, perr := r.pump(stdout, 0, nil, nil)
	n := pp.n
	if cmd.Process != nil {
		_ = cmd.Process.Kill()
	}
	werr := cmd.Wait()
	ferr := <-feedErr

	// Explain the most useful cause: the original stream ending, else what
	// FFmpeg printed, else how it exited.
	switch {
	case ferr != nil && !errors.Is(ferr, errFeed) && !errors.Is(ferr, context.Canceled):
		return n, fmt.Errorf("original stream: %w", ferr)
	case stderr.String() != "":
		return n, fmt.Errorf("ffmpeg: %s", stderr.String())
	case werr != nil && perr != nil:
		return n, fmt.Errorf("ffmpeg: %w", werr)
	}
	return n, perr
}

// errFeed marks a failed write to FFmpeg's stdin: FFmpeg went away, which
// its own exit explains better.
var errFeed = errors.New("ffmpeg stopped reading")

type feedWriter struct{ w io.Writer }

func (f feedWriter) Write(p []byte) (int, error) {
	n, err := f.w.Write(p)
	if err != nil {
		err = fmt.Errorf("%w: %w", errFeed, err)
	}
	return n, err
}

// tailBuffer keeps the last max bytes written (FFmpeg's error output),
// trimmed to whole lines.
type tailBuffer struct {
	mu  sync.Mutex
	max int
	b   []byte
}

func (t *tailBuffer) Write(p []byte) (int, error) {
	t.mu.Lock()
	defer t.mu.Unlock()
	t.b = append(t.b, p...)
	if over := len(t.b) - t.max; over > 0 {
		t.b = t.b[over:]
	}
	return len(p), nil
}

func (t *tailBuffer) String() string {
	t.mu.Lock()
	defer t.mu.Unlock()
	s := strings.TrimSpace(string(t.b))
	if i := strings.LastIndex(s, "\n"); i >= 0 {
		s = strings.TrimSpace(s[i+1:])
	}
	if len(s) > 300 {
		s = s[:300]
	}
	return s
}
