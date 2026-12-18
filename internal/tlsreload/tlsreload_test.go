package tlsreload

import (
	"crypto/x509"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/mailsail-app/mailsail/internal/testutil"
)

// A renewed certificate is served without a restart.
func TestConfigReloads(t *testing.T) {
	dir := t.TempDir()
	testutil.WriteCert(t, dir, "old.example")
	cfg, err := Config(filepath.Join(dir, "cert.pem"), filepath.Join(dir, "key.pem"))
	if err != nil {
		t.Fatal(err)
	}
	name := func() string {
		c, err := cfg.GetCertificate(nil)
		if err != nil {
			t.Fatal(err)
		}
		leaf, err := x509.ParseCertificate(c.Certificate[0])
		if err != nil {
			t.Fatal(err)
		}
		return leaf.Subject.CommonName
	}
	if n := name(); n != "old.example" {
		t.Fatal(n)
	}
	testutil.WriteCert(t, dir, "new.example")
	later := time.Now().Add(time.Minute)
	_ = os.Chtimes(filepath.Join(dir, "cert.pem"), later, later)
	if n := name(); n != "old.example" {
		t.Errorf("checked again within the minute: %s", n)
	}
	certCheck = 0
	defer func() { certCheck = time.Minute }()
	if n := name(); n != "new.example" {
		t.Errorf("after renewal: %s", n)
	}
	// A half-written pair keeps the old certificate.
	_ = os.WriteFile(filepath.Join(dir, "key.pem"), []byte("garbage"), 0o600)
	if n := name(); n != "new.example" {
		t.Errorf("after a broken renewal: %s", n)
	}
	if _, err := Config(filepath.Join(dir, "missing.pem"), filepath.Join(dir, "key.pem")); err == nil {
		t.Error("a missing certificate loaded")
	}
}
