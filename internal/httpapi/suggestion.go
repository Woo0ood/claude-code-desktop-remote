package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"sync"
	"time"

	"ccdr/internal/desktop"
)

const suggestionTTL = 1500 * time.Millisecond

type SuggestionAPI struct {
	reader *desktop.Reader

	mu    sync.Mutex
	cache map[string]*suggestionRead
}

type suggestionRead struct {
	done       chan struct{}
	expires    time.Time
	suggestion json.RawMessage
	err        error
}

func NewSuggestionAPI(reader *desktop.Reader) *SuggestionAPI {
	return &SuggestionAPI{reader: reader, cache: make(map[string]*suggestionRead)}
}

func (a *SuggestionAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/ext/suggestion": a.get,
	}
}

func (a *SuggestionAPI) get(w http.ResponseWriter, r *http.Request) {
	id := r.URL.Query().Get("id")
	if id == "" || utf16Length(id) > 128 {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}

	ctx := r.Context()
	a.mu.Lock()
	now := time.Now()
	for key, entry := range a.cache {
		if !entry.expires.IsZero() && !entry.expires.After(now) {
			delete(a.cache, key)
		}
	}
	read := a.cache[id]
	if read == nil {
		read = &suggestionRead{done: make(chan struct{})}
		a.cache[id] = read
		// Other callers can still use this read if the first phone leaves.
		go a.load(context.WithoutCancel(ctx), id, read)
	}
	a.mu.Unlock()

	select {
	case <-read.done:
		if read.err != nil {
			discoveryDesktopError(w, read.err)
			return
		}
		writeDiscoveryJSON(w, http.StatusOK, struct {
			OK         bool            `json:"ok"`
			Suggestion json.RawMessage `json:"suggestion"`
		}{true, read.suggestion})
	case <-ctx.Done():
		discoveryDesktopError(w, ctx.Err())
	}
}

func (a *SuggestionAPI) load(ctx context.Context, id string, read *suggestionRead) {
	ctx, cancel := context.WithTimeout(ctx, desktopReadBudget)
	defer cancel()
	read.err = a.reader.Read(ctx, "getSession", "read_suggestion", &read.suggestion, id)
	a.mu.Lock()
	defer a.mu.Unlock()
	if read.err != nil || a.reader.UsesHost() {
		delete(a.cache, id)
	} else {
		read.expires = time.Now().Add(suggestionTTL)
	}
	close(read.done)
}
