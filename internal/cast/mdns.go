package cast

import (
	"context"
	"encoding/binary"
	"errors"
	"net"
	"strings"
	"time"
)

// Finding Cast devices on the network with mDNS (DNS-SD): one query for
// _googlecast._tcp.local sent from an ordinary UDP port, so devices answer
// straight back to it (RFC 6762 §6.7). It only reaches the LAN when the
// server shares the host's network (Docker's host networking); in a bridged
// container it finds nothing and TVs are added by address instead.

const castService = "_googlecast._tcp.local"

var mdnsGroup = &net.UDPAddr{IP: net.IPv4(224, 0, 0, 251), Port: 5353}

// Found is a Cast device found on the network.
type Found struct {
	ID    string // the device's id (TXT id=), else its address
	Name  string // friendly name (TXT fn=)
	Model string // model (TXT md=)
	Host  string
	Port  int
}

// mdnsQuery is a DNS query for the PTR records of castService.
func mdnsQuery() []byte {
	b := make([]byte, 12, 64)
	binary.BigEndian.PutUint16(b[4:], 1) // one question
	for _, l := range strings.Split(castService, ".") {
		b = append(b, byte(len(l))) //nolint:gosec // labels of a constant name, all short
		b = append(b, l...)
	}
	return append(b, 0, 0, 12, 0, 1) // PTR, IN
}

type dnsRecord struct {
	name  string
	typ   uint16
	data  []byte
	start int // offset of data in the message (for compressed names)
}

// readName decodes a possibly compressed DNS name at off, returning the name
// and the offset after it in the original position.
func readName(msg []byte, off int) (string, int, error) {
	var labels []string
	end := -1
	for jumps := 0; ; {
		if off >= len(msg) {
			return "", 0, errBadFrame
		}
		l := int(msg[off])
		switch {
		case l == 0:
			if end < 0 {
				end = off + 1
			}
			return strings.Join(labels, "."), end, nil
		case l&0xc0 == 0xc0:
			if off+1 >= len(msg) || jumps > 20 {
				return "", 0, errBadFrame
			}
			if end < 0 {
				end = off + 2
			}
			off = int(binary.BigEndian.Uint16(msg[off:]) & 0x3fff)
			jumps++
		default:
			if off+1+l > len(msg) {
				return "", 0, errBadFrame
			}
			labels = append(labels, string(msg[off+1:off+1+l]))
			off += 1 + l
		}
	}
}

// parseRecords returns every answer, authority and additional record.
func parseRecords(msg []byte) ([]dnsRecord, error) {
	if len(msg) < 12 {
		return nil, errBadFrame
	}
	qd := int(binary.BigEndian.Uint16(msg[4:]))
	rr := int(binary.BigEndian.Uint16(msg[6:])) + int(binary.BigEndian.Uint16(msg[8:])) + int(binary.BigEndian.Uint16(msg[10:]))
	off := 12
	for i := 0; i < qd; i++ {
		_, n, err := readName(msg, off)
		if err != nil {
			return nil, err
		}
		off = n + 4
	}
	var out []dnsRecord
	for i := 0; i < rr; i++ {
		name, n, err := readName(msg, off)
		if err != nil {
			return out, err
		}
		if n+10 > len(msg) {
			return out, errBadFrame
		}
		typ := binary.BigEndian.Uint16(msg[n:])
		l := int(binary.BigEndian.Uint16(msg[n+8:]))
		start := n + 10
		if start+l > len(msg) {
			return out, errBadFrame
		}
		out = append(out, dnsRecord{name: strings.ToLower(name), typ: typ, data: msg[start : start+l], start: start})
		off = start + l
	}
	return out, nil
}

// parseFound reads the Cast devices described in one mDNS answer.
func parseFound(msg []byte) []Found {
	recs, _ := parseRecords(msg)
	type srv struct {
		target string
		port   int
	}
	var instances []string
	srvs := map[string]srv{}
	txts := map[string]map[string]string{}
	addrs := map[string]string{}
	for _, r := range recs {
		switch r.typ {
		case 12: // PTR
			if r.name == castService {
				if inst, _, err := readName(msg, r.start); err == nil {
					instances = append(instances, strings.ToLower(inst))
				}
			}
		case 33: // SRV
			if len(r.data) > 6 {
				if t, _, err := readName(msg, r.start+6); err == nil {
					srvs[r.name] = srv{target: strings.ToLower(t), port: int(binary.BigEndian.Uint16(r.data[4:]))}
				}
			}
		case 16: // TXT
			kv := map[string]string{}
			for d := r.data; len(d) > 0; {
				l := int(d[0])
				if 1+l > len(d) {
					break
				}
				if k, v, ok := strings.Cut(string(d[1:1+l]), "="); ok {
					kv[strings.ToLower(k)] = v
				}
				d = d[1+l:]
			}
			txts[r.name] = kv
		case 1: // A
			if len(r.data) == 4 {
				addrs[r.name] = net.IP(r.data).String()
			}
		}
	}
	// Answers may carry SRV/TXT without the PTR; any SRV under the service
	// counts too.
	for name := range srvs {
		if strings.HasSuffix(name, "."+castService) {
			instances = append(instances, name)
		}
	}
	seen := map[string]bool{}
	var out []Found
	for _, inst := range instances {
		if seen[inst] {
			continue
		}
		seen[inst] = true
		s, ok := srvs[inst]
		host := addrs[s.target]
		if !ok || host == "" {
			continue
		}
		txt := txts[inst]
		f := Found{ID: txt["id"], Name: txt["fn"], Model: txt["md"], Host: host, Port: s.port}
		if f.Name == "" {
			f.Name = strings.TrimSuffix(inst, "."+castService)
		}
		out = append(out, f)
	}
	return out
}

// Discover asks the network for Cast devices and collects answers for wait.
func Discover(ctx context.Context, wait time.Duration) ([]Found, error) {
	c, err := net.ListenUDP("udp4", &net.UDPAddr{})
	if err != nil {
		return nil, err
	}
	defer func() { _ = c.Close() }()
	deadline := time.Now().Add(wait)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	q := mdnsQuery()
	if _, err := c.WriteToUDP(q, mdnsGroup); err != nil {
		return nil, err
	}
	byAddr := map[string]Found{}
	var order []string
	buf := make([]byte, 9000)
	half, resent := time.Now().Add(wait/2), false
	for {
		d := deadline
		if !resent && half.Before(d) {
			d = half
		}
		_ = c.SetReadDeadline(d)
		n, _, err := c.ReadFromUDP(buf)
		if err != nil {
			var ne net.Error
			if !errors.As(err, &ne) || !ne.Timeout() {
				return nil, err
			}
			if resent || !time.Now().Before(deadline) {
				break
			}
			_, _ = c.WriteToUDP(q, mdnsGroup) // a second ask for devices that missed the first
			resent = true
			continue
		}
		for _, f := range parseFound(buf[:n]) {
			k := hostPort(f.Host, f.Port)
			if _, ok := byAddr[k]; !ok {
				order = append(order, k)
			}
			byAddr[k] = f
		}
	}
	out := make([]Found, 0, len(order))
	for _, k := range order {
		out = append(out, byAddr[k])
	}
	return out, nil
}
