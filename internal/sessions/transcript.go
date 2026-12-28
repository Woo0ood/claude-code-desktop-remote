package sessions

import (
	"bytes"
	"container/heap"
	"context"
	"os"
	"slices"
	"strings"
	"time"
)

const pageWindowBytes = 512 * 1024

type Transcript struct {
	OK        bool      `json:"ok"`
	File      string    `json:"file,omitempty"`
	Size      *int64    `json:"size,omitempty"`
	StartByte *int64    `json:"startByte"`
	HasMore   bool      `json:"hasMore"`
	Truncated *bool     `json:"truncated,omitempty"`
	Messages  []Message `json:"messages"`
	// Compacting is when a manual /compact was taken, in Unix milliseconds, while Claude
	// is still compacting: the command row and summary reach the transcript together when it ends.
	Compacting *int64 `json:"compacting,omitempty"`
	Error      string `json:"error,omitempty"`
}

type positionedMessage struct {
	message *Message
	at      int64
}

type queuedMessage struct {
	raw   string
	ts    *string
	taken bool
	// unnamed: taken by a dequeue that does not name it. Claude writes that both when it starts on
	// the message (a user row with the same text follows) and when the message is taken back.
	unnamed bool
}

// Pending rows keep their original order when the same content is enqueued
// again. The heap tracks the first pending row for anonymous dequeues.
type queuePositions []int

func (q queuePositions) Len() int           { return len(q) }
func (q queuePositions) Less(i, j int) bool { return q[i] < q[j] }
func (q queuePositions) Swap(i, j int)      { q[i], q[j] = q[j], q[i] }
func (q *queuePositions) Push(v any)        { *q = append(*q, v.(int)) }
func (q *queuePositions) Pop() any {
	last := len(*q) - 1
	pos := (*q)[last]
	*q = (*q)[:last]
	return pos
}

type messageWindow struct {
	start      int64
	messages   []positionedMessage
	queued     []queuedMessage
	compacting int64
}

// trackCompacting follows a manual /compact from the transcript alone. A /compact typed during a
// running turn only waits in the queue until the turn ends, so the compaction starts when a dequeue
// takes the command off the queue (startCompacting). It ends when the next message row lands: Claude
// writes the command row, summary and output together when the compaction ends, so rows arriving in
// between (queue operations, titles, routing) leave it in flight.
func trackCompacting(w *messageWindow, row TranscriptRow) {
	switch row.Type {
	case "user", "assistant", "system", "attachment":
		w.compacting = 0
	}
}

// startCompacting marks the queue handing a /compact to Claude as the start of the compaction. A
// queued /compact that is removed before it runs is never dequeued and never starts one.
func startCompacting(w *messageWindow, raw, timestamp string) {
	if strings.TrimSpace(raw) != "/compact" {
		return
	}
	if at, err := time.Parse(time.RFC3339Nano, timestamp); err == nil {
		w.compacting = at.UnixMilli()
	}
}

func (s *Store) Transcript(row Session, limit int, before *int64) Transcript {
	return s.TranscriptContext(context.Background(), row, limit, before)
}

// TranscriptContext is Transcript with cooperative cancellation while decoding rows.
func (s *Store) TranscriptContext(ctx context.Context, row Session, limit int, before *int64) Transcript {
	fail := func(reason string) Transcript { return Transcript{Messages: []Message{}, Error: reason} }
	if err := ctx.Err(); err != nil {
		return fail(err.Error())
	}
	path, ok := s.TranscriptPath(row)
	var forkEnd int64
	if !ok && row.rewindParent != "" {
		if row.rewindForkPoint == "" {
			return Transcript{OK: true, Messages: []Message{}}
		}
		// Claude can defer writing the fork until its first prompt. Read only
		// the retained prefix of the parent until then.
		parent := Session{CLIID: row.rewindParent, CWD: row.CWD}
		path, ok = s.TranscriptPath(parent)
		point, found, err := s.HistoryPoint(ctx, parent, row.rewindForkPoint)
		if err != nil {
			return fail(err.Error())
		}
		ok = ok && found
		forkEnd = point.End
	}
	if !ok {
		return fail("no transcript on disk")
	}
	f, err := os.Open(path)
	if err != nil {
		return fail(err.Error())
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return fail(err.Error())
	}
	total := info.Size()
	if forkEnd != 0 {
		total = min(total, forkEnd)
	}
	end := total
	if before != nil {
		end = max(0, min(end, *before))
	}
	if limit <= 0 {
		limit = 60
	}

	var window messageWindow
	budget := int64(pageWindowBytes)
	for range 4 {
		window, err = readWindow(ctx, f, end, budget)
		if err != nil {
			return fail(err.Error())
		}
		if window.start == 0 || window.enough(limit) {
			break
		}
		budget *= 3
	}
	resolveTools(window.messages)
	start, messages := window.page(limit, before != nil)
	truncated := window.start > 0
	var compacting *int64
	if before == nil && window.compacting != 0 {
		compacting = &window.compacting
	}
	return Transcript{
		OK: true, File: path, Size: &total, StartByte: &start, HasMore: start > 0,
		Truncated: &truncated, Messages: messages, Compacting: compacting,
	}
}

func readWindow(ctx context.Context, f *os.File, end, budget int64) (messageWindow, error) {
	start := max(0, end-budget)
	win := messageWindow{start: start}
	from := max(0, start-1)
	buf := make([]byte, end-from)
	if len(buf) == 0 {
		return win, nil
	}
	if _, err := f.ReadAt(buf, from); err != nil {
		return win, err
	}
	if from < start {
		// The previous byte distinguishes a complete first line from a
		// fragment, including a fragment starting inside a UTF-8 sequence.
		atBoundary := buf[0] == '\n'
		buf = buf[1:]
		if !atBoundary {
			nl := bytes.IndexByte(buf, '\n')
			if nl < 0 {
				return win, nil
			}
			start += int64(nl + 1)
			buf = buf[nl+1:]
		}
	}

	queued := make(map[string]int)
	var pending queuePositions
	for len(buf) > 0 {
		if err := ctx.Err(); err != nil {
			return messageWindow{}, err
		}
		line, rest, complete := bytes.Cut(buf, []byte{'\n'})
		if !complete {
			break
		}
		at := start
		start += int64(len(line) + 1)
		buf = rest
		row, ok := ParseRow(line)
		if !ok {
			continue
		}
		trackCompacting(&win, row)
		if row.Type == "queue-operation" {
			if raw, hasContent := rawString(row.Content); row.Operation == "enqueue" && hasContent {
				q := queuedMessage{raw: raw, ts: nullable(row.Timestamp)}
				if index, ok := queued[raw]; ok {
					if win.queued[index].taken {
						heap.Push(&pending, index)
					}
					win.queued[index] = q
				} else {
					index := len(win.queued)
					queued[raw] = index
					win.queued = append(win.queued, q)
					heap.Push(&pending, index)
				}
			} else if hasContent {
				if index, ok := queued[raw]; ok {
					win.queued[index].taken = true
					if row.Operation == "dequeue" {
						startCompacting(&win, raw, row.Timestamp)
					}
				}
			} else if row.Operation == "dequeue" {
				// Claude takes a typed message ahead of notifications queued before it.
				var skipped []int
				taken := -1
				for len(pending) > 0 && taken < 0 {
					index := heap.Pop(&pending).(int)
					if win.queued[index].taken {
						continue
					}
					if _, notice := unwrap(win.queued[index].raw); notice {
						skipped = append(skipped, index)
						continue
					}
					taken = index
				}
				if taken < 0 && len(skipped) > 0 {
					taken, skipped = skipped[0], skipped[1:]
				}
				for _, index := range skipped {
					heap.Push(&pending, index)
				}
				if taken >= 0 {
					win.queued[taken].taken, win.queued[taken].unnamed = true, true
					startCompacting(&win, win.queued[taken].raw, row.Timestamp)
				}
			}
			continue
		}
		if m := flatten(row); m != nil {
			win.messages = append(win.messages, positionedMessage{m, at})
		}
	}
	return win, nil
}

type messageCounts struct{ total, spoken, users int }

func (n *messageCounts) add(m *Message) {
	n.total++
	switch m.Role {
	case "user":
		n.users++
		n.spoken++
	case "peer", "system", "attachment", "notice":
		n.spoken++
	case "assistant":
		if textValue(m.Text) != "" {
			n.spoken++
		}
	}
}

func (n messageCounts) enough(limit int) bool {
	return n.total >= limit && n.spoken >= 8 && (n.users >= 2 || n.total >= max(limit, 150))
}

func (w messageWindow) enough(limit int) bool {
	var counts messageCounts
	for _, item := range w.messages {
		counts.add(item.message)
		if counts.enough(limit) {
			return true
		}
	}
	return false
}

func resolveTools(items []positionedMessage) {
	byAsk := make(map[string]*Message)
	answeredIDs := make(map[string]bool)
	lastAssistant := -1
	for i, item := range items {
		m := item.message
		if m.Role == "answered" && m.ForAsk != nil {
			byAsk[*m.ForAsk] = m
		}
		for _, id := range m.ForTools {
			answeredIDs[id] = true
		}
		if m.Role == "assistant" {
			lastAssistant = i
		}
	}
	for i, item := range items {
		m := item.message
		if m.Ask != nil && m.Ask.ID != nil {
			if answer := byAsk[*m.Ask.ID]; answer != nil {
				m.Ask.Answers, m.Ask.Dismissed = answer.Pairs, &answer.Dismissed
			}
		}
		for j := range m.Tools {
			t := &m.Tools[j]
			t.Done = i < lastAssistant || t.ID == nil || answeredIDs[*t.ID]
		}
	}
}

func (w messageWindow) page(limit int, older bool) (int64, []Message) {
	start := w.start
	var counts messageCounts
	cut := 0
	for i, item := range slices.Backward(w.messages) {
		counts.add(item.message)
		if counts.enough(limit) {
			cut = i
			break
		}
	}
	if cut > 0 {
		start = w.messages[cut].at
	}
	kept := make([]*Message, 0, len(w.messages)-cut)
	peers := make(map[string]bool)
	for _, item := range w.messages[cut:] {
		m := item.message
		if m.Role == "peer" {
			key := firstString(textValue(m.MsgID), textValue(m.Name)+"|"+prefix(textValue(m.Text), 80))
			if peers[key] {
				continue
			}
			peers[key] = true
		}
		kept = append(kept, m)
	}
	used := 0
	for _, m := range slices.Backward(kept) {
		length := textLength(textValue(m.Text))
		if used+length <= pageBudget {
			used += length
			continue
		}
		if length > textLimit {
			text := clip(*m.Text, textLimit)
			m.Text = &text
		}
		used += min(length, textLimit)
	}
	messages := make([]Message, len(kept))
	for i, m := range kept {
		messages[i] = *m
	}
	return start, w.addQueued(byTypedTime(messages), limit, older)
}

func byTypedTime(messages []Message) []Message {
	out := make([]Message, 0, len(messages))
	for _, m := range messages {
		ts := textValue(m.TS)
		if (m.Role == "user" || m.Role == "peer") && ts != "" && len(out) > 0 {
			prev, errPrev := time.Parse(time.RFC3339Nano, textValue(out[len(out)-1].TS))
			stamp, errStamp := time.Parse(time.RFC3339Nano, ts)
			if errPrev == nil && errStamp == nil && prev.Sub(stamp) > 2*time.Second {
				if at := slices.IndexFunc(out, func(x Message) bool { return textValue(x.TS) > ts }); at >= 0 {
					out = slices.Insert(out, at, m)
					continue
				}
			}
		}
		out = append(out, m)
	}
	return out
}

func (w messageWindow) addQueued(kept []Message, limit int, older bool) []Message {
	if len(w.queued) == 0 {
		return kept
	}
	norm := func(text string) string { return prefix(strings.Join(strings.Fields(text), " "), 120) }
	arrived := make(map[string]bool)
	for _, item := range w.messages {
		m := item.message
		text := textValue(m.Text)
		if m.Role == "user" {
			arrived[norm(text)] = true
		}
		if cmd := commandAsTyped(text); cmd != "" {
			arrived[norm(cmd)] = true
		}
	}
	var eligible []queuedMessage
	for _, q := range w.queued {
		text, injected := unwrap(q.raw)
		// One taken by an unnamed dequeue that never arrived was taken back: it never reached Claude.
		if injected || q.ts == nil || arrived[norm(text)] || q.unnamed {
			continue
		}
		if older && (len(kept) == 0 || *q.ts < textValue(kept[0].TS)) {
			continue
		}
		q.raw = text
		eligible = append(eligible, q)
	}
	slices.SortStableFunc(eligible, func(a, b queuedMessage) int { return strings.Compare(*a.ts, *b.ts) })
	eligible = eligible[max(0, len(eligible)-limit):]
	if len(eligible) == 0 {
		return kept
	}

	merged := make([]Message, 0, len(kept)+len(eligible))
	appendQueued := func(q queuedMessage) {
		text := clip(q.raw, textLimit)
		waiting := !q.taken
		merged = append(merged, Message{Role: "user", TS: q.ts, Text: &text, Queued: &waiting})
	}
	for _, m := range kept {
		for len(eligible) > 0 && *eligible[0].ts < textValue(m.TS) {
			appendQueued(eligible[0])
			eligible = eligible[1:]
		}
		merged = append(merged, m)
	}
	for _, q := range eligible {
		appendQueued(q)
	}
	return merged
}
