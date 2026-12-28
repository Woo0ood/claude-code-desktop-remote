package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"ccdr/internal/auth"
	"ccdr/internal/sessions"
)

const (
	streamPollInterval = 2500 * time.Millisecond
	streamPingInterval = 20 * time.Second
	streamWriteTimeout = 5 * time.Second
	streamListLimit    = 80
	streamTailLimit    = 60
	streamWatchBudget  = 250 * time.Millisecond
	streamWatchLimit   = 4
	streamsPerDevice   = 4
	streamEventLimit   = 256
	uiResultTTL        = 5 * time.Minute
)

type streamList struct {
	order []string
	rows  map[string]json.RawMessage
	full  []json.RawMessage
}

func newStreamList(view []SlimSession) *streamList {
	size := min(len(view), streamListLimit)
	list := &streamList{
		order: make([]string, 0, size),
		rows:  make(map[string]json.RawMessage, size),
		full:  make([]json.RawMessage, 0, size),
	}
	for _, row := range view {
		if row.Archived {
			continue
		}
		encoded, _ := json.Marshal(row)
		list.order = append(list.order, row.ID)
		list.rows[row.ID] = encoded
		list.full = append(list.full, encoded)
		if len(list.order) == streamListLimit {
			break
		}
	}
	return list
}

func (list *streamList) update(previous *streamList, delta bool) any {
	if previous != nil {
		changed := make([]json.RawMessage, 0)
		for _, id := range list.order {
			if !bytes.Equal(list.rows[id], previous.rows[id]) {
				changed = append(changed, list.rows[id])
			}
		}
		if len(changed) == 0 && slices.Equal(list.order, previous.order) {
			return nil
		}
		if delta {
			return struct {
				Delta bool              `json:"delta"`
				Order []string          `json:"order"`
				Rows  []json.RawMessage `json:"rows"`
			}{true, list.order, changed}
		}
	}
	return struct {
		Sessions []json.RawMessage `json:"sessions"`
	}{list.full}
}

type streamMessages struct {
	ID              string                    `json:"id"`
	Messages        []sessions.Message        `json:"messages"`
	StartByte       *int64                    `json:"startByte"`
	HasMore         bool                      `json:"hasMore"`
	PendingQuestion *sessions.PendingQuestion `json:"pendingQuestion"`
	Meta            *SlimSession              `json:"meta"`
	Compacting      *int64                    `json:"compacting,omitempty"`
}

type streamTail struct {
	stamp          sessions.Stamp
	processCrashed bool
	// running is the session list's view of the row when frame was built; a change
	// re-evaluates whether a transcript's /compact is still in flight.
	running bool
	// compactingUntil bounds how long a /compact reads as in flight without the list's running flag.
	compactingUntil time.Time
	frame           []byte
}

type streamWatch struct {
	ctx    context.Context
	cancel context.CancelFunc
	refs   int
	busy   bool
	tail   *streamTail
}

// streamTailReader produces one watched transcript update within ctx's budget.
type streamTailReader func(ctx context.Context, row sessions.Session, meta *SlimSession, prior *streamTail) *streamTail

type streamSubscription struct {
	watchIDs []string
	watches  []*streamWatch
	origin   Origin
	ready    chan struct{}
	events   [][]byte
	overflow bool
}

type recentUIResult struct {
	origin Origin
	frame  []byte
	at     time.Time
}

type streamHub struct {
	mu      sync.Mutex
	subs    map[*streamSubscription]struct{}
	counts  map[string]int
	watches map[string]*streamWatch
	wake    chan struct{}
	latest  *streamList
	recent  []recentUIResult
}

func parseWatch(watch string) []string {
	var ids []string
	for id := range strings.SplitSeq(watch, ",") {
		if id == "" || slices.Contains(ids, id) {
			continue
		}
		ids = append(ids, id)
		if len(ids) == streamWatchLimit {
			break
		}
	}
	return ids
}

func (a *ReadAPI) subscribeStream(watchIDs []string, origin Origin) *streamSubscription {
	hub := &a.streams
	hub.mu.Lock()
	defer hub.mu.Unlock()

	if hub.counts[origin.DeviceID] >= streamsPerDevice {
		return nil
	}
	if hub.counts == nil {
		hub.counts = make(map[string]int)
		hub.watches = make(map[string]*streamWatch)
	}
	hub.counts[origin.DeviceID]++
	sub := &streamSubscription{
		watchIDs: watchIDs,
		watches:  make([]*streamWatch, 0, len(watchIDs)),
		origin:   origin,
		ready:    make(chan struct{}, 1),
	}
	for _, id := range watchIDs {
		current := hub.watches[id]
		if current == nil {
			ctx, cancel := context.WithCancel(a.ctx)
			current = &streamWatch{ctx: ctx, cancel: cancel}
			hub.watches[id] = current
		}
		current.refs++
		sub.watches = append(sub.watches, current)
	}
	hub.pruneResults(time.Now())
	for _, result := range hub.recent {
		if result.origin == origin {
			sub.events = append(sub.events, result.frame)
		}
	}
	if len(sub.events) > 0 || hub.latest != nil {
		signalStream(sub.ready)
	}
	if hub.wake == nil {
		hub.wake = make(chan struct{}, 1)
		hub.subs = make(map[*streamSubscription]struct{})
		go a.runStreamPoller(hub.wake, a.readStreamTail)
	}
	hub.subs[sub] = struct{}{}
	signalStream(hub.wake)
	return sub
}

// Publish queues an event for one authenticated tab. Outbox and alert can
// also be broadcast to all authenticated streams by passing a nil origin.
func (a *ReadAPI) Publish(origin *Origin, event string, value any) {
	frame, err := streamFrame(event, value)
	if err != nil {
		a.logger.Printf("encode stream event %q: %v", event, err)
		return
	}
	a.streams.publish(origin, event, frame)
}

func (hub *streamHub) publish(origin *Origin, event string, frame []byte) {
	if origin == nil {
		if event != "outbox" && event != "alert" {
			return
		}
	} else if origin.DeviceID == "" || origin.Client == "" {
		return
	}
	hub.mu.Lock()
	defer hub.mu.Unlock()
	if event == "uiresult" {
		now := time.Now()
		hub.pruneResults(now)
		if len(hub.recent) == streamEventLimit {
			hub.recent = slices.Delete(hub.recent, 0, 1)
		}
		hub.recent = append(hub.recent, recentUIResult{origin: *origin, frame: frame, at: now})
	}
	for sub := range hub.subs {
		if origin != nil && sub.origin != *origin {
			continue
		}
		if len(sub.events) == streamEventLimit {
			// Disconnect this slow writer so its tab can reconnect and replay.
			sub.overflow = true
		} else if !sub.overflow {
			sub.events = append(sub.events, frame)
		}
		signalStream(sub.ready)
	}
}

func (hub *streamHub) pruneResults(now time.Time) {
	expired := 0
	for expired < len(hub.recent) && now.Sub(hub.recent[expired].at) >= uiResultTTL {
		expired++
	}
	hub.recent = slices.Delete(hub.recent, 0, expired)
}

func (hub *streamHub) unsubscribe(sub *streamSubscription) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	delete(hub.subs, sub)
	id := sub.origin.DeviceID
	hub.counts[id]--
	if hub.counts[id] == 0 {
		delete(hub.counts, id)
	}
	for i, watch := range sub.watches {
		watch.refs--
		if watch.refs == 0 {
			watch.cancel()
			delete(hub.watches, sub.watchIDs[i])
		}
	}
	if len(hub.subs) == 0 && hub.wake != nil {
		signalStream(hub.wake)
	}
}

func signalStream(ch chan<- struct{}) {
	select {
	case ch <- struct{}{}:
	default:
	}
}

func (a *ReadAPI) runStreamPoller(wake <-chan struct{}, readTail streamTailReader) {
	hub := &a.streams
	// Check only open transcripts between the regular session-list updates.
	// Keep the expensive Desktop snapshot and list encoding at their old rate.
	steps := 1
	if runtime.GOOS == "windows" {
		steps = 5
	}
	tick := time.NewTicker(streamPollInterval / time.Duration(steps))
	defer tick.Stop()
	var view []SlimSession
	var step int
	for {
		tailOnly := false
		select {
		case <-a.ctx.Done():
		case <-wake:
		case <-tick.C:
			step = (step + 1) % steps
			tailOnly = step != 0
		}

		hub.mu.Lock()
		if len(hub.subs) == 0 || a.ctx.Err() != nil {
			hub.latest = nil
			hub.wake = nil
			hub.mu.Unlock()
			return
		}
		watched := len(hub.watches) != 0
		hub.mu.Unlock()

		if tailOnly {
			if watched && view != nil {
				a.pollStreamWatches(view, readTail)
			}
			continue
		}
		var err error
		view, err = a.sessionView(a.ctx)
		if err != nil {
			if a.ctx.Err() == nil {
				a.logger.Printf("stream sessions: %v", err)
			}
			continue
		}
		list := newStreamList(view)
		hub.mu.Lock()
		hub.latest = list
		for sub := range hub.subs {
			// Handlers compare the latest state with what they sent.
			signalStream(sub.ready)
		}
		hasWatches := len(hub.watches) != 0
		hub.mu.Unlock()
		if hasWatches {
			a.pollStreamWatches(view, readTail)
		}
	}
}

func (a *ReadAPI) pollStreamWatches(view []SlimSession, readTail streamTailReader) {
	records, err := a.sessions.List(a.ctx, false)
	if err != nil {
		return
	}
	meta := make(map[string]*SlimSession, len(view))
	for i := range view {
		meta[view[i].ID] = &view[i]
	}
	hub := &a.streams
	hub.mu.Lock()
	defer hub.mu.Unlock()
	active := make(map[string]bool, len(hub.watches))
	for _, row := range records {
		watch := hub.watches[row.ID]
		if watch == nil {
			continue
		}
		active[row.ID] = true
		if watch.busy {
			continue
		}
		watch.busy = true
		go hub.updateStreamWatch(watch, row, meta[row.ID], watch.tail, readTail)
	}
	for id, watch := range hub.watches {
		if !active[id] && !watch.busy {
			watch.tail = nil
		}
	}
}

func (hub *streamHub) updateStreamWatch(watch *streamWatch, row sessions.Session, meta *SlimSession, prior *streamTail, readTail streamTailReader) {
	ctx, cancel := context.WithTimeout(watch.ctx, streamWatchBudget)
	defer cancel()
	tail := readTail(ctx, row, meta, prior)

	hub.mu.Lock()
	defer hub.mu.Unlock()
	watch.busy = false
	if ctx.Err() != nil || tail == watch.tail {
		return
	}
	watch.tail = tail
	for sub := range hub.subs {
		if slices.Contains(sub.watches, watch) {
			signalStream(sub.ready)
		}
	}
}

func (a *ReadAPI) readStreamTail(ctx context.Context, row sessions.Session, meta *SlimSession, prior *streamTail) *streamTail {
	stamp, found := a.sessions.TranscriptStamp(row)
	crashed := meta != nil && meta.ProcessCrashed
	running := meta != nil && meta.Running
	if prior != nil && prior.stamp == stamp && prior.processCrashed == crashed && prior.running == running &&
		(prior.compactingUntil.IsZero() || time.Now().Before(prior.compactingUntil)) {
		return prior
	}
	var page sessions.Transcript
	var question *sessions.PendingQuestion
	if found {
		page = a.sessions.TranscriptContext(ctx, row, streamTailLimit, nil)
		if !page.OK {
			return prior
		}
		question = a.sessions.PendingQuestionContext(ctx, row)
	} else {
		if !crashed || prior != nil && prior.stamp != (sessions.Stamp{}) {
			return nil
		}
		// The first turn can crash before Claude creates a transcript.
		page.Messages = []sessions.Message{}
	}
	if ctx.Err() != nil {
		return prior
	}
	if current, _ := a.sessions.TranscriptStamp(row); current != stamp {
		// Retry if Claude replaced or appended to the file while we read it.
		return prior
	}
	compacting := a.compacting(row.ID, page.Compacting, running, time.Now())
	var compactingUntil time.Time
	if compacting != nil && !running {
		compactingUntil = time.UnixMilli(*compacting).Add(compactingGrace)
	}
	frame, err := streamFrame("messages", streamMessages{
		ID: row.ID, Messages: page.Messages, StartByte: page.StartByte,
		HasMore: page.HasMore, PendingQuestion: question, Meta: meta, Compacting: compacting,
	})
	if err != nil {
		a.logger.Printf("stream transcript: %v", err)
		return prior
	}
	return &streamTail{stamp: stamp, processCrashed: crashed, running: running, compactingUntil: compactingUntil, frame: frame}
}

func (a *ReadAPI) stream(w http.ResponseWriter, r *http.Request) {
	device, ok := auth.DeviceFromContext(r.Context())
	if !ok || a.devices == nil || !a.devices.Active(device.ID) {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	if r.Method == http.MethodHead {
		w.Header().Set("Allow", http.MethodGet)
		w.WriteHeader(http.StatusMethodNotAllowed)
		return
	}
	query := r.URL.Query()
	sub := a.subscribeStream(parseWatch(query.Get("watch")), Origin{DeviceID: device.ID, Client: tabClient(query.Get("client"))})
	if sub == nil {
		w.Header().Set("Retry-After", "1")
		apiError(w, http.StatusTooManyRequests, "TOO_MANY_STREAMS")
		return
	}
	defer a.streams.unsubscribe(sub)

	if build := query.Get("build"); build != "" {
		if current := a.build(); build != current && a.allowPhoneLog(r) {
			client := prefixText(r.URL.Query().Get("client"), 64)
			a.logger.Printf("stream client %q build %q differs from served build %q", client, prefixText(build, 80), current)
		}
	}

	controller := http.NewResponseController(w)
	if err := controller.SetWriteDeadline(time.Now().Add(streamWriteTimeout)); err != nil {
		apiError(w, http.StatusInternalServerError, "STREAM_UNAVAILABLE")
		return
	}
	if r.Context().Err() != nil || a.ctx.Err() != nil {
		return
	}
	revoked, stop, ok := a.devices.WatchRevocation(device.ID)
	if !ok {
		apiError(w, http.StatusUnauthorized, "unauthorized")
		return
	}
	defer stop()
	w.Header().Set("Content-Type", "text/event-stream; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache, no-transform")
	w.Header().Set("X-Accel-Buffering", "no")

	canceled := func() bool {
		select {
		case <-revoked:
			return true
		default:
			return r.Context().Err() != nil || a.ctx.Err() != nil
		}
	}
	flush := func(frame []byte) bool {
		if _, err := w.Write(frame); err != nil || controller.Flush() != nil {
			return false
		}
		// In particular for HTTP/2, the deadline must not expire while idle.
		return controller.SetWriteDeadline(time.Time{}) == nil
	}
	write := func(frame []byte) bool {
		return !canceled() && controller.SetWriteDeadline(time.Now().Add(streamWriteTimeout)) == nil && flush(frame)
	}
	send := func(event string, value any) bool {
		frame, err := streamFrame(event, value)
		return err == nil && write(frame)
	}

	if canceled() || !flush([]byte(": connected\n\n")) {
		return
	}
	delta := query.Get("delta") == "1"

	ping := time.NewTicker(streamPingInterval)
	defer ping.Stop()
	var sentList *streamList
	sentTail := make(map[*streamWatch]*streamTail, len(sub.watches))
	tails := make([]*streamTail, len(sub.watches))
	for {
		select {
		case <-revoked:
			return
		case <-r.Context().Done():
			return
		case <-a.ctx.Done():
			return
		case now := <-ping.C:
			if !send("ping", struct {
				T int64 `json:"t"`
			}{now.UnixMilli()}) {
				return
			}
		case <-sub.ready:
			a.streams.mu.Lock()
			list := a.streams.latest
			for i, watch := range sub.watches {
				tails[i] = watch.tail
			}
			events, overflow := sub.events, sub.overflow
			sub.events = nil
			a.streams.mu.Unlock()
			if overflow {
				return
			}
			for _, frame := range events {
				if !write(frame) {
					return
				}
			}
			if list == nil {
				continue
			}
			if payload := list.update(sentList, delta); payload != nil && !send("sessions", payload) {
				return
			}
			sentList = list
			for i, watch := range sub.watches {
				tail := tails[i]
				if tail != nil && tail != sentTail[watch] && !write(tail.frame) {
					return
				}
				sentTail[watch] = tail
			}
		}
	}
}

func streamFrame(event string, value any) ([]byte, error) {
	if event == "" || bytes.ContainsAny([]byte(event), "\r\n") {
		return nil, fmt.Errorf("invalid SSE event name %q", event)
	}
	data, err := json.Marshal(value)
	if err != nil {
		return nil, err
	}
	return fmt.Appendf(nil, "event: %s\ndata: %s\n\n", event, data), nil
}
