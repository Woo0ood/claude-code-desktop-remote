package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"os"
	"os/exec"
	"regexp"
	"slices"
	"strconv"
	"strings"
	"time"

	"ccdr/internal/platform"
	"ccdr/internal/sessions"
)

var (
	defaultPRHost      = "github" + ".com"
	prPathPattern      = regexp.MustCompile(`^/([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+)/pull/([0-9]+)/?$`)
	prRepoPattern      = regexp.MustCompile(`^/?([A-Za-z0-9_.-]+/[A-Za-z0-9_.-]+?)(?:\.git)?/?$`)
	prHostPattern      = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9.-]*[a-zA-Z0-9]$`)
	errPRTargetChanged = errors.New("PR target changed")
	errPRHost          = errors.New("PR host is not configured")
	errPRRefresh       = errors.New("PR head or base moved during the read")
)

type prTarget struct {
	host, repo string
	number     int
}

func (p prTarget) key() string        { return strings.ToLower(p.repository()) + "/" + strconv.Itoa(p.number) }
func (p prTarget) repository() string { return p.host + "/" + p.repo }
func (p prTarget) endpoint() string   { return fmt.Sprintf("repos/%s/pulls/%d", p.repo, p.number) }

func prHTTPS(value string) *url.URL {
	u, err := url.Parse(value)
	if err != nil || u.Scheme != "https" || u.Host == "" || u.User != nil {
		return nil
	}
	return u
}

func parsePRTarget(value string) (prTarget, bool) {
	u := prHTTPS(value)
	if u == nil || u.Host != u.Hostname() || !prHostPattern.MatchString(u.Host) || u.RawPath != "" {
		return prTarget{}, false
	}
	parts := prPathPattern.FindStringSubmatch(u.Path)
	if parts == nil || !validPRRepository(parts[1]) {
		return prTarget{}, false
	}
	n, err := strconv.Atoi(parts[2])
	return prTarget{strings.ToLower(u.Host), parts[1], n}, err == nil && positivePRID(n)
}

func validPRRepository(repo string) bool {
	owner, name, _ := strings.Cut(repo, "/")
	return owner != "." && owner != ".." && name != "." && name != ".."
}

func positivePRID(value int) bool { return value > 0 && uint64(value) <= 1<<53-1 }

type prInput struct {
	ID                string
	Number, CommentID int
	Method, Body      string
	HeadSHA           *string
	Ready, On         *bool
}

func (p prInput) valid(action string) bool {
	if !repositoryString(p.ID) || !positivePRID(p.Number) {
		return false
	}
	validHead := p.HeadSHA != nil && platform.IsGitObjectID(*p.HeadSHA)
	switch action {
	case "ready":
		return validHead && p.Ready != nil
	case "merge":
		return validHead && slices.Contains([]string{"squash", "merge", "rebase"}, p.Method)
	case "automerge":
		return p.On != nil && (validHead || (!*p.On && p.HeadSHA == nil))
	case "reply":
		return validHead && positivePRID(p.CommentID) && strings.TrimSpace(p.Body) != "" && !strings.ContainsRune(p.Body, 0)
	case "resolve":
		return validHead && positivePRID(p.CommentID)
	}
	return false
}

type PRAPI struct {
	sessions repositorySessions
	writes   platform.RepositoryWriteLocks
}

func NewPRAPI(store *sessions.Store, reader DesktopPageReader, system platform.Platform, configDir string) *PRAPI {
	return &PRAPI{sessions: repositorySessions{store: store, reader: reader, system: system, configDir: configDir}}
}

func (a *PRAPI) SetCLIRepositoryOpener(open func(context.Context, platform.Platform, string) (*platform.Repository, error)) {
	a.sessions.openCLI = open
}

func (a *PRAPI) Routes() map[string]http.HandlerFunc {
	routes := map[string]http.HandlerFunc{"GET /api/ext/pr": a.request("")}
	for _, action := range []string{"ready", "merge", "automerge", "reply", "resolve"} {
		routes["POST /api/ext/pr/"+action] = a.request(action)
	}
	return routes
}

func (a *PRAPI) request(action string) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		input := prInput{ID: q.Get("id")}
		if action != "" {
			input.ID = ""
			if !repositoryBody(w, r, &input) {
				return
			}
		}
		selected, valid := parsePRTarget(q.Get("pr"))
		if !repositoryString(input.ID) || (q.Has("pr") && !valid) ||
			(action != "" && (!input.valid(action) || (valid && selected.number != input.Number))) {
			apiError(w, 400, "BAD_REQUEST")
			return
		}
		ctx, cancel := context.WithTimeout(r.Context(), 24*time.Second)
		defer cancel()
		session, err := a.sessions.read(ctx, input.ID)
		if err != nil {
			writePRSessionError(w, err, action == "", selected.number == 0)
			return
		}
		target, err := boundPR(session, selected, input.Number)
		if err != nil {
			writePRError(w, err, false)
			return
		}
		if action != "" && target.number != 0 && target.host != defaultPRHost {
			apiError(w, 409, "PR_HOST")
			return
		}
		repo, err := a.sessions.open(ctx, session.CWD)
		if err != nil {
			writePRSessionError(w, err, action == "", selected.number == 0 && len(session.PRs) == 0)
			return
		}
		if target.number == 0 {
			target, err = discoveredPR(ctx, repo, selected, input.Number)
			if err != nil {
				writePRError(w, err, false)
				return
			}
		}
		if target.number == 0 {
			repositoryOK(w, map[string]any{"number": nil})
			return
		}
		if action != "" {
			a.write(w, ctx, session, repo, target, action, input)
			return
		}
		if !prReadableHost(target.host) {
			writePRError(w, errPRHost, false)
			return
		}
		if q.Get("peek") == "1" {
			repositoryOK(w, map[string]any{"number": target.number})
			return
		}
		overview, err := readPROverview(ctx, repo, target)
		if err == nil {
			var details map[string]any
			details, err = readPRDetails(ctx, repo, target, overview)
			if err == nil {
				repositoryOK(w, details)
				return
			}
		}
		writePRError(w, err, false)
	}
}

func boundPR(session *repositorySession, selected prTarget, number int) (prTarget, error) {
	if len(session.PRs) == 0 {
		return prTarget{}, nil
	}
	var matches []prTarget
	seen := make(map[string]bool)
	for _, binding := range session.PRs {
		target, ok := parsePRTarget(binding.URL)
		if !ok || binding.PRNumber != target.number || !strings.EqualFold(binding.Repo, target.repo) ||
			(binding.Host != "" && !strings.EqualFold(binding.Host, target.host)) {
			continue
		}
		if !seen[target.key()] && (selected.number == 0 || selected.key() == target.key()) &&
			(number == 0 || number == target.number) {
			matches = append(matches, target)
			seen[target.key()] = true
		}
	}
	if len(matches) == 0 || (number != 0 && len(matches) != 1) {
		return prTarget{}, errPRTargetChanged
	}
	return matches[0], nil
}

func prReadableHost(host string) bool {
	return platform.GHConfiguredHost(host) ||
		(host == defaultPRHost && (os.Getenv("GH_TOKEN") != "" || os.Getenv("GITHUB_TOKEN") != ""))
}

func remotePR(value string) (prTarget, bool) {
	host, path := "", ""
	if u := prHTTPS(value); u != nil && u.Host == u.Hostname() && u.RawPath == "" {
		host, path = u.Host, u.Path
	} else if rest, ok := strings.CutPrefix(value, "git@"); ok {
		host, path, _ = strings.Cut(rest, ":")
		if !strings.EqualFold(host, defaultPRHost) {
			return prTarget{}, false
		}
	} else if u, err := url.Parse(value); err == nil && u.Scheme == "ssh" && u.User != nil &&
		u.User.String() == "git" && strings.EqualFold(u.Host, defaultPRHost) {
		host, path = u.Host, u.Path
	}
	parts := prRepoPattern.FindStringSubmatch(path)
	if !prHostPattern.MatchString(host) || parts == nil || !validPRRepository(parts[1]) {
		return prTarget{}, false
	}
	return prTarget{host: strings.ToLower(host), repo: parts[1]}, true
}

func discoveredPR(ctx context.Context, repo *platform.Repository, selected prTarget, number int) (prTarget, error) {
	target, err := lookupPR(ctx, repo)
	if err != nil {
		return prTarget{}, err
	}
	if (selected.number != 0 && target.key() != selected.key()) || (number != 0 && number != target.number) {
		return prTarget{}, errPRTargetChanged
	}
	return target, nil
}

// branchPull is one pull request GitHub lists for a branch.
type branchPull struct {
	URL    string `json:"html_url"`
	Number int
	State  string
}

func (p branchPull) open() bool { return p.State == "open" }

func lookupPR(ctx context.Context, repo *platform.Repository) (prTarget, error) {
	out, err := repo.Run(ctx, "git", "symbolic-ref", "--quiet", "--short", "HEAD")
	if platform.RepositoryExitCode(err, 1) {
		return prTarget{}, nil
	}
	if err != nil {
		return prTarget{}, err
	}
	branch := strings.TrimSuffix(string(out), "\n")
	remote, err := repo.Run(ctx, "git", "config", "--get", "branch."+branch+".remote")
	if platform.RepositoryExitCode(err, 1) {
		remote = []byte("origin")
	} else if err != nil {
		return prTarget{}, err
	}
	value, err := repo.Run(ctx, "git", "config", "--get", "remote."+strings.TrimSpace(string(remote))+".url")
	if platform.RepositoryExitCode(err, 1) {
		return prTarget{}, nil
	}
	if err != nil {
		return prTarget{}, err
	}
	target, ok := remotePR(strings.TrimSuffix(string(value), "\n"))
	if !ok {
		return prTarget{}, nil
	}
	if !prReadableHost(target.host) {
		return prTarget{}, errPRHost
	}
	var result []branchPull
	owner, _, _ := strings.Cut(target.repo, "/")
	// Merged and closed ones too, newest first: a PR merged from the phone must stay in the pane.
	err = ghJSON(ctx, repo, &result, "api", "--hostname", target.host, "--method", "GET",
		"repos/"+target.repo+"/pulls", "-f", "head="+owner+":"+branch, "-f", "state=all", "-F", "per_page=10")
	if err != nil || len(result) == 0 {
		return prTarget{}, err
	}
	pick := 0
	if open := slices.IndexFunc(result, branchPull.open); open >= 0 {
		if slices.ContainsFunc(result[open+1:], branchPull.open) {
			return prTarget{}, errPRTargetChanged
		}
		pick = open
	}
	found, ok := parsePRTarget(result[pick].URL)
	if !ok || found.number != result[pick].Number || !strings.EqualFold(found.repository(), target.repository()) {
		return prTarget{}, errPRTargetChanged
	}
	return found, nil
}

type prOverview struct {
	Number                                           int
	ID, URL, Title, State                            string
	HeadRefName, BaseRefName, HeadRefOid, BaseRefOid string
	Mergeable, MergeStateStatus, ReviewDecision      string
	ChangedFiles, Additions, Deletions               int
	IsDraft                                          bool
	AutoMergeRequest                                 *struct{}
	StatusCheckRollup                                []struct {
		Name, Context, Status, Conclusion, State, DetailsURL, TargetURL string
	}
}

const prOverviewFields = "number,id,url,title,state,headRefName,baseRefName,headRefOid,baseRefOid,mergeable,mergeStateStatus,reviewDecision,changedFiles,additions,deletions,isDraft,autoMergeRequest,statusCheckRollup"

func readPROverview(ctx context.Context, repo *platform.Repository, target prTarget) (prOverview, error) {
	var overview prOverview
	err := ghJSON(ctx, repo, &overview, "pr", "view", strconv.Itoa(target.number), "--repo", target.repository(), "--json", prOverviewFields)
	if err != nil {
		return overview, err
	}
	found, ok := parsePRTarget(overview.URL)
	if !ok || found.key() != target.key() || overview.Number != target.number {
		return overview, errPRTargetChanged
	}
	return overview, nil
}

type prHeads struct {
	Number     int
	URL        string `json:"html_url"`
	Head, Base struct{ SHA string }
}

func readPRHeads(ctx context.Context, repo *platform.Repository, target prTarget) (prHeads, error) {
	var heads prHeads
	err := ghJSON(ctx, repo, &heads, "api", "--hostname", target.host, target.endpoint())
	if err != nil {
		return heads, err
	}
	verified, ok := parsePRTarget(heads.URL)
	if !ok || verified.key() != target.key() || heads.Number != target.number {
		return heads, errPRTargetChanged
	}
	return heads, nil
}

type prThread struct {
	ID         string
	IsResolved bool
	Comments   struct{ Nodes []struct{ DatabaseID int } }
}

type prGraphPage struct {
	Data struct {
		Repository struct {
			AutoMergeAllowed *bool
			PullRequest      *struct {
				ID, URL         string
				MergeQueueEntry *struct{ ID string }
				ReviewThreads   struct{ Nodes []prThread }
			}
		}
	}
}

const prThreadsQuery = `query($owner:String!, $name:String!, $number:Int!, $endCursor:String) {
  repository(owner:$owner, name:$name) {
    autoMergeAllowed
    pullRequest(number:$number) {
      id url mergeQueueEntry { id }
      reviewThreads(first:100, after:$endCursor) {
        nodes { id isResolved comments(first:1) { nodes { databaseId } } }
        pageInfo { hasNextPage endCursor }
      }
    }
  }
}`

type prMetadata struct {
	threads     map[int]prThread
	queued      bool
	autoAllowed *bool
}

func readPRMetadata(ctx context.Context, repo *platform.Repository, target prTarget, overview prOverview) (prMetadata, error) {
	owner, name, _ := strings.Cut(target.repo, "/")
	var pages []prGraphPage
	err := ghJSON(ctx, repo, &pages, "api", "graphql", "--hostname", target.host, "--paginate", "--slurp",
		"-f", "query="+prThreadsQuery, "-f", "owner="+owner, "-f", "name="+name, "-F", "number="+strconv.Itoa(target.number))
	if err != nil {
		return prMetadata{}, err
	}
	if len(pages) == 0 {
		return prMetadata{}, errors.New("missing PR thread information")
	}
	result := prMetadata{threads: make(map[int]prThread)}
	for _, page := range pages {
		pr := page.Data.Repository.PullRequest
		if pr == nil {
			return prMetadata{}, errPRTargetChanged
		}
		found, ok := parsePRTarget(pr.URL)
		if !ok || found.key() != target.key() || (overview.ID != "" && overview.ID != pr.ID) {
			return prMetadata{}, errPRTargetChanged
		}
		result.queued, result.autoAllowed = pr.MergeQueueEntry != nil, page.Data.Repository.AutoMergeAllowed
		for _, thread := range pr.ReviewThreads.Nodes {
			if len(thread.Comments.Nodes) == 1 {
				result.threads[thread.Comments.Nodes[0].DatabaseID] = thread
			}
		}
	}
	return result, nil
}

type prReviewComment struct {
	ID          int
	InReplyToID int `json:"in_reply_to_id"`
	Body, Path  string
	Line        *int
	User        struct{ Login string }
}

func readReviewComments(ctx context.Context, repo *platform.Repository, target prTarget) ([]prReviewComment, error) {
	var pages [][]prReviewComment
	err := ghJSON(ctx, repo, &pages, "api", "--hostname", target.host, "--paginate", "--slurp",
		target.endpoint()+"/comments?per_page=100")
	if err != nil {
		return nil, err
	}
	var comments []prReviewComment
	for _, page := range pages {
		comments = append(comments, page...)
	}
	return comments, nil
}

func projectReviewComments(comments []prReviewComment, metadata prMetadata) []map[string]any {
	byID := make(map[int]prReviewComment, len(comments))
	for _, comment := range comments {
		byID[comment.ID] = comment
	}
	result := make([]map[string]any, 0, len(comments))
	for _, comment := range comments {
		root := comment.ID
		seen := make(map[int]bool)
		for parent := comment.InReplyToID; parent > 0 && !seen[parent]; parent = byID[parent].InReplyToID {
			seen[parent] = true
			root = parent
		}
		result = append(result, map[string]any{
			"id": comment.ID, "threadId": root, "author": comment.User.Login, "body": comment.Body,
			"path": nilIfEmpty(comment.Path), "line": comment.Line, "resolved": metadata.threads[root].IsResolved,
		})
	}
	return result
}

func readPRDetails(ctx context.Context, repo *platform.Repository, target prTarget, overview prOverview) (map[string]any, error) {
	metadata, err := readPRMetadata(ctx, repo, target, overview)
	if err != nil {
		return nil, err
	}
	comments, err := readReviewComments(ctx, repo, target)
	if err != nil {
		return nil, err
	}
	// The REST pull resource identifies the current file comparison by its
	// head and base objects. Read after the other metadata to catch refreshes.
	heads, err := readPRHeads(ctx, repo, target)
	if err != nil {
		return nil, err
	}
	if !samePRHeads(overview, heads) {
		return nil, errPRRefresh
	}
	state := strings.ToLower(overview.State)
	if state == "open" && (overview.IsDraft || strings.EqualFold(overview.MergeStateStatus, "draft")) {
		state = "draft"
	}
	checks := make([]map[string]any, 0, min(len(overview.StatusCheckRollup), 100))
	for _, check := range overview.StatusCheckRollup[:min(len(overview.StatusCheckRollup), 100)] {
		name, state, link := check.Name, strings.ToUpper(check.Conclusion), check.DetailsURL
		if state == "" {
			state = strings.ToUpper(check.Status)
		}
		if check.Context != "" {
			name, state, link = check.Context, strings.ToUpper(check.State), check.TargetURL
		}
		bucket := prCheckBucket(state)
		var safeURL *string
		if prHTTPS(link) != nil {
			safeURL = &link
		}
		checks = append(checks, map[string]any{"name": name, "state": state, "bucket": bucket, "url": safeURL})
	}
	return map[string]any{
		"number": target.number, "url": overview.URL, "repo": target.repo, "title": overview.Title, "state": state,
		"branch": overview.HeadRefName, "base": overview.BaseRefName, "headSha": nilIfEmpty(overview.HeadRefOid),
		"mergeable": nilIfEmpty(strings.ToUpper(overview.Mergeable)), "mergeState": nilIfEmpty(strings.ToUpper(overview.MergeStateStatus)),
		"review": nilIfEmpty(strings.ToUpper(overview.ReviewDecision)), "checks": checks,
		"checksTruncated": len(overview.StatusCheckRollup) > len(checks), "comments": projectReviewComments(comments, metadata),
		"files":     map[string]int{"count": overview.ChangedFiles, "additions": overview.Additions, "deletions": overview.Deletions},
		"autoMerge": metadata.queued || overview.AutoMergeRequest != nil, "autoMergeAllowed": metadata.autoAllowed,
		"queued": metadata.queued, "canWrite": target.host == defaultPRHost,
	}, nil
}

func samePRHeads(overview prOverview, heads prHeads) bool {
	return platform.IsGitObjectID(overview.HeadRefOid) && platform.IsGitObjectID(overview.BaseRefOid) &&
		strings.EqualFold(overview.HeadRefOid, heads.Head.SHA) && strings.EqualFold(overview.BaseRefOid, heads.Base.SHA)
}

func prCheckBucket(state string) string {
	switch state {
	case "SUCCESS":
		return "pass"
	case "NEUTRAL", "SKIPPED":
		return "skipping"
	case "CANCELLED":
		return "cancel"
	case "FAILURE", "ERROR", "TIMED_OUT", "ACTION_REQUIRED", "STALE", "STARTUP_FAILURE":
		return "fail"
	default:
		return "pending"
	}
}

func nilIfEmpty(text string) any {
	if text == "" {
		return nil
	}
	return text
}

func (a *PRAPI) write(w http.ResponseWriter, ctx context.Context, session *repositorySession, repo *platform.Repository, target prTarget, action string, input prInput) {
	if target.host != defaultPRHost {
		apiError(w, 409, "PR_HOST")
		return
	}
	unlock, err := a.writes.Lock(ctx, target.key())
	if err != nil {
		writePRError(w, err, false)
		return
	}
	defer unlock()
	live, err := a.sessions.read(ctx, input.ID)
	if err != nil || live.CWD != session.CWD {
		apiError(w, 409, "PR_TARGET_CHANGED")
		return
	}
	current, err := a.sessions.open(ctx, live.CWD)
	if err != nil || !repo.SameWorktree(current) {
		apiError(w, 409, "PR_TARGET_CHANGED")
		return
	}
	// Under the target lock, reject a binding that changed while queued.
	confirmed, err := boundPR(live, target, input.Number)
	if err != nil || (confirmed.number == 0 && len(session.PRs) != 0) ||
		(confirmed.number != 0 && confirmed.key() != target.key()) {
		apiError(w, 409, "PR_TARGET_CHANGED")
		return
	}
	overview, err := readPROverview(ctx, current, target)
	if err != nil {
		writePRError(w, err, false)
		return
	}
	if input.HeadSHA != nil && !strings.EqualFold(*input.HeadSHA, overview.HeadRefOid) {
		apiError(w, 409, "HEAD_MOVED")
		return
	}
	args, err := prWriteArgs(ctx, current, target, overview, action, input)
	if err != nil {
		writePRError(w, err, false)
		return
	}
	// The network reads can outlast a Desktop binding or folder change.
	if !a.confirmWriteTarget(ctx, input, session, current, target) {
		apiError(w, 409, "PR_TARGET_CHANGED")
		return
	}
	// Ready and review mutations do not expose a compare-and-set SHA in
	// gh. Recheck after the other preflight reads, just before submission.
	if input.HeadSHA != nil && (action == "ready" || action == "reply" || action == "resolve") {
		latest, err := readPROverview(ctx, current, target)
		if err != nil {
			writePRError(w, err, false)
			return
		}
		if !strings.EqualFold(*input.HeadSHA, latest.HeadRefOid) {
			apiError(w, 409, "HEAD_MOVED")
			return
		}
	}
	if err := ctx.Err(); err != nil {
		writePRError(w, err, false)
		return
	}
	// Keep the per-target lock through submission and readback even if the
	// client goes away. The independent deadline still bounds the attempt.
	writeCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 24*time.Second)
	defer cancel()
	if _, err := current.Run(writeCtx, "gh", args...); err != nil {
		writePRError(w, err, true)
		return
	}
	queued := false
	if action == "merge" || (action == "automerge" && *input.On) {
		latest, err := readPROverview(writeCtx, current, target)
		if err != nil {
			apiError(w, 503, "PR_WRITE_UNCONFIRMED")
			return
		}
		if strings.EqualFold(latest.State, "open") {
			metadata, err := readPRMetadata(writeCtx, current, target, latest)
			if err != nil || (!metadata.queued && latest.AutoMergeRequest == nil) {
				apiError(w, 503, "PR_WRITE_UNCONFIRMED")
				return
			}
			queued = metadata.queued
		} else if !strings.EqualFold(latest.State, "merged") {
			apiError(w, 503, "PR_WRITE_UNCONFIRMED")
			return
		}
	}
	repositoryOK(w, map[string]any{"queued": queued})
}

func (a *PRAPI) confirmWriteTarget(ctx context.Context, input prInput, session *repositorySession, repo *platform.Repository, target prTarget) bool {
	live, err := a.sessions.read(ctx, input.ID)
	if err != nil || live.CWD != session.CWD {
		return false
	}
	current, err := a.sessions.open(ctx, live.CWD)
	if err != nil || !repo.SameWorktree(current) {
		return false
	}
	confirmed, err := boundPR(live, target, input.Number)
	if err == nil && confirmed.number == 0 && len(session.PRs) == 0 {
		confirmed, err = discoveredPR(ctx, current, target, input.Number)
	}
	return err == nil && confirmed.key() == target.key()
}

func prWriteArgs(ctx context.Context, repo *platform.Repository, target prTarget, overview prOverview, action string, input prInput) ([]string, error) {
	number := strconv.Itoa(target.number)
	targetArgs := []string{number, "--repo", target.repository()}
	switch action {
	case "ready":
		args := append([]string{"pr", "ready"}, targetArgs...)
		if !*input.Ready {
			args = append(args, "--undo")
		}
		return args, nil
	case "merge", "automerge":
		args := append([]string{"pr", "merge"}, targetArgs...)
		switch {
		case action == "merge":
			args = append(args, "--"+input.Method)
		case *input.On:
			args = append(args, "--auto", "--squash")
		default:
			return append(args, "--disable-auto"), nil
		}
		if input.HeadSHA != nil {
			args = append(args, "--match-head-commit", strings.ToLower(*input.HeadSHA))
		}
		return args, nil
	case "reply", "resolve":
		metadata, err := readPRMetadata(ctx, repo, target, overview)
		if err != nil {
			return nil, err
		}
		thread, found := metadata.threads[input.CommentID]
		if !found {
			return nil, errPRTargetChanged
		}
		if action == "reply" {
			endpoint := fmt.Sprintf("%s/comments/%d/replies", target.endpoint(), input.CommentID)
			return []string{"api", "--hostname", target.host, "--method", "POST", endpoint, "-f", "body=" + input.Body}, nil
		}
		if thread.ID == "" {
			return nil, errPRTargetChanged
		}
		return []string{"api", "graphql", "--hostname", target.host, "-f",
			"query=mutation($thread:ID!){ resolveReviewThread(input:{threadId:$thread}){ thread{ id isResolved } } }",
			"-f", "thread=" + thread.ID}, nil
	}
	return nil, errors.New("unsupported PR write")
}

func ghJSON(ctx context.Context, repo *platform.Repository, out any, args ...string) error {
	raw, err := repo.Run(ctx, "gh", args...)
	if err != nil {
		return err
	}
	return json.Unmarshal(raw, out)
}

func writePRSessionError(w http.ResponseWriter, err error, reading, unselected bool) {
	switch {
	case errors.Is(err, errRepositorySession):
		apiError(w, 404, "NO_SUCH_SESSION")
	case errors.Is(err, errRepositoryRemote), errors.Is(err, platform.ErrNoRepository):
		if reading && unselected {
			repositoryOK(w, map[string]any{"number": nil})
		} else {
			apiError(w, 409, "PR_TARGET_CHANGED")
		}
	case errors.Is(err, platform.ErrRepositoryUntrusted), errors.Is(err, platform.ErrOutsideRoot), errors.Is(err, errRepositoryFolder):
		apiError(w, 403, "CHG_UNTRUSTED")
	case repositoryDesktopFailure(err):
		discoveryDesktopError(w, err)
	default:
		writePRError(w, err, false)
	}
}

func writePRError(w http.ResponseWriter, err error, writing bool) {
	message := strings.ToLower(err.Error())
	switch {
	case errors.Is(err, errPRTargetChanged), errors.Is(err, platform.ErrRepositoryChanged):
		apiError(w, 409, "PR_TARGET_CHANGED")
	case errors.Is(err, errPRHost):
		apiError(w, 409, "PR_HOST")
	case errors.Is(err, errPRRefresh):
		apiError(w, 409, "PR_REFRESH_NEEDED")
	case strings.Contains(message, "head sha") && (strings.Contains(message, "match") || strings.Contains(message, "modified")),
		strings.Contains(message, "head branch was modified"), strings.Contains(message, "head commit changed"):
		apiError(w, 409, "HEAD_MOVED")
	case strings.Contains(message, "rate limit"), strings.Contains(message, "http 429"):
		apiError(w, 429, "PR_RATE_LIMIT")
	case errors.Is(err, exec.ErrNotFound), platform.RepositoryExitCode(err, 4), strings.Contains(message, "gh auth login"),
		strings.Contains(message, "http 401"), strings.Contains(message, "bad credentials"):
		apiError(w, 409, "PR_AUTH")
	case writing && (errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) ||
		errors.Is(err, platform.ErrRepositoryOutput) || strings.Contains(message, "connection") ||
		strings.Contains(message, "timeout") || strings.Contains(message, "unexpected eof")):
		apiError(w, 503, "PR_WRITE_UNCONFIRMED")
	case writing:
		apiError(w, 409, "PR_WRITE_FAILED")
	default:
		apiError(w, 502, "PR_READ_FAILED")
	}
}
