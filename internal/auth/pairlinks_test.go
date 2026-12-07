package auth

import "testing"

func TestPairLinksFollowPublicURLChanges(t *testing.T) {
	links := NewPairLinks("127.0.0.1:8790", "", NewPairCodes(&Limiter{}))
	_, _, before := links.Issue()
	if len(before) != 1 || before[0].Kind != "local" {
		t.Fatalf("before = %+v", before)
	}
	links.SetPublic("https://ccdr.example.com")
	_, _, after := links.Issue()
	if len(after) != 2 || after[0].Kind != "public" || after[0].URL[:len("https://ccdr.example.com/p/")] != "https://ccdr.example.com/p/" {
		t.Fatalf("after = %+v", after)
	}
	links.SetPublic("")
	if _, _, cleared := links.Issue(); len(cleared) != 1 {
		t.Fatalf("cleared = %+v", cleared)
	}
}
