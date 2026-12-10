// Command pushpayload seals a new-mail preview to a device's push key the
// way the server does, and prints an APNs payload for `xcrun simctl push`
// or the FCM data for `adb`. It is for testing the apps' decryption.
//
//	go run ./apps/scripts/pushpayload -key <base64 X25519 public key> -subject "Hello" > push.apns
//	xcrun simctl push booted app.mailsail.ios push.apns
package main

import (
	"encoding/base64"
	"encoding/json"
	"flag"
	"fmt"
	"os"
	"time"

	"github.com/google/uuid"

	"github.com/mailsail-app/mailsail/internal/push"
)

func main() {
	key := flag.String("key", "", "the device's X25519 public key, base64")
	subject := flag.String("subject", "Board meeting moved", "subject")
	from := flag.String("from", "Pat Example", "sender name")
	fromEmail := flag.String("from-email", "pat@example.org", "sender address")
	preview := flag.String("preview", "Thursday at 3 instead.", "first line")
	format := flag.String("format", "apns", "apns (simctl push payload) or raw (the sealed base64 only)")
	flag.Parse()
	pk, err := base64.StdEncoding.DecodeString(*key)
	if err != nil || len(pk) != 32 {
		fmt.Fprintln(os.Stderr, "-key must be a base64 X25519 public key")
		os.Exit(2)
	}
	plain, _ := json.Marshal(push.Preview{Version: 1, AccountID: uuid.New(), EmailID: uuid.New(), ThreadID: uuid.New(),
		FromName: *from, FromEmail: *fromEmail, Subject: *subject, Preview: *preview, ReceivedAt: time.Now().UTC()})
	sealed, err := push.Seal(pk, plain)
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	m := base64.StdEncoding.EncodeToString(sealed)
	if *format == "raw" {
		fmt.Println(m)
		return
	}
	// The same shape the relay sends (pushrelay/apns.go).
	out, _ := json.MarshalIndent(map[string]any{
		"aps": map[string]any{"alert": map[string]string{"title": "Mailsail", "body": "New mail"}, "sound": "default", "mutable-content": 1},
		"m":   m,
	}, "", "  ")
	fmt.Println(string(out))
}
