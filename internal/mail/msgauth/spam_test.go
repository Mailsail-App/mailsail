package msgauth

import "testing"

func clean() Signals {
	return Signals{Auth: Result{SPF: Pass, DKIM: Pass, DMARC: Pass}, HasFrom: true, HasDate: true, HasMessageID: true}
}

func TestEvaluate(t *testing.T) {
	cases := []struct {
		name  string
		edit  func(*Signals)
		junk  bool
		score float64
	}{
		{"clean", func(*Signals) {}, false, 0},
		{"dmarc reject", func(s *Signals) { s.Auth.DMARC, s.Auth.DMARCPolicy = Fail, "reject" }, true, 2},
		{"dmarc quarantine", func(s *Signals) { s.Auth.DMARC, s.Auth.DMARCPolicy = Fail, "quarantine" }, true, 2},
		{"dmarc none policy", func(s *Signals) { s.Auth.DMARC, s.Auth.DMARCPolicy = Fail, "none" }, false, 2},
		{"spf+dkim fail", func(s *Signals) { s.Auth.SPF, s.Auth.DKIM = Fail, Fail }, false, 4.5},
		{"everything wrong", func(s *Signals) {
			s.Auth = Result{SPF: Fail, DKIM: Fail, DMARC: Fail}
			s.HasFrom, s.HasDate, s.HasMessageID = false, false, false
		}, true, 10.5},
		{"softfail and permerrors", func(s *Signals) { s.Auth.SPF, s.Auth.DKIM = SoftFail, PermError }, false, 2},
		{"spf permerror", func(s *Signals) { s.Auth.SPF = PermError }, false, 0.5},
		{"relay spam", func(s *Signals) { s.RelaySpam = "FAIL" }, true, 6},
		{"relay virus", func(s *Signals) { s.RelayVirus = "FAIL" }, true, 10},
		{"relay gray", func(s *Signals) { s.RelaySpam = "GRAY" }, false, 0},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			s := clean()
			tc.edit(&s)
			v := Evaluate(s)
			if v.Junk != tc.junk || v.Score != tc.score {
				t.Errorf("junk %v score %v, want %v %v (%q)", v.Junk, v.Score, tc.junk, tc.score, v.Reasons)
			}
		})
	}
}

func TestFromRelay(t *testing.T) {
	r := FromRelay("ses", "Example.com", "PASS", "GRAY", "FAIL", "REJECT")
	if r.SPF != Pass || r.DKIM != None || r.DMARC != Fail || r.DMARCPolicy != "reject" || r.FromDomain != "example.com" || r.Source != "ses" {
		t.Errorf("%+v", r)
	}
	for in, want := range map[string]string{
		"processing_failed": TempError, "unknown": None, "softfail": SoftFail,
		"neutral": Neutral, "permerror": PermError, "failed": Fail, "": None,
	} {
		if got := Normalize(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}
