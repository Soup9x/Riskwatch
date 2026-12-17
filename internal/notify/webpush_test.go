package notify

import (
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/Soup9x/Riskwatch/internal/events"
)

// browser is a fake push subscriber: it holds the keys a browser would.
type browser struct {
	key  *ecdh.PrivateKey
	auth []byte
}

func newBrowser(t *testing.T) browser {
	t.Helper()
	k, err := ecdh.P256().GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	return browser{key: k, auth: []byte("0123456789abcdef")}
}

func (b browser) p256dh() string {
	return base64.RawURLEncoding.EncodeToString(b.key.PublicKey().Bytes())
}
func (b browser) authKey() string { return base64.RawURLEncoding.EncodeToString(b.auth) }

// open decrypts an aes128gcm push body (RFC 8291) as the browser.
func (b browser) open(t *testing.T, msg []byte) pushPayload {
	t.Helper()
	salt, idlen := msg[:16], int(msg[20])
	asRaw := msg[21 : 21+idlen]
	as, err := ecdh.P256().NewPublicKey(asRaw)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := b.key.ECDH(as)
	prkKey, _ := hkdf.Extract(sha256.New, shared, b.auth)
	ikm, _ := hkdf.Expand(sha256.New, prkKey, "WebPush: info\x00"+string(b.key.PublicKey().Bytes())+string(asRaw), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, msg[21+idlen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	var p pushPayload
	if err := json.Unmarshal(plain[:len(plain)-1], &p); err != nil {
		t.Fatal(err)
	}
	return p
}

func TestWebPushDelivery(t *testing.T) {
	s := newService(t, nil)
	if s.PushKey() == "" {
		t.Fatal("no push key with a secret key set")
	}
	b := newBrowser(t)
	got := make(chan *http.Request, 4)
	bodies := make(chan []byte, 4)
	var status atomic.Int32
	status.Store(http.StatusCreated)
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, _ := io.ReadAll(r.Body)
		got <- r
		bodies <- body
		w.WriteHeader(int(status.Load()))
	}))
	defer srv.Close()
	s.client = srv.Client()
	ctx := context.Background()

	// Invalid subscriptions are refused.
	if _, err := s.Store.Create(ctx, Input{Name: ptr("Phone"), Kind: ptr(KindWebPush), Endpoint: ptr("http://push.example/x"),
		P256dh: ptr(b.p256dh()), Auth: ptr(b.authKey())}); err == nil {
		t.Fatal("http endpoint accepted")
	}
	d, err := s.Store.Create(ctx, Input{Name: ptr("Nolan's iPhone"), Kind: ptr(KindWebPush), Endpoint: ptr(srv.URL + "/push/SECRET-TOKEN"),
		P256dh: ptr(b.p256dh()), Auth: ptr(b.authKey()), Topics: ptr([]string{"stream.started"})})
	if err != nil {
		t.Fatal(err)
	}
	if d.Target != strings.TrimPrefix(srv.URL, "https://") {
		t.Fatalf("target %q", d.Target)
	}

	s.route(events.Event{Type: "stream.started", Level: events.Info, Message: "alice started Lions vs Bears", Time: time.Now(),
		Data: map[string]any{"url": "https://rw.example/watch/5"}})
	var r *http.Request
	select {
	case r = <-got:
	case <-time.After(5 * time.Second):
		t.Fatal("no push sent")
	}
	if r.Header.Get("Content-Encoding") != "aes128gcm" || !strings.HasPrefix(r.Header.Get("Authorization"), "vapid t=") ||
		!strings.HasSuffix(r.Header.Get("Authorization"), "k="+s.PushKey()) || r.Header.Get("Urgency") != "high" {
		t.Fatalf("headers %v", r.Header)
	}
	p := b.open(t, <-bodies)
	if p.Body != "alice started Lions vs Bears" || p.URL != "https://rw.example/watch/5" || p.Tag != "stream.started" || p.Title == "" {
		t.Fatalf("payload %+v", p)
	}

	// A subscription the push service says is gone turns the destination off.
	status.Store(http.StatusGone)
	err = s.Test(ctx, d.ID, "admin")
	if err == nil || strings.Contains(err.Error(), "SECRET-TOKEN") {
		t.Fatalf("err = %v", err)
	}
	<-got
	deadline := time.Now().Add(5 * time.Second)
	for {
		cur, _ := s.Store.Get(ctx, d.ID)
		if !cur.Enabled {
			if !strings.Contains(cur.LastError, "turned notifications off") {
				t.Fatalf("last_error %q", cur.LastError)
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("gone subscription still enabled")
		}
		time.Sleep(10 * time.Millisecond)
	}
}
