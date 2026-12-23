package mime

import (
	"strings"
	"testing"
)

func TestPreview(t *testing.T) {
	if got := Preview("  hello\n\n  world  ", 100); got != "hello world" {
		t.Errorf("%q", got)
	}
	if got := Preview("你好世界朋友", 4); got != "你好世界" {
		t.Errorf("%q", got)
	}
	for in, want := range map[string]string{
		"Cheaper internet?<https://x.example/a-b> [cid:d92e-63@01]<https://x.example>\nCompare now": "Cheaper internet? Compare now",
		"[image: Logo] Hi \u034f \u200c \u00ad\u200b there":                                         "Hi there",
		"a < b, [draft] and https://x.example stay, 👩‍💻 too":                                        "a < b, [draft] and https://x.example stay, 👩‍💻 too",
		"<https://x.example/only>": "<https://x.example/only>",
	} {
		if got := Preview(in, 100); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}

func TestNormalizeSubject(t *testing.T) {
	cases := map[string]string{
		"Re: Hello":                     "hello",
		"RE: Fwd: [team] Re: Hello":     "hello",
		"Re[2]: Hello":                  "hello",
		"RE(3): Hello":                  "hello",
		"回复：会议安排":                       "会议安排",
		"转发: 答复: 会议安排":                  "会议安排",
		"AW: WG: Termin":                "termin",
		"  Multiple   spaces  ":         "multiple spaces",
		"Report: Q3":                    "report: q3",
		"[closed] Re: [list] Bug   123": "bug 123",
	}
	for in, want := range cases {
		if got := NormalizeSubject(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}

func TestSearchText(t *testing.T) {
	got := strings.Fields(SearchText("Hello 季度报告 x 中"))
	want := []string{"Hello", "季度", "度报", "报告", "季", "度", "报", "告", "x", "中"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Errorf("%q", got)
	}
}

func TestSearchQuery(t *testing.T) {
	cases := map[string]string{
		"":                "",
		"  !!  ":          "",
		"Hello world":     "'hello':* & 'world':*",
		"o'brien":         "'o':* & 'brien':*",
		"季度报告":            "('季度' <-> '度报' <-> '报告')",
		"中":               "'中'",
		"Q3季度":            "'q3':* & ('季度')",
		"report-2026 季度x": "'report':* & '2026':* & ('季度') & 'x':*",
	}
	for in, want := range cases {
		if got := SearchQuery(in); got != want {
			t.Errorf("%q → %q, want %q", in, got, want)
		}
	}
}
