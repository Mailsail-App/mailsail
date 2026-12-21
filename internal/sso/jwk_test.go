package sso

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"encoding/base64"
	"testing"
)

func TestECKey(t *testing.T) {
	for _, tc := range []struct {
		crv   string
		curve elliptic.Curve
	}{{"P-256", elliptic.P256()}, {"P-384", elliptic.P384()}, {"P-521", elliptic.P521()}} {
		priv, err := ecdsa.GenerateKey(tc.curve, rand.Reader)
		if err != nil {
			t.Fatal(err)
		}
		raw, err := priv.PublicKey.Bytes()
		if err != nil {
			t.Fatal(err)
		}
		size := (len(raw) - 1) / 2
		enc := base64.RawURLEncoding.EncodeToString
		// Leading zero bytes may be left out; the key must still parse.
		x := raw[1 : 1+size]
		for len(x) > 1 && x[0] == 0 {
			x = x[1:]
		}
		k := jwk{Kty: "EC", Crv: tc.crv, X: enc(x), Y: enc(raw[1+size:])}
		pub, err := k.public()
		if err != nil {
			t.Fatalf("%s: %v", tc.crv, err)
		}
		if !pub.(*ecdsa.PublicKey).Equal(&priv.PublicKey) {
			t.Fatalf("%s: parsed a different key", tc.crv)
		}

		off := append([]byte(nil), raw[1+size:]...)
		off[len(off)-1] ^= 1
		if _, err := (jwk{Kty: "EC", Crv: tc.crv, X: k.X, Y: enc(off)}).public(); err == nil {
			t.Fatalf("%s: accepted a point off the curve", tc.crv)
		}
		long := append([]byte{1}, raw[1+size:]...)
		if _, err := (jwk{Kty: "EC", Crv: tc.crv, X: k.X, Y: enc(long)}).public(); err == nil {
			t.Fatalf("%s: accepted an over-long coordinate", tc.crv)
		}
	}
	if _, err := (jwk{Kty: "EC", Crv: "P-192"}).public(); err == nil {
		t.Fatal("accepted an unknown curve")
	}
}
