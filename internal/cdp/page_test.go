package cdp

import "testing"

func TestIsChatWindowURL(t *testing.T) {
	for _, tc := range []struct {
		url  string
		want bool
	}{
		{"https://claude.ai/code/123", true},
		{"https://claude.ai/new", true},
		{"app://localhost/epitaxy/local_aaaaaaaa-0000-0000-0000-000000000000", true},
		{"claude-ui://bundle/main_window/index.html", false},
		{"about:blank", false},
		{"", false},
	} {
		if got := isChatWindowURL(tc.url); got != tc.want {
			t.Errorf("isChatWindowURL(%q) = %v, want %v", tc.url, got, tc.want)
		}
	}
}
