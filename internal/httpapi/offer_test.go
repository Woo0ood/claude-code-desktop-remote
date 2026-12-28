package httpapi

import (
	"encoding/json"
	"testing"
)

func TestLiveRowShowsSessionOffer(t *testing.T) {
	offer := pendingTool{RequestID: "task_1", Offer: true, Input: json.RawMessage(`{"title":"Show sent messages at once"}`)}
	row := makeLiveRow(SlimSession{Running: true}, nil, nil, nil, []pendingTool{offer}, nil)
	if row.Phase != "offer" || row.Offer == nil || row.Offer.TaskID != "task_1" || row.Offer.Title != "Show sent messages at once" {
		t.Fatalf("row = %+v, offer = %+v", row, row.Offer)
	}
	if row.Approval != nil || row.Question != nil || row.OnComputer {
		t.Fatalf("offer row also reports another prompt: %+v", row)
	}
}

func TestLiveRowShowsClaudeCodeDialog(t *testing.T) {
	input := json.RawMessage(`{"kind":"trust","id":"move_1","directory":"/tmp/x","sources":[]}`)
	row := makeLiveRow(SlimSession{Running: true}, nil, nil, nil, []pendingTool{{RequestID: "move_1", Dialog: true, Input: input}}, nil)
	if row.Phase != "dialog" || string(row.Dialog) != string(input) || row.OnComputer {
		t.Fatalf("row = %+v", row)
	}
}

func TestDialogChoicesMatchDesktop(t *testing.T) {
	for kind, want := range map[string][]string{"refusal": {"retry_fallback", "edit_prompt"}, "autoMode": {"continue", "interrupt"}, "trust": {"trust", "decline"}} {
		got := dialogChoices[kind]
		if len(got) != 2 || got[0] != want[0] || got[1] != want[1] {
			t.Fatalf("%s choices = %v", kind, got)
		}
	}
	if dialogNotice(json.RawMessage(`{"kind":"refusal","fallbackModel":"claude-sonnet-5-5"}`)) == "" {
		t.Fatal("refusal dialog has no notice")
	}
}
