package relay

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"net/http"
	"strconv"
	"strings"
	"testing"
	"time"
)

const testSecret = "whsec_MfKQ9r8GKYqrTwjUPD8ILPZIo2LaLaSw"

func svixHeaders(secret, id string, ts time.Time, body []byte) http.Header {
	key, _ := svixKey(secret)
	stamp := strconv.FormatInt(ts.Unix(), 10)
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(id + "." + stamp + "."))
	mac.Write(body)
	h := http.Header{}
	h.Set("svix-id", id)
	h.Set("svix-timestamp", stamp)
	h.Set("svix-signature", "v1,bm90LXRoZS1zaWduYXR1cmU= v1,"+base64.StdEncoding.EncodeToString(mac.Sum(nil)))
	return h
}

func TestVerifySvix(t *testing.T) {
	now := time.Unix(1_800_000_000, 0)
	body := []byte(`{"type":"email.received"}`)
	good := svixHeaders(testSecret, "msg_1", now, body)
	if err := verifySvix(testSecret, good, body, now); err != nil {
		t.Fatalf("valid signature rejected: %v", err)
	}
	cases := map[string]func() (string, http.Header, []byte, time.Time){
		"tampered body": func() (string, http.Header, []byte, time.Time) { return testSecret, good, []byte(`{"type":"x"}`), now },
		"wrong secret": func() (string, http.Header, []byte, time.Time) {
			return "whsec_" + base64.StdEncoding.EncodeToString([]byte("another-secret-key!!")), good, body, now
		},
		"too old": func() (string, http.Header, []byte, time.Time) {
			return testSecret, good, body, now.Add(6 * time.Minute)
		},
		"in future": func() (string, http.Header, []byte, time.Time) {
			return testSecret, good, body, now.Add(-6 * time.Minute)
		},
		"missing headers": func() (string, http.Header, []byte, time.Time) {
			return testSecret, http.Header{}, body, now
		},
		"bad timestamp": func() (string, http.Header, []byte, time.Time) {
			h := good.Clone()
			h.Set("svix-timestamp", "yesterday")
			return testSecret, h, body, now
		},
		"other version": func() (string, http.Header, []byte, time.Time) {
			h := good.Clone()
			h.Set("svix-signature", strings.ReplaceAll(h.Get("svix-signature"), "v1,", "v2,"))
			return testSecret, h, body, now
		},
		"bad secret": func() (string, http.Header, []byte, time.Time) { return "secret", good, body, now },
	}
	for name, c := range cases {
		t.Run(name, func(t *testing.T) {
			if err := verifySvix(c()); err == nil {
				t.Error("accepted")
			}
		})
	}
}

func TestSNSStringToSign(t *testing.T) {
	n := snsMessage{Type: "Notification", Message: "m", MessageID: "id", Subject: "s", Timestamp: "t", TopicArn: "arn"}
	got, err := n.stringToSign()
	if err != nil || got != "Message\nm\nMessageId\nid\nSubject\ns\nTimestamp\nt\nTopicArn\narn\nType\nNotification\n" {
		t.Errorf("%q %v", got, err)
	}
	n.Subject = ""
	if got, _ := n.stringToSign(); strings.Contains(got, "Subject") {
		t.Errorf("empty subject signed: %q", got)
	}
	c := snsMessage{Type: "SubscriptionConfirmation", Message: "m", MessageID: "id", SubscribeURL: "u", Timestamp: "t", Token: "k", TopicArn: "arn"}
	if got, _ := c.stringToSign(); got != "Message\nm\nMessageId\nid\nSubscribeURL\nu\nTimestamp\nt\nToken\nk\nTopicArn\narn\nType\nSubscriptionConfirmation\n" {
		t.Errorf("%q", got)
	}
	if _, err := (&snsMessage{Type: "Bogus"}).stringToSign(); err == nil {
		t.Error("unknown type accepted")
	}
}

func TestAWSURL(t *testing.T) {
	s := New(nil, nil, nil, nil, nil, nil)
	for _, u := range []string{
		"https://sns.us-east-1.amazonaws.com/SimpleNotificationService-abc.pem",
		"https://sns.cn-north-1.amazonaws.com.cn/x.pem",
	} {
		if _, err := s.awsURL(u); err != nil {
			t.Errorf("%s refused: %v", u, err)
		}
	}
	for _, u := range []string{
		"http://sns.us-east-1.amazonaws.com/x.pem",
		"https://sns.us-east-1.amazonaws.com.evil.example/x.pem",
		"https://evil.example/sns.us-east-1.amazonaws.com/x.pem",
		"https://user@sns.us-east-1.amazonaws.com/x.pem",
		"https://s3.amazonaws.com/x.pem",
		"::",
	} {
		if _, err := s.awsURL(u); err == nil {
			t.Errorf("%s accepted", u)
		}
	}
}

func TestSESContent(t *testing.T) {
	n := &sesNotification{Content: base64.StdEncoding.EncodeToString([]byte("Subject: x\r\n\r\nb"))}
	n.Receipt.Action.Encoding = "BASE64"
	if raw, err := sesContent(n); err != nil || string(raw) != "Subject: x\r\n\r\nb" {
		t.Errorf("%q %v", raw, err)
	}
	n = &sesNotification{Content: "Subject: y\r\n\r\nb"}
	n.Receipt.Action.Encoding = "UTF8"
	if raw, _ := sesContent(n); string(raw) != "Subject: y\r\n\r\nb" {
		t.Errorf("%q", raw)
	}
	if _, err := sesContent(&sesNotification{}); err == nil {
		t.Error("empty content accepted")
	}
}

func TestExtractAddress(t *testing.T) {
	for in, want := range map[string]string{
		"Alice <alice@example.com>": "alice@example.com",
		"  bob@example.com ":        "bob@example.com",
		"broken <":                  "broken <",
	} {
		if got := extractAddress(in); got != want {
			t.Errorf("%q → %q", in, got)
		}
	}
}
