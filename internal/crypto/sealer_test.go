package crypto

import (
	"bytes"
	"testing"
)

func testKey(b byte) []byte {
	key := make([]byte, 32)
	for i := range key {
		key[i] = b
	}
	return key
}

func newTestSealer(t *testing.T, key []byte) *Sealer {
	t.Helper()
	s, err := NewSealer(key)
	if err != nil {
		t.Fatalf("NewSealer: %v", err)
	}
	return s
}

func TestSealer_RoundTrip(t *testing.T) {
	s := newTestSealer(t, testKey(1))
	plain := []byte("glpat-secret-token")

	sealed, err := s.Seal(plain)
	if err != nil {
		t.Fatalf("Seal: %v", err)
	}
	if sealed[0] != 0x01 {
		t.Errorf("version byte = %#x, want 0x01", sealed[0])
	}
	if bytes.Contains(sealed, plain) {
		t.Error("sealed output contains the plaintext")
	}

	got, err := s.Open(sealed)
	if err != nil {
		t.Fatalf("Open: %v", err)
	}
	if !bytes.Equal(got, plain) {
		t.Errorf("Open = %q, want %q", got, plain)
	}
}

func TestSealer_NonceUnique(t *testing.T) {
	s := newTestSealer(t, testKey(1))
	plain := []byte("same input")

	a, err := s.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	b, err := s.Seal(plain)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(a, b) {
		t.Error("two seals of the same input are identical; nonce is not random")
	}
}

func TestSealer_TamperDetected(t *testing.T) {
	s := newTestSealer(t, testKey(1))
	sealed, err := s.Seal([]byte("payload"))
	if err != nil {
		t.Fatal(err)
	}
	sealed[len(sealed)-1] ^= 0xff

	if _, err := s.Open(sealed); err == nil {
		t.Error("Open of tampered data: want error, got nil")
	}
}

func TestSealer_WrongKey(t *testing.T) {
	sealed, err := newTestSealer(t, testKey(1)).Seal([]byte("payload"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := newTestSealer(t, testKey(2)).Open(sealed); err == nil {
		t.Error("Open with a different key: want error, got nil")
	}
}

func TestSealer_RejectsBadInput(t *testing.T) {
	s := newTestSealer(t, testKey(1))
	sealed, err := s.Seal([]byte("payload"))
	if err != nil {
		t.Fatal(err)
	}

	wrongVersion := append([]byte{0x02}, sealed[1:]...)
	cases := map[string][]byte{
		"wrong version byte": wrongVersion,
		"short input":        []byte{0x01, 0x00, 0x01},
		"empty input":        nil,
	}
	for name, in := range cases {
		if _, err := s.Open(in); err == nil {
			t.Errorf("%s: Open: want error, got nil", name)
		}
	}
}

func TestNewSealer_BadKeyLen(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33, 64} {
		if _, err := NewSealer(make([]byte, n)); err == nil {
			t.Errorf("NewSealer with %d-byte key: want error, got nil", n)
		}
	}
}
