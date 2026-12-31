package secretbox

import (
	"bytes"
	"testing"
)

func key(b byte) []byte { return bytes.Repeat([]byte{b}, 32) }

func TestSealOpen(t *testing.T) {
	box, err := New(key(1))
	if err != nil {
		t.Fatal(err)
	}
	for _, plain := range [][]byte{nil, []byte("token"), bytes.Repeat([]byte("x"), 1<<20)} {
		ct, nonce, err := box.Seal(plain)
		if err != nil {
			t.Fatal(err)
		}
		if len(plain) > 0 && bytes.Contains(ct, plain) {
			t.Fatal("ciphertext contains the plaintext")
		}
		got, err := box.Open(ct, nonce)
		if err != nil || !bytes.Equal(got, plain) {
			t.Fatalf("round trip: %v", err)
		}
	}
	_, n1, _ := box.Seal([]byte("a"))
	_, n2, _ := box.Seal([]byte("a"))
	if bytes.Equal(n1, n2) {
		t.Fatal("nonce must not repeat")
	}
}

func TestOpenRejects(t *testing.T) {
	box, _ := New(key(1))
	other, _ := New(key(2))
	ct, nonce, err := box.Seal([]byte("token"))
	if err != nil {
		t.Fatal(err)
	}
	if _, err := other.Open(ct, nonce); err == nil {
		t.Fatal("wrong key must fail")
	}
	if _, err := box.Open(ct, nonce[:4]); err == nil {
		t.Fatal("short nonce must fail, not panic")
	}
	ct[0] ^= 1
	if _, err := box.Open(ct, nonce); err == nil {
		t.Fatal("tampered ciphertext must fail")
	}
}

func TestNewKeyLength(t *testing.T) {
	for _, n := range []int{0, 16, 31, 33} {
		if _, err := New(make([]byte, n)); err == nil {
			t.Fatalf("key of %d bytes accepted", n)
		}
	}
}
