package push

import (
	"testing"
	"time"
)

func TestQuiet(t *testing.T) {
	night := &Quiet{From: 22 * 60, To: 7 * 60, TimeZone: "Asia/Shanghai"}
	noon := &Quiet{From: 12 * 60, To: 13 * 60, TimeZone: "UTC"}
	weekend := &Quiet{Weekends: true, TimeZone: "America/Los_Angeles"}
	for _, c := range []struct {
		q    *Quiet
		at   string
		want bool
	}{
		{nil, "2026-12-24T23:00:00Z", false},
		{night, "2026-12-24T13:59:00Z", false}, // 21:59 in Shanghai
		{night, "2026-12-24T14:00:00Z", true},
		{night, "2026-12-24T22:59:00Z", true},
		{night, "2026-12-24T23:00:00Z", false}, // 07:00
		{noon, "2026-12-24T11:59:00Z", false},
		{noon, "2026-12-24T12:00:00Z", true},
		{noon, "2026-12-24T13:00:00Z", false},
		{weekend, "2026-12-26T07:59:00Z", false}, // still Friday there
		{weekend, "2026-12-26T08:00:00Z", true},
		{weekend, "2026-12-28T07:59:00Z", true},
		{weekend, "2026-12-28T08:00:00Z", false},
		{&Quiet{From: 0, To: 1, TimeZone: "Gone/Zone"}, "2026-12-24T00:00:00Z", false},
	} {
		at, err := time.Parse(time.RFC3339, c.at)
		if err != nil {
			t.Fatal(err)
		}
		if got := c.q.at(at); got != c.want {
			t.Errorf("%+v at %s = %v", c.q, c.at, got)
		}
	}
	for _, bad := range []Quiet{{From: -1, TimeZone: "UTC"}, {To: 1440, TimeZone: "UTC"}, {}, {TimeZone: "Local"}, {TimeZone: "Mars/Base"}} {
		if bad.check() == nil {
			t.Errorf("%+v accepted", bad)
		}
	}
	if (*Quiet)(nil).check() != nil || night.check() != nil {
		t.Error("good quiet hours refused")
	}
}
