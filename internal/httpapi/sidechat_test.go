package httpapi

import (
	"context"
	"strings"
	"testing"

	"ccdr/internal/sessions"
)

type sideChatWriter struct {
	script string
	args   []any
	reply  sideChatStartReply
}

func (w *sideChatWriter) Write(_ context.Context, script string, out any, args ...any) error {
	w.script, w.args = script, args
	if reply, ok := out.(*sideChatStartReply); ok {
		*reply = w.reply
	}
	return nil
}

func TestStartSideChatForksBtwChild(t *testing.T) {
	w := &sideChatWriter{reply: sideChatStartReply{Status: "started", SessionID: "local_child"}}
	api := NewControlsAPI(nil, nil, nil, nil, w)
	code, out := postControl(t, api, "/api/ext/sidechat", `{"id":"local_parent","openedBy":"selection"}`)
	if code != 200 || out["ok"] != true || out["sessionId"] != "local_child" {
		t.Fatalf("status %d body %v", code, out)
	}
	if w.script != "start_btw_child" || len(w.args) != 2 || w.args[0] != "local_parent" || w.args[1] != "selection" {
		t.Fatalf("wrote %s %v", w.script, w.args)
	}
	if code, _ := postControl(t, api, "/api/ext/sidechat", `{"id":"local_parent"}`); code != 200 || w.args[1] != "bare" {
		t.Fatalf("default openedBy: status %d args %v", code, w.args)
	}
	if code, _ := postControl(t, api, "/api/ext/sidechat", `{"id":" "}`); code != 400 {
		t.Fatalf("blank id status %d", code)
	}
	if code, _ := postControl(t, api, "/api/ext/sidechat", `{"id":"local_parent","openedBy":"other"}`); code != 400 {
		t.Fatalf("unknown openedBy status %d", code)
	}
}

func TestStartSideChatReportsRefusals(t *testing.T) {
	cases := []struct {
		name  string
		reply sideChatStartReply
		code  int
		err   string
	}{
		{"refused", sideChatStartReply{Status: "refused", RefusalReason: "busy"}, 409, "SIDE_CHAT_REFUSED"},
		{"disabled", sideChatStartReply{Status: "disabled"}, 503, "SIDE_CHAT_DISABLED"},
		{"failed", sideChatStartReply{Status: "failed"}, 502, "SIDE_CHAT_FAILED"},
		{"missing script", sideChatStartReply{Missing: "startBtwChild"}, 503, "DESKTOP_INTERFACE_UNAVAILABLE"},
		{"started without id", sideChatStartReply{Status: "started"}, 502, "SIDE_CHAT_FAILED"},
	}
	for _, c := range cases {
		api := NewControlsAPI(nil, nil, nil, nil, &sideChatWriter{reply: c.reply})
		code, out := postControl(t, api, "/api/ext/sidechat", `{"id":"local_parent"}`)
		if code != c.code || out["error"] != c.err {
			t.Fatalf("%s: status %d body %v", c.name, code, out)
		}
	}
}

func TestSideChatsOfFiltersParentSideChats(t *testing.T) {
	rows := []SlimSession{
		{ID: "a", SideChat: true, Parent: &sessions.SessionParent{ID: "p"}, At: 10},
		{ID: "b", SideChat: false, Parent: &sessions.SessionParent{ID: "p"}, At: 20},
		{ID: "c", SideChat: true, Parent: &sessions.SessionParent{ID: "other"}, At: 30},
		{ID: "d", SideChat: true, At: 40},
		{ID: "e", SideChat: true, Parent: &sessions.SessionParent{ID: "p"}, At: 50},
	}
	got := sideChatsOf(rows, "p")
	if len(got) != 2 || got[0].ID != "e" || got[1].ID != "a" {
		t.Fatalf("side chats = %+v", got)
	}
}

func TestSideChatTitleReadsTheFirstPrompt(t *testing.T) {
	cases := []struct{ prompt, want string }{
		{"现在是什么版本？", "现在是什么版本？"},
		{"> quoted line\n> second line\n\nwhat changed?", "what changed?"},
		{"> only a quote\n> on two lines", "only a quote on two lines"},
		{"first line\nsecond line", "first line second line"},
		{strings.Repeat("长", 31), strings.Repeat("长", 30) + "…"},
	}
	for _, c := range cases {
		if got := sideChatTitle(c.prompt); got != c.want {
			t.Errorf("sideChatTitle(%q) = %q, want %q", c.prompt, got, c.want)
		}
	}
}

func TestDisplayTitleDropsSideChatBtwPrefix(t *testing.T) {
	cases := []struct {
		title string
		side  bool
		want  string
	}{
		{"btw: 当前版本号查询", true, "当前版本号查询"},
		{"BTW: Caps", true, "Caps"},
		{"btw:   spaced  ", true, "spaced"},
		{"btw:", true, "btw:"},
		{"btw: x", false, "btw: x"},
		{"plain", true, "plain"},
	}
	for _, c := range cases {
		if got := displayTitle(sessions.Session{Title: c.title, SideChat: c.side}); got != c.want {
			t.Errorf("displayTitle(%q, side=%v) = %q, want %q", c.title, c.side, got, c.want)
		}
	}
}
