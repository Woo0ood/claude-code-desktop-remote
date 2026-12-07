package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sync"
	"time"

	"ccdr/internal/cdp"
	"ccdr/internal/desktop"
	"ccdr/internal/sessions"
	"ccdr/internal/store"
)

const (
	renameMaxAge        = 6 * time.Hour
	renameDrainInterval = 45 * time.Second
	renameMaxAttempts   = 3
)

var errRenameExpired = errors.New("queued rename expired")

type queuedRename struct {
	ID          string    `json:"id"`
	Session     string    `json:"session"`
	Title       string    `json:"title"`
	SeenTitle   *string   `json:"seenTitle,omitempty"`
	RequestedAt time.Time `json:"requestedAt"`
	Attempts    int       `json:"attempts"`
	InFlight    bool      `json:"inFlight,omitempty"`
}

type renameQueueFile struct {
	Items []queuedRename `json:"items"`
}

type renameQueue struct {
	path  string
	mu    sync.Mutex
	items []queuedRename
}

func openRenameQueue(path string) (*renameQueue, error) {
	var data renameQueueFile
	if err := store.ReadJSON(path, &data); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return &renameQueue{path: path, items: data.Items}, nil
}

func (q *renameQueue) save(items []queuedRename) error {
	if err := os.MkdirAll(filepath.Dir(q.path), 0o700); err != nil {
		return err
	}
	if err := store.WriteJSON(q.path, renameQueueFile{Items: items}); err != nil {
		return err
	}
	q.items = items
	return nil
}

func (q *renameQueue) lookup(id, title, seenTitle string, now time.Time) (queuedRename, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	return q.find(id, title, seenTitle, now)
}

func (q *renameQueue) find(id, title, seenTitle string, now time.Time) (queuedRename, bool) {
	for _, item := range q.items {
		if item.Session == id && item.Title == title && item.SeenTitle != nil && *item.SeenTitle == seenTitle && !item.expired(now) {
			return item, true
		}
	}
	return queuedRename{}, false
}

func (q *renameQueue) enqueue(id, title, seenTitle string, now time.Time) (queuedRename, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if item, found := q.find(id, title, seenTitle, now); found {
		return item, nil
	}
	var idBytes [6]byte
	rand.Read(idBytes[:])
	item := queuedRename{
		ID: hex.EncodeToString(idBytes[:]), Session: id, Title: title, SeenTitle: &seenTitle, RequestedAt: now,
	}
	return item, q.save(append(slices.Clone(q.items), item))
}

func (item queuedRename) expired(now time.Time) bool {
	return !now.Before(item.RequestedAt.Add(renameMaxAge)) || item.Attempts >= renameMaxAttempts
}

func (q *renameQueue) pending(now time.Time) ([]queuedRename, error) {
	q.mu.Lock()
	defer q.mu.Unlock()
	items := slices.DeleteFunc(slices.Clone(q.items), func(item queuedRename) bool { return item.expired(now) || item.SeenTitle == nil })
	if len(items) != len(q.items) {
		if err := q.save(items); err != nil {
			return nil, err
		}
	}
	return slices.DeleteFunc(slices.Clone(items), func(item queuedRename) bool { return item.InFlight }), nil
}

func (q *renameQueue) markInFlight(id string, now time.Time) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.IndexFunc(q.items, func(item queuedRename) bool { return item.ID == id })
	if i == -1 || q.items[i].expired(now) || q.items[i].InFlight {
		return errRenameExpired
	}
	items := slices.Clone(q.items)
	items[i].InFlight = true
	return q.save(items)
}

func (q *renameQueue) finish(id string, err error) error {
	q.mu.Lock()
	defer q.mu.Unlock()
	i := slices.IndexFunc(q.items, func(item queuedRename) bool { return item.ID == id })
	if i == -1 {
		return nil
	}
	items := slices.Clone(q.items)
	switch {
	case errors.Is(err, cdp.ErrNoReply) && !errors.Is(err, cdp.ErrUnavailable):
		// Retain the unknown result across restart and skip it on future drains.
		items[i].InFlight = true
	case !items[i].InFlight && (errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded)):
		return nil
	case !items[i].InFlight && errors.Is(err, desktop.ErrIdleTimeout) && items[i].Attempts+1 < renameMaxAttempts:
		items[i].Attempts++
	default:
		items = slices.Delete(items, i, i+1)
	}
	return q.save(items)
}

func (a *SessionActionsAPI) drainRenames(ctx context.Context, now time.Time) error {
	start := time.Now()
	items, err := a.queue.pending(now)
	if err != nil || len(items) == 0 {
		return err
	}
	rows, err := a.jobs.api.sessions.List(ctx, true)
	if err != nil {
		return err
	}
	for _, item := range items {
		if ctx.Err() != nil || !a.desktop.Idle() {
			break
		}
		if item.expired(now.Add(time.Since(start))) {
			continue
		}
		if !slices.ContainsFunc(rows, func(row sessions.Session) bool {
			return row.ID == item.Session && row.Title == *item.SeenTitle
		}) {
			if err := a.queue.finish(item.ID, desktop.ErrWindowChanged); err != nil {
				return err
			}
			continue
		}
		err := a.desktop.ReplayRename(ctx, item.Session, item.Title, item.SeenTitle, func() error {
			return a.queue.markInFlight(item.ID, now.Add(time.Since(start)))
		})
		if saveErr := a.queue.finish(item.ID, err); saveErr != nil {
			return saveErr
		}
	}
	return ctx.Err()
}
