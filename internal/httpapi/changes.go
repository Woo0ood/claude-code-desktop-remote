package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
	"path/filepath"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"ccdr/internal/cdp"
	"ccdr/internal/desktop"
	"ccdr/internal/platform"
	"ccdr/internal/sessions"
)

type repositorySession struct {
	CWD, Branch         string
	Remote, TurnRunning bool
	Running             *bool
	PRs                 []struct {
		URL, Repo, Host string
		PRNumber        int
	}
}

type repositoryOpener func(context.Context, platform.Platform, string) (*platform.Repository, error)

type repositorySessions struct {
	store     *sessions.Store
	reader    DesktopPageReader
	system    platform.Platform
	configDir string
	openCLI   repositoryOpener
}

var (
	errRepositorySession = errors.New("local session not found")
	errRepositoryRemote  = errors.New("remote session")
	errRepositoryFolder  = errors.New("session folder changed")
	commitPrefix         = regexp.MustCompile(`^[a-fA-F0-9]{4,64}$`)
)

func (s repositorySessions) read(ctx context.Context, id string) (*repositorySession, error) {
	if _, err := s.store.List(ctx, true); err != nil {
		return nil, err
	}
	row, found, err := s.store.Get(ctx, id)
	if err != nil {
		return nil, err
	}
	if !found {
		return nil, errRepositorySession
	}
	var live *repositorySession
	if err := s.reader.Read(ctx, "getSession", "read_repository_session", &live, id); err != nil {
		return nil, err
	}
	if live == nil {
		return nil, errRepositorySession
	}
	if live.Remote {
		return live, errRepositoryRemote
	}
	if live.CWD == "" || row.CWD == "" {
		return nil, platform.ErrNoRepository
	}
	folder := platform.RepositoryFolder
	if s.openCLI != nil {
		folder = platform.CLIRepositoryFolder
	}
	recorded, first := folder(row.CWD)
	effective, second := folder(live.CWD)
	if first != nil || second != nil || effective != recorded {
		return nil, errRepositoryFolder
	}
	live.CWD = effective
	return live, nil
}

func (s repositorySessions) open(ctx context.Context, cwd string) (*platform.Repository, error) {
	if s.openCLI != nil {
		return s.openCLI(ctx, s.system, cwd)
	}
	return platform.OpenTrustedRepository(ctx, s.system, cwd, s.configDir)
}

func repositoryDesktopFailure(err error) bool {
	var missing *desktop.InterfaceUnavailable
	return errors.Is(err, cdp.ErrUnavailable) || errors.Is(err, cdp.ErrNoReply) || errors.As(err, &missing)
}

func repositoryOK(w http.ResponseWriter, fields map[string]any) {
	fields["ok"] = true
	writeDiscoveryJSON(w, 200, fields)
}

func repositoryBody(w http.ResponseWriter, r *http.Request, out any) bool {
	r.Body = http.MaxBytesReader(w, r.Body, 64<<10)
	return readSendBody(w, r, out)
}

func repositoryString(s string) bool { return s != "" && !strings.ContainsRune(s, 0) }

// ChangesAPI serves repository diffs and confirmed local branch changes.
type ChangesAPI struct {
	sessions repositorySessions
	writes   platform.RepositoryWriteLocks
	readFile worktreeFileReader
}

func NewChangesAPI(store *sessions.Store, reader DesktopPageReader, system platform.Platform, configDir string) *ChangesAPI {
	return &ChangesAPI{sessions: repositorySessions{store: store, reader: reader, system: system, configDir: configDir}}
}

func (a *ChangesAPI) SetCLIRepositoryOpener(open func(context.Context, platform.Platform, string) (*platform.Repository, error)) {
	a.sessions.openCLI = open
}

func (a *ChangesAPI) Routes() map[string]http.HandlerFunc {
	return map[string]http.HandlerFunc{
		"GET /api/ext/changes":          a.read("summary"),
		"GET /api/ext/changes/file":     a.read("file"),
		"GET /api/ext/changes/commits":  a.read("commits"),
		"GET /api/ext/changes/commit":   a.read("commit"),
		"GET /api/ext/changes/branches": a.read("branches"),
		"POST /api/ext/changes/switch":  a.switchBranch,
	}
}

func (a *ChangesAPI) repository(w http.ResponseWriter, ctx context.Context, id string, summary, probe bool) (*repositorySession, *platform.Repository) {
	session, err := a.sessions.read(ctx, id)
	if err == nil {
		var repo *platform.Repository
		repo, err = a.sessions.open(ctx, session.CWD)
		if err == nil {
			if summary && probe {
				repositoryOK(w, map[string]any{"repo": true})
				return nil, nil
			}
			return session, repo
		}
	}
	switch {
	case errors.Is(err, errRepositorySession):
		apiError(w, 404, "NO_SUCH_SESSION")
	case errors.Is(err, errRepositoryRemote):
		if summary && probe {
			repositoryOK(w, map[string]any{"repo": false})
		} else {
			apiError(w, 409, "CHG_OFF_COMPUTER")
		}
	case errors.Is(err, platform.ErrNoRepository):
		if summary {
			repositoryOK(w, map[string]any{"repo": false})
		} else {
			apiError(w, 404, "CHG_NO_REPO")
		}
	case errors.Is(err, platform.ErrRepositoryUntrusted), errors.Is(err, platform.ErrOutsideRoot), errors.Is(err, errRepositoryFolder):
		apiError(w, 403, "CHG_UNTRUSTED")
	case repositoryDesktopFailure(err):
		discoveryDesktopError(w, err)
	default:
		apiError(w, 502, "CHG_READ_FAILED")
	}
	return nil, nil
}

func (a *ChangesAPI) read(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		id, name, previous, sha := q.Get("id"), q.Get("path"), q.Get("prev"), q.Get("sha")
		if !repositoryString(id) ||
			(action == "file" && (!repositoryString(name) || (q.Has("prev") && !repositoryString(previous)))) ||
			(action == "commit" && !commitPrefix.MatchString(sha)) {
			apiError(w, 400, "BAD_REQUEST")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 20*time.Second)
		defer cancel()
		_, repo := a.repository(w, ctx, id, action == "summary", q.Get("probe") == "1")
		if repo == nil {
			return
		}
		reader := a.readFile
		if reader == nil {
			reader = (*platform.Repository).ReadWorktreeFile
		}
		data, err := readChanges(ctx, repo, action, name, previous, sha, reader)
		switch {
		case err == nil:
			repositoryOK(w, data)
		case errors.Is(err, errChangeFile):
			apiError(w, 404, "CHG_FILE_GONE")
		default:
			apiError(w, 502, "CHG_READ_FAILED")
		}
	}
}

type changedFile struct {
	Path                        string  `json:"path"`
	Previous                    string  `json:"prev,omitempty"`
	Status                      string  `json:"status"`
	Additions                   int     `json:"additions"`
	Deletions                   int     `json:"deletions"`
	Conflicted                  bool    `json:"conflicted,omitempty"`
	IndexStatus                 string  `json:"indexStatus,omitempty"`
	WorktreeStatus              string  `json:"worktreeStatus,omitempty"`
	Patch                       *string `json:"patch,omitempty"`
	binary, untracked, separate bool
}

type worktreeChange struct {
	path, previous, status string
}

var errChangeFile = errors.New("file is no longer listed in the changes")

const (
	changePatchLimit = 512 << 10
	changeFileLimit  = 1000
)

type worktreeFileReader func(*platform.Repository, string, int64) ([]byte, error)

type changeTotals struct {
	Files     int  `json:"files"`
	Additions int  `json:"additions"`
	Deletions int  `json:"deletions"`
	Partial   bool `json:"partial,omitempty"`
}

func readChanges(ctx context.Context, repo *platform.Repository, action, name, previous, sha string, reader worktreeFileReader) (map[string]any, error) {
	switch action {
	case "branches":
		branches, tips, err := repositoryBranchTips(ctx, repo)
		return map[string]any{"branches": branches, "tips": tips}, err
	case "commit":
		return changeCommit(ctx, repo, sha)
	}
	base, label, err := changeBase(ctx, repo)
	if err != nil {
		return nil, err
	}
	if action == "commits" {
		return changeCommits(ctx, repo, base, label != nil)
	}
	if action == "file" {
		return readWorkingFile(ctx, repo, base, name, previous, reader)
	}
	branch, err := repo.Run(ctx, "git", "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil && !platform.RepositoryExitCode(err, 1) {
		return nil, err
	}
	files, totals, uncommitted, err := workingChanges(ctx, repo, base, reader)
	if err != nil {
		return nil, err
	}
	return map[string]any{
		"repo": true, "branch": strings.TrimSuffix(string(branch), "\n"), "base": label,
		"uncommitted": uncommitted, "files": files,
		"truncated": totals.Files - len(files), "totals": totals,
	}, nil
}

func changeBase(ctx context.Context, repo *platform.Repository) (string, *string, error) {
	head, err := repo.Run(ctx, "git", "rev-parse", "--verify", "--quiet", "HEAD^{commit}")
	if err != nil {
		if platform.RepositoryExitCode(err, 1) {
			return "", nil, nil // Unborn working tree.
		}
		return "", nil, err
	}
	ref, err := repo.Run(ctx, "git", "symbolic-ref", "--quiet", "refs/remotes/origin/HEAD")
	if platform.RepositoryExitCode(err, 1) {
		refs, listErr := repo.Run(ctx, "git", "for-each-ref", "--format=%(refname)%09%(symref)", "refs/remotes/")
		if listErr != nil {
			return "", nil, listErr
		}
		for line := range strings.SplitSeq(string(refs), "\n") {
			name, target, _ := strings.Cut(line, "\t")
			if strings.HasSuffix(name, "/HEAD") && target != "" {
				ref = []byte(target)
				break
			}
		}
	} else if err != nil {
		return "", nil, err
	}
	if strings.TrimSpace(string(ref)) == "" {
		ref = []byte(defaultBranchRef(ctx, repo))
	}
	full := strings.TrimSpace(string(ref))
	if short, ok := strings.CutPrefix(full, "refs/heads/"); ok && short != "" {
		mergeBase, err := repo.Run(ctx, "git", "merge-base", "HEAD", full)
		if err == nil {
			return strings.TrimSpace(string(mergeBase)), &short, nil
		}
		if !platform.RepositoryExitCode(err, 1) && !platform.RepositoryExitCode(err, 128) {
			return "", nil, err
		}
	} else if remote, short, ok := strings.Cut(strings.TrimPrefix(full, "refs/remotes/"), "/"); ok && strings.HasPrefix(full, "refs/remotes/") && remote != "" && short != "" {
		mergeBase, err := repo.Run(ctx, "git", "merge-base", "HEAD", full)
		if err == nil {
			return strings.TrimSpace(string(mergeBase)), &short, nil
		}
		if !platform.RepositoryExitCode(err, 1) && !platform.RepositoryExitCode(err, 128) {
			return "", nil, err
		}
	}
	return strings.TrimSpace(string(head)), nil, nil
}

// defaultBranchRef finds the branch to compare with when no remote names its HEAD (a repository pushed from a
// local `git init`): the configured default branch, then main, then master; on origin first, then here.
func defaultBranchRef(ctx context.Context, repo *platform.Repository) string {
	names := []string{"main", "master"}
	if configured, err := repo.Run(ctx, "git", "config", "--get", "init.defaultBranch"); err == nil {
		if name := strings.TrimSpace(string(configured)); name != "" && !slices.Contains(names, name) {
			names = append([]string{name}, names...)
		}
	}
	for _, prefix := range []string{"refs/remotes/origin/", "refs/heads/"} {
		for _, name := range names {
			if _, err := repo.Run(ctx, "git", "rev-parse", "--verify", "--quiet", prefix+name+"^{commit}"); err == nil {
				return prefix + name
			}
		}
	}
	return ""
}

func changeStatusArgs(untracked string, paths ...string) []string {
	args := []string{"--porcelain=v1", "-z", "--untracked-files=" + untracked, "--ignore-submodules=dirty", "--renames", "--"}
	for _, path := range paths {
		args = append(args, ":(top,literal)"+path)
	}
	return args
}

func changeStatus(ctx context.Context, repo *platform.Repository, untracked string, paths ...string) ([]worktreeChange, error) {
	out, err := repo.Run(ctx, "git", append([]string{"status"}, changeStatusArgs(untracked, paths...)...)...)
	if err != nil {
		return nil, err
	}
	var status []worktreeChange
	records := statusRecords{ctx: ctx, visit: func(item worktreeChange) { status = append(status, item) }}
	if _, err := records.Write(out); err != nil {
		return nil, err
	}
	return status, records.finish()
}

type statusRecords struct {
	ctx      context.Context
	visit    func(worktreeChange)
	fragment []byte
	rename   worktreeChange
}

func (s *statusRecords) Write(data []byte) (int, error) {
	size := len(data)
	for len(data) > 0 {
		if err := s.ctx.Err(); err != nil {
			return size - len(data), err
		}
		field, rest, complete := bytes.Cut(data, []byte{0})
		if len(s.fragment)+len(field) > 64<<10 {
			return size - len(data), errors.New("Git status path exceeds limit")
		}
		if !complete {
			s.fragment = append(s.fragment, field...)
			break
		}
		if len(s.fragment) > 0 {
			field = append(s.fragment, field...)
			s.fragment = s.fragment[:0]
		}
		if err := s.field(string(field)); err != nil {
			return size - len(data), err
		}
		data = rest
	}
	return size, nil
}

func (s *statusRecords) field(field string) error {
	if s.rename.path != "" {
		if field == "" {
			return errors.New("missing previous Git status path")
		}
		s.rename.previous = field
		s.visit(s.rename)
		s.rename = worktreeChange{}
		return nil
	}
	if len(field) < 4 || field[2] != ' ' {
		return errors.New("malformed Git status")
	}
	item := worktreeChange{path: field[3:], status: field[:2]}
	if strings.ContainsAny(item.status, "RC") {
		s.rename = item
	} else {
		s.visit(item)
	}
	return nil
}

func (s *statusRecords) finish() error {
	if len(s.fragment) != 0 || s.rename.path != "" {
		return errors.New("incomplete Git status record")
	}
	return s.ctx.Err()
}

func scanChangeStatus(ctx context.Context, repo *platform.Repository, untracked string, visit func(worktreeChange)) error {
	status := statusRecords{ctx: ctx, visit: visit}
	if err := repo.WriteGitStatus(ctx, &status, changeStatusArgs(untracked)...); err != nil {
		return err
	}
	return status.finish()
}

func nulFields(out []byte) []string {
	if len(out) == 0 {
		return nil
	}
	return strings.Split(strings.TrimSuffix(string(out), "\x00"), "\x00")
}

var changeDiffOptions = []string{
	"--no-ext-diff", "--no-textconv", "--no-color", "--no-relative", "--find-renames",
	"--ignore-submodules=dirty",
}

func changeDiff(ctx context.Context, repo *platform.Repository, prefix []string, mode string, paths ...string) ([]byte, error) {
	args := slices.Clone(prefix[:1])
	args = append(args, changeDiffOptions...)
	args = append(args, mode)
	if mode != "--patch" {
		args = append(args, "-z")
	}
	args = append(args, prefix[1:]...)
	args = append(args, "--")
	for _, path := range paths {
		args = append(args, ":(top,literal)"+path)
	}
	return repo.Run(ctx, "git", args...)
}

func changeNames(ctx context.Context, repo *platform.Repository, prefix []string, paths ...string) ([]changedFile, error) {
	out, err := changeDiff(ctx, repo, prefix, "--name-status", paths...)
	if err != nil {
		return nil, err
	}
	names := nulFields(out)
	files := make([]changedFile, 0, len(names)/2)
	for len(names) >= 2 {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		code, path := names[0], names[1]
		names = names[2:]
		if code == "" {
			return nil, errors.New("missing Git diff status")
		}
		file := changedFile{Path: path, Status: changeKind(code[0]), Conflicted: code[0] == 'U'}
		if code[0] == 'R' || code[0] == 'C' {
			if len(names) == 0 {
				return nil, errors.New("missing Git rename destination")
			}
			file.Path, file.Previous, names = names[0], path, names[1:]
		}
		files = append(files, file)
	}
	if len(names) != 0 {
		return nil, errors.New("malformed Git name-status")
	}
	return files, nil
}

func listedChanges(ctx context.Context, repo *platform.Repository, prefix []string, paths ...string) ([]changedFile, error) {
	files, err := changeNames(ctx, repo, prefix, paths...)
	if err != nil || len(files) == 0 {
		return files, err
	}
	byPath := make(map[string]int, len(files))
	for i, file := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		byPath[file.Path] = i
	}
	out, err := changeDiff(ctx, repo, prefix, "--numstat", paths...)
	if err != nil {
		return nil, err
	}
	for rows := nulFields(out); len(rows) > 0; {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		counts := strings.SplitN(rows[0], "\t", 3)
		rows = rows[1:]
		if len(counts) != 3 {
			return nil, errors.New("malformed Git numstat")
		}
		path := counts[2]
		if path == "" {
			if len(rows) < 2 {
				return nil, errors.New("missing Git numstat rename")
			}
			path, rows = rows[1], rows[2:]
		}
		if index, ok := byPath[path]; ok {
			f := &files[index]
			add, _ := strconv.Atoi(counts[0])
			del, _ := strconv.Atoi(counts[1])
			f.Additions += add
			f.Deletions += del
			f.binary = f.binary || counts[0] == "-" || counts[1] == "-"
		}
	}
	return files, nil
}

func changeKind(status byte) string {
	switch status {
	case 'A', '?':
		return "added"
	case 'D':
		return "deleted"
	case 'R':
		return "renamed"
	case 'C':
		return "copied"
	default:
		return "modified"
	}
}

func changeConflict(status string) bool {
	return strings.ContainsRune(status, 'U') || status == "AA" || status == "DD"
}

func workingDiffPrefix(base string) []string {
	if base == "" {
		return []string{"diff", "--cached"}
	}
	return []string{"diff", base}
}

func workingChanges(ctx context.Context, repo *platform.Repository, base string, reader worktreeFileReader) ([]changedFile, changeTotals, int, error) {
	tracked, err := listedChanges(ctx, repo, workingDiffPrefix(base))
	if err != nil {
		return nil, changeTotals{}, 0, err
	}
	files := make([]changedFile, 0, changeFileLimit)
	totals := changeTotals{Files: len(tracked)}
	byPath := make(map[string]int, len(tracked))
	for i, file := range tracked {
		if err := ctx.Err(); err != nil {
			return nil, changeTotals{}, 0, err
		}
		byPath[file.Path] = i
		if i < changeFileLimit {
			files = append(files, file)
		}
		totals.Additions += file.Additions
		totals.Deletions += file.Deletions
	}
	uncommitted := 0
	// Git emits tracked status records before untracked ones. Read the whole
	// stream for exact counts, keeping only the rows that can be returned.
	err = scanChangeStatus(ctx, repo, "all", func(item worktreeChange) {
		uncommitted++
		index, found := byPath[item.path]
		if found {
			if index < changeFileLimit {
				applyWorktreeStatus(&files[index], item)
			}
			return
		}
		if item.status != "??" {
			byPath[item.path] = totals.Files
		}
		totals.Files++
		if len(files) < changeFileLimit {
			file := newWorktreeChange(item)
			applyWorktreeStatus(&file, item)
			files = append(files, file)
		} else if item.status == "??" {
			totals.Partial = true
		}
	})
	if err != nil {
		return nil, changeTotals{}, 0, err
	}
	if err := countUntracked(ctx, repo, reader, files, &totals); err != nil {
		return nil, changeTotals{}, 0, err
	}
	return files, totals, uncommitted, nil
}

func countUntracked(ctx context.Context, repo *platform.Repository, reader worktreeFileReader, files []changedFile, totals *changeTotals) error {
	for i := range files {
		if err := ctx.Err(); err != nil {
			return err
		}
		file := &files[i]
		if !file.untracked {
			continue
		}
		data, err := reader(repo, file.Path, changePatchLimit)
		if err != nil {
			totals.Partial = true
			continue
		}
		file.binary = binaryChange(data)
		if !file.binary {
			file.Additions = textLines(data)
			totals.Additions += file.Additions
		}
	}
	return ctx.Err()
}

func newWorktreeChange(item worktreeChange) changedFile {
	code := item.status[1]
	if code == ' ' {
		code = item.status[0]
	}
	return changedFile{Path: item.path, Previous: item.previous, Status: changeKind(code),
		untracked: item.status == "??", separate: item.status != "??"}
}

func applyWorktreeStatus(file *changedFile, item worktreeChange) {
	file.Conflicted = file.Conflicted || changeConflict(item.status)
	file.IndexStatus = strings.TrimSpace(item.status[:1])
	file.WorktreeStatus = strings.TrimSpace(item.status[1:])
}

func readWorkingFile(ctx context.Context, repo *platform.Repository, base, name, previous string, reader worktreeFileReader) (map[string]any, error) {
	name, previous = filepath.ToSlash(name), filepath.ToSlash(previous)
	if !platform.ValidWorktreePath(name) || (previous != "" && !platform.ValidWorktreePath(previous)) {
		return nil, errChangeFile
	}
	paths := []string{name}
	if previous != "" {
		paths = append(paths, previous)
	}
	status, err := changeStatus(ctx, repo, "all", paths...)
	if err != nil {
		return nil, err
	}
	prefix := workingDiffPrefix(base)
	files, err := listedChanges(ctx, repo, prefix, paths...)
	if err != nil {
		return nil, err
	}
	file := fileAtPath(files, name)
	if previous == "" {
		file, status, err = resolveWorkingRename(ctx, repo, prefix, name, file, status)
		if err != nil {
			return nil, err
		}
	}
	for _, item := range status {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if item.path == name {
			if file.Path == "" {
				file = newWorktreeChange(item)
			}
			applyWorktreeStatus(&file, item)
		}
	}
	if file.Path == "" || (previous != "" && file.Previous != previous) {
		return nil, errChangeFile
	}
	return changeFilePatch(ctx, repo, base, file, reader)
}

func fileAtPath(files []changedFile, path string) changedFile {
	for _, file := range files {
		if file.Path == path {
			return file
		}
	}
	return changedFile{}
}

// A pathspec can hide the other side of a rename. Look up tracked rename
// metadata only when a request without prev might have split a pair.
func resolveWorkingRename(ctx context.Context, repo *platform.Repository, prefix []string, name string, file changedFile, status []worktreeChange) (changedFile, []worktreeChange, error) {
	if file.Status == "added" || file.Status == "deleted" {
		pairs, err := changeNames(ctx, repo, append(slices.Clone(prefix), "--diff-filter=RC"))
		if err != nil {
			return changedFile{}, nil, err
		}
		if pair := fileAtPath(pairs, name); pair.Path != "" {
			files, err := listedChanges(ctx, repo, prefix, name, pair.Previous)
			return fileAtPath(files, name), status, err
		}
		for _, pair := range pairs {
			if pair.Status == "renamed" && pair.Previous == name {
				file = changedFile{}
				break
			}
		}
	}
	if file.Path == "" && slices.ContainsFunc(status, func(item worktreeChange) bool {
		return item.path == name && strings.ContainsAny(item.status, "AD")
	}) {
		var tracked []worktreeChange
		err := scanChangeStatus(ctx, repo, "no", func(item worktreeChange) {
			if item.path == name {
				tracked = append(tracked, item)
			}
		})
		if err != nil {
			return changedFile{}, nil, err
		}
		untracked := slices.DeleteFunc(status, func(item worktreeChange) bool { return item.status != "??" })
		status = append(tracked, untracked...)
	}
	return file, status, nil
}

func changeFilePatch(ctx context.Context, repo *platform.Repository, base string, file changedFile, reader worktreeFileReader) (map[string]any, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	result := map[string]any{"patch": nil, "binary": file.binary, "content": nil}
	if file.untracked {
		data, err := reader(repo, file.Path, changePatchLimit)
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		if err != nil {
			return result, nil // A non-regular, vanished or oversized path has no text patch.
		}
		if binaryChange(data) {
			result["binary"] = true
		} else if len(data) > 0 {
			result["patch"] = addedPatch(data)
		}
		return result, nil
	}
	paths := []string{file.Path}
	if file.Previous != "" {
		paths = append(paths, file.Previous)
	}
	prefix := workingDiffPrefix(base)
	patch, err := changeDiff(ctx, repo, prefix, "--patch", paths...)
	if err != nil && !errors.Is(err, platform.ErrRepositoryOutput) {
		return nil, err
	}
	if file.separate || base == "" {
		unstaged, err := changeDiff(ctx, repo, []string{"diff"}, "--patch", paths...)
		if err != nil && !errors.Is(err, platform.ErrRepositoryOutput) {
			return nil, err
		}
		if file.separate && base != "" && len(patch) == 0 {
			patch, err = changeDiff(ctx, repo, []string{"diff", "--cached"}, "--patch", paths...)
			if err != nil && !errors.Is(err, platform.ErrRepositoryOutput) {
				return nil, err
			}
		}
		patch = append(patch, unstaged...)
	}
	if len(patch) > 0 && len(patch) <= changePatchLimit {
		result["patch"] = string(patch)
	}
	hasHunks := bytes.Contains(patch, []byte("\n@@ "))
	binary := file.binary || bytes.Contains(patch, []byte("\nBinary files "))
	result["binary"] = binary
	if binary || (file.Previous != "" && !hasHunks) {
		old := file.Path
		if file.Previous != "" {
			old = file.Previous
		}
		var oldText, newText *string
		if base != "" {
			if blob, err := repo.Run(ctx, "git", "cat-file", "blob", base+":"+old); err == nil {
				oldText = changeText(blob)
			}
		}
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		if data, err := reader(repo, file.Path, changePatchLimit); err == nil {
			newText = changeText(data)
		}
		if oldText != nil || newText != nil {
			result["content"] = map[string]any{"oldText": oldText, "newText": newText}
		}
	}
	return result, ctx.Err()
}

func binaryChange(data []byte) bool { return bytes.ContainsRune(data, 0) || !utf8.Valid(data) }

func changeText(data []byte) *string {
	if len(data) > changePatchLimit || binaryChange(data) {
		return nil
	}
	text := string(data)
	return &text
}

func textLines(data []byte) int {
	n := bytes.Count(data, []byte{'\n'})
	if len(data) != 0 && data[len(data)-1] != '\n' {
		n++
	}
	return n
}

func addedPatch(data []byte) string {
	var patch strings.Builder
	fmt.Fprintf(&patch, "@@ -0,0 +1,%d @@\n", textLines(data))
	for line := range strings.SplitSeq(strings.TrimSuffix(string(data), "\n"), "\n") {
		patch.WriteByte('+')
		patch.WriteString(line)
		patch.WriteByte('\n')
	}
	if data[len(data)-1] != '\n' {
		patch.WriteString("\\ No newline at end of file\n")
	}
	return patch.String()
}

type changeCommitEntry struct {
	SHA      string `json:"sha"`
	ShortSHA string `json:"shortSha"`
	Subject  string `json:"subject"`
	Date     int64  `json:"date"`
}

func changeCommits(ctx context.Context, repo *platform.Repository, base string, comparable bool) (map[string]any, error) {
	entries := make([]changeCommitEntry, 0)
	if base == "" {
		return map[string]any{"commits": entries}, nil
	}
	revision := "HEAD"
	if comparable {
		revision = base + "..HEAD"
	}
	out, err := repo.Run(ctx, "git", "log", "-z", "--max-count=50", "--format=%H%x00%h%x00%s%x00%ct", revision, "--")
	if err != nil {
		return nil, err
	}
	fields := nulFields(out)
	if len(fields)%4 != 0 {
		return nil, errors.New("malformed Git log")
	}
	for len(fields) > 0 {
		date, err := strconv.ParseInt(fields[3], 10, 64)
		if err != nil {
			return nil, err
		}
		entries = append(entries, changeCommitEntry{fields[0], fields[1], fields[2], date})
		fields = fields[4:]
	}
	return map[string]any{"commits": entries}, nil
}

func changeCommit(ctx context.Context, repo *platform.Repository, sha string) (map[string]any, error) {
	objects, err := repo.Run(ctx, "git", "rev-parse", "--disambiguate="+sha)
	if err != nil || len(strings.Fields(string(objects))) != 1 {
		return nil, errors.New("invalid or ambiguous commit")
	}
	full := strings.TrimSpace(string(objects))
	kind, err := repo.Run(ctx, "git", "cat-file", "-t", full)
	if err != nil || strings.TrimSpace(string(kind)) != "commit" {
		return nil, errors.New("not a commit")
	}
	prefix := []string{"diff-tree", "--root", "--no-commit-id", "-r", "--diff-merges=first-parent", full}
	files, err := listedChanges(ctx, repo, prefix)
	if err != nil {
		return nil, err
	}
	budget, withheld := changePatchLimit, false
	for i := range files {
		if err := ctx.Err(); err != nil {
			return nil, err
		}
		file := &files[i]
		if budget <= 0 {
			withheld = true
			break
		}
		paths := []string{file.Path}
		if file.Previous != "" {
			paths = append(paths, file.Previous)
		}
		patch, err := changeDiff(ctx, repo, prefix, "--patch", paths...)
		if errors.Is(err, platform.ErrRepositoryOutput) || len(patch) > budget {
			withheld = true
			continue
		}
		if err != nil {
			return nil, err
		}
		if len(patch) != 0 {
			text := string(patch)
			file.Patch = &text
			budget -= len(patch)
		}
	}
	return map[string]any{"files": files, "patchesWithheld": withheld}, nil
}

func repositoryBranches(ctx context.Context, repo *platform.Repository) ([]string, error) {
	branches, _, err := repositoryBranchTips(ctx, repo)
	return branches, err
}

func repositoryBranchTips(ctx context.Context, repo *platform.Repository) ([]string, map[string]string, error) {
	out, err := repo.Run(ctx, "git", "for-each-ref", "--format=%(refname:lstrip=2)%09%(objectname)", "refs/heads/")
	if err != nil {
		return nil, nil, err
	}
	branches := make([]string, 0)
	tips := make(map[string]string)
	for line := range strings.SplitSeq(string(out), "\n") {
		if line == "" {
			continue
		}
		branch, tip, ok := strings.Cut(line, "\t")
		if !ok || branch == "" || !platform.IsGitObjectID(tip) {
			return nil, nil, errors.New("invalid Git branch reference")
		}
		branches = append(branches, branch)
		tips[branch] = tip
	}
	return branches, tips, nil
}

func (a *ChangesAPI) switchBranch(w http.ResponseWriter, r *http.Request) {
	var input struct{ ID, Branch, Tip string }
	if !repositoryBody(w, r, &input) {
		return
	}
	if !repositoryString(input.ID) || !repositoryString(input.Branch) || strings.HasPrefix(input.Branch, "-") || !platform.IsGitObjectID(input.Tip) {
		apiError(w, 400, "BAD_REQUEST")
		return
	}
	ctx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
	defer cancel()
	session, repo := a.repository(w, ctx, input.ID, false, false)
	if repo == nil {
		return
	}
	if session.TurnRunning || (session.Running != nil && *session.Running) {
		apiError(w, 409, "CHG_RUNNING")
		return
	}
	if session.Running == nil {
		apiError(w, 409, "CHG_CHECK_FAILED")
		return
	}
	unlock, err := a.writes.Lock(ctx, repo.Root())
	if err != nil {
		apiError(w, 409, "CHG_CHECK_FAILED")
		return
	}
	defer unlock()
	if !checkBranchSwitch(w, ctx, repo, input.Branch, input.Tip) {
		return
	}
	live, err := a.sessions.read(ctx, input.ID)
	switch {
	case live != nil && (live.TurnRunning || (live.Running != nil && *live.Running)):
		apiError(w, 409, "CHG_RUNNING")
		return
	case errors.Is(err, errRepositoryFolder), errors.Is(err, errRepositorySession), errors.Is(err, errRepositoryRemote), errors.Is(err, platform.ErrNoRepository):
		apiError(w, 409, "CHG_FOLDER_MOVED")
		return
	case err != nil || live.Running == nil:
		apiError(w, 409, "CHG_CHECK_FAILED")
		return
	case live.CWD != session.CWD:
		apiError(w, 409, "CHG_FOLDER_MOVED")
		return
	}
	current, err := a.sessions.open(ctx, live.CWD)
	if err != nil || !repo.SameWorktree(current) {
		apiError(w, 409, "CHG_FOLDER_MOVED")
		return
	}
	if !checkBranchSwitch(w, ctx, current, input.Branch, input.Tip) {
		return
	}
	filtered, err := current.HasSwitchFilters(ctx, input.Tip)
	if err != nil || filtered {
		apiError(w, 409, "CHG_SWITCH_REFUSED")
		return
	}
	if !checkBranchTip(w, ctx, current, input.Branch, input.Tip) {
		return
	}
	_, err = current.Run(ctx, "git", "checkout", "--no-merge", "--no-guess", "--no-overwrite-ignore", "--no-recurse-submodules", input.Branch, "--")
	switch {
	case err == nil:
		repositoryOK(w, map[string]any{"branch": input.Branch})
	case errors.Is(err, platform.ErrRepositoryChanged), errors.Is(err, platform.ErrOutsideRoot):
		apiError(w, 409, "CHG_FOLDER_MOVED")
	case platform.RepositoryExitCode(err, 1), platform.RepositoryExitCode(err, 128):
		apiError(w, 409, "CHG_SWITCH_REFUSED")
	default:
		apiError(w, 503, "CHG_SWITCH_UNKNOWN")
	}
}

func checkBranchTip(w http.ResponseWriter, ctx context.Context, repo *platform.Repository, branch, tip string) bool {
	_, tips, err := repositoryBranchTips(ctx, repo)
	switch {
	case err != nil:
		apiError(w, 409, "CHG_CHECK_FAILED")
	case tips[branch] == "":
		apiError(w, 409, "CHG_BRANCH_GONE")
	case !strings.EqualFold(tips[branch], tip):
		apiError(w, 409, "CHG_BRANCH_MOVED")
	default:
		return true
	}
	return false
}

func checkBranchSwitch(w http.ResponseWriter, ctx context.Context, repo *platform.Repository, branch, tip string) bool {
	if !checkBranchTip(w, ctx, repo, branch, tip) {
		return false
	}
	status, err := changeStatus(ctx, repo, "all")
	if err != nil {
		apiError(w, 409, "CHG_CHECK_FAILED")
		return false
	}
	paths := make([]string, 0, len(status))
	for _, item := range status {
		if ctx.Err() != nil {
			apiError(w, 409, "CHG_CHECK_FAILED")
			return false
		}
		if changeConflict(item.status) {
			apiError(w, 409, "CHG_CONFLICT")
			return false
		}
		paths = append(paths, item.path)
	}
	if len(paths) != 0 {
		writeDiscoveryJSON(w, 409, map[string]any{"ok": false, "error": "CHG_DIRTY", "paths": paths})
		return false
	}
	out, err := repo.Run(ctx, "git", "worktree", "list", "--porcelain", "-z")
	if err != nil {
		apiError(w, 409, "CHG_CHECK_FAILED")
		return false
	}
	var worktree string
	for _, part := range nulFields(out) {
		if dir, ok := strings.CutPrefix(part, "worktree "); ok {
			worktree = dir
		}
		if part == "branch refs/heads/"+branch && worktree != repo.Root() {
			apiError(w, 409, "CHG_BRANCH_ELSEWHERE")
			return false
		}
	}
	return true
}
