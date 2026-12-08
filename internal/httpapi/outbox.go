package httpapi

import (
	"cmp"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"time"

	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
	"ccdr/internal/store"
)

const (
	outboxKeep           = 7 * 24 * time.Hour
	outboxCompletedLimit = 500
)

type pcOutboxItem struct {
	ID           string  `json:"id"`
	Session      string  `json:"session"`
	Text         string  `json:"text"`
	At           int64   `json:"at"`
	Delivery     *string `json:"delivery"`
	State        string  `json:"state"`
	Error        *string `json:"error"`
	AgeMS        int64   `json:"ageMs"`
	Suspect      bool    `json:"suspect"`
	HeldLong     bool    `json:"heldLong"`
	Held         bool    `json:"held"`
	Accepted     bool    `json:"accepted"`
	NotDelivered bool    `json:"notDelivered"`
	Resent       bool    `json:"resent"`
	Redelivered  bool    `json:"redelivered"`
}

type sendAttempt struct {
	At         int64
	Token      string `json:",omitempty"`
	Boundary   sessions.TranscriptBoundary
	Before     desktop.SendState
	Process    string
	Transport  string
	Prefix     string `json:",omitempty"`
	LegacyBody string `json:"Body,omitempty"` // Preserved only if an older body cannot be reconstructed.
	Outcome    string // writing, unknown, acknowledged, or rejected
	Resend     bool
}

type outboxEntry struct {
	pcOutboxItem
	Origin      Origin
	CMID        string
	JobID       string
	Attachments []string
	Attempt     *sendAttempt
	Previous    *sendAttempt
	UUID        string
	Result      *SendResult
	RetryAt     int64
	FinishedAt  int64
	ConfirmedBy transcriptLineID
	QueueAction string
	Version     uint64
}

// Older outboxes stored both the original text and the rendered wire body.
func (e *outboxEntry) UnmarshalJSON(data []byte) error {
	type entry outboxEntry
	var saved struct {
		*entry
		Original *string
	}
	saved.entry = (*entry)(e)
	if err := json.Unmarshal(data, &saved); err != nil {
		return err
	}
	if e.Attempt != nil && e.Attempt.Outcome == "rejected" && e.State == "pending" {
		e.State = "failed"
		e.FinishedAt = e.Attempt.At
		e.Error = optionalString("BRIDGE_REJECTED")
		e.Result = resultFor(*e, "BRIDGE_REJECTED")
	}
	if e.Result != nil {
		e.Result.Text = nil
	}
	if saved.Original != nil {
		e.Text = *saved.Original
		for _, attempt := range []*sendAttempt{e.Attempt, e.Previous} {
			if attempt == nil || attempt.LegacyBody == "" {
				continue
			}
			if attempt.LegacyBody == sendBody(e.Text, e.Attachments) {
				attempt.LegacyBody = ""
				continue
			}
			text := attempt.LegacyBody
			if len(e.Attachments) != 0 {
				text = strings.TrimPrefix(text, sendBody("", e.Attachments)+"\n")
			}
			prefix, rest, ok := strings.Cut(text, "\n")
			if ok && strings.HasPrefix(prefix, "[Redelivered by Claude Code Desktop Remote at ") && rest == e.Text {
				attempt.Prefix = prefix + "\n"
				attempt.LegacyBody = ""
			}
		}
	}
	return nil
}

func (e outboxEntry) wireBody(attempt *sendAttempt, paths []string) string {
	if attempt.LegacyBody != "" {
		return attempt.LegacyBody
	}
	return sendBody(attempt.Prefix+e.Text, paths)
}

type outboxFile struct {
	Entries []outboxEntry `json:"entries"`
}

type sendKey struct{ device, cmid string }

type outbox struct {
	mu      sync.Mutex
	path    string
	entries []outboxEntry
	index   map[string]int
	dedup   map[sendKey]int
	changed chan struct{}
}

func openOutbox(home string) (*outbox, error) {
	dir := filepath.Join(home, "state")
	if err := os.MkdirAll(dir, 0700); err != nil {
		return nil, err
	}
	b := &outbox{path: filepath.Join(dir, "outbox.json"), changed: make(chan struct{})}
	var file outboxFile
	if err := store.ReadJSON(b.path, &file); err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	seen := make(map[string]bool)
	keys := make(map[sendKey]bool)
	for _, e := range file.Entries {
		key := sendKey{e.Origin.DeviceID, e.CMID}
		if e.ID == "" || e.JobID == "" || e.Session == "" || seen[e.ID] || (e.CMID != "" && keys[key]) {
			return nil, errors.New("invalid PC outbox record")
		}
		seen[e.ID] = true
		keys[key] = true
	}
	b.setEntries(file.Entries)
	return b, nil
}

func (b *outbox) setEntries(entries []outboxEntry) {
	b.entries = entries
	b.index = make(map[string]int, len(entries))
	b.dedup = make(map[sendKey]int, len(entries))
	for i, e := range entries {
		b.index[e.ID] = i
		if e.CMID != "" {
			b.dedup[sendKey{e.Origin.DeviceID, e.CMID}] = i
		}
	}
}

// All mutations write a fresh slice before publishing it in memory.
func (b *outbox) commitLocked(entries []outboxEntry) error {
	if err := store.WriteJSON(b.path, outboxFile{Entries: entries}); err != nil {
		return err
	}
	b.setEntries(entries)
	close(b.changed)
	b.changed = make(chan struct{})
	return nil
}

func (b *outbox) lookup(origin Origin, cmid string) (outboxEntry, bool) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.lookupLocked(origin, cmid)
}

func (b *outbox) lookupLocked(origin Origin, cmid string) (outboxEntry, bool) {
	i, ok := b.dedup[sendKey{origin.DeviceID, cmid}]
	if !ok {
		return outboxEntry{}, false
	}
	return b.entries[i], true
}

func (b *outbox) get(id string) (outboxEntry, <-chan struct{}) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i, ok := b.index[id]
	if !ok {
		return outboxEntry{}, b.changed
	}
	return b.entries[i], b.changed
}

func (e outboxEntry) canRetry(jobID string) bool {
	return jobID != "" && e.JobID == jobID && e.State == "failed" && !e.Accepted && e.Result != nil && !e.Result.OK
}

func (b *outbox) add(e outboxEntry, retryJobID string) (outboxEntry, bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	key := sendKey{e.Origin.DeviceID, e.CMID}
	i, exists := b.dedup[key]
	if exists && !b.entries[i].canRetry(retryJobID) {
		return b.entries[i], true, nil
	}
	if !exists && retryJobID != "" {
		return outboxEntry{}, false, &sendProblem{404, "NO_SUCH_MESSAGE"}
	}
	pending := 0
	for _, entry := range b.entries {
		if entry.Origin.DeviceID == e.Origin.DeviceID && entry.State == "pending" {
			pending++
		}
	}
	if pending >= devicePendingSends {
		return outboxEntry{}, false, &sendProblem{429, "OUTBOX_FULL"}
	}
	e.Version = 1
	next := slices.Clone(b.entries)
	if exists {
		// Keep the outbox identity and invalidate any snapshots of the previous attempt.
		// A retry joins the queue after messages admitted in the meantime.
		e.ID, e.Version = next[i].ID, next[i].Version+1
		next = slices.Delete(next, i, i+1)
	}
	return e, false, b.commitLocked(append(next, e))
}

var errOutboxChanged = errors.New("outbox record changed")

func (b *outbox) update(e outboxEntry) (bool, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	i, ok := b.index[e.ID]
	if !ok || b.entries[i].Version != e.Version {
		return false, errOutboxChanged
	}
	firstResult := e.Result != nil && b.entries[i].Result == nil
	e.Version++
	next := slices.Clone(b.entries)
	next[i] = e
	return firstResult, b.commitLocked(next)
}

func (b *outbox) sessionEntries(session string) []outboxEntry {
	b.mu.Lock()
	defer b.mu.Unlock()
	var entries []outboxEntry
	for _, e := range b.entries {
		if e.Session == session {
			entries = append(entries, e)
		}
	}
	return entries
}

func (b *outbox) pending(now time.Time) []pcOutboxItem {
	b.mu.Lock()
	defer b.mu.Unlock()
	items := make([]pcOutboxItem, 0)
	for i := len(b.entries) - 1; i >= 0; i-- {
		e := b.entries[i]
		if e.State == "pending" || e.State == "failed" {
			item := e.pcOutboxItem
			item.Text = sendBody(e.Text, e.Attachments)
			item.AgeMS = max(0, now.UnixMilli()-item.At)
			items = append(items, item)
		}
	}
	return items
}

func (b *outbox) expire(now time.Time, protected func(string) bool) error {
	b.mu.Lock()
	defer b.mu.Unlock()
	cutoff := now.Add(-outboxKeep).UnixMilli()
	keep := make([]outboxEntry, 0, len(b.entries))
	// Completion order can differ from admission order across sessions.
	var completed []int
	for i, e := range b.entries {
		if e.FinishedAt >= cutoff && (e.State == "confirmed" || e.State == "cancelled") {
			completed = append(completed, i)
		}
	}
	slices.SortStableFunc(completed, func(i, j int) int {
		return cmp.Compare(b.entries[i].FinishedAt, b.entries[j].FinishedAt)
	})
	completed = completed[max(0, len(completed)-outboxCompletedLimit):]
	slices.Sort(completed)
	for i, e := range b.entries {
		if e.State == "confirmed" || e.State == "cancelled" {
			if _, ok := slices.BinarySearch(completed, i); !ok {
				continue
			}
		} else if e.At <= cutoff && (protected == nil || !protected(e.Session)) {
			continue
		}
		keep = append(keep, e)
	}
	if len(keep) == len(b.entries) {
		return nil
	}
	return b.commitLocked(keep)
}

func sendJobID() string {
	var b [6]byte
	rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

func newMessageUUID() string {
	var b [16]byte
	rand.Read(b[:])
	b[6] = b[6]&0x0f | 0x40
	b[8] = b[8]&0x3f | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[:4], b[4:6], b[6:8], b[8:10], b[10:])
}
