package secrets

import (
	"errors"
	"strings"
	"testing"
)

func TestSealOpen(t *testing.T) {
	b, err := New("correct horse battery staple")
	if err != nil {
		t.Fatal(err)
	}
	for _, in := range []string{"", "x", "http://example.test/get.php?username=u&password=p"} {
		s, err := b.Seal(in)
		if err != nil {
			t.Fatal(err)
		}
		if len(in) > 3 && strings.Contains(s, in) {
			t.Fatalf("sealed value leaks plaintext: %q", s)
		}
		got, err := b.Open(s)
		if err != nil || got != in {
			t.Fatalf("Open = %q, %v; want %q", got, err, in)
		}
	}
	a, _ := b.Seal("same")
	c, _ := b.Seal("same")
	if a == c {
		t.Error("two seals of the same value are identical; nonce not random")
	}
}

func TestWrongKeyAndNoKey(t *testing.T) {
	b1, _ := New("one")
	b2, _ := New("two")
	s, _ := b1.Seal("secret")
	if _, err := b2.Open(s); !errors.Is(err, ErrDecrypt) {
		t.Errorf("wrong key err = %v, want ErrDecrypt", err)
	}
	if _, err := b1.Open("garbage"); !errors.Is(err, ErrDecrypt) {
		t.Errorf("garbage err = %v", err)
	}
	none, _ := New("")
	if none.HasKey() {
		t.Error("empty secret should have no key")
	}
	if _, err := none.Seal("x"); !errors.Is(err, ErrNoKey) {
		t.Errorf("Seal without key err = %v", err)
	}
	if got, err := none.Open(""); got != "" || err != nil {
		t.Errorf("Open(\"\") = %q, %v", got, err)
	}
}

func TestMAC(t *testing.T) {
	b1, _ := New("one")
	b2, _ := New("two")
	again, _ := New("one")
	if b1.MAC("a", "b") != again.MAC("a", "b") {
		t.Error("MAC not deterministic")
	}
	if b1.MAC("a", "b") == b2.MAC("a", "b") {
		t.Error("MAC ignores key")
	}
	if b1.MAC("ab", "") == b1.MAC("a", "b") {
		t.Error("MAC parts are ambiguous")
	}
}
