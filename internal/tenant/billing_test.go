package tenant

import (
	"bytes"
	"testing"
)

// The billing page (a separate system) recomputes this signature; this
// vector pins the format documented in docs/hosting.md.
func TestBillingSignatureVector(t *testing.T) {
	got := BillingSignature(bytes.Repeat([]byte{9}, 32), "t-1", 1800000900)
	if got != "b1b96b9421d7308db48af5d1cfd10e36f91bfb771ba37ae5179cc773e3b51d9d" {
		t.Fatalf("signature changed: %s", got)
	}
}
