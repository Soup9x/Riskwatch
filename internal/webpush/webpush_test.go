package webpush

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/hkdf"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"
)

// RFC 8291 Appendix A.
const (
	rfcPlain     = "When I grow up, I want to be a watermelon"
	rfcASPrivate = "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"
	rfcASPublic  = "BP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A8"
	rfcUAPrivate = "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"
	rfcUAPublic  = "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4"
	rfcAuth      = "BTBZMqHH6r4Tts7J_aSIgg"
	rfcSalt      = "DGv6ra1nlYgDCS1FRnbzlw"
	rfcMessage   = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
)

func mustDecode(t *testing.T, s string) []byte {
	t.Helper()
	b, err := decode(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

func TestEncryptRFC8291Example(t *testing.T) {
	as, err := ecdh.P256().NewPrivateKey(mustDecode(t, rfcASPrivate))
	if err != nil {
		t.Fatal(err)
	}
	if got := b64.EncodeToString(as.PublicKey().Bytes()); got != rfcASPublic {
		t.Fatalf("as public = %s", got)
	}
	sub := Subscription{Endpoint: "https://push.example.net/push/JzLQ3raZJfFBR0aqvOMsLrt54w4rJUsV", P256dh: rfcUAPublic, Auth: rfcAuth}
	out, err := encrypt(sub, []byte(rfcPlain), as, mustDecode(t, rfcSalt))
	if err != nil {
		t.Fatal(err)
	}
	if got := b64.EncodeToString(out); got != rfcMessage {
		t.Fatalf("message =\n%s\nwant\n%s", got, rfcMessage)
	}
	// And the browser's side reads it back.
	if got := decryptAsBrowser(t, out, rfcUAPrivate, rfcAuth); got != rfcPlain {
		t.Fatalf("decrypted %q", got)
	}
}

// decryptAsBrowser is the user agent's half of RFC 8291.
func decryptAsBrowser(t *testing.T, msg []byte, uaPrivate, auth string) string {
	t.Helper()
	ua, err := ecdh.P256().NewPrivateKey(mustDecode(t, uaPrivate))
	if err != nil {
		t.Fatal(err)
	}
	salt, idlen := msg[:16], int(msg[20])
	asPubRaw := msg[21 : 21+idlen]
	asPub, err := ecdh.P256().NewPublicKey(asPubRaw)
	if err != nil {
		t.Fatal(err)
	}
	shared, _ := ua.ECDH(asPub)
	prkKey, _ := hkdf.Extract(sha256.New, shared, mustDecode(t, auth))
	ikm, _ := hkdf.Expand(sha256.New, prkKey, "WebPush: info\x00"+string(ua.PublicKey().Bytes())+string(asPubRaw), 32)
	prk, _ := hkdf.Extract(sha256.New, ikm, salt)
	cek, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: aes128gcm\x00", 16)
	nonce, _ := hkdf.Expand(sha256.New, prk, "Content-Encoding: nonce\x00", 12)
	block, _ := aes.NewCipher(cek)
	gcm, _ := cipher.NewGCM(block)
	plain, err := gcm.Open(nil, nonce, msg[21+idlen:], nil)
	if err != nil {
		t.Fatal(err)
	}
	if plain[len(plain)-1] != 2 {
		t.Fatalf("no last-record delimiter")
	}
	return string(plain[:len(plain)-1])
}

func TestEncryptRoundTrip(t *testing.T) {
	sub := Subscription{Endpoint: "https://web.push.apple.com/abc", P256dh: rfcUAPublic, Auth: rfcAuth}
	out, err := Encrypt(sub, []byte(`{"title":"Lions kick off in 15 minutes"}`))
	if err != nil {
		t.Fatal(err)
	}
	if got := decryptAsBrowser(t, out, rfcUAPrivate, rfcAuth); got != `{"title":"Lions kick off in 15 minutes"}` {
		t.Fatalf("got %q", got)
	}
	if _, err := Encrypt(sub, make([]byte, MaxPayload+1)); err == nil {
		t.Fatal("oversized payload accepted")
	}
}

func TestValidate(t *testing.T) {
	ok := Subscription{Endpoint: "https://fcm.googleapis.com/fcm/send/x", P256dh: rfcUAPublic, Auth: rfcAuth}
	cases := []struct {
		name string
		sub  Subscription
		ok   bool
	}{
		{"valid", ok, true},
		{"padded base64", Subscription{ok.Endpoint, rfcUAPublic + "=", rfcAuth + "=="}, true},
		{"http endpoint", Subscription{"http://push.example/x", rfcUAPublic, rfcAuth}, false},
		{"no host", Subscription{"https:///x", rfcUAPublic, rfcAuth}, false},
		{"bad point", Subscription{ok.Endpoint, "BAAA", rfcAuth}, false},
		{"short auth", Subscription{ok.Endpoint, rfcUAPublic, "AAAA"}, false},
	}
	for _, tc := range cases {
		if err := tc.sub.Validate(); (err == nil) != tc.ok {
			t.Errorf("%s: err = %v", tc.name, err)
		}
	}
}

func TestVAPID(t *testing.T) {
	seed := []byte("0123456789abcdef0123456789abcdef")
	v, err := NewVAPID(seed, "https://example.com/riskwatch")
	if err != nil {
		t.Fatal(err)
	}
	again, _ := NewVAPID(seed, "x")
	if v.PublicKey() != again.PublicKey() {
		t.Fatal("key not stable for the same seed")
	}
	other, _ := NewVAPID([]byte("another seed, another key......"), "x")
	if other.PublicKey() == v.PublicKey() {
		t.Fatal("different seeds gave the same key")
	}
	if len(mustDecode(t, v.PublicKey())) != 65 {
		t.Fatal("public key is not an uncompressed point")
	}

	now := time.Unix(1_800_000_000, 0)
	h, err := v.authorization("https://web.push.apple.com/QGuQyavXutnMH/abc?x=1", now)
	if err != nil {
		t.Fatal(err)
	}
	tok, k, ok := strings.Cut(strings.TrimPrefix(h, "vapid t="), ", k=")
	if !ok || k != v.PublicKey() {
		t.Fatalf("header %q", h)
	}
	parts := strings.Split(tok, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt %q", tok)
	}
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	raw, _ := base64.RawURLEncoding.DecodeString(parts[1])
	if err := json.Unmarshal(raw, &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Aud != "https://web.push.apple.com" || claims.Sub != "https://example.com/riskwatch" || claims.Exp != now.Add(12*time.Hour).Unix() {
		t.Fatalf("claims %+v", claims)
	}
	// The signature verifies with the public key.
	sig, _ := base64.RawURLEncoding.DecodeString(parts[2])
	pub, err := ecdsa.ParseUncompressedPublicKey(elliptic.P256(), mustDecode(t, v.PublicKey()))
	if err != nil {
		t.Fatal(err)
	}
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if !ecdsa.Verify(pub, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("signature does not verify")
	}
}

func TestRequestHeaders(t *testing.T) {
	v, _ := NewVAPID([]byte("0123456789abcdef0123456789abcdef"), "https://example.com")
	sub := Subscription{Endpoint: "https://web.push.apple.com/abc", P256dh: rfcUAPublic, Auth: rfcAuth}
	req, err := v.Request(t.Context(), sub, []byte("hi"), Options{TTL: 15 * time.Minute, Urgency: "high", Topic: "r1"}, time.Now())
	if err != nil {
		t.Fatal(err)
	}
	want := map[string]string{"Content-Encoding": "aes128gcm", "TTL": "900", "Urgency": "high", "Topic": "r1"}
	for k, w := range want {
		if got := req.Header.Get(k); got != w {
			t.Errorf("%s = %q, want %q", k, got, w)
		}
	}
	if !strings.HasPrefix(req.Header.Get("Authorization"), "vapid t=") {
		t.Error("no VAPID authorization")
	}
}
