// Package webpush sends Web Push messages (RFC 8030) to browsers and
// home-screen web apps, including Safari on iPhone and iPad. Payloads are
// encrypted for the subscribing browser (RFC 8291, aes128gcm) and requests
// are signed with a VAPID key (RFC 8292). Only the standard library is used.
package webpush

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strconv"
	"time"
)

// MaxPayload is the largest plaintext Encrypt accepts. Push services take
// 4096 bytes of encrypted body; the header and tag take 103 of them.
const MaxPayload = 3800

// recordSize is the aes128gcm record size: one record holds the payload.
const recordSize = 4096

// Subscription is what a browser's PushManager.subscribe returns: where to
// send, and the browser's public key and auth secret (base64url).
type Subscription struct {
	Endpoint string
	P256dh   string
	Auth     string
}

// ErrInvalid is returned for a subscription whose keys can't be used.
var ErrInvalid = errors.New("invalid push subscription")

// Validate checks that the endpoint is an https URL and the keys decode to a
// P-256 point and a 16-byte secret.
func (s Subscription) Validate() error {
	u, err := url.Parse(s.Endpoint)
	if err != nil || u.Scheme != "https" || u.Host == "" {
		return fmt.Errorf("%w: endpoint must be an https URL", ErrInvalid)
	}
	if _, _, err := s.keys(); err != nil {
		return err
	}
	return nil
}

func (s Subscription) keys() (*ecdh.PublicKey, []byte, error) {
	raw, err := decode(s.P256dh)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: p256dh is not base64url", ErrInvalid)
	}
	pub, err := ecdh.P256().NewPublicKey(raw)
	if err != nil {
		return nil, nil, fmt.Errorf("%w: p256dh is not a P-256 public key", ErrInvalid)
	}
	auth, err := decode(s.Auth)
	if err != nil || len(auth) != 16 {
		return nil, nil, fmt.Errorf("%w: auth must be 16 bytes of base64url", ErrInvalid)
	}
	return pub, auth, nil
}

// decode reads base64url with or without padding (browsers differ).
func decode(s string) ([]byte, error) {
	if b, err := base64.RawURLEncoding.DecodeString(s); err == nil {
		return b, nil
	}
	return base64.URLEncoding.DecodeString(s)
}

var b64 = base64.RawURLEncoding

// Encrypt encrypts payload for the subscription (RFC 8291, aes128gcm).
func Encrypt(sub Subscription, payload []byte) ([]byte, error) {
	as, err := ecdh.P256().GenerateKey(rand.Reader)
	if err != nil {
		return nil, err
	}
	salt := make([]byte, 16)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	return encrypt(sub, payload, as, salt)
}

// encrypt is Encrypt with the server's one-time key and salt given (tests
// use RFC 8291's example values).
func encrypt(sub Subscription, payload []byte, as *ecdh.PrivateKey, salt []byte) ([]byte, error) {
	if len(payload) > MaxPayload {
		return nil, fmt.Errorf("push payload is %d bytes, more than %d", len(payload), MaxPayload)
	}
	ua, auth, err := sub.keys()
	if err != nil {
		return nil, err
	}
	shared, err := as.ECDH(ua)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalid, err)
	}
	asPub := as.PublicKey().Bytes()
	prkKey, err := hkdf.Extract(sha256.New, shared, auth)
	if err != nil {
		return nil, err
	}
	keyInfo := "WebPush: info\x00" + string(ua.Bytes()) + string(asPub)
	ikm, err := hkdf.Expand(sha256.New, prkKey, keyInfo, 32)
	if err != nil {
		return nil, err
	}
	prk, err := hkdf.Extract(sha256.New, ikm, salt)
	if err != nil {
		return nil, err
	}
	cek, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	if err != nil {
		return nil, err
	}
	nonce, err := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(cek)
	if err != nil {
		return nil, err
	}
	gcm, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	var out bytes.Buffer
	out.Write(salt)
	_ = binary.Write(&out, binary.BigEndian, uint32(recordSize))
	out.WriteByte(65) // key id length: an uncompressed P-256 point
	out.Write(asPub)
	// One record: the payload, then the last-record delimiter 0x02.
	plain := append(append(make([]byte, 0, len(payload)+1), payload...), 2)
	out.Write(gcm.Seal(nil, nonce, plain, nil))
	return out.Bytes(), nil
}

// VAPID identifies this server to push services (RFC 8292).
type VAPID struct {
	key     *ecdsa.PrivateKey
	public  string
	subject string
}

// NewVAPID derives a stable P-256 key from seed, so the key survives
// restarts without being stored: browsers subscribed with it keep working
// as long as the seed (derived from RISKWATCH_SECRET_KEY) stays the same.
// subject is a mailto: or https: contact URL for push services.
func NewVAPID(seed []byte, subject string) (*VAPID, error) {
	if len(seed) < 16 {
		return nil, errors.New("webpush: seed too short")
	}
	for i := range 16 {
		h := sha256.Sum256(append([]byte(fmt.Sprintf("riskwatch/webpush/vapid/%d\x00", i)), seed...))
		key, err := ecdsa.ParseRawPrivateKey(elliptic.P256(), h[:])
		if err != nil {
			continue // not a valid scalar (vanishingly rare): try the next
		}
		pub, err := key.PublicKey.Bytes()
		if err != nil {
			return nil, err
		}
		return &VAPID{key: key, public: b64.EncodeToString(pub), subject: subject}, nil
	}
	return nil, errors.New("webpush: no usable key")
}

// PublicKey is the application server key browsers subscribe with (base64url).
func (v *VAPID) PublicKey() string { return v.public }

// authorization returns the VAPID Authorization header for endpoint.
func (v *VAPID) authorization(endpoint string, now time.Time) (string, error) {
	u, err := url.Parse(endpoint)
	if err != nil {
		return "", err
	}
	header := b64.EncodeToString([]byte(`{"typ":"JWT","alg":"ES256"}`))
	claims, err := json.Marshal(map[string]any{
		"aud": u.Scheme + "://" + u.Host,
		"exp": now.Add(12 * time.Hour).Unix(),
		"sub": v.subject,
	})
	if err != nil {
		return "", err
	}
	signing := header + "." + b64.EncodeToString(claims)
	digest := sha256.Sum256([]byte(signing))
	r, s, err := ecdsa.Sign(rand.Reader, v.key, digest[:])
	if err != nil {
		return "", err
	}
	sig := make([]byte, 64)
	r.FillBytes(sig[:32])
	s.FillBytes(sig[32:])
	return "vapid t=" + signing + "." + b64.EncodeToString(sig) + ", k=" + v.public, nil
}

// Options for one message.
type Options struct {
	// TTL is how long the push service keeps the message for an offline
	// device. Default 1 hour.
	TTL time.Duration
	// Urgency: very-low, low, normal or high. Default normal.
	Urgency string
	// Topic replaces an undelivered message with the same topic (at most 32
	// base64url characters).
	Topic string
}

// Request builds the POST that delivers payload to sub.
func (v *VAPID) Request(ctx context.Context, sub Subscription, payload []byte, o Options, now time.Time) (*http.Request, error) {
	body, err := Encrypt(sub, payload)
	if err != nil {
		return nil, err
	}
	auth, err := v.authorization(sub.Endpoint, now)
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, sub.Endpoint, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	ttl := o.TTL
	if ttl <= 0 {
		ttl = time.Hour
	}
	urgency := o.Urgency
	if urgency == "" {
		urgency = "normal"
	}
	req.Header.Set("Authorization", auth)
	req.Header.Set("Content-Encoding", "aes128gcm")
	req.Header.Set("Content-Type", "application/octet-stream")
	req.Header.Set("TTL", strconv.Itoa(int(ttl/time.Second)))
	req.Header.Set("Urgency", urgency)
	if o.Topic != "" {
		req.Header.Set("Topic", o.Topic)
	}
	return req, nil
}

// Gone reports whether a push service's status means the subscription no
// longer exists (the user turned notifications off or removed the app).
func Gone(status int) bool { return status == http.StatusNotFound || status == http.StatusGone }
