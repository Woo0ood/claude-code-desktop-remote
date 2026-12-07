package logbuf

import (
	"fmt"
	"strings"
	"testing"
)

func texts(lines []Line) []string {
	out := make([]string, len(lines))
	for i, l := range lines {
		out[i] = l.Text
	}
	return out
}

func TestKeepsNewestLines(t *testing.T) {
	b := New(3)
	for i := 1; i <= 5; i++ {
		fmt.Fprintf(b, "line %d\n", i)
	}
	if got := strings.Join(texts(b.Lines("", "")), ","); got != "line 3,line 4,line 5" {
		t.Fatalf("lines = %s", got)
	}
}

func TestJoinsPartialWrites(t *testing.T) {
	b := New(10)
	b.Write([]byte("hello "))
	if len(b.Lines("", "")) != 0 {
		t.Fatal("partial line must wait for its newline")
	}
	b.Write([]byte("world\nnext\n"))
	if got := strings.Join(texts(b.Lines("", "")), ","); got != "hello world,next" {
		t.Fatalf("lines = %s", got)
	}
}

func TestLevels(t *testing.T) {
	b := New(10)
	fmt.Fprint(b, "ccdr: phone listening\nccdr: warning: unknown Claude Desktop version\nccdr: send FAILED\nccdr: CDP_UNAVAILABLE: dial\nccdr: Error decoding\n")
	want := []string{"info", "warn", "error", "error", "error"}
	for i, l := range b.Lines("", "") {
		if l.Level != want[i] {
			t.Errorf("%q level %s, want %s", l.Text, l.Level, want[i])
		}
	}
	if n := len(b.Lines("error", "")); n != 3 {
		t.Errorf("error filter returned %d", n)
	}
	if n := len(b.Lines("warn", "")); n != 1 {
		t.Errorf("warn filter returned %d", n)
	}
}

func TestSearchIsCaseInsensitive(t *testing.T) {
	b := New(10)
	fmt.Fprint(b, "Debugger connected\nsomething else\n")
	if got := texts(b.Lines("", "DEBUGGER")); len(got) != 1 || got[0] != "Debugger connected" {
		t.Fatalf("search = %v", got)
	}
}

func TestRedactsPairPathsAndQueries(t *testing.T) {
	b := New(10)
	fmt.Fprint(b, `ccdr: unknown phone API GET "/p/ABCD-1234/x?code=secret&a=1"`+"\n")
	fmt.Fprint(b, `ccdr: unimplemented phone API POST "/api/x?token=abc"`+"\n")
	got := texts(b.Lines("", ""))
	if strings.Contains(got[0], "ABCD") || strings.Contains(got[0], "secret") || !strings.Contains(got[0], `"/p/…"`) {
		t.Errorf("pair path not redacted: %s", got[0])
	}
	if strings.Contains(got[1], "abc") || !strings.Contains(got[1], `"/api/x"`) {
		t.Errorf("query not stripped: %s", got[1])
	}
}

func TestStripsLoggerPrefix(t *testing.T) {
	b := New(10)
	fmt.Fprint(b, "ccdr: 2026/12/07 19:42:20 phone listening\n2026/12/07 19:42:21 admin: saved\n")
	got := texts(b.Lines("", ""))
	if got[0] != "phone listening" || got[1] != "admin: saved" {
		t.Fatalf("lines = %q", got)
	}
}
