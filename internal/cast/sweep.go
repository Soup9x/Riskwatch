package cast

import (
	"context"
	"net"
	"net/netip"
	"sync"
	"time"
)

// Finding TVs without mDNS: in Docker's default (bridged) network the
// server can't hear devices announce themselves, but it can still connect
// to them. So the home network next to the person casting (their address's
// /24) is checked for anything answering the Cast protocol on port 8009.
// Only private IPv4 networks are swept, one at a time, and only port 8009.

// SweepNet returns the /24 network to sweep around addr, or false when addr
// isn't a private IPv4 address (a phone on mobile data, loopback, IPv6).
func SweepNet(addr netip.Addr) (netip.Prefix, bool) {
	addr = addr.Unmap()
	if !addr.Is4() || !addr.IsPrivate() {
		return netip.Prefix{}, false
	}
	p, err := addr.Prefix(24)
	return p, err == nil
}

// Sweeper checks a network for Cast devices.
type Sweeper struct {
	CC *Chromecast
	// Name looks up a found device's name and model; nil skips it.
	Name func(ctx context.Context, host string) (string, string)
	// Connect is how long a connection attempt may take (default 400 ms:
	// a home network answers in a few ms, absent hosts never do).
	Connect time.Duration
	// Parallel bounds connection attempts at once (default 64).
	Parallel int
	// Dial is replaced by tests.
	Dial func(ctx context.Context, addr string) (net.Conn, error)
}

// Sweep returns the Cast devices answering in p (a /24 at most).
func (sw *Sweeper) Sweep(ctx context.Context, p netip.Prefix) []Found {
	if p.Bits() < 24 || !p.Addr().Is4() {
		return nil
	}
	connect := sw.Connect
	if connect <= 0 {
		connect = 400 * time.Millisecond
	}
	parallel := sw.Parallel
	if parallel <= 0 {
		parallel = 64
	}
	dial := sw.Dial
	if dial == nil {
		d := &net.Dialer{Timeout: connect}
		dial = func(ctx context.Context, addr string) (net.Conn, error) { return d.DialContext(ctx, "tcp", addr) }
	}
	var (
		mu    sync.Mutex
		found []Found
		wg    sync.WaitGroup
		slots = make(chan struct{}, parallel)
	)
	for a := p.Masked().Addr().Next(); p.Contains(a) && ctx.Err() == nil; a = a.Next() {
		if a.As4()[3] == 255 {
			break
		}
		slots <- struct{}{}
		wg.Add(1)
		go func(host string) {
			defer func() { <-slots; wg.Done() }()
			addr := hostPort(host, DefaultCastPort)
			cctx, cancel := context.WithTimeout(ctx, connect)
			c, err := dial(cctx, addr)
			cancel()
			if err != nil {
				return
			}
			_ = c.Close()
			// Something listens on 8009: only a Cast device answers its protocol.
			pctx, cancel := context.WithTimeout(ctx, 3*time.Second)
			defer cancel()
			if sw.CC.Probe(pctx, addr) != nil {
				return
			}
			f := Found{ID: addr, Host: host, Port: DefaultCastPort}
			if sw.Name != nil {
				f.Name, f.Model = sw.Name(pctx, host)
			}
			if f.Name == "" {
				f.Name = "TV at " + host
			}
			mu.Lock()
			found = append(found, f)
			mu.Unlock()
		}(a.String())
	}
	wg.Wait()
	return found
}
