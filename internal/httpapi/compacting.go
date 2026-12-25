package httpapi

import "time"

// compactingGrace shows a running /compact before the session list's running flag, which is
// scraped far less often than the transcript changes, catches up with the command.
const compactingGrace = 45 * time.Second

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
