package cast

import (
	"bufio"
	"context"
	"crypto/tls"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"strconv"
	"time"
)

// The Cast v2 protocol, as far as the server needs it to play a URL on a
// Chromecast or Google TV: TLS to port 8009, each message a 4-byte length
// and a small protobuf (CastMessage) carrying a JSON payload. Riskwatch
// only ever launches Google's Default Media Receiver and gives it the
// cast's HLS URL; the TV then fetches the stream from Riskwatch itself.

// DefaultMediaReceiver is Google's own player app on every Cast device.
const DefaultMediaReceiver = "CC1AD845"

// DefaultCastPort is the port Cast devices listen on.
const DefaultCastPort = 8009

const (
	nsConnection = "urn:x-cast:com.google.cast.tp.connection"
	nsHeartbeat  = "urn:x-cast:com.google.cast.tp.heartbeat"
	nsReceiver   = "urn:x-cast:com.google.cast.receiver"
	nsMedia      = "urn:x-cast:com.google.cast.media"
	senderID     = "sender-riskwatch"
	receiverID   = "receiver-0"
	maxMessage   = 64 << 10
)

// Errors from the TV.
var (
	ErrLaunch    = errors.New("the TV did not start its media player")
	ErrLoad      = errors.New("the TV could not load the stream")
	ErrNoAnswer  = errors.New("the TV did not answer")
	errBadFrame  = errors.New("cast: malformed message")
	errTooLarge  = errors.New("cast: message too large")
	errNoPayload = errors.New("cast: message without a text payload")
)

// Media is what a TV is asked to play.
type Media struct {
	URL   string
	Title string
	// Image is an optional poster URL (it must be one the TV can fetch).
	Image string
}

// castMessage is the part of the protobuf CastMessage Riskwatch uses.
type castMessage struct {
	Source, Dest, Namespace, Payload string
}

func appendVarint(b []byte, v uint64) []byte { return binary.AppendUvarint(b, v) }

func appendString(b []byte, field uint64, s string) []byte {
	b = appendVarint(b, field<<3|2)
	b = appendVarint(b, uint64(len(s)))
	return append(b, s...)
}

// marshal encodes a CastMessage: protocol_version CASTV2_1_0 (0),
// source_id, destination_id, namespace, payload_type STRING (0) and
// payload_utf8.
func (m castMessage) marshal() []byte {
	b := []byte{0x08, 0x00}
	b = appendString(b, 2, m.Source)
	b = appendString(b, 3, m.Dest)
	b = appendString(b, 4, m.Namespace)
	b = append(b, 0x28, 0x00)
	return appendString(b, 6, m.Payload)
}

// unmarshalMessage decodes a CastMessage, skipping fields it doesn't use.
func unmarshalMessage(b []byte) (castMessage, error) {
	var m castMessage
	hasPayload := false
	for len(b) > 0 {
		key, n := binary.Uvarint(b)
		if n <= 0 {
			return m, errBadFrame
		}
		b = b[n:]
		field, wire := key>>3, key&7
		switch wire {
		case 0:
			_, n := binary.Uvarint(b)
			if n <= 0 {
				return m, errBadFrame
			}
			b = b[n:]
		case 2:
			l64, n := binary.Uvarint(b)
			if n <= 0 || l64 > maxMessage || int(l64) > len(b)-n { //nolint:gosec // l64 is at most maxMessage
				return m, errBadFrame
			}
			l := int(l64) //nolint:gosec // checked above
			v := string(b[n : n+l])
			b = b[n+l:]
			switch field {
			case 2:
				m.Source = v
			case 3:
				m.Dest = v
			case 4:
				m.Namespace = v
			case 6:
				m.Payload, hasPayload = v, true
			}
		default:
			return m, errBadFrame
		}
	}
	if !hasPayload {
		return m, errNoPayload
	}
	return m, nil
}

// castConn is one connection to a Cast device.
type castConn struct {
	c net.Conn
	r *bufio.Reader
}

func (c *castConn) send(dest, ns string, payload any) error {
	p, err := json.Marshal(payload)
	if err != nil {
		return err
	}
	body := castMessage{Source: senderID, Dest: dest, Namespace: ns, Payload: string(p)}.marshal()
	frame := binary.BigEndian.AppendUint32(make([]byte, 0, 4+len(body)), uint32(len(body))) //nolint:gosec // bounded by the payloads built here
	_, err = c.c.Write(append(frame, body...))
	return err
}

func (c *castConn) recv() (castMessage, error) {
	var head [4]byte
	if _, err := io.ReadFull(c.r, head[:]); err != nil {
		return castMessage{}, err
	}
	n := binary.BigEndian.Uint32(head[:])
	if n > maxMessage {
		return castMessage{}, errTooLarge
	}
	body := make([]byte, n)
	if _, err := io.ReadFull(c.r, body); err != nil {
		return castMessage{}, err
	}
	return unmarshalMessage(body)
}

// reply is the JSON of a message from the TV, as far as it is read here.
type reply struct {
	Type      string `json:"type"`
	RequestID int    `json:"requestId"`
	Reason    string `json:"reason"`
	Status    struct {
		Applications []struct {
			AppID       string `json:"appId"`
			SessionID   string `json:"sessionId"`
			TransportID string `json:"transportId"`
			DisplayName string `json:"displayName"`
		} `json:"applications"`
	} `json:"status"`
}

// mediaReply is a MEDIA_STATUS message.
type mediaReply struct {
	Type      string `json:"type"`
	RequestID int    `json:"requestId"`
	Status    []struct {
		MediaSessionID int `json:"mediaSessionId"`
		Media          *struct {
			ContentID string `json:"contentId"`
		} `json:"media"`
	} `json:"status"`
}

// wait reads messages until match accepts one, answering heartbeats.
func (c *castConn) wait(match func(m castMessage) (bool, error)) error {
	for {
		m, err := c.recv()
		if errors.Is(err, errNoPayload) {
			continue
		}
		if err != nil {
			var ne net.Error
			if errors.As(err, &ne) && ne.Timeout() {
				return ErrNoAnswer
			}
			return err
		}
		if m.Namespace == nsHeartbeat {
			var r reply
			if json.Unmarshal([]byte(m.Payload), &r) == nil && r.Type == "PING" {
				if err := c.send(m.Source, nsHeartbeat, map[string]string{"type": "PONG"}); err != nil {
					return err
				}
			}
			continue
		}
		ok, err := match(m)
		if err != nil || ok {
			return err
		}
	}
}

// Chromecast talks to Cast devices.
type Chromecast struct {
	// Timeout bounds one whole exchange (launching the player can take a
	// few seconds on a sleeping TV).
	Timeout time.Duration
	// Dial opens the TLS connection; tests replace it.
	Dial func(ctx context.Context, addr string) (net.Conn, error)
}

func (cc *Chromecast) dial(ctx context.Context, addr string) (*castConn, error) {
	timeout := cc.Timeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	dial := cc.Dial
	if dial == nil {
		dial = dialTLS
	}
	c, err := dial(ctx, addr)
	if err != nil {
		return nil, err
	}
	deadline := time.Now().Add(timeout)
	if d, ok := ctx.Deadline(); ok && d.Before(deadline) {
		deadline = d
	}
	_ = c.SetDeadline(deadline)
	conn := &castConn{c: c, r: bufio.NewReader(c)}
	if err := conn.send(receiverID, nsConnection, map[string]string{"type": "CONNECT"}); err != nil {
		_ = c.Close()
		return nil, err
	}
	return conn, nil
}

func dialTLS(ctx context.Context, addr string) (net.Conn, error) {
	d := tls.Dialer{
		NetDialer: &net.Dialer{Timeout: 5 * time.Second},
		// Cast devices present a certificate signed by Google's device CA,
		// not a name a client can check; the stream URL is the secret and
		// it is on the LAN either way.
		Config: &tls.Config{InsecureSkipVerify: true}, //nolint:gosec // Cast devices have no verifiable certificate
	}
	return d.DialContext(ctx, "tcp", addr)
}

// Play starts the Default Media Receiver on the TV at addr (host:port) and
// loads the media as a live HLS stream. The TV keeps playing after this
// returns: it fetches the stream itself.
func (cc *Chromecast) Play(ctx context.Context, addr string, m Media) error {
	c, err := cc.dial(ctx, addr)
	if err != nil {
		return err
	}
	defer func() { _ = c.c.Close() }()

	if err := c.send(receiverID, nsReceiver, map[string]any{"type": "LAUNCH", "appId": DefaultMediaReceiver, "requestId": 1}); err != nil {
		return err
	}
	var session, transport string
	err = c.wait(func(m castMessage) (bool, error) {
		if m.Namespace != nsReceiver {
			return false, nil
		}
		var r reply
		if json.Unmarshal([]byte(m.Payload), &r) != nil {
			return false, nil
		}
		switch r.Type {
		case "LAUNCH_ERROR":
			return false, fmt.Errorf("%w (%s)", ErrLaunch, r.Reason)
		case "RECEIVER_STATUS":
			for _, a := range r.Status.Applications {
				if a.AppID == DefaultMediaReceiver && a.TransportID != "" {
					session, transport = a.SessionID, a.TransportID
					return true, nil
				}
			}
		}
		return false, nil
	})
	if err != nil {
		return err
	}
	if err := c.send(transport, nsConnection, map[string]string{"type": "CONNECT"}); err != nil {
		return err
	}
	meta := map[string]any{"metadataType": 0, "title": m.Title}
	if m.Image != "" {
		meta["images"] = []map[string]string{{"url": m.Image}}
	}
	load := map[string]any{
		"type":        "LOAD",
		"requestId":   2,
		"sessionId":   session,
		"autoplay":    true,
		"currentTime": 0,
		"media": map[string]any{
			"contentId":        m.URL,
			"contentUrl":       m.URL,
			"contentType":      "application/x-mpegurl",
			"streamType":       "LIVE",
			"hlsSegmentFormat": "ts",
			"metadata":         meta,
		},
	}
	if err := c.send(transport, nsMedia, load); err != nil {
		return err
	}
	// Wait for the TV to take the URL, then just drop the connection: no
	// CLOSE, since a sender that says goodbye can make the receiver quit
	// when no other sender is connected.
	return c.wait(func(m castMessage) (bool, error) {
		if m.Namespace != nsMedia {
			return false, nil
		}
		var r struct {
			Type      string `json:"type"`
			RequestID int    `json:"requestId"`
		}
		if json.Unmarshal([]byte(m.Payload), &r) != nil {
			return false, nil
		}
		switch r.Type {
		case "LOAD_FAILED", "LOAD_CANCELLED", "INVALID_REQUEST", "ERROR":
			return false, ErrLoad
		case "MEDIA_STATUS":
			return r.RequestID == 2, nil
		}
		return false, nil
	})
}

// StopIfPlaying stops the Default Media Receiver on the TV at addr, but only
// while it plays url (or nothing): something else started on the TV since
// is left alone. It reports whether it stopped anything.
func (cc *Chromecast) StopIfPlaying(ctx context.Context, addr, url string) (bool, error) {
	c, err := cc.dial(ctx, addr)
	if err != nil {
		return false, err
	}
	defer func() { _ = c.c.Close() }()
	if err := c.send(receiverID, nsReceiver, map[string]any{"type": "GET_STATUS", "requestId": 1}); err != nil {
		return false, err
	}
	var session, transport string
	err = c.wait(func(m castMessage) (bool, error) {
		var r reply
		if m.Namespace != nsReceiver || json.Unmarshal([]byte(m.Payload), &r) != nil || r.Type != "RECEIVER_STATUS" {
			return false, nil
		}
		for _, a := range r.Status.Applications {
			if a.AppID == DefaultMediaReceiver {
				session, transport = a.SessionID, a.TransportID
			}
		}
		return true, nil
	})
	if err != nil || session == "" {
		return false, err
	}
	if transport != "" {
		if err := c.send(transport, nsConnection, map[string]string{"type": "CONNECT"}); err != nil {
			return false, err
		}
		if err := c.send(transport, nsMedia, map[string]any{"type": "GET_STATUS", "requestId": 2}); err != nil {
			return false, err
		}
		other := false
		err = c.wait(func(m castMessage) (bool, error) {
			var r mediaReply
			if m.Namespace != nsMedia || json.Unmarshal([]byte(m.Payload), &r) != nil || r.Type != "MEDIA_STATUS" {
				return false, nil
			}
			for _, st := range r.Status {
				if st.Media != nil && st.Media.ContentID != "" && st.Media.ContentID != url {
					other = true
				}
			}
			return true, nil
		})
		if err != nil {
			return false, err
		}
		if other {
			return false, nil
		}
	}
	if err := c.send(receiverID, nsReceiver, map[string]any{"type": "STOP", "sessionId": session, "requestId": 3}); err != nil {
		return false, err
	}
	return true, nil
}

// Probe checks that a Cast device answers at addr.
func (cc *Chromecast) Probe(ctx context.Context, addr string) error {
	c, err := cc.dial(ctx, addr)
	if err != nil {
		return err
	}
	defer func() { _ = c.c.Close() }()
	if err := c.send(receiverID, nsReceiver, map[string]any{"type": "GET_STATUS", "requestId": 1}); err != nil {
		return err
	}
	return c.wait(func(m castMessage) (bool, error) {
		var r reply
		return m.Namespace == nsReceiver && json.Unmarshal([]byte(m.Payload), &r) == nil && r.Type == "RECEIVER_STATUS", nil
	})
}

// hostPort joins a host and port, defaulting to the Cast port.
func hostPort(host string, port int) string {
	if port <= 0 {
		port = DefaultCastPort
	}
	return net.JoinHostPort(host, strconv.Itoa(port))
}
