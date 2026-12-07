package desktop

import (
	"testing"
	"time"
)

func TestUIIdleGateFollowsSetting(t *testing.T) {
	gate := 120
	u := newUI(nil, func() (time.Duration, error) { return 30 * time.Second, nil }, func() int { return gate })
	if u.Idle() {
		t.Fatal("idle for 30s should not pass a 120s gate")
	}
	gate = 10
	if !u.Idle() {
		t.Fatal("idle for 30s should pass a 10s gate after the setting changes")
	}
	gate = 0
	if !u.Idle() {
		t.Fatal("a 0s gate is always idle")
	}
}
