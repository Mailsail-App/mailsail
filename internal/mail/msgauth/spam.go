package msgauth

import (
	"fmt"
	"strings"
)

// JunkThreshold is the score at which a message goes to junk.
const JunkThreshold = 5.0

// Signals are what the basic spam filter looks at.
type Signals struct {
	Auth         Result
	HasFrom      bool
	HasDate      bool
	HasMessageID bool
	// RelaySpam and RelayVirus are a relay's own verdicts (pass/fail/…),
	// empty for direct SMTP.
	RelaySpam  string
	RelayVirus string
}

// Verdict is the filter's decision.
type Verdict struct {
	Score   float64  `json:"score"`
	Junk    bool     `json:"junk"`
	Reasons []string `json:"reasons,omitempty"`
}

// Evaluate scores a message. This is a deliberately small rule set based
// on authentication and header sanity; content filtering (Rspamd) is a
// later milestone.
func Evaluate(s Signals) Verdict {
	var v Verdict
	add := func(points float64, reason string) {
		v.Score += points
		v.Reasons = append(v.Reasons, fmt.Sprintf("%s (%+.1f)", reason, points))
	}
	switch s.Auth.SPF {
	case Fail:
		add(3, "SPF fail")
	case SoftFail:
		add(1.5, "SPF softfail")
	case PermError:
		add(0.5, "SPF permerror")
	}
	switch s.Auth.DKIM {
	case Fail:
		add(1.5, "DKIM signature invalid")
	case PermError:
		add(0.5, "DKIM permerror")
	}
	if s.Auth.DMARC == Fail {
		add(2, "DMARC fail")
		if p := s.Auth.DMARCPolicy; p == "reject" || p == "quarantine" {
			// The domain owner asked for this; honour it regardless of score.
			v.Junk = true
			v.Reasons = append(v.Reasons, "DMARC policy "+p)
		}
	}
	if !s.HasFrom {
		add(2, "no From address")
	}
	if !s.HasDate {
		add(1, "no Date")
	}
	if !s.HasMessageID {
		add(1, "no Message-ID")
	}
	if Normalize(s.RelaySpam) == Fail {
		add(6, "relay spam verdict")
	}
	if Normalize(s.RelayVirus) == Fail {
		add(10, "relay virus verdict")
	}
	if v.Score >= JunkThreshold {
		v.Junk = true
	}
	return v
}

// Normalize maps a relay's verdict spelling to our result values:
// SES uses PASS/FAIL/GRAY/PROCESSING_FAILED, Resend pass/fail/gray/
// processing_failed/unknown.
func Normalize(v string) string {
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "pass":
		return Pass
	case "fail", "failed":
		return Fail
	case "softfail":
		return SoftFail
	case "neutral":
		return Neutral
	case "processing_failed", "temperror":
		return TempError
	case "permerror":
		return PermError
	default: // gray, unknown, disabled, empty
		return None
	}
}

// FromRelay builds a Result from a relay's verdicts. policy is the DMARC
// policy if the relay reports it.
func FromRelay(source, fromDomain, spfVerdict, dkimVerdict, dmarcVerdict, policy string) Result {
	return Result{
		Source:      source,
		FromDomain:  strings.ToLower(fromDomain),
		SPF:         Normalize(spfVerdict),
		DKIM:        Normalize(dkimVerdict),
		DMARC:       Normalize(dmarcVerdict),
		DMARCPolicy: strings.ToLower(policy),
	}
}
