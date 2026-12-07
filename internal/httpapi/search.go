package httpapi

import (
	"context"
	"net/http"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"unicode"
	"unicode/utf16"
	"unicode/utf8"

	"ccdr/internal/sessions"
)

type discoverySearchHit struct {
	ID          string   `json:"id"`
	Title       string   `json:"title"`
	CWD         *string  `json:"cwd"`
	Folder      *string  `json:"folder"`
	Archived    bool     `json:"archived"`
	Snippet     string   `json:"snippet"`
	Matches     [][2]int `json:"matches"`
	At          int64    `json:"at"`
	ParentTitle string   `json:"parentTitle,omitempty"`
	HasParent   bool     `json:"hasParent,omitempty"`
	SideChat    bool     `json:"sideChat,omitempty"`
}

type searchRequest struct {
	Query           string `json:"-"`
	Limit           int    `json:"limit"`
	IncludeArchived bool   `json:"includeArchived"`
}

type searchFlights struct {
	mu      sync.Mutex
	pending map[searchRequest]*searchFlight
}

type searchFlight struct {
	done chan struct{}
	hits []discoverySearchHit
	err  error
}

func (d *DiscoveryAPI) search(w http.ResponseWriter, r *http.Request) {
	params := r.URL.Query()
	query := strings.TrimFunc(params.Get("q"), jsSpace)
	if utf8.RuneCountInString(query) < 2 {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	pattern, err := regexp.Compile("(?i)" + regexp.QuoteMeta(query))
	if err != nil {
		apiError(w, http.StatusBadRequest, "BAD_REQUEST")
		return
	}
	options := searchRequest{query, searchLimit(params.Get("limit")), params.Get("archived") == "1"}
	ctx := r.Context()
	d.searches.mu.Lock()
	flight := d.searches.pending[options]
	if flight == nil {
		if d.searches.pending == nil {
			d.searches.pending = make(map[searchRequest]*searchFlight)
		}
		flight = &searchFlight{done: make(chan struct{})}
		d.searches.pending[options] = flight
		go d.completeSearch(context.WithoutCancel(ctx), options, pattern, flight)
	}
	d.searches.mu.Unlock()

	select {
	case <-ctx.Done():
		return
	case <-flight.done:
	}
	if flight.err != nil {
		discoveryDesktopError(w, flight.err)
		return
	}
	writeDiscoveryJSON(w, http.StatusOK, struct {
		OK   bool                 `json:"ok"`
		Hits []discoverySearchHit `json:"hits"`
	}{true, flight.hits})
}

func (d *DiscoveryAPI) completeSearch(ctx context.Context, options searchRequest, pattern *regexp.Regexp, flight *searchFlight) {
	ctx, cancel := context.WithTimeout(ctx, discoveryReadTimeout)
	defer cancel()
	flight.hits, flight.err = d.searchHits(ctx, options, pattern)
	d.searches.mu.Lock()
	delete(d.searches.pending, options)
	close(flight.done)
	d.searches.mu.Unlock()
}

func (d *DiscoveryAPI) searchHits(ctx context.Context, options searchRequest, pattern *regexp.Regexp) ([]discoverySearchHit, error) {
	var hits []struct {
		SessionID      string `json:"sessionId"`
		Snippet        string `json:"snippet"`
		LastActivityAt int64  `json:"lastActivityAt"`
	}
	if err := d.desktop.Read(ctx, "searchSessions", "search_sessions", &hits, options.Query, options); err != nil {
		return nil, err
	}
	// Search may load archived records in Desktop. Refresh after it returns.
	rows, err := d.sessions.List(ctx, true)
	if err != nil {
		return nil, err
	}
	byID := make(map[string]sessions.Session, len(rows))
	for _, row := range rows {
		byID[row.ID] = row
	}
	seen := make(map[string]bool)
	results := make([]discoverySearchHit, 0, min(len(hits), options.Limit))
	for _, hit := range hits {
		row, found := byID[hit.SessionID]
		if !found || seen[hit.SessionID] || (row.Archived && !options.IncludeArchived) {
			continue
		}
		seen[hit.SessionID] = true
		result := discoverySearchHit{
			ID: row.ID, Title: row.Title, Archived: row.Archived, Snippet: hit.Snippet,
			Matches: searchMatches(pattern, hit.Snippet), At: hit.LastActivityAt,
			HasParent: row.Parent.ID != "", ParentTitle: byID[row.Parent.ID].Title, SideChat: row.SideChat,
		}
		if row.CWD != "" {
			folder := filepath.Base(row.CWD)
			if folder == string(filepath.Separator) {
				folder = ""
			}
			result.CWD, result.Folder = &row.CWD, &folder
		}
		results = append(results, result)
		if len(results) == options.Limit {
			break
		}
	}
	return results, nil
}

func searchLimit(value string) int {
	if value == "" || strings.ContainsFunc(value, func(r rune) bool { return r < '0' || r > '9' }) {
		return 30
	}
	value = strings.TrimLeft(value, "0")
	if len(value) > 2 {
		return 50
	}
	n, _ := strconv.Atoi(value)
	return min(50, max(1, n))
}

func searchMatches(pattern *regexp.Regexp, snippet string) [][2]int {
	indices := pattern.FindAllStringIndex(snippet, -1)
	matches := make([][2]int, 0, len(indices))
	byteEnd, utf16End := 0, 0
	for _, pair := range indices {
		start := utf16End + utf16Length(snippet[byteEnd:pair[0]])
		utf16End = start + utf16Length(snippet[pair[0]:pair[1]])
		byteEnd = pair[1]
		matches = append(matches, [2]int{start, utf16End})
	}
	return matches
}

func utf16Length(text string) int {
	length := 0
	for _, r := range text {
		length += utf16.RuneLen(r)
	}
	return length
}

func jsSpace(r rune) bool {
	return r == '\uFEFF' || (r != '\u0085' && unicode.IsSpace(r))
}
