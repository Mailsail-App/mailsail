package mime

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"
)

type golden struct {
	Subject  *string `json:"subject"`
	Body     *string `json:"body"`
	BodyKind *string `json:"body_kind"`
}

// normalize compares text the way a reader would: whitespace differences
// (folding, CRLF, trailing blanks, non-breaking spaces) do not count.
func normalize(s string) string {
	return strings.Join(strings.Fields(strings.ReplaceAll(s, " ", " ")), " ")
}

// M2 acceptance: at least 200 real-world messages (multilingual encodings,
// nested multipart, inline images, malformed MIME) parse without panicking,
// and subjects and bodies decode correctly in at least 99% of cases.
//
// The expected values come from Python's email package, an independent
// implementation, plus messages built with known content; see
// scripts/mailcorpus. Sources and licenses are in testdata/corpus/*/LICENSE.
func TestCorpus(t *testing.T) {
	root := filepath.Join("testdata", "corpus")
	raw, err := os.ReadFile(filepath.Join(root, "golden.json"))
	if err != nil {
		t.Fatal(err)
	}
	var want map[string]golden
	if err := json.Unmarshal(raw, &want); err != nil {
		t.Fatal(err)
	}
	if len(want) < 200 {
		t.Fatalf("corpus has %d messages, need at least 200", len(want))
	}

	keys := make([]string, 0, len(want))
	for k := range want {
		keys = append(keys, k)
	}
	sort.Strings(keys)

	var checked, correct int
	var failures []string
	perSource := map[string][2]int{}
	for _, key := range keys {
		g := want[key]
		data, err := os.ReadFile(filepath.Join(root, key))
		if err != nil {
			t.Fatal(err)
		}
		m := ParseBytes(data) // a panic fails the whole test
		source := strings.SplitN(key, "/", 2)[0]
		count := perSource[source]

		if g.Subject != nil {
			checked++
			count[0]++
			if normalize(m.Subject) == normalize(*g.Subject) {
				correct++
				count[1]++
			} else {
				failures = append(failures, fmt.Sprintf("%s subject: got %q, want %q", key, m.Subject, *g.Subject))
			}
		}
		if g.Body != nil && g.BodyKind != nil {
			checked++
			count[0]++
			got := m.Text
			if *g.BodyKind == "html" {
				got = m.HTML
			}
			// Our body can be longer when a message has several inline text
			// parts (we show them all; Python's get_body returns the first).
			if exp := normalize(*g.Body); exp == "" && normalize(got) == "" || exp != "" && strings.Contains(normalize(got), exp) {
				correct++
				count[1]++
			} else {
				failures = append(failures, fmt.Sprintf("%s %s body:\n  got  %.200q\n  want %.200q", key, *g.BodyKind, normalize(got), normalize(*g.Body)))
			}
		}
		perSource[source] = count
	}

	rate := float64(correct) / float64(checked)
	t.Logf("%d messages, %d checks, %d correct (%.2f%%)", len(want), checked, correct, 100*rate)
	for _, s := range sortedKeys(perSource) {
		t.Logf("  %-12s %d/%d", s, perSource[s][1], perSource[s][0])
	}
	for _, f := range failures {
		t.Log(f)
	}
	if rate < 0.99 {
		t.Fatalf("decoding accuracy %.2f%% is below 99%%", 100*rate)
	}
}

func sortedKeys[V any](m map[string]V) []string {
	out := make([]string, 0, len(m))
	for k := range m {
		out = append(out, k)
	}
	sort.Strings(out)
	return out
}
