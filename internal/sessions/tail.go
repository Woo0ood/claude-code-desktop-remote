package sessions

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"regexp"
	"slices"
	"strings"
	"syscall"
	"time"

	"ccdr/internal/platform"
)

const (
	tailBytes                = 2 * 1024 * 1024
	jobLineLimit             = 16 * 1024 * 1024
	jobMaxAge                = 12 * time.Hour
	transcriptVisitLineLimit = 64 << 20
)

type PendingChip struct {
	Title string  `json:"title"`
	TS    *string `json:"ts"`
}

type BackgroundTask struct {
	ID          string  `json:"id"`
	Name        string  `json:"name"`
	Description string  `json:"description"`
	StartedAt   *string `json:"startedAt"`
	TaskID      string  `json:"taskId,omitempty"`
}

type scanEntry struct {
	tailGate chan struct{}
	tail     scanCursor
	recent   recentState

	jobGate chan struct{}
	jobs    scanCursor
	work    jobState
}

func (s *Store) scanEntry(path string) *scanEntry {
	s.tailMu.Lock()
	defer s.tailMu.Unlock()
	entry := s.tails[path]
	if entry == nil {
		if len(s.tails) >= 200 {
			for key := range s.tails {
				delete(s.tails, key)
				break
			}
		}
		entry = &scanEntry{tailGate: make(chan struct{}, 1), jobGate: make(chan struct{}, 1)}
		s.tails[path] = entry
	}
	return entry
}

type scanCursor struct {
	info         fs.FileInfo
	offset       int64
	skipFirst    bool
	head, ending string
}

func fingerprint(file *os.File, at, size int64) (string, error) {
	buf := make([]byte, size)
	if len(buf) > 0 {
		if _, err := file.ReadAt(buf, at); err != nil {
			return "", err
		}
	}
	return string(buf), nil
}

func (c *scanCursor) continues(f *os.File, info fs.FileInfo) bool {
	if c.info == nil || !os.SameFile(c.info, info) || info.Size() < c.info.Size() {
		return false
	}
	if info.Size() == c.info.Size() && !info.ModTime().Equal(c.info.ModTime()) {
		return false
	}
	head, err := fingerprint(f, 0, int64(len(c.head)))
	if err != nil || head != c.head {
		return false
	}
	n := int64(len(c.ending))
	ending, err := fingerprint(f, c.offset-n, n)
	return err == nil && ending == c.ending
}

// advance keeps the cursor at the last newline. A later call re-reads any
// unfinished line, including a partial UTF-8 sequence, with its new bytes.
func (c *scanCursor) advance(ctx context.Context, path string, window, maxLine int64, reset func(), feed func([]byte, int64)) (int64, error) {
	f, err := os.Open(path)
	if err != nil {
		c.info = nil
		return 0, err
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		c.info = nil
		return 0, err
	}
	size := info.Size()
	var from int64
	if window > 0 {
		from = max(0, size-window)
	}
	if !c.continues(f, info) || c.offset < from {
		reset()
		*c = scanCursor{offset: from}
		if from > 0 {
			prev, err := fingerprint(f, from-1, 1)
			if err != nil {
				return from, err
			}
			c.skipFirst = prev != "\n"
		}
	} else if sameVersion(c.info, info) && ctx.Err() == nil && c.offset == size {
		return from, nil
	}
	end, err := scanLines(ctx, io.NewSectionReader(f, c.offset, size-c.offset), c.offset, maxLine, c.skipFirst, feed)
	if end != c.offset {
		c.skipFirst = false
	}
	c.offset = end
	n := min(128, end)
	ending, endErr := fingerprint(f, end-n, n)
	head, headErr := fingerprint(f, 0, min(256, size))
	if endErr != nil || headErr != nil {
		c.info = nil
		return from, errors.Join(err, endErr, headErr)
	}
	c.info, c.head, c.ending = info, head, ending
	return from, err
}

// scanLines feeds complete rows using bounded reads. Overlong lines are skipped
// once their newline is found, so the next row can still be parsed.
func scanLines(ctx context.Context, r io.Reader, from, maxLine int64, skipFirst bool, feed func([]byte, int64)) (int64, error) {
	return scanLinesWhile(ctx, r, from, maxLine, skipFirst, false, func(line []byte, offset int64) bool {
		feed(line, offset)
		return true
	})
}

func scanLinesWhile(ctx context.Context, r io.Reader, from, maxLine int64, skipFirst, rejectOverlong bool, feed func([]byte, int64) bool) (int64, error) {
	reader := bufio.NewReaderSize(r, 64*1024)
	start, pos := from, from
	var line []byte
	skip := skipFirst
	for {
		if err := ctx.Err(); err != nil {
			return start, err
		}
		part, err := reader.ReadSlice('\n')
		pos += int64(len(part))
		if !skip && pos-start > maxLine {
			if rejectOverlong {
				return start, errors.New("transcript line exceeds scan limit")
			}
			skip, line = true, nil
		}
		switch err {
		case nil:
			if !skip {
				part = part[:len(part)-1]
				if len(line) > 0 {
					part = append(line, part...)
				}
				if !feed(part, start) {
					return pos, nil
				}
			}
			start, line, skip = pos, line[:0], false
		case bufio.ErrBufferFull:
			if !skip {
				line = append(line, part...)
			}
		case io.EOF:
			return start, nil
		default:
			return start, err
		}
	}
}

type recentState struct {
	asks  map[string]timedQuestion
	chips map[string]timedChip
	order int64
}

type timedQuestion struct {
	question PendingQuestion
	at       int64
	order    int64
}

type timedChip struct {
	chip  PendingChip
	at    int64
	order int64
}

var nonTitle = regexp.MustCompile(`[^a-z0-9]+`)

func normTitle(title string) string {
	return strings.TrimSpace(nonTitle.ReplaceAllString(strings.ToLower(title), " "))
}

func (r *recentState) feed(line []byte, at int64) {
	if !bytes.Contains(line, []byte("AskUserQuestion")) && !bytes.Contains(line, []byte("spawn_task")) &&
		!bytes.Contains(line, []byte("dismiss_task")) &&
		(len(r.asks) == 0 || !bytes.Contains(line, []byte("tool_use_id"))) {
		return
	}
	row, ok := ParseRow(line)
	if !ok || row.Message == nil {
		return
	}
	for _, b := range row.Blocks() {
		switch b.Type {
		case "tool_result":
			delete(r.asks, b.ToolUseID)
		case "tool_use":
			r.order++
			switch name := strings.ToLower(b.Name); {
			case b.Name == "AskUserQuestion" && b.ID != "":
				delete(r.asks, b.ID)
				if qs := questions(b.Input); len(qs) > 0 {
					r.asks[b.ID] = timedQuestion{PendingQuestion{ID: b.ID, Questions: qs}, at, r.order}
				}
			case strings.HasSuffix(name, "spawn_task"):
				title := inputOf(b.Input).string("title")
				if title == "" {
					continue
				}
				key := normTitle(title)
				order := r.order
				if prev, ok := r.chips[key]; ok {
					order = prev.order
				}
				r.chips[key] = timedChip{PendingChip{Title: title, TS: nullable(row.Timestamp)}, at, order}
			case strings.HasSuffix(name, "dismiss_task"):
				if title := inputOf(b.Input).string("title"); title != "" {
					delete(r.chips, normTitle(title))
				}
			}
		}
	}
}

func (e *scanEntry) scanRecent(ctx context.Context, path string) bool {
	from, err := e.tail.advance(ctx, path, tailBytes, tailBytes, func() {
		e.recent = recentState{asks: make(map[string]timedQuestion), chips: make(map[string]timedChip)}
	}, e.recent.feed)
	if err != nil {
		return false
	}
	for id, ask := range e.recent.asks {
		if ask.at < from {
			delete(e.recent.asks, id)
		}
	}
	for key, chip := range e.recent.chips {
		if chip.at < from {
			delete(e.recent.chips, key)
		}
	}
	return true
}

func (s *Store) PendingQuestion(row Session) *PendingQuestion {
	return s.PendingQuestionContext(context.Background(), row)
}

// PendingQuestionContext bounds both the wait for the tail reader and its scan.
func (s *Store) PendingQuestionContext(ctx context.Context, row Session) *PendingQuestion {
	if ctx.Err() != nil {
		return nil
	}
	path, ok := s.TranscriptPath(row)
	if !ok {
		return nil
	}
	e := s.scanEntry(path)
	select {
	case e.tailGate <- struct{}{}:
		defer func() { <-e.tailGate }()
	case <-ctx.Done():
		return nil
	}
	if !e.scanRecent(ctx, path) {
		return nil
	}
	var newest timedQuestion
	for _, ask := range e.recent.asks {
		if ask.order > newest.order {
			newest = ask
		}
	}
	if newest.order == 0 {
		return nil
	}
	out := newest.question
	out.Questions = slices.Clone(out.Questions)
	for i, q := range out.Questions {
		out.Questions[i].Header = clonePointer(q.Header)
		out.Questions[i].MultiSelect = clonePointer(q.MultiSelect)
		out.Questions[i].Options = slices.Clone(q.Options)
		for j, o := range q.Options {
			out.Questions[i].Options[j].Description = clonePointer(o.Description)
			out.Questions[i].Options[j].Preview = clonePointer(o.Preview)
		}
	}
	return &out
}

func clonePointer[T any](value *T) *T {
	if value == nil {
		return nil
	}
	copy := *value
	return &copy
}

func (s *Store) PendingChips(row Session, all []Session) []PendingChip {
	out := []PendingChip{}
	path, ok := s.TranscriptPath(row)
	if !ok {
		return out
	}
	e := s.scanEntry(path)
	e.tailGate <- struct{}{}
	defer func() { <-e.tailGate }()
	if !e.scanRecent(context.Background(), path) {
		return out
	}
	started := make(map[string]bool)
	for _, s := range all {
		if key := normTitle(s.Title); key != "" {
			started[key] = true
		}
	}
	found := make([]timedChip, 0, len(e.recent.chips))
	for key, chip := range e.recent.chips {
		if !started[key] {
			found = append(found, chip)
		}
	}
	slices.SortFunc(found, func(a, b timedChip) int { return cmp.Compare(a.order, b.order) })
	for _, chip := range found {
		out = append(out, PendingChip{Title: chip.chip.Title, TS: clonePointer(chip.chip.TS)})
	}
	return out
}

type jobState struct {
	launched map[string]BackgroundTask
	agents   map[string]BackgroundTask
	finished map[string]bool
	stopped  map[string]bool
	order    []string
}

var (
	toolIDTag = regexp.MustCompile(`<tool-use-id>([A-Za-z0-9_-]+)</tool-use-id>`)
	taskIDTag = regexp.MustCompile(`<task-id>([A-Za-z0-9_-]+)</task-id>`)
	resultID  = regexp.MustCompile(`(?:in background with ID:|agentId:) ([A-Za-z0-9_-]+)`)
)

func (j *jobState) launch(task BackgroundTask) {
	j.launched[task.ID] = task
	j.order = append(j.order, task.ID)
}

func (j *jobState) feed(line []byte, _ int64) {
	if !bytes.Contains(line, []byte("run_in_background")) && !bytes.Contains(line, []byte("background with ID")) &&
		!bytes.Contains(line, []byte("agentId")) && (len(j.agents) == 0 || !bytes.Contains(line, []byte("tool_use_id"))) &&
		!bytes.Contains(line, []byte("<task-id>")) && !bytes.Contains(line, []byte("<tool-use-id>")) &&
		!bytes.Contains(line, []byte("TaskStop")) && !bytes.Contains(line, []byte("KillShell")) &&
		!bytes.Contains(line, []byte("KillBash")) && !bytes.Contains(line, []byte("Agent")) &&
		!bytes.Contains(line, []byte("Task")) {
		return
	}
	row, ok := ParseRow(line)
	if !ok || row.Type == "api-request-blob" {
		return
	}
	if row.Message != nil {
		for _, b := range row.Blocks() {
			switch b.Type {
			case "tool_use":
				j.toolUse(b, row.Timestamp)
			case "tool_result":
				j.toolResult(b)
			}
		}
	}
	for _, match := range toolIDTag.FindAllSubmatch(line, -1) {
		j.finished[string(match[1])] = true
	}
	if bytes.Contains(line, []byte("<status>")) {
		for _, match := range taskIDTag.FindAllSubmatch(line, -1) {
			j.stopped[string(match[1])] = true
		}
	}
}

func (j *jobState) toolUse(b ContentBlock, timestamp string) {
	in := inputOf(b.Input)
	switch b.Name {
	case "TaskStop", "KillShell", "KillBash":
		if id := firstString(in.string("task_id"), in.string("shell_id"), in.string("bash_id")); id != "" {
			j.stopped[id] = true
		}
	}
	if b.ID == "" {
		return
	}
	if _, exists := j.launched[b.ID]; exists {
		return
	}
	desc := firstString(jsText(in["description"]), jsText(in["command"]), jsText(in["prompt"]), b.Name)
	task := BackgroundTask{ID: b.ID, Name: b.Name, Description: prefix(desc, 120), StartedAt: nullable(timestamp)}
	if bytes.Equal(in["run_in_background"], []byte("true")) {
		j.launch(task)
	} else if b.Name == "Agent" || b.Name == "Task" {
		j.agents[b.ID] = task
	}
}

func (j *jobState) toolResult(b ContentBlock) {
	text, ok := rawString(b.Content)
	if !ok {
		text = string(b.Content)
	}
	match := resultID.FindStringSubmatch(text)
	if agent, exists := j.agents[b.ToolUseID]; exists {
		delete(j.agents, b.ToolUseID)
		if _, launched := j.launched[b.ToolUseID]; !launched && strings.Contains(text, "Async agent launched") {
			if match != nil {
				agent.TaskID = match[1]
			}
			j.launch(agent)
		}
	}
	if task, exists := j.launched[b.ToolUseID]; exists && match != nil && task.TaskID == "" {
		task.TaskID = match[1]
		j.launched[b.ToolUseID] = task
	}
}

func (s *Store) BackgroundTasks(ctx context.Context, row Session) []BackgroundTask {
	return s.background(ctx, row, false)
}

func (s *Store) RecentJobs(ctx context.Context, row Session) []BackgroundTask {
	return s.background(ctx, row, true)
}

func (s *Store) background(ctx context.Context, row Session, all bool) []BackgroundTask {
	out := []BackgroundTask{}
	if ctx.Err() != nil {
		return out
	}
	path, ok := s.TranscriptPath(row)
	if !ok {
		return out
	}
	e := s.scanEntry(path)
	select {
	case <-ctx.Done():
		return out
	case e.jobGate <- struct{}{}:
		defer func() { <-e.jobGate }()
	}
	_, err := e.jobs.advance(ctx, path, 0, jobLineLimit, func() {
		e.work = jobState{
			launched: make(map[string]BackgroundTask), agents: make(map[string]BackgroundTask),
			finished: make(map[string]bool), stopped: make(map[string]bool),
		}
	}, e.work.feed)
	if err != nil && !errors.Is(err, context.Canceled) && !errors.Is(err, context.DeadlineExceeded) {
		return out
	}
	now := time.Now()
	for _, id := range e.work.order {
		task := e.work.launched[id]
		if e.work.finished[id] || e.work.stopped[task.TaskID] {
			continue
		}
		if all {
			start, err := time.Parse(time.RFC3339Nano, textValue(task.StartedAt))
			if err != nil || now.Sub(start) > jobMaxAge {
				continue
			}
		} else if task.Name != "Task" && task.Name != "Agent" {
			continue
		}
		task.StartedAt = clonePointer(task.StartedAt)
		out = append(out, task)
	}
	return out
}

// VisitTranscript visits complete JSONL lines from the start of the file.
// The byte slice is valid until visit returns. Returning false stops the scan.
func (s *Store) VisitTranscript(ctx context.Context, row Session, visit func([]byte) bool) error {
	return s.visitTranscript(ctx, row, func(line []byte, _ int64) bool { return visit(line) })
}

func (s *Store) visitTranscript(ctx context.Context, row Session, visit func([]byte, int64) bool) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	path, ok := s.TranscriptPath(row)
	if !ok {
		return nil
	}
	file, err := os.Open(path)
	if err != nil {
		return err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return err
	}
	_, err = scanLinesWhile(ctx, io.NewSectionReader(file, 0, info.Size()), 0, transcriptVisitLineLimit, false, true, visit)
	return err
}

// HistoryPoint finds a main transcript message and the preceding resume point.
// Prompt is nil for a row that is not an ordinary user prompt.
type HistoryPoint struct {
	Before          string
	End             int64
	Prompt          *string
	Compacted, Bash bool
}

func (s *Store) HistoryPoint(ctx context.Context, row Session, id string) (HistoryPoint, bool, error) {
	return s.historyPoint(ctx, row, id, false)
}

func (s *Store) RewindPoint(ctx context.Context, row Session, id string) (HistoryPoint, bool, error) {
	return s.historyPoint(ctx, row, id, true)
}

func (s *Store) historyPoint(ctx context.Context, row Session, id string, rewind bool) (HistoryPoint, bool, error) {
	var point HistoryPoint
	var previous string
	found, hadPrompt := false, false
	positions := make(map[string]int64)
	lastCompact, lastBash := int64(-1), int64(-1)
	err := s.visitTranscript(ctx, row, func(line []byte, offset int64) bool {
		var entry struct {
			TranscriptRow
			ParentUUID, LogicalParentUUID string
			IsSidechain                   bool
		}
		if json.Unmarshal(line, &entry) != nil {
			return true
		}
		if rewind {
			if entry.Type == "system" && entry.Subtype == "compact_boundary" && !entry.IsSidechain {
				lastCompact = offset
			}
			if entry.Type == "assistant" && entry.Message != nil {
				if slices.ContainsFunc(contentBlocks(entry.Message.Content), func(b ContentBlock) bool {
					return b.Type == "tool_use" && b.Name == "Bash"
				}) {
					lastBash = offset
				}
			}
		}
		if found || entry.IsSidechain || entry.UUID == "" ||
			(entry.Type != "user" && entry.Type != "assistant" && entry.Type != "system" && entry.Type != "attachment") {
			return true
		}
		var prompt *string
		if entry.Type == "user" && (rewind || entry.UUID == id) {
			if message := flatten(entry.TranscriptRow); message != nil && message.Role == "user" {
				text := promptText(entry.Message.Content)
				prompt = &text
			}
		}
		if entry.UUID != id {
			previous = entry.UUID
			if rewind {
				positions[previous] = offset
				hadPrompt = hadPrompt || prompt != nil
			}
			return true
		}
		found = true
		point.Before = firstString(entry.ParentUUID, entry.LogicalParentUUID, previous)
		if rewind && !hadPrompt {
			point.Before = ""
		}
		point.End, point.Prompt = offset+int64(len(line))+1, prompt
		return rewind && prompt != nil
	})
	if rewind && found {
		before := int64(-1)
		if at, ok := positions[point.Before]; ok {
			before = at
		} else if point.Before != "" {
			// The CLI cannot fork at a missing predecessor.
			return point, false, err
		}
		point.Compacted, point.Bash = lastCompact > before, lastBash > before
	}
	return point, found, err
}

// RewindPromptUUID reports whether a transcript line is an ordinary user
// prompt at the exact timestamp. A match can have an empty or invalid UUID.
func RewindPromptUUID(line []byte, timestamp string) (string, bool) {
	var row struct {
		TranscriptRow
		IsSidechain bool
	}
	if json.Unmarshal(line, &row) != nil || row.Timestamp != timestamp || row.Type != "user" || row.IsSidechain {
		return "", false
	}
	message := flatten(row.TranscriptRow)
	return row.UUID, message != nil && message.Role == "user"
}

// VisitTranscriptTail visits complete JSONL lines in the final window bytes.
func (s *Store) VisitTranscriptTail(ctx context.Context, row Session, window int64, visit func([]byte)) error {
	_, err := s.ScanTranscriptTail(ctx, row, window, visit)
	return err
}

// ScanTranscriptTail also reports the size of the scanned window for shared byte budgets.
func (s *Store) ScanTranscriptTail(ctx context.Context, row Session, window int64, visit func([]byte)) (int64, error) {
	if err := ctx.Err(); err != nil {
		return 0, err
	}
	path, ok := s.TranscriptPath(row)
	if !ok {
		return 0, nil
	}
	file, err := os.OpenFile(path, os.O_RDONLY|syscall.O_NONBLOCK|syscall.O_NOFOLLOW, 0)
	if err != nil {
		return 0, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, err
	}

	if !info.Mode().IsRegular() {
		return 0, errors.New("transcript is not a regular file")
	}
	start := max(0, info.Size()-window)
	skipFirst := false
	if start > 0 {
		prev, err := fingerprint(file, start-1, 1)
		if err != nil {
			return 0, err
		}
		skipFirst = prev != "\n"
	}
	_, err = scanLines(ctx, io.NewSectionReader(file, start, info.Size()-start), start, window, skipFirst, func(line []byte, _ int64) {
		visit(line)
	})
	return info.Size() - start, err
}

// TranscriptBoundary records the file and the bytes immediately before a send.
type TranscriptBoundary struct {
	File   string
	Offset int64
	Anchor [sha256.Size]byte
	// Read reports whether the file was readable or genuinely absent.
	Read bool
}

// TranscriptWindow is a consistent snapshot of the bounded transcript suffix.
type TranscriptWindow struct {
	End   TranscriptBoundary
	start int64
	data  []byte
	skip  bool
}

const transcriptAnchorBytes = 4096

func (s *Store) ReadTranscriptWindow(row Session, window int64) (TranscriptWindow, error) {
	path, ok := s.TranscriptPath(row)
	if !ok {
		// TranscriptPath also returns false on read errors. Without a known
		// path absence can only be used for positive, timestamped evidence.
		return TranscriptWindow{}, nil
	}
	file, err := os.Open(path)
	if err != nil {
		return TranscriptWindow{}, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return TranscriptWindow{}, err
	}
	start := max(0, info.Size()-window)
	data := make([]byte, info.Size()-start)
	if len(data) != 0 {
		if _, err := file.ReadAt(data, start); err != nil {
			return TranscriptWindow{}, err
		}
	}
	var skip bool
	if start > 0 {
		prev, err := fingerprint(file, start-1, 1)
		if err != nil {
			return TranscriptWindow{}, err
		}
		skip = prev != "\n"
	}
	identity := platform.FileIdentity(info)
	end := TranscriptBoundary{
		File: identity, Read: identity != "", Offset: info.Size(),
		Anchor: sha256.Sum256(data[max(0, len(data)-transcriptAnchorBytes):]),
	}
	return TranscriptWindow{End: end, start: start, skip: skip, data: data}, nil
}

// Continues verifies that the saved boundary and every following byte are
// represented in this snapshot. A partial final line leaves absence uncertain.
func (w TranscriptWindow) Continues(b TranscriptBoundary) bool {
	start := max(0, b.Offset-transcriptAnchorBytes)
	return b.Read && w.End.Read && w.End.File == b.File &&
		start >= w.start && b.Offset <= w.End.Offset &&
		sha256.Sum256(w.data[start-w.start:b.Offset-w.start]) == b.Anchor
}

func (w TranscriptWindow) Complete() bool {
	return w.End.Read && (len(w.data) == 0 || w.data[len(w.data)-1] == '\n')
}

func (w TranscriptWindow) Visit(ctx context.Context, visit func([]byte, int64)) error {
	_, err := scanLines(ctx, bytes.NewReader(w.data), w.start, int64(len(w.data)), w.skip, visit)
	return err
}
