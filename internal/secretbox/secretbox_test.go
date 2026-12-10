package secretbox

import (
	"bytes"
	"errors"
	"testing"
)

func TestSealOpen(t *testing.T) {
	key := bytes.Repeat([]byte{7}, 32)
	box, err := New(key)
	if err != nil {
		t.Fatal(err)
	}
	secret := []byte("JBSWY3DPEHPK3PXP")
	sealed, err := box.Seal(secret, "totp:user-1")
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Contains(sealed, secret) {
		t.Fatal("ciphertext contains the plaintext")
	}
	again, _ := box.Seal(secret, "totp:user-1")
	if bytes.Equal(sealed, again) {
		t.Fatal("two seals of the same value are identical (nonce reuse)")
	}
	plain, err := box.Open(sealed, "totp:user-1")
	if err != nil || !bytes.Equal(plain, secret) {
		t.Fatalf("Open = %q, %v", plain, err)
	}

	// Wrong purpose, wrong key, tampering and truncation all fail closed.
	if _, err := box.Open(sealed, "totp:user-2"); !errors.Is(err, ErrOpen) {
		t.Errorf("wrong purpose: %v", err)
	}
	other, _ := New(bytes.Repeat([]byte{8}, 32))
	if _, err := other.Open(sealed, "totp:user-1"); !errors.Is(err, ErrOpen) {
		t.Errorf("wrong key: %v", err)
	}
	tampered := bytes.Clone(sealed)
	tampered[len(tampered)-1] ^= 1
	if _, err := box.Open(tampered, "totp:user-1"); !errors.Is(err, ErrOpen) {
		t.Errorf("tampered: %v", err)
	}
	if _, err := box.Open(sealed[:5], "totp:user-1"); !errors.Is(err, ErrOpen) {
		t.Errorf("truncated: %v", err)
	}
	if _, err := New([]byte("short")); err == nil {
		t.Error("New accepted a short key")
	}
}
