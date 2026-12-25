package platform

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"
)

var (
	ErrRepositoryUntrusted = errors.New("Claude project trust unavailable")
	ErrNoRepository        = errors.New("no local Git working tree")
	ErrRepositoryChanged   = errors.New("Git working tree changed")
	ErrRepositoryOutput    = errors.New("repository command output exceeded limit")
)

const repositoryOutputLimit = 8 << 20

// Repository is a checked Git working tree and its original session directory.
type Repository struct {
	system                                 Platform
	outsideHome                            bool
	cwd, root, gitDir, common              string
	cwdInfo, rootInfo, gitInfo, commonInfo os.FileInfo
}

// RepositoryFolder resolves a session directory strictly below the user's home.
func RepositoryFolder(cwd string) (string, error) {
	home, err := filepath.EvalSymlinks(HomeDir())
	if err != nil || !filepath.IsAbs(cwd) {
		return "", ErrOutsideRoot
	}
	return repositoryFolder(cwd, home)
}

// CLIRepositoryFolder resolves an absolute directory below the filesystem root.
func CLIRepositoryFolder(cwd string) (string, error) {
	if !filepath.IsAbs(cwd) {
		return "", ErrOutsideRoot
	}
	return repositoryFolder(cwd, volumeRoot(cwd))
}

// volumeRoot returns the filesystem root of an absolute path: "/" on Unix and
// the drive root such as `C:\` on Windows.
func volumeRoot(path string) string {
	root := string(filepath.Separator)
	if volume := filepath.VolumeName(path); volume != "" {
		root = volume + root
	}
	return root
}

func repositoryFolder(cwd, boundary string) (string, error) {
	rel, err := filepath.Rel(boundary, filepath.Clean(cwd))
	if err != nil || rel == "." || !filepath.IsLocal(rel) {
		return "", ErrOutsideRoot
	}
	dir, _, real, err := OpenWithinPaths(boundary, rel)
	if err != nil {
		return "", err
	}
	defer dir.Close()
	if info, err := dir.Stat(); err != nil || !info.IsDir() || real == boundary {
		return "", ErrOutsideRoot
	}
	return real, nil
}

// inspectRepository finds the nearest .git without consulting Git config or the environment.
func inspectRepository(cwd string, outsideHome bool) (*Repository, error) {
	folder := RepositoryFolder
	if outsideHome {
		folder = CLIRepositoryFolder
	}
	dir, err := folder(cwd)
	if err != nil {
		return nil, err
	}
	boundary := volumeRoot(dir)
	if !outsideHome {
		boundary, err = filepath.EvalSymlinks(HomeDir())
		if err != nil {
			return nil, err
		}
	}
	for root := dir; root != boundary && root != filepath.Dir(root); root = filepath.Dir(root) {
		marker := filepath.Join(root, ".git")
		entry, err := os.Lstat(marker)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		r := &Repository{cwd: dir, root: root, gitDir: marker, common: marker, outsideHome: outsideHome}
		switch {
		case entry.IsDir():
			if _, err := os.Lstat(filepath.Join(marker, "commondir")); !errors.Is(err, os.ErrNotExist) {
				return nil, ErrOutsideRoot
			}
		case entry.Mode().IsRegular():
			if err := r.linkedMetadata(marker, folder); err != nil {
				return nil, err
			}
		default:
			return nil, ErrOutsideRoot
		}
		if err := r.checkMetadata(); err != nil {
			return nil, err
		}
		if err := r.statIdentity(); err != nil {
			return nil, err
		}
		return r, nil
	}
	if _, err := os.Lstat(filepath.Join(boundary, ".git")); !errors.Is(err, os.ErrNotExist) {
		return nil, ErrOutsideRoot
	}
	return nil, ErrNoRepository
}

// MainWorktree finds the main directory for a linked worktree using local Git
// metadata. It does not run Git or consult repository configuration.
func MainWorktree(cwd string) string {
	repo, err := inspectRepository(cwd, false)
	if err != nil || repo.gitDir == repo.common {
		return ""
	}
	return filepath.Dir(repo.common)
}

func (r *Repository) linkedMetadata(marker string, folder func(string) (string, error)) error {
	data, err := readRepositoryFile(marker, 4096)
	pointer, ok := strings.CutPrefix(strings.TrimSpace(string(data)), "gitdir: ")
	if err != nil || !ok || pointer == "" {
		return ErrOutsideRoot
	}
	gitDir := resolveGitPath(r.root, pointer)
	worktrees := filepath.Dir(gitDir)
	common := filepath.Dir(worktrees)
	if filepath.Base(worktrees) != "worktrees" || filepath.Base(common) != ".git" {
		return ErrOutsideRoot
	}
	main, err := folder(filepath.Dir(common))
	if err != nil || !samePath(filepath.Join(main, ".git"), common) {
		return ErrOutsideRoot
	}
	for _, path := range []string{common, worktrees, gitDir} {
		info, err := os.Lstat(path)
		if err != nil || !info.IsDir() {
			return ErrOutsideRoot
		}
	}
	backlink, backErr := readRepositoryFile(filepath.Join(gitDir, "gitdir"), 4096)
	commonDir, commonErr := readRepositoryFile(filepath.Join(gitDir, "commondir"), 4096)
	if backErr != nil || commonErr != nil ||
		!samePath(resolveGitPath(gitDir, strings.TrimSpace(string(backlink))), marker) ||
		!samePath(resolveGitPath(gitDir, strings.TrimSpace(string(commonDir))), common) {
		return ErrOutsideRoot
	}
	r.gitDir, r.common = gitDir, common
	return nil
}

func resolveGitPath(base, path string) string {
	if !filepath.IsAbs(path) {
		path = filepath.Join(base, path)
	}
	return filepath.Clean(path)
}

func (r *Repository) checkMetadata() error {
	for _, group := range []struct {
		dir   string
		paths []string
	}{
		{r.gitDir, []string{"HEAD", "index", "config.worktree", "logs", "logs/HEAD"}},
		{r.common, []string{"config", "refs", "refs/heads", "refs/remotes", "packed-refs", "objects", "objects/info", "objects/pack", "reftable", "worktrees"}},
	} {
		for _, name := range group.paths {
			info, err := os.Lstat(filepath.Join(group.dir, name))
			if errors.Is(err, os.ErrNotExist) {
				continue
			}
			if err != nil {
				return err
			}
			if info.Mode()&os.ModeSymlink != 0 {
				return ErrOutsideRoot
			}
		}
	}
	for _, name := range []string{"objects/info/alternates", "objects/info/http-alternates"} {
		if _, err := os.Lstat(filepath.Join(r.common, name)); !errors.Is(err, os.ErrNotExist) {
			return ErrOutsideRoot
		}
	}
	return nil
}

func (r *Repository) statIdentity() error {
	var err error
	r.cwdInfo, err = os.Stat(r.cwd)
	if err != nil {
		return err
	}
	r.rootInfo, err = os.Stat(r.root)
	if err != nil {
		return err
	}
	r.gitInfo, err = os.Stat(r.gitDir)
	if err != nil {
		return err
	}
	r.commonInfo, err = os.Stat(r.common)
	return err
}

// OpenRepository validates the filesystem scope and verifies Git agrees about it.
func OpenRepository(ctx context.Context, p Platform, cwd string) (*Repository, error) {
	return openRepository(ctx, p, cwd, false, nil)
}

// OpenTrustedRepository verifies the Claude trust record before starting Git.
func OpenTrustedRepository(ctx context.Context, p Platform, cwd, configDir string) (*Repository, error) {
	return openRepository(ctx, p, cwd, false, func(r *Repository) bool { return r.trusted(configDir) })
}

// OpenCLIRepository opens a repository for an explicitly selected CLI start directory.
func OpenCLIRepository(ctx context.Context, p Platform, cwd string) (*Repository, error) {
	return openRepository(ctx, p, cwd, true, nil)
}

// OpenTrustedCLIRepository requires a known CLI directory or a Claude trust
// record before starting Git. sessionTrusted receives the inspected directory.
func OpenTrustedCLIRepository(ctx context.Context, p Platform, cwd, configDir string, sessionTrusted func(string) bool) (*Repository, error) {
	return openRepository(ctx, p, cwd, true, func(r *Repository) bool {
		return sessionTrusted(r.cwd) || r.trusted(configDir)
	})
}

func openRepository(ctx context.Context, p Platform, cwd string, outsideHome bool, trusted func(*Repository) bool) (*Repository, error) {
	r, err := inspectRepository(cwd, outsideHome)
	if err != nil {
		return nil, err
	}
	if trusted != nil && !trusted(r) {
		return nil, ErrRepositoryUntrusted
	}
	r.system = p
	if err := r.verifyGit(ctx); err != nil {
		return nil, err
	}
	return r, nil
}

func (r *Repository) trusted(configDir string) bool {
	if configDir == "" {
		return false
	}
	data, err := readRepositoryFile(trustFile(configDir), 8<<20)
	return err == nil && projectTrusted(data, r.cwd, r.root)
}

// trustFile is where Claude Code keeps its project trust records: ~/.claude.json, or .claude.json in
// CLAUDE_CONFIG_DIR when that moves the configuration elsewhere.
func trustFile(configDir string) string {
	if filepath.Clean(configDir) == filepath.Clean(Current().ClaudeConfigDir()) {
		return filepath.Join(HomeDir(), ".claude.json")
	}
	return filepath.Join(configDir, ".claude.json")
}

// projectTrusted reports whether Claude Code trusts the folder: it, the repository root, or a folder
// above them was accepted in the trust dialog.
func projectTrusted(data []byte, paths ...string) bool {
	var recorded struct {
		Projects map[string]struct{ HasTrustDialogAccepted bool }
	}
	if json.Unmarshal(data, &recorded) != nil {
		return false
	}
	for _, path := range paths {
		for dir := filepath.Clean(path); dir != "" && filepath.IsAbs(dir); dir = filepath.Dir(dir) {
			if recorded.Projects[dir].HasTrustDialogAccepted {
				return true
			}
			if dir == filepath.Dir(dir) {
				break
			}
		}
	}
	return false
}

func readRepositoryFile(path string, max int64) ([]byte, error) {
	info, err := os.Lstat(path)
	if err != nil {
		return nil, err
	}
	if !info.Mode().IsRegular() || info.Size() > max {
		return nil, ErrOutsideRoot
	}
	file, err := OpenWithin(filepath.Dir(path), filepath.Base(path))
	if err != nil {
		return nil, err
	}
	defer file.Close()
	actual, err := file.Stat()
	if err != nil || !os.SameFile(info, actual) {
		return nil, ErrOutsideRoot
	}
	data, err := io.ReadAll(io.LimitReader(file, max+1))
	if int64(len(data)) > max {
		return nil, ErrRepositoryOutput
	}
	return data, err
}

func (r *Repository) Root() string { return r.root }

func (r *Repository) SameWorktree(other *Repository) bool {
	return other != nil && r.cwd == other.cwd && r.root == other.root &&
		r.gitDir == other.gitDir && r.common == other.common &&
		os.SameFile(r.cwdInfo, other.cwdInfo) && os.SameFile(r.rootInfo, other.rootInfo) &&
		os.SameFile(r.gitInfo, other.gitInfo) && os.SameFile(r.commonInfo, other.commonInfo)
}

// ValidWorktreePath accepts Git's slash-separated names and the host's native
// separators, but rejects traversal and metadata before running any Git command.
func ValidWorktreePath(name string) bool {
	if !validRootName(name) || name == "." || filepath.ToSlash(filepath.Clean(name)) != filepath.ToSlash(name) {
		return false
	}
	for part := range strings.SplitSeq(filepath.ToSlash(name), "/") {
		if samePath(part, ".git") || !Current().ValidName(part) {
			return false
		}
	}
	return true
}

// ReadWorktreeFile reads a bounded, regular path from the checked worktree.
func (r *Repository) ReadWorktreeFile(name string, max int64) ([]byte, error) {
	if !ValidWorktreePath(name) {
		return nil, ErrOutsideRoot
	}
	root, err := os.OpenRoot(r.root)
	if err != nil {
		return nil, err
	}
	defer root.Close()
	file, err := root.OpenFile(name, os.O_RDONLY|OpenNoFollowFlags, 0)
	if err != nil {
		return nil, err
	}
	defer file.Close()
	actual, err := FilePath(file)
	if err != nil || !samePath(actual, filepath.Join(r.root, name)) {
		return nil, ErrOutsideRoot
	}
	info, err := file.Stat()
	if err != nil || !info.Mode().IsRegular() || !SingleLink(file, info) {
		return nil, ErrOutsideRoot
	}
	if info.Size() > max {
		return nil, ErrRepositoryOutput
	}
	data, err := io.ReadAll(io.LimitReader(file, max+1))
	if int64(len(data)) > max {
		return nil, ErrRepositoryOutput
	}
	return data, err
}

// CCDR uses builtin, fixed subcommands. Diff calls disable external diff and
// textconv, checkout disables merge fallback, and filter keys are cleared
// before index/worktree operations. Includes are checked before discovery.
var gitRepoOptions = []string{
	"-c", "core.hooksPath=" + nullDevice, "-c", "core.fsmonitor=false",
	"-c", "core.attributesFile=" + nullDevice, "-c", "core.pager=",
	"-c", "diff.external=", "-c", "diff.relative=false",
	"-c", "submodule.recurse=false", "-c", "protocol.allow=never",
	"-c", "maintenance.auto=false", "-c", "gc.auto=0",
	"-c", "log.showSignature=false", "-c", "gpg.program=" + falseCommand,
	"-c", "gpg.openpgp.program=" + falseCommand,
	"-c", "gpg.ssh.program=" + falseCommand, "-c", "gpg.x509.program=" + falseCommand,
	"-c", "core.sshCommand=" + falseCommand, "-c", "core.askPass=" + falseCommand,
	"-c", "credential.helper=", "-c", "checkout.workers=1",
}

func (r *Repository) git(ctx context.Context, options []string, args ...string) ([]byte, error) {
	return r.command(ctx, "git", r.gitArgs(options, args)...)
}

func (r *Repository) gitArgs(options, args []string) []string {
	argv := append([]string{"-C", r.cwd}, gitRepoOptions...)
	argv = append(argv, options...)
	if args[0] == "log" {
		argv = append(argv, "log", "--no-show-signature")
		args = args[1:]
	}
	return append(argv, args...)
}

func (r *Repository) verifyGit(ctx context.Context) error {
	if err := r.rejectConfigIncludes(ctx); err != nil {
		return err
	}
	// Check each value independently so directory names cannot spoof separators
	// in multi-line output.
	for _, check := range []struct{ arg, want string }{
		{"--show-toplevel", r.root}, {"--absolute-git-dir", r.gitDir}, {"--git-common-dir", r.common},
	} {
		out, err := r.git(ctx, nil, "rev-parse", "--path-format=absolute", check.arg)
		if err != nil {
			return err
		}
		if !samePath(strings.TrimSuffix(strings.TrimSuffix(string(out), "\n"), "\r"), check.want) {
			return ErrOutsideRoot
		}
	}
	return nil
}

// A command-scope include.path override cannot remove a lower-scope include.
// Inspect the local files with discovery and include processing disabled.
func (r *Repository) rejectConfigIncludes(ctx context.Context) error {
	for _, path := range []string{filepath.Join(r.common, "config"), filepath.Join(r.gitDir, "config.worktree")} {
		info, err := os.Lstat(path)
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil || !info.Mode().IsRegular() {
			return ErrOutsideRoot
		}
		args := append([]string{"-C", r.cwd, "--git-dir=" + nullDevice}, gitRepoOptions...)
		args = append(args, "config", "--file", path, "--no-includes", "--name-only", "--get-regexp", "^(include|includeif)\\.")
		_, err = r.command(ctx, "git", args...)
		if !RepositoryExitCode(err, 1) {
			return ErrOutsideRoot
		}
	}
	return nil
}

// Run executes the feature's fixed Git and gh commands inside the session folder.
func (r *Repository) Run(ctx context.Context, tool string, args ...string) ([]byte, error) {
	return r.run(ctx, nil, tool, args...)
}

// WriteGitStatus streams status records to a caller that bounds what it retains.
func (r *Repository) WriteGitStatus(ctx context.Context, output io.Writer, args ...string) error {
	_, err := r.run(ctx, output, "git", append([]string{"status"}, args...)...)
	return err
}

func (r *Repository) run(ctx context.Context, output io.Writer, tool string, args ...string) ([]byte, error) {
	if err := ctx.Err(); err != nil {
		return nil, err
	}
	if len(args) == 0 {
		return nil, errors.New("repository command is empty")
	}
	current, err := inspectRepository(r.cwd, r.outsideHome)
	if err != nil || !r.SameWorktree(current) {
		return nil, ErrRepositoryChanged
	}
	switch tool {
	case "git":
		switch args[0] {
		case "symbolic-ref", "rev-parse", "for-each-ref", "merge-base", "diff", "diff-tree",
			"status", "log", "cat-file", "worktree", "config", "checkout", "check-ref-format", "check-ignore":
		default:
			return nil, errors.New("unsupported repository Git command")
		}
		if err := r.verifyGit(ctx); err != nil {
			return nil, err
		}
		var options []string
		switch args[0] {
		case "diff", "diff-tree", "status", "checkout":
			options, err = r.disableFilters(ctx)
		case "worktree":
			if len(args) > 1 && args[1] == "add" {
				options, err = r.disableFilters(ctx)
			}
		}
		if err != nil {
			return nil, err
		}
		return r.commandIO(ctx, nil, output, "git", r.gitArgs(options, args)...)
	case "gh":
		if args[0] != "pr" && args[0] != "api" {
			return nil, errors.New("unsupported repository gh command")
		}
		if err := r.verifyGit(ctx); err != nil {
			return nil, err
		}
		return r.command(ctx, tool, append([]string{"-C", r.cwd}, args...)...)
	default:
		return nil, errors.New("unsupported repository tool")
	}
}

func (r *Repository) disableFilters(ctx context.Context) ([]string, error) {
	out, err := r.git(ctx, nil, "config", "--null", "--name-only", "--get-regexp", "^filter\\.")
	if err != nil && !RepositoryExitCode(err, 1) {
		return nil, err
	}
	var options []string
	for key := range strings.SplitSeq(string(out), "\x00") {
		if key == "" {
			continue
		}
		if strings.ContainsAny(key, "=\n\r") {
			return nil, ErrOutsideRoot
		}
		options = append(options, "-c", key+"=")
		if strings.HasSuffix(key, ".required") {
			options[len(options)-1] = key + "=false"
		}
	}
	return options, nil
}

func (r *Repository) command(ctx context.Context, tool string, args ...string) ([]byte, error) {
	return r.commandInput(ctx, nil, tool, args...)
}

func (r *Repository) commandInput(ctx context.Context, input io.Reader, tool string, args ...string) ([]byte, error) {
	return r.commandIO(ctx, input, nil, tool, args...)
}

func (r *Repository) commandIO(ctx context.Context, input io.Reader, output io.Writer, tool string, args ...string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(ctx, 8*time.Second)
	defer cancel()
	cmd := r.system.Command(ctx, tool, args...)
	cmd.Dir = r.cwd
	cmd.Env = repositoryEnv(cmd.Environ())
	cmd.Stdin = input
	SetupProcessGroup(cmd)
	killGroup := func() error {
		return KillProcessGroup(cmd)
	}
	cmd.Cancel = killGroup
	cmd.WaitDelay = time.Second
	var stdout, stderr boundedRepositoryOutput
	stdout.limit, stderr.limit = repositoryOutputLimit, 64<<10
	if output == nil {
		output = &stdout
	}
	cmd.Stdout, cmd.Stderr = output, &stderr
	if err := cmd.Start(); err != nil {
		return nil, err
	}
	err := cmd.Wait()
	if errors.Is(err, exec.ErrWaitDelay) || ctx.Err() != nil {
		_ = killGroup()
	}
	switch {
	case ctx.Err() != nil:
		return nil, ctx.Err()
	case stdout.exceeded || stderr.exceeded:
		return nil, ErrRepositoryOutput
	case err != nil:
		return nil, fmt.Errorf("%w: %s", err, strings.TrimSpace(stderr.buffer.String()))
	default:
		return stdout.buffer.Bytes(), nil
	}
}

func repositoryEnv(env []string) []string {
	var clean []string
	for _, variable := range env {
		key, _, _ := strings.Cut(variable, "=")
		if strings.HasPrefix(key, "GIT_") || slices.Contains([]string{
			"GH_REPO", "GH_HOST", "GH_FORCE_TTY", "GH_BROWSER", "GH_DEBUG",
			"GH_ENTERPRISE_TOKEN", "GITHUB_ENTERPRISE_TOKEN",
			"GH_PROMPT_DISABLED", "GH_NO_UPDATE_NOTIFIER", "GH_NO_EXTENSION_UPDATE_NOTIFIER",
			"GH_PAGER", "CLICOLOR_FORCE", "LC_ALL",
		}, key) {
			continue
		}
		clean = append(clean, variable)
	}
	return append(clean,
		"GIT_CONFIG_NOSYSTEM=1", "GIT_CONFIG_GLOBAL=" + nullDevice, "GIT_ATTR_NOSYSTEM=1",
		"GIT_TERMINAL_PROMPT=0", "GIT_OPTIONAL_LOCKS=0", "GIT_NO_LAZY_FETCH=1", "GIT_NO_REPLACE_OBJECTS=1",
		"GIT_ALLOW_PROTOCOL=", "GIT_SSH_COMMAND=" + falseCommand, "GIT_ASKPASS=" + falseCommand, "GH_PROMPT_DISABLED=1", "GH_NO_UPDATE_NOTIFIER=1",
		"GH_NO_EXTENSION_UPDATE_NOTIFIER=1", "GH_PAGER=cat", "LC_ALL=C",
	)
}

// GHConfiguredHost recognizes the top-level host keys written by gh. Reading
// only these keys avoids invoking auth status or retrieving any credentials.
func GHConfiguredHost(host string) bool {
	dir := os.Getenv("GH_CONFIG_DIR")
	if dir == "" {
		dir = os.Getenv("XDG_CONFIG_HOME")
		if dir == "" {
			dir = filepath.Join(HomeDir(), ".config")
		}
		dir = filepath.Join(dir, "gh")
	}
	config, err := readRepositoryFile(filepath.Join(dir, "hosts.yml"), 1<<20)
	if err != nil {
		return false
	}
	for line := range strings.SplitSeq(string(config), "\n") {
		key, value, ok := strings.Cut(strings.TrimSuffix(line, "\r"), ":")
		if ok && strings.EqualFold(key, host) && (strings.TrimSpace(value) == "" || strings.HasPrefix(strings.TrimSpace(value), "#")) {
			return true
		}
	}
	return false
}

var fullGitObjectID = regexp.MustCompile(`^(?:[0-9a-fA-F]{40}|[0-9a-fA-F]{64})$`)

// IsGitObjectID accepts the full object IDs of SHA-1 and SHA-256 repositories.
func IsGitObjectID(value string) bool { return fullGitObjectID.MatchString(value) }

// HasSwitchFilters checks both ends of the checkout. The input is NUL-delimited
// because Git paths can include whitespace, newlines, or leading dashes.
func (r *Repository) HasSwitchFilters(ctx context.Context, tip string) (bool, error) {
	if !IsGitObjectID(tip) {
		return false, errors.New("invalid checkout target object ID")
	}
	tip = strings.ToLower(tip)
	out, err := r.Run(ctx, "git", "diff-tree", "-r", "--no-commit-id", "--name-only", "-z",
		"--no-renames", "--no-ext-diff", "--no-textconv", "--no-relative", "--ignore-submodules=none", "HEAD", tip, "--")
	if err != nil || len(out) == 0 {
		return false, err
	}
	prefix, err := filepath.Rel(r.cwd, r.root)
	if err != nil {
		return false, err
	}
	var input strings.Builder
	for path := range strings.SplitSeq(strings.TrimSuffix(string(out), "\x00"), "\x00") {
		input.WriteString(filepath.Join(prefix, path))
		input.WriteByte(0)
	}
	for _, source := range []string{"", tip} {
		args := append([]string{"-C", r.cwd}, gitRepoOptions...)
		args = append(args, "check-attr", "--all", "-z", "--stdin")
		if source != "" {
			args = append(args, "--source="+source)
		}
		out, err := r.commandInput(ctx, strings.NewReader(input.String()), "git", args...)
		if err != nil {
			return false, err
		}
		if len(out) == 0 {
			continue
		}
		fields := strings.Split(string(out), "\x00")
		if len(fields)%3 != 1 || fields[len(fields)-1] != "" {
			return false, errors.New("invalid Git attribute output")
		}
		for i := 1; i < len(fields); i += 3 {
			// --all omits unspecified attributes, so a driver literally
			// named "unspecified" still appears. Treat explicit -filter
			// conservatively too, since a driver can also be named "unset".
			if fields[i] == "filter" {
				return true, nil
			}
		}
	}
	return false, nil
}

type boundedRepositoryOutput struct {
	buffer   bytes.Buffer
	limit    int
	exceeded bool
}

func (b *boundedRepositoryOutput) Write(p []byte) (int, error) {
	if len(p) > b.limit-b.buffer.Len() {
		b.exceeded = true
		return 0, ErrRepositoryOutput
	}
	return b.buffer.Write(p)
}

// RepositoryExitCode identifies a completed command's exit code.
func RepositoryExitCode(err error, code int) bool {
	var exit *exec.ExitError
	return errors.As(err, &exit) && exit.ExitCode() == code
}

// RepositoryWriteLocks serializes writes to a worktree or PR target.
type RepositoryWriteLocks struct {
	mu    sync.Mutex
	gates map[string]*repositoryWriteGate
}

type repositoryWriteGate struct {
	token chan struct{}
	users int
}

func (l *RepositoryWriteLocks) Lock(ctx context.Context, key string) (func(), error) {
	l.mu.Lock()
	if l.gates == nil {
		l.gates = make(map[string]*repositoryWriteGate)
	}
	gate := l.gates[key]
	if gate == nil {
		gate = &repositoryWriteGate{token: make(chan struct{}, 1)}
		l.gates[key] = gate
	}
	gate.users++
	l.mu.Unlock()
	release := func() {
		l.mu.Lock()
		defer l.mu.Unlock()
		gate.users--
		if gate.users == 0 {
			delete(l.gates, key)
		}
	}
	select {
	case gate.token <- struct{}{}:
		return func() { <-gate.token; release() }, nil
	case <-ctx.Done():
		release()
		return nil, ctx.Err()
	}
}
