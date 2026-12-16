package epg

import (
	"io"
	"sync"
	"time"
)

// stallReader reads r ahead in a goroutine. When the reader has to wait
// longer than wait for more input (a slow or stalled download), it calls
// onStall once for that wait, so the import commits and releases SQLite's
// write lock instead of holding it while the network is idle.
type stallReader struct {
	ch      chan chunk
	done    chan struct{}
	once    sync.Once
	wait    time.Duration
	onStall func() error

	cur []byte
	err error
}

type chunk struct {
	b   []byte
	err error
}

func newStallReader(r io.Reader, wait time.Duration, onStall func() error) *stallReader {
	s := &stallReader{ch: make(chan chunk, 4), done: make(chan struct{}), wait: wait, onStall: onStall}
	go s.pump(r)
	return s
}

func (s *stallReader) pump(r io.Reader) {
	for {
		buf := make([]byte, 64<<10)
		n, err := r.Read(buf)
		select {
		case s.ch <- chunk{buf[:n], err}:
		case <-s.done:
			return
		}
		if err != nil {
			return
		}
	}
}

func (s *stallReader) Read(p []byte) (int, error) {
	for len(s.cur) == 0 {
		if s.err != nil {
			return 0, s.err
		}
		var c chunk
		select {
		case c = <-s.ch:
		default:
			t := time.NewTimer(s.wait)
			select {
			case c = <-s.ch:
				t.Stop()
			case <-t.C:
				if err := s.onStall(); err != nil {
					return 0, err
				}
				c = <-s.ch
			}
		}
		s.cur, s.err = c.b, c.err
	}
	n := copy(p, s.cur)
	s.cur = s.cur[n:]
	return n, nil
}

// close stops the read-ahead goroutine. The caller still closes the
// underlying body, which unblocks a Read in progress.
func (s *stallReader) close() { s.once.Do(func() { close(s.done) }) }
