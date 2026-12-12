package labels

import "testing"

func TestKeywordAndName(t *testing.T) {
	for _, tc := range []struct{ name, keyword, back string }{
		{"Receipts", "receipts", "receipts"},
		{"Work Projects", "work_projects", "work projects"},
		{"客户", "&W6JiNw-", "客户"},
		{"A&B (2026)", "a&-b__2026_", "a&b  2026 "},
		{"$seen", "", ""},
		{"  ", "", ""},
	} {
		if got := Keyword(tc.name); got != tc.keyword {
			t.Errorf("Keyword(%q) = %q, want %q", tc.name, got, tc.keyword)
		}
		if tc.keyword != "" {
			if got := Name(tc.keyword); got != tc.back {
				t.Errorf("Name(%q) = %q, want %q", tc.keyword, got, tc.back)
			}
		}
	}
	for _, k := range []string{"&W6J", "&!!!-"} {
		if got := Name(k); got != k {
			t.Errorf("Name(%q) = %q, want it kept", k, got)
		}
	}
}

func TestCheck(t *testing.T) {
	in := Input{Name: "  Two   words "}
	k, err := in.check()
	if err != nil || k != "two_words" || in.Name != "Two words" || in.Color != "gray" {
		t.Fatalf("check = %q, %v, %+v", k, err, in)
	}
	for _, bad := range []Input{{Name: ""}, {Name: "x", Color: "lime"}, {Name: string(make([]rune, MaxName+1))}, {Name: "$x"}} {
		if _, err := bad.check(); err == nil {
			t.Errorf("check(%+v) passed", bad)
		}
	}
}
