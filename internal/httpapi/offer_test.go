package httpapi

import (
	"encoding/json"
	"testing"
)

func TestLiveRowShowsSessionOffer(t *testing.T) {
	offer := pendingTool{RequestID: "task_1", Offer: true, Input: json.RawMessage(`{"title":"Show sent messages at once"}`)}
	row := makeLiveRow(SlimSession{Running: true}, nil, nil, nil, []pendingTool{offer})
	if row.Phase != "offer" || row.Offer == nil || row.Offer.TaskID != "task_1" || row.Offer.Title != "Show sent messages at once" {
		t.Fatalf("row = %+v, offer = %+v", row, row.Offer)
	}
	if row.Approval != nil || row.Question != nil || row.OnComputer {
		t.Fatalf("offer row also reports another prompt: %+v", row)
	}
}
