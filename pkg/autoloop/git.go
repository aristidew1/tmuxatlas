package autoloop

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

// git runs a git command and returns its trimmed output; the error carries stderr.
func git(dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	err := cmd.Run()
	if err != nil {
		msg := strings.TrimSpace(errb.String())
		if msg == "" {
			msg = strings.TrimSpace(out.String())
		}
		return strings.TrimSpace(out.String()), fmt.Errorf("git %s : %s", strings.Join(args, " "), firstLineOf(msg, err.Error()))
	}
	return strings.TrimSpace(out.String()), nil
}

func firstLineOf(s, fallback string) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return fallback
	}
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		return s[:i]
	}
	return s
}

// commitArgs adds an identity when the repository has none.
func commitArgs(dir string, args ...string) []string {
	if email, _ := git(dir, "config", "user.email"); email != "" {
		return args
	}
	return append([]string{"-c", "user.name=TmuxAtlas", "-c", "user.email=tmuxatlas@localhost"}, args...)
}

func revParse(dir, ref string) (string, error) {
	return git(dir, "rev-parse", "--verify", "--quiet", ref+"^{commit}")
}

func currentBranch(dir string) string {
	b, err := git(dir, "symbolic-ref", "--short", "-q", "HEAD")
	if err != nil {
		return ""
	}
	return b
}

func branchExists(dir, branch string) bool {
	_, err := git(dir, "show-ref", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

// ensureWorkspace creates the agent's folder as a detached worktree of the project.
// The folder never moves: Claude can only resume a session from the folder that
// created it.
func ensureWorkspace(project, ws, ref string) error {
	if _, err := os.Stat(filepath.Join(ws, ".git")); err == nil {
		return nil
	}
	_ = os.RemoveAll(ws)
	_, _ = git(project, "worktree", "prune")
	if err := os.MkdirAll(filepath.Dir(ws), 0o700); err != nil {
		return err
	}
	_, err := git(project, "worktree", "add", "--detach", "--force", ws, ref)
	return err
}

// cleanTo puts the workspace on ref (detached) with no change left. Ignored files
// (node_modules, build caches) stay, so checks do not reinstall everything.
func cleanTo(ws, ref string) error {
	_, _ = git(ws, "merge", "--abort")
	if _, err := git(ws, "checkout", "--detach", "--force", ref); err != nil {
		return err
	}
	if _, err := git(ws, "reset", "--hard", "-q"); err != nil {
		return err
	}
	_, err := git(ws, "clean", "-fdq")
	return err
}

// checkoutTask puts the task's branch in the workspace, created from base when new.
func checkoutTask(ws, branch, base string) error {
	_, _ = git(ws, "merge", "--abort")
	if branchExists(ws, branch) {
		if _, err := git(ws, "checkout", "--force", branch); err != nil {
			return err
		}
	} else if _, err := git(ws, "checkout", "--force", "-B", branch, base); err != nil {
		return err
	}
	_, err := git(ws, "clean", "-fdq")
	return err
}

// syncWithBase merges the base into the task branch. Conflicts stay in the files for
// the coder to resolve; the merge is concluded by the next commitAll.
func syncWithBase(ws, base string) (conflict bool, err error) {
	_, err = git(ws, commitArgs(ws, "merge", "--no-edit", "--no-ff", base)...)
	if err == nil {
		return false, nil
	}
	if out, _ := git(ws, "diff", "--name-only", "--diff-filter=U"); out != "" {
		return true, nil
	}
	return false, err
}

// commitAll commits every change of the workspace (and concludes a pending merge).
func commitAll(ws, message string) (bool, error) {
	if _, err := git(ws, "add", "-A"); err != nil {
		return false, err
	}
	merging := mergeInProgress(ws)
	if _, err := git(ws, "diff", "--cached", "--quiet"); err == nil && !merging {
		return false, nil
	}
	if out, _ := git(ws, "diff", "--cached", "--name-only", "--diff-filter=U"); out != "" {
		return false, fmt.Errorf("conflits non résolus : %s", strings.ReplaceAll(out, "\n", ", "))
	}
	if _, err := git(ws, commitArgs(ws, "commit", "-q", "--no-verify", "-m", message)...); err != nil {
		return false, err
	}
	return true, nil
}

// hasChanges reports whether the branch carries commits that base lacks.
func hasChanges(dir, base, branch string) bool {
	n, err := git(dir, "rev-list", "--count", base+".."+branch)
	if err != nil {
		return false
	}
	count, _ := strconv.Atoi(n)
	return count > 0
}

// diffOf returns the stat and the patch of the branch against base (from their merge
// base), the patch bounded to max bytes.
func diffOf(dir, base, branch string, max int) (stat, patch string, truncated bool) {
	stat, _ = git(dir, "diff", "--stat=100", base+"..."+branch)
	patch, _ = git(dir, "diff", "--no-color", "-U3", base+"..."+branch)
	if len(patch) > max {
		return stat, patch[:max], true
	}
	return stat, patch, false
}

// shortStat returns "3 fichiers, +40 −7".
func shortStat(dir, base, branch string) string {
	out, err := git(dir, "diff", "--shortstat", base+"..."+branch)
	if err != nil || out == "" {
		return ""
	}
	return out
}

// worktreeOf returns the folder where branch is checked out, or "".
func worktreeOf(project, branch string) string {
	out, err := git(project, "worktree", "list", "--porcelain")
	if err != nil {
		return ""
	}
	path := ""
	sc := bufio.NewScanner(strings.NewReader(out))
	for sc.Scan() {
		line := sc.Text()
		switch {
		case strings.HasPrefix(line, "worktree "):
			path = strings.TrimPrefix(line, "worktree ")
		case line == "branch refs/heads/"+branch:
			return path
		}
	}
	return ""
}

// ErrMergeConflict means the task does not merge cleanly into the base any more.
var ErrMergeConflict = errors.New("conflit avec la branche de base")

// mergeTree simulates the merge of branch into base. It returns the merged tree, or
// conflict = true (git merge-tree exits with 1 on conflicts).
func mergeTree(project, base, branch string) (tree string, conflict bool, err error) {
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", "-C", project, "merge-tree", "--write-tree", "--no-messages", base, branch)
	cmd.Env = append(os.Environ(), "LC_ALL=C")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	runErr := cmd.Run()
	var exitErr *exec.ExitError
	if errors.As(runErr, &exitErr) && exitErr.ExitCode() == 1 {
		return "", true, nil
	}
	if runErr != nil {
		return "", false, fmt.Errorf("fusion simulée impossible : %s", firstLineOf(errb.String(), runErr.Error()))
	}
	fields := strings.Fields(out.String())
	if len(fields) == 0 {
		return "", false, fmt.Errorf("fusion simulée illisible")
	}
	return fields[0], false, nil
}

// mergeInProgress reports whether git left a merge to conclude in dir.
func mergeInProgress(dir string) bool {
	path, err := git(dir, "rev-parse", "--git-path", "MERGE_HEAD")
	if err != nil {
		return false
	}
	if !filepath.IsAbs(path) {
		path = filepath.Join(dir, path)
	}
	_, err = os.Stat(path)
	return err == nil
}

// publishCandidate advances a target to the exact tested commit.
// For a checked-out branch Git preserves unrelated local edits and rejects overlap.
func publishCandidate(project, base, old, next string) error {
	if next == old {
		return nil
	}
	if dir := worktreeOf(project, base); dir != "" {
		if actual, _ := revParse(dir, "HEAD"); actual != old || currentBranch(dir) != base || mergeInProgress(dir) {
			return fmt.Errorf("le dossier cible a changé")
		}
		if _, err := git(dir, "merge", "--ff-only", next); err != nil {
			return fmt.Errorf("Git refuse la fusion dans %s, vérifie les modifications en cours : %w", dir, err)
		}
		return nil
	}
	_, err := git(project, "update-ref", "refs/heads/"+base, next, old)
	return err
}

func deleteBranch(project, branch string) { _, _ = git(project, "branch", "-D", branch) }

func removeWorkspace(project, ws string) {
	_, _ = git(project, "worktree", "remove", "--force", ws)
	_ = os.RemoveAll(ws)
	_, _ = git(project, "worktree", "prune")
}
