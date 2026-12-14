package push

import (
	"crypto/ecdh"
	"crypto/ecdsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"math/big"
	"strings"
	"testing"
	"time"
)

func b64(t *testing.T, s string) []byte {
	t.Helper()
	b, err := base64.RawURLEncoding.DecodeString(s)
	if err != nil {
		t.Fatal(err)
	}
	return b
}

// The example in RFC 8291, appendix A.
func TestEncryptWebPushRFC8291(t *testing.T) {
	plain := []byte("When I grow up, I want to be a watermelon")
	asPriv, err := ecdh.P256().NewPrivateKey(b64(t, "yfWPiYE-n46HLnH0KqZOF1fJJU3MYrct3AELtAQ-oRw"))
	if err != nil {
		t.Fatal(err)
	}
	uaPublic := b64(t, "BCVxsr7N_eNgVRqvHtD0zTZsEc6-VV-JvLexhqUzORcxaOzi6-AYWXvTBHm4bjyPjs7Vd8pZGH6SRpkNtoIAiw4")
	uaPriv, err := ecdh.P256().NewPrivateKey(b64(t, "q1dXpw3UpT5VOmu_cf_v6ih07Aems3njxI-JWgLcM94"))
	if err != nil {
		t.Fatal(err)
	}
	salt := b64(t, "DGv6ra1nlYgDCS1FRnbzlw")
	auth := b64(t, "BTBZMqHH6r4Tts7J_aSIgg")

	body, err := encryptWebPush(uaPublic, auth, plain, salt, asPriv)
	if err != nil {
		t.Fatal(err)
	}
	const want = "DGv6ra1nlYgDCS1FRnbzlwAAEABBBP4z9KsN6nGRTbVYI_c7VJSPQTBtkgcy27mlmlMoZIIgDll6e3vCYLocInmYWAmS6TlzAC8wEqKK6PBru3jl7A_yl95bQpu6cVPTpK4Mqgkf1CXztLVBSt2Ks3oZwbuwXPXLWyouBWLVWGNWQexSgSxsj_Qulcy4a-fN"
	if got := base64.RawURLEncoding.EncodeToString(body); got != want {
		t.Fatalf("body\n got %s\nwant %s", got, want)
	}
	back, err := OpenWebPush(uaPriv, auth, body)
	if err != nil || string(back) != string(plain) {
		t.Fatalf("open: %q %v", back, err)
	}

	// A fresh encryption opens too, and a wrong secret does not.
	body, err = EncryptWebPush(uaPublic, auth, plain)
	if err != nil {
		t.Fatal(err)
	}
	if back, err := OpenWebPush(uaPriv, auth, body); err != nil || string(back) != string(plain) {
		t.Fatalf("open fresh: %q %v", back, err)
	}
	if _, err := OpenWebPush(uaPriv, make([]byte, 16), body); err == nil {
		t.Fatal("opened with the wrong auth secret")
	}
	if _, err := EncryptWebPush(uaPublic, auth, make([]byte, 4096)); err == nil {
		t.Fatal("encrypted more than one record holds")
	}
}

func TestVAPID(t *testing.T) {
	master := make([]byte, 32)
	master[0] = 7
	k1, err := DeriveVAPIDKey(master)
	if err != nil {
		t.Fatal(err)
	}
	k2, _ := DeriveVAPIDKey(master)
	if !k1.Equal(k2) {
		t.Fatal("the VAPID key is not stable")
	}
	master[0] = 8
	if k3, _ := DeriveVAPIDKey(master); k1.Equal(k3) {
		t.Fatal("different master keys gave the same VAPID key")
	}

	s := &Service{}
	if err := s.SetWebPush(k1, "https://mail.example.com"); err != nil {
		t.Fatal(err)
	}
	now := time.Unix(1_800_000_000, 0)
	jwt, err := s.vapid.token("https://fcm.googleapis.com", now)
	if err != nil {
		t.Fatal(err)
	}
	parts := strings.Split(jwt, ".")
	if len(parts) != 3 {
		t.Fatalf("jwt %q", jwt)
	}
	var claims struct {
		Aud string `json:"aud"`
		Exp int64  `json:"exp"`
		Sub string `json:"sub"`
	}
	if err := json.Unmarshal(b64(t, parts[1]), &claims); err != nil {
		t.Fatal(err)
	}
	if claims.Aud != "https://fcm.googleapis.com" || claims.Sub != "https://mail.example.com" || claims.Exp != now.Add(12*time.Hour).Unix() {
		t.Fatalf("claims %+v", claims)
	}
	sig := b64(t, parts[2])
	digest := sha256.Sum256([]byte(parts[0] + "." + parts[1]))
	if len(sig) != 64 || !ecdsa.Verify(&k1.PublicKey, digest[:], new(big.Int).SetBytes(sig[:32]), new(big.Int).SetBytes(sig[32:])) {
		t.Fatal("the VAPID signature does not verify")
	}
	if len(s.vapid.public) != 65 || s.vapid.public[0] != 4 {
		t.Fatal("the VAPID public key is not an uncompressed point")
	}
}
