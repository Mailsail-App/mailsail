package auth

import "testing"

func TestRedirectURIs(t *testing.T) {
	for uri, want := range map[string]bool{
		"https://grok.com/connectors/callback":         true,
		"https://claude.ai/api/mcp/auth_callback?x=1":  true,
		"http://localhost:33418/callback":              true,
		"http://127.0.0.1/cb":                          true,
		"http://[::1]:9/cb":                            true,
		"cursor://anysphere.cursor-mcp/oauth/callback": true,
		"com.example.app:/oauth":                       true,
		"":                                             false,
		"https://":                                     false,
		"http://evil.example/cb":                       false,
		"http://localhost.evil.example/cb":             false,
		"https://a.example/cb#frag":                    false,
		"https://a.example/cb#":                        false,
		"https://user@a.example/cb":                    false,
		"javascript:alert(1)":                          false,
		"javascript://a.example/%0aalert(1)":           false,
		"JavaScript://a.example/%0aalert(1)":           false,
		"data:text/html,x":                             false,
		"data://x/y":                                   false,
		"file:///etc/passwd":                           false,
		"mailto:x@example.com":                         false,
		"/relative":                                    false,
		"//a.example/cb":                               false,
		"https://a.example/c b":                        false,
		"https://a.example\\@b.example/":               false,
		"https://a.example/\ncb":                       false,
	} {
		if got := validRedirectURI(uri); got != want {
			t.Errorf("validRedirectURI(%q) = %v", uri, got)
		}
	}
	for _, c := range []struct {
		registered, given string
		want              bool
	}{
		{"https://a.example/cb", "https://a.example/cb", true},
		{"https://a.example/cb", "https://a.example/cb/", false},
		{"https://a.example/cb", "https://a.example:444/cb", false},
		{"https://a.example/cb", "https://a.example/cb?x=1", false},
		{"http://localhost:1/cb", "http://localhost:2/cb", true},
		{"http://localhost/cb", "http://localhost:2/cb", true},
		{"http://localhost:1/cb", "http://127.0.0.1:1/cb", false},
		{"http://localhost:1/cb", "http://localhost:1/other", false},
		{"http://localhost:1/cb", "http://x@localhost:1/cb", false},
		{"http://localhost:1/cb", "http://localhost:1/cb#x", false},
	} {
		if got := redirectMatches(c.registered, c.given); got != c.want {
			t.Errorf("redirectMatches(%q, %q) = %v", c.registered, c.given, got)
		}
	}
	if got := cleanClientName("  Grok\n\u202e bot\x00 "); got != "Grok bot" {
		t.Errorf("name %q", got)
	}
}
