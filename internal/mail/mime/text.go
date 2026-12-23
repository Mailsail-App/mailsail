package mime

import (
	"regexp"
	"slices"
	"strings"
	"unicode"

	"golang.org/x/net/html"
)

// HTMLToText renders HTML as readable plain text for previews and search:
// it keeps the visible text and line structure and drops scripts, styles
// and markup. It is not a sanitizer.
func HTMLToText(src string) string {
	z := html.NewTokenizer(strings.NewReader(src))
	var b strings.Builder
	skip := 0 // depth inside <script>, <style>, <head>, <title>
	newline := func(n int) {
		s := b.String()
		trailing := len(s) - len(strings.TrimRight(s, "\n"))
		for i := trailing; i < n && b.Len() > 0; i++ {
			b.WriteByte('\n')
		}
	}
	for {
		tt := z.Next()
		switch tt {
		case html.ErrorToken:
			return tidy(b.String())
		case html.StartTagToken, html.EndTagToken, html.SelfClosingTagToken:
			name, _ := z.TagName()
			tag := string(name)
			switch tag {
			case "script", "style", "head", "title", "noscript", "template":
				if tt == html.StartTagToken {
					skip++
				} else if tt == html.EndTagToken && skip > 0 {
					skip--
				}
				continue
			}
			if skip > 0 {
				continue
			}
			switch tag {
			case "br":
				b.WriteByte('\n')
			case "p", "div", "table", "ul", "ol", "blockquote", "h1", "h2", "h3", "h4", "h5", "h6", "pre", "hr", "section", "article", "header", "footer":
				newline(2)
			case "tr", "li", "dt", "dd":
				newline(1)
			case "td", "th":
				if tt == html.EndTagToken {
					b.WriteByte('\t')
				}
			}
		case html.TextToken:
			if skip > 0 {
				continue
			}
			b.Write(z.Text())
		}
	}
}

// tidy collapses runs of spaces within lines and limits blank lines.
func tidy(s string) string {
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	blank := 0
	for _, l := range lines {
		l = strings.Join(strings.FieldsFunc(l, func(r rune) bool { return unicode.IsSpace(r) }), " ")
		if l == "" {
			blank++
			if blank > 1 || len(out) == 0 {
				continue
			}
		} else {
			blank = 0
		}
		out = append(out, l)
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// Preview is the first n characters of the text with whitespace collapsed,
// as shown in message lists and notifications. What mail programs write in
// place of links and pictures is left out.
func Preview(text string, n int) string {
	s := readable(text)
	if s == "" {
		s = strings.Join(strings.Fields(text), " ")
	}
	if r := []rune(s); len(r) > n {
		return strings.TrimSpace(string(r[:n]))
	}
	return s
}

// markup is how plain-text alternatives made from HTML show a link's target
// and a picture: "Shop<https://…>", "[cid:logo@01]", "[image: Logo]".
var markup = regexp.MustCompile(`(?i)<\s*(?:https?://|mailto:|tel:)[^<>]*>|\[(?:cid:|image:)[^\[\]]*\]|\[https?://[^\[\]\s]*\]`)

// readable drops markup, and the invisible characters newsletters pad their
// first line with.
func readable(text string) string {
	words := strings.Fields(markup.ReplaceAllString(text, " "))
	return strings.Join(slices.DeleteFunc(words, func(w string) bool {
		return strings.IndexFunc(w, func(r rune) bool { return r != '\u034f' && !unicode.Is(unicode.Cf, r) }) < 0
	}), " ")
}

// NormalizeSubject strips reply/forward prefixes and list tags for threading
// and display: "Re: [list] Fwd: Hello" → "hello".
func NormalizeSubject(s string) string {
	s = strings.TrimSpace(s)
	for {
		before := s
		lower := strings.ToLower(s)
		for _, p := range subjectPrefixes {
			if strings.HasPrefix(lower, p) {
				s = strings.TrimSpace(s[len(p):])
				lower = strings.ToLower(s)
			}
		}
		// "Re[2]:" and "RE(3):"
		if i := strings.IndexAny(s, ":："); i > 0 && i <= 8 {
			head := strings.ToLower(strings.TrimSpace(s[:i]))
			if strings.HasPrefix(head, "re") && strings.Trim(head[2:], "[]()0123456789 ") == "" {
				s = strings.TrimSpace(s[i+len(string([]rune(s[i:])[0])):])
			}
		}
		if strings.HasPrefix(s, "[") {
			if j := strings.Index(s, "]"); j > 0 && j < 64 {
				s = strings.TrimSpace(s[j+1:])
			}
		}
		if s == before {
			break
		}
	}
	return strings.ToLower(strings.Join(strings.Fields(s), " "))
}

var subjectPrefixes = []string{"re:", "fw:", "fwd:", "aw:", "wg:", "sv:", "vs:", "tr:", "rif:", "回复:", "回复：", "答复:", "答复：", "转发:", "转发：", "re：", "fw：", "fwd："}

// SearchText prepares text for PostgreSQL's 'simple' full-text parser.
// Scripts written without spaces (Chinese, Japanese, Thai…) would otherwise
// become one huge token; they are split into overlapping character pairs
// (bigrams), and single characters are kept too, so both one- and
// two-character queries match. Queries go through the same function.
func SearchText(s string) string {
	var b strings.Builder
	b.Grow(len(s) + len(s)/2)
	var run []rune
	flush := func() {
		switch len(run) {
		case 0:
		case 1:
			b.WriteString(" " + string(run) + " ")
		default:
			b.WriteByte(' ')
			for i := 0; i+1 < len(run); i++ {
				b.WriteString(string(run[i : i+2]))
				b.WriteByte(' ')
			}
			for _, r := range run {
				b.WriteRune(r)
				b.WriteByte(' ')
			}
		}
		run = run[:0]
	}
	for _, r := range s {
		if isUnspacedScript(r) {
			run = append(run, r)
			continue
		}
		flush()
		b.WriteRune(r)
	}
	flush()
	return b.String()
}

func isUnspacedScript(r rune) bool {
	return unicode.Is(unicode.Han, r) || unicode.Is(unicode.Hiragana, r) || unicode.Is(unicode.Katakana, r) ||
		unicode.Is(unicode.Thai, r) || unicode.Is(unicode.Lao, r) || unicode.Is(unicode.Khmer, r) || unicode.Is(unicode.Myanmar, r)
}

// SearchQuery turns user input into a tsquery: every word must match, and
// CJK runs must match as consecutive bigrams. Returns "" for no usable words.
func SearchQuery(input string) string {
	var terms []string
	for _, field := range strings.Fields(input) {
		var run []rune
		var word []rune
		flushWord := func() {
			if w := cleanTerm(string(word)); w != "" {
				terms = append(terms, w+":*")
			}
			word = word[:0]
		}
		flushRun := func() {
			switch {
			case len(run) == 1:
				terms = append(terms, quoteTerm(string(run)))
			case len(run) > 1:
				var grams []string
				for i := 0; i+1 < len(run); i++ {
					grams = append(grams, quoteTerm(string(run[i:i+2])))
				}
				terms = append(terms, "("+strings.Join(grams, " <-> ")+")")
			}
			run = run[:0]
		}
		for _, r := range field {
			if isUnspacedScript(r) {
				flushWord()
				run = append(run, r)
				continue
			}
			flushRun()
			if unicode.IsLetter(r) || unicode.IsDigit(r) {
				word = append(word, unicode.ToLower(r))
			} else {
				flushWord()
			}
		}
		flushWord()
		flushRun()
	}
	return strings.Join(terms, " & ")
}

func cleanTerm(s string) string { return quoteTerm(s) }

func quoteTerm(s string) string {
	if s == "" {
		return ""
	}
	return "'" + strings.ReplaceAll(s, "'", "''") + "'"
}
