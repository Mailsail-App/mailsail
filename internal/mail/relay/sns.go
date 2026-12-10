package relay

import (
	"context"
	"crypto"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // SNS SignatureVersion 1 is SHA1-with-RSA.
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// snsMessage is an Amazon SNS HTTP(S) delivery.
type snsMessage struct {
	Type             string `json:"Type"`
	MessageID        string `json:"MessageId"`
	TopicArn         string `json:"TopicArn"`
	Subject          string `json:"Subject"`
	Message          string `json:"Message"`
	Timestamp        string `json:"Timestamp"`
	SignatureVersion string `json:"SignatureVersion"`
	Signature        string `json:"Signature"`
	SigningCertURL   string `json:"SigningCertURL"`
	SubscribeURL     string `json:"SubscribeURL"`
	Token            string `json:"Token"`
}

var errBadSignature = errors.New("relay: bad signature")

// stringToSign builds the canonical text SNS signs.
func (m *snsMessage) stringToSign() (string, error) {
	var fields [][2]string
	switch m.Type {
	case "Notification":
		fields = append(fields, [2]string{"Message", m.Message}, [2]string{"MessageId", m.MessageID})
		if m.Subject != "" {
			fields = append(fields, [2]string{"Subject", m.Subject})
		}
		fields = append(fields, [2]string{"Timestamp", m.Timestamp}, [2]string{"TopicArn", m.TopicArn}, [2]string{"Type", m.Type})
	case "SubscriptionConfirmation", "UnsubscribeConfirmation":
		fields = [][2]string{
			{"Message", m.Message}, {"MessageId", m.MessageID}, {"SubscribeURL", m.SubscribeURL},
			{"Timestamp", m.Timestamp}, {"Token", m.Token}, {"TopicArn", m.TopicArn}, {"Type", m.Type},
		}
	default:
		return "", fmt.Errorf("relay: unknown SNS message type %q", m.Type)
	}
	var b strings.Builder
	for _, f := range fields {
		b.WriteString(f[0])
		b.WriteByte('\n')
		b.WriteString(f[1])
		b.WriteByte('\n')
	}
	return b.String(), nil
}

// verifySNS checks the message's signature against its signing
// certificate, which must come from an Amazon SNS host over HTTPS.
func (s *Service) verifySNS(ctx context.Context, m *snsMessage) error {
	text, err := m.stringToSign()
	if err != nil {
		return err
	}
	sig, err := base64.StdEncoding.DecodeString(m.Signature)
	if err != nil {
		return errBadSignature
	}
	key, err := s.snsCert(ctx, m.SigningCertURL)
	if err != nil {
		return err
	}
	var hash crypto.Hash
	var digest []byte
	switch m.SignatureVersion {
	case "1":
		h := sha1.Sum([]byte(text)) //nolint:gosec
		hash, digest = crypto.SHA1, h[:]
	case "2":
		h := sha256.Sum256([]byte(text))
		hash, digest = crypto.SHA256, h[:]
	default:
		return errBadSignature
	}
	if err := rsa.VerifyPKCS1v15(key, hash, digest, sig); err != nil {
		return errBadSignature
	}
	return nil
}

// awsURL accepts only https URLs on an Amazon SNS host.
func (s *Service) awsURL(raw string) (*url.URL, error) {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || !s.certHost.MatchString(u.Host) {
		return nil, fmt.Errorf("relay: refusing URL outside Amazon SNS: %q", raw)
	}
	return u, nil
}

type cachedCert struct {
	key     *rsa.PublicKey
	fetched time.Time
}

func (s *Service) snsCert(ctx context.Context, raw string) (*rsa.PublicKey, error) {
	u, err := s.awsURL(raw)
	if err != nil || !strings.HasSuffix(u.Path, ".pem") {
		return nil, errBadSignature
	}
	key := u.String()
	s.certMu.Lock()
	c, ok := s.certs[key]
	s.certMu.Unlock()
	if ok && s.now().Sub(c.fetched) < 24*time.Hour {
		return c.key, nil
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, key, nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("relay: fetch SNS certificate: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("relay: fetch SNS certificate: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, 64<<10))
	if err != nil {
		return nil, err
	}
	block, _ := pem.Decode(body)
	if block == nil {
		return nil, errBadSignature
	}
	cert, err := x509.ParseCertificate(block.Bytes)
	if err != nil {
		return nil, errBadSignature
	}
	pub, ok := cert.PublicKey.(*rsa.PublicKey)
	if !ok {
		return nil, errBadSignature
	}
	s.certMu.Lock()
	s.certs[key] = cachedCert{key: pub, fetched: s.now()}
	s.certMu.Unlock()
	return pub, nil
}

// confirmSubscription visits the SubscribeURL so SNS starts delivering.
func (s *Service) confirmSubscription(ctx context.Context, m *snsMessage) error {
	u, err := s.awsURL(m.SubscribeURL)
	if err != nil {
		return err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u.String(), nil)
	if err != nil {
		return err
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return fmt.Errorf("relay: confirm SNS subscription: %w", err)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("relay: confirm SNS subscription: HTTP %d", resp.StatusCode)
	}
	return nil
}

// sesNotification is the SES receipt notification inside an SNS message.
type sesNotification struct {
	// NotificationType is set on identity notifications and receipts,
	// EventType on configuration-set events.
	NotificationType string            `json:"notificationType"`
	EventType        string            `json:"eventType"`
	Bounce           *sesBounce        `json:"bounce"`
	Complaint        *sesComplaint     `json:"complaint"`
	Delivery         *sesDelivery      `json:"delivery"`
	DeliveryDelay    *sesDeliveryDelay `json:"deliveryDelay"`
	Mail             struct {
		Source      string   `json:"source"`
		MessageID   string   `json:"messageId"`
		Destination []string `json:"destination"`
	} `json:"mail"`
	Receipt struct {
		Recipients   []string   `json:"recipients"`
		SPFVerdict   sesVerdict `json:"spfVerdict"`
		DKIMVerdict  sesVerdict `json:"dkimVerdict"`
		DMARCVerdict sesVerdict `json:"dmarcVerdict"`
		DMARCPolicy  string     `json:"dmarcPolicy"`
		SpamVerdict  sesVerdict `json:"spamVerdict"`
		VirusVerdict sesVerdict `json:"virusVerdict"`
		Action       struct {
			Type     string `json:"type"`
			Encoding string `json:"encoding"`
		} `json:"action"`
	} `json:"receipt"`
	Content string `json:"content"`
}

type sesVerdict struct {
	Status string `json:"status"`
}

// sesContent decodes the raw message from an SNS action notification.
func sesContent(n *sesNotification) ([]byte, error) {
	if n.Content == "" {
		return nil, errors.New("relay: SES notification has no message content (messages over 150 KB need an S3 action, which Mailsail does not support yet)")
	}
	if strings.EqualFold(n.Receipt.Action.Encoding, "BASE64") {
		return base64.StdEncoding.DecodeString(n.Content)
	}
	return []byte(n.Content), nil
}

func parseSNS(body []byte) (*snsMessage, error) {
	var m snsMessage
	if err := json.Unmarshal(body, &m); err != nil {
		return nil, err
	}
	if m.Type == "" || m.TopicArn == "" || m.Signature == "" {
		return nil, errors.New("relay: not an SNS message")
	}
	return &m, nil
}
