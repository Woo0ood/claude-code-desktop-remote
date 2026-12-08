package httpapi

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"net/http"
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
		data, err := readChanges(ctx, repo, action, name, previous, sha)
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

const changePatchLimit = 512 << 10

func readChanges(ctx context.Context, repo *platform.Repository, action, name, previous, sha string) (map[string]any, error) {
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
	status, err := changeStatus(ctx, repo)
	if err != nil {
		return nil, err
	}
	files, err := workingChanges(ctx, repo, base, status)
	if err != nil {
		return nil, err
	}
	if action == "file" {
		for _, file := range files {
			if file.Path == name && (previous == "" || file.Previous == previous) {
				return changeFilePatch(ctx, repo, base, file)
			}
		}
		return nil, errChangeFile
	}
	branch, err := repo.Run(ctx, "git", "symbolic-ref", "--quiet", "--short", "HEAD")
	if err != nil && !platform.RepositoryExitCode(err, 1) {
		return nil, err
	}
	additions, deletions := 0, 0
	for _, file := range files {
		additions += file.Additions
		deletions += file.Deletions
	}
	return map[string]any{
		"repo": true, "branch": strings.TrimSuffix(string(branch), "\n"), "base": label,
		"uncommitted": len(status), "files": files,
		"totals": map[string]int{"files": len(files), "additions": additions, "deletions": deletions},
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

func changeStatus(ctx context.Context, repo *platform.Repository) ([]worktreeChange, error) {
	out, err := repo.Run(ctx, "git", "status", "--porcelain=v1", "-z", "--untracked-files=all", "--ignore-submodules=dirty", "--renames")
	if err != nil {
		return nil, err
	}
	var status []worktreeChange
	rows := nulFields(out)
	for i := 0; i < len(rows); i++ {
		row := rows[i]
		if len(row) < 4 || row[2] != ' ' {
			return nil, errors.New("malformed Git status")
		}
		item := worktreeChange{path: row[3:], status: row[:2]}
		if strings.ContainsAny(item.status, "RC") {
			i++
			if i >= len(rows) {
				return nil, errors.New("missing previous Git status path")
			}
			item.previous = rows[i]
		}
		status = append(status, item)
	}
	return status, nil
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

func listedChanges(ctx context.Context, repo *platform.Repository, prefix []string) ([]changedFile, error) {
	out, err := changeDiff(ctx, repo, prefix, "--name-status")
	if err != nil {
		return nil, err
	}
	names := nulFields(out)
	files := make([]changedFile, 0, len(names)/2)
	byPath := make(map[string]int)
	for len(names) >= 2 {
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
		byPath[file.Path] = len(files)
		files = append(files, file)
	}
	if len(names) != 0 {
		return nil, errors.New("malformed Git name-status")
	}
	out, err = changeDiff(ctx, repo, prefix, "--numstat")
	if err != nil {
		return nil, err
	}
	for rows := nulFields(out); len(rows) > 0; {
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

func workingChanges(ctx context.Context, repo *platform.Repository, base string, status []worktreeChange) ([]changedFile, error) {
	prefix := []string{"diff", base}
	if base == "" {
		prefix = []string{"diff", "--cached"}
	}
	files, err := listedChanges(ctx, repo, prefix)
	if err != nil {
		return nil, err
	}
	byPath := make(map[string]int, len(files))
	for i, file := range files {
		byPath[file.Path] = i
	}
	for _, item := range status {
		where, found := byPath[item.path]
		if !found {
			where = len(files)
			code := item.status[1]
			if code == ' ' {
				code = item.status[0]
			}
			files = append(files, changedFile{Path: item.path, Previous: item.previous, Status: changeKind(code),
				untracked: item.status == "??", separate: item.status != "??"})
			if item.status == "??" {
				f := &files[where]
				if data, err := repo.ReadWorktreeFile(f.Path, changePatchLimit); err == nil {
					f.binary = binaryChange(data)
					if !f.binary {
						f.Additions = textLines(data)
					}
				}
			}
		}
		file := &files[where]
		file.Conflicted = file.Conflicted || changeConflict(item.status)
		file.IndexStatus = strings.TrimSpace(item.status[:1])
		file.WorktreeStatus = strings.TrimSpace(item.status[1:])
	}
	return files, nil
}

func changeFilePatch(ctx context.Context, repo *platform.Repository, base string, file changedFile) (map[string]any, error) {
	result := map[string]any{"patch": nil, "binary": file.binary, "content": nil}
	if file.untracked {
		data, err := repo.ReadWorktreeFile(file.Path, changePatchLimit)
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
	prefix := []string{"diff", base}
	if base == "" {
		prefix = []string{"diff", "--cached"}
	}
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
		if data, err := repo.ReadWorktreeFile(file.Path, changePatchLimit); err == nil {
			newText = changeText(data)
		}
		if oldText != nil || newText != nil {
			result["content"] = map[string]any{"oldText": oldText, "newText": newText}
		}
	}
	return result, nil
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
	status, err := changeStatus(ctx, repo)
	if err != nil {
		apiError(w, 409, "CHG_CHECK_FAILED")
		return false
	}
	paths := make([]string, 0, len(status))
	for _, item := range status {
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
