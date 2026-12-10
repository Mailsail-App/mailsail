package main

import (
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"encoding/pem"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestLoad(t *testing.T) {
	dir := t.TempDir()
	k, _ := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	der, _ := x509.MarshalPKCS8PrivateKey(k)
	p8 := filepath.Join(dir, "AuthKey.p8")
	if err := os.WriteFile(p8, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: der}), 0o600); err != nil {
		t.Fatal(err)
	}
	env := map[string]string{
		"PUSHRELAY_HANDLE_KEY":    "AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA=",
		"PUSHRELAY_APNS_KEY_FILE": p8, "PUSHRELAY_APNS_TEAM_ID": "T", "PUSHRELAY_APNS_KEY_ID": "K",
		"PUSHRELAY_APNS_TOPICS": "ios=com.example.mail, macos=com.example.mail.mac",
	}
	get := func(k string) string { return env[k] }
	cfg, addr, err := load(get)
	if err != nil || addr != ":8090" || cfg.APNs == nil || cfg.FCM != nil || cfg.Topics["macos"] != "com.example.mail.mac" {
		t.Fatalf("load: %+v %s %v", cfg, addr, err)
	}
	for key, want := range map[string]string{
		"PUSHRELAY_HANDLE_KEY":    "32 random bytes",
		"PUSHRELAY_APNS_KEY_FILE": "configure APNs",
		"PUSHRELAY_APNS_TOPICS":   "app=bundle.id",
	} {
		saved := env[key]
		env[key] = map[string]string{"PUSHRELAY_HANDLE_KEY": "short", "PUSHRELAY_APNS_KEY_FILE": "", "PUSHRELAY_APNS_TOPICS": "nonsense"}[key]
		if _, _, err := load(get); err == nil || !strings.Contains(err.Error(), want) {
			t.Errorf("%s: %v", key, err)
		}
		env[key] = saved
	}
}
