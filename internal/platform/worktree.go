package platform

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type Worktree struct {
	Path, Branch string
	repo         *Repository
	tip          string
}

// CreateWorktree checks out a local branch tip or the current HEAD on a new
// branch in the repository's .claude/worktrees directory.
func (r *Repository) CreateWorktree(ctx context.Context, name, sourceBranch string) (*Worktree, error) {
	if name == "" || !filepath.IsLocal(name) || filepath.Base(name) != name || strings.HasPrefix(name, "-") {
		return nil, errors.New("invalid worktree name")
	}
	ref := "refs/heads/" + name
	if _, err := r.Run(ctx, "git", "check-ref-format", ref); err != nil {
		return nil, err
	}
	if _, err := r.git(ctx, nil, "show-ref", "--verify", "--quiet", ref); !RepositoryExitCode(err, 1) {
		return nil, fmt.Errorf("worktree branch %q is unavailable", name)
	}
	source := "HEAD"
	if sourceBranch != "" {
		source = "refs/heads/" + sourceBranch
		if _, err := r.Run(ctx, "git", "check-ref-format", source); err != nil {
			return nil, err
		}
	}
	out, err := r.Run(ctx, "git", "rev-parse", "--verify", "--end-of-options", source+"^{commit}")
	if err != nil {
		return nil, err
	}
	tip := strings.TrimSpace(string(out))
	if !IsGitObjectID(tip) {
		return nil, errors.New("invalid worktree commit")
	}

	root := r.root
	for _, part := range []string{".claude", "worktrees"} {
		root = filepath.Join(root, part)
		if err := os.Mkdir(root, 0o700); err != nil && !errors.Is(err, os.ErrExist) {
			return nil, err
		}
		if info, err := os.Lstat(root); err != nil || !info.IsDir() {
			return nil, ErrOutsideRoot
		}
	}
	if err := r.excludeWorktreeDirectory(ctx); err != nil {
		return nil, fmt.Errorf("ignore Claude worktrees: %w", err)
	}
	w := &Worktree{Path: filepath.Join(root, name), Branch: name, repo: r, tip: tip}
	if err := os.Mkdir(w.Path, 0o700); err != nil {
		return nil, err
	}
	// Register the worktree and check out its files before creating the branch.
	// This keeps checkout failures from leaving a branch behind.
	if _, err := r.Run(ctx, "git", "worktree", "add", "--detach", "--", w.Path, tip); err != nil {
		return nil, errors.Join(err, w.remove(ctx))
	}
	// Require an absent ref so a concurrent branch of the same name cannot be overwritten.
	zero := strings.Repeat("0", len(tip))
	if _, err := r.git(ctx, nil, "update-ref", ref, tip, zero); err != nil {
		if errors.Is(err, context.Canceled) || errors.Is(err, context.DeadlineExceeded) {
			// Git may have committed the new ref before cancellation reached it.
			return nil, errors.Join(err, w.Remove(ctx))
		}
		return nil, errors.Join(err, w.remove(ctx))
	}
	worktree, err := openRepository(ctx, r.system, w.Path, r.outsideHome, nil)
	if err == nil {
		_, err = worktree.Run(ctx, "git", "symbolic-ref", "HEAD", ref)
	}
	if err != nil {
		return nil, errors.Join(err, w.Remove(ctx))
	}
	return w, nil
}

const claudeWorktreeExclude = "/.claude/worktrees/"

var worktreeExcludeLocks RepositoryWriteLocks

func (r *Repository) excludeWorktreeDirectory(ctx context.Context) error {
	unlock, err := worktreeExcludeLocks.Lock(ctx, r.common)
	if err != nil {
		return err
	}
	defer unlock()
	path := filepath.Join(r.root, claudeWorktreeExclude) + string(filepath.Separator)
	_, err = r.Run(ctx, "git", "check-ignore", "--quiet", "--no-index", "--", path)
	if err == nil || !RepositoryExitCode(err, 1) {
		return err
	}

	common, err := os.OpenRoot(r.common)
	if err != nil {
		return err
	}
	defer common.Close()
	if err := common.Mkdir("info", 0o755); err != nil && !errors.Is(err, os.ErrExist) {
		return err
	}
	if info, err := common.Lstat("info"); err != nil || !info.IsDir() {
		return ErrOutsideRoot
	}
	file, err := common.OpenFile("info/exclude", os.O_RDWR|os.O_APPEND|os.O_CREATE|OpenNoFollowFlags, 0o666)
	if err != nil {
		return err
	}
	defer file.Close()
	actual, err := FilePath(file)
	if err != nil || !samePath(actual, filepath.Join(r.common, "info", "exclude")) {
		return ErrOutsideRoot
	}
	info, err := file.Stat()
	if err != nil {
		return err
	}
	if !info.Mode().IsRegular() || !SingleLink(file, info) {
		return ErrOutsideRoot
	}
	rule := claudeWorktreeExclude + "\n"
	if info.Size() > 0 {
		var last [1]byte
		if _, err := file.ReadAt(last[:], info.Size()-1); err != nil {
			return err
		}
		if last[0] != '\n' {
			rule = "\n" + rule
		}
	}
	_, err = file.WriteString(rule)
	return err
}

// Remove rolls back a worktree whose first session could not be started.
func (w *Worktree) Remove(ctx context.Context) error {
	removeErr := w.remove(ctx)
	_, branchErr := w.repo.git(context.WithoutCancel(ctx), nil, "update-ref", "-d", "refs/heads/"+w.Branch, w.tip)
	return errors.Join(removeErr, branchErr)
}

func (w *Worktree) remove(ctx context.Context) error {
	ctx = context.WithoutCancel(ctx)
	if _, err := w.repo.Run(ctx, "git", "worktree", "remove", "--force", "--", w.Path); err == nil {
		return nil
	} else {
		// Git normally cleans up failed adds itself. Check for a registration
		// before removing the directory reserved by CreateWorktree.
		out, listErr := w.repo.Run(ctx, "git", "worktree", "list", "--porcelain", "-z")
		if listErr != nil || strings.Contains("\x00"+string(out), "\x00worktree "+w.Path+"\x00") {
			return errors.Join(err, listErr)
		}
	}
	return os.RemoveAll(w.Path)
}
