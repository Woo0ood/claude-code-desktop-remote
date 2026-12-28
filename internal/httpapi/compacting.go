package httpapi

import "time"

// compactingGrace shows a running /compact before the session list's running flag, which is
// scraped far less often than the transcript changes, catches up with the command.
const compactingGrace = 45 * time.Second

// compactTookBackSlack is how far from a cancellation of ours the compacting time that the
// cancellation's dequeue row left still counts as that cancellation.
const compactTookBackSlack = 5 * time.Second

// compactingSince reports an in-flight /compact from the transcript when the session's list
// row agrees it is working, or the command was taken within the grace window.
func compactingSince(raw *int64, running bool, now time.Time) *int64 {
	if raw == nil {
		return nil
	}
	if running || now.Sub(time.UnixMilli(*raw)) < compactingGrace {
		return raw
	}
	return nil
}

// noteCompactTookBack records that a queued /compact was taken back at ms. Claude writes the same
// unnamed dequeue for taking the command back as for starting it, so the transcript alone cannot
// tell the two apart; the compacting time that dequeue left is ignored instead (see compacting).
func (a *ReadAPI) noteCompactTookBack(session string, ms int64) {
	a.tookBackMu.Lock()
	defer a.tookBackMu.Unlock()
	if a.compactTookBack == nil {
		a.compactTookBack = make(map[string]int64)
	}
	a.compactTookBack[session] = ms
}

// compacting reports an in-flight /compact for one session: compactingSince, minus a queued
// /compact CCDR itself took back before it ran.
func (a *ReadAPI) compacting(session string, raw *int64, running bool, now time.Time) *int64 {
	if raw == nil {
		return nil
	}
	slack := compactTookBackSlack.Milliseconds()
	a.tookBackMu.Lock()
	at, ok := a.compactTookBack[session]
	a.tookBackMu.Unlock()
	if ok && *raw >= at-slack && *raw <= at+slack {
		return nil
	}
	return compactingSince(raw, running, now)
}
