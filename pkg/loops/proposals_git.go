package loops

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
)

// Git plumbing for proposals loops. Every operation targets refs and worktrees
// owned by the loop; the user's own checkout is never modified.

const atlasGitName = "TmuxAtlas"
const atlasGitEmail = "tmuxatlas@localhost"

var errMergeConflict = errors.New("conflit de fusion")

// repoLocks serialize the operations that touch a repository's shared
// state (worktrees, branches, the integration ref) when several agents of
// one or more loops work on the same project at once. Work inside a
// worktree (edits, commits on its own branch) needs no lock.
var repoLocks sync.Map

func lockRepo(dir string) func() {
	key := canonicalDir(dir)
	value, _ := repoLocks.LoadOrStore(key, &sync.Mutex{})
	mu := value.(*sync.Mutex)
	mu.Lock()
	return mu.Unlock
}

func gitCmd(dir string, args ...string) *exec.Cmd {
	cmd := exec.Command("git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(), "GIT_TERMINAL_PROMPT=0", "GIT_EDITOR=true", "GIT_MERGE_AUTOEDIT=no")
	return cmd
}

// gitOut runs git and returns trimmed stdout, or an error carrying stderr.
func gitOut(dir string, args ...string) (string, error) {
	cmd := gitCmd(dir, args...)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	if err != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = err.Error()
		}
		return strings.TrimSpace(string(out)), fmt.Errorf("git %s: %s", args[0], msg)
	}
	return strings.TrimSpace(string(out)), nil
}

// identityArgs makes Atlas commits work on repositories without a configured
// identity, while keeping the user's identity when there is one.
func identityArgs(dir string) []string {
	if email, err := gitOut(dir, "config", "user.email"); err == nil && email != "" {
		return nil
	}
	return []string{"-c", "user.name=" + atlasGitName, "-c", "user.email=" + atlasGitEmail}
}

func identityEnv(dir string) []string {
	if email, err := gitOut(dir, "config", "user.email"); err == nil && email != "" {
		return nil
	}
	return []string{
		"GIT_AUTHOR_NAME=" + atlasGitName, "GIT_AUTHOR_EMAIL=" + atlasGitEmail,
		"GIT_COMMITTER_NAME=" + atlasGitName, "GIT_COMMITTER_EMAIL=" + atlasGitEmail,
	}
}

func branchExists(dir, branch string) bool {
	_, err := gitOut(dir, "rev-parse", "--verify", "--quiet", "refs/heads/"+branch)
	return err == nil
}

func slugify(s string, max int) string {
	slug := strings.Trim(slugUnsafe.ReplaceAllString(strings.ToLower(asciiFold(s)), "-"), "-")
	for strings.Contains(slug, "--") {
		slug = strings.ReplaceAll(slug, "--", "-")
	}
	if len(slug) > max {
		slug = strings.Trim(slug[:max], "-")
	}
	return slug
}

var foldReplacer = strings.NewReplacer(
	"à", "a", "â", "a", "ä", "a", "á", "a", "ç", "c", "é", "e", "è", "e", "ê", "e", "ë", "e",
	"î", "i", "ï", "i", "í", "i", "ô", "o", "ö", "o", "ó", "o", "ù", "u", "û", "u", "ü", "u", "ú", "u",
	"ÿ", "y", "œ", "oe", "æ", "ae", "’", "-", "'", "-",
)

func asciiFold(s string) string { return foldReplacer.Replace(strings.ToLower(s)) }

// integrationBranchName is atlas/<project>-<id>/acceptees. Proposal branches
// live next to it (atlas/<project>-<id>/p12-…), so no ref is a prefix of another.
func integrationBranchName(projectDir, loopID string) string {
	return "atlas/" + loopBranchSlug(projectDir, loopID) + "/acceptees"
}

func loopBranchSlug(projectDir, loopID string) string {
	slug := slugify(filepath.Base(projectDir), 32)
	if slug == "" {
		slug = "projet"
	}
	short := loopID
	if len(short) > 4 {
		short = short[:4]
	}
	return slug + "-" + short
}

func proposalBranchName(integration string, p *Proposal) string {
	prefix := strings.TrimSuffix(integration, "/acceptees")
	slug := slugify(p.Title, 40)
	if slug == "" {
		slug = "correctif"
	}
	return fmt.Sprintf("%s/p%d-%s", prefix, p.Number, slug)
}

// ensureIntegrationBranch creates the branch from the project's current
// commit when it does not exist yet, and returns the ref it started from.
func ensureIntegrationBranch(projectDir, branch string) (string, error) {
	if _, err := gitOut(projectDir, "rev-parse", "--verify", "--quiet", "HEAD^{commit}"); err != nil {
		return "", fmt.Errorf("%w: le projet n’a encore aucun commit, fais un premier commit avant de lancer la boucle", ErrInvalid)
	}
	base, _ := gitOut(projectDir, "rev-parse", "--abbrev-ref", "HEAD")
	if base == "" || base == "HEAD" {
		base, _ = gitOut(projectDir, "rev-parse", "HEAD")
	}
	unlock := lockRepo(projectDir)
	defer unlock()
	if branchExists(projectDir, branch) {
		return base, nil
	}
	if _, err := gitOut(projectDir, "branch", branch, "HEAD"); err != nil {
		return "", fmt.Errorf("création de la branche %s : %w", branch, err)
	}
	return base, nil
}

func isWorktreeDir(path string) bool {
	info, err := os.Stat(filepath.Join(path, ".git"))
	return err == nil && !info.IsDir()
}

// addWorktree attaches path to ref; detach keeps the branch free for updates.
func addWorktree(projectDir, path string, args ...string) error {
	unlock := lockRepo(projectDir)
	defer unlock()
	_, _ = gitOut(projectDir, "worktree", "prune")
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	if _, err := os.Stat(path); err == nil && !isWorktreeDir(path) {
		_ = os.RemoveAll(path)
	}
	_, err := gitOut(projectDir, append([]string{"worktree", "add"}, args...)...)
	return err
}

// resetScout puts the discovery worktree back on the integration branch tip,
// without any local change. Ignored files (installed dependencies) are kept.
func resetScout(projectDir, path, integration string) error {
	if !isWorktreeDir(path) {
		if err := addWorktree(projectDir, path, "--detach", path, integration); err != nil {
			return fmt.Errorf("préparation du dossier d’exploration : %w", err)
		}
		return nil
	}
	if _, err := gitOut(path, "checkout", "--detach", "--force", "-q", integration); err != nil {
		return fmt.Errorf("remise à zéro du dossier d’exploration : %w", err)
	}
	_, err := gitOut(path, "clean", "-fdq")
	return err
}

// ensureProposalWorktree returns the commit the branch started from when it
// had to create it.
func ensureProposalWorktree(projectDir, path, branch, integration string) (string, error) {
	if isWorktreeDir(path) {
		return "", nil
	}
	if branchExists(projectDir, branch) {
		if err := addWorktree(projectDir, path, path, branch); err != nil {
			return "", fmt.Errorf("ouverture de la branche %s : %w", branch, err)
		}
		return "", nil
	}
	base, err := gitOut(projectDir, "rev-parse", "refs/heads/"+integration)
	if err != nil {
		return "", fmt.Errorf("branche %s introuvable : %w", integration, err)
	}
	if err := addWorktree(projectDir, path, "-b", branch, path, base); err != nil {
		return "", fmt.Errorf("création de la branche %s : %w", branch, err)
	}
	return base, nil
}

// syncWithIntegration merges the integration branch into the proposal so a
// conflicting proposal can be fixed by the next agent. Conflicts stay in the
// worktree; any other failure is returned.
func syncWithIntegration(path, integration string) (bool, error) {
	args := append(identityArgs(path), "merge", "--no-edit", "-q", integration)
	cmd := gitCmd(path, args...)
	out, err := cmd.CombinedOutput()
	if err == nil {
		return false, nil
	}
	if conflicted, _ := gitOut(path, "diff", "--name-only", "--diff-filter=U"); conflicted != "" {
		return true, nil
	}
	return false, fmt.Errorf("fusion de %s : %s", integration, strings.TrimSpace(string(out)))
}

func mergeInProgress(path string) bool {
	gitDir, err := gitOut(path, "rev-parse", "--git-dir")
	if err != nil {
		return false
	}
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(path, gitDir)
	}
	_, err = os.Stat(filepath.Join(gitDir, "MERGE_HEAD"))
	return err == nil
}

// unresolvedConflicts lists files that still contain conflict markers.
func unresolvedConflicts(path string) []string {
	names, _ := gitOut(path, "diff", "--name-only", "--diff-filter=U")
	var out []string
	for _, name := range strings.Split(names, "\n") {
		name = strings.TrimSpace(name)
		if name == "" {
			continue
		}
		data, err := os.ReadFile(filepath.Join(path, name))
		if err != nil {
			continue
		}
		text := string(data)
		if strings.Contains(text, "\n<<<<<<< ") || strings.HasPrefix(text, "<<<<<<< ") || strings.Contains(text, "\n>>>>>>> ") {
			out = append(out, name)
		}
	}
	return out
}

// commitProposal records every change of the worktree in one commit.
func commitProposal(path, message string) (string, error) {
	if _, err := gitOut(path, "add", "-A"); err != nil {
		return "", err
	}
	_, diffErr := gitOut(path, "diff", "--cached", "--quiet")
	if diffErr != nil || mergeInProgress(path) {
		args := append(identityArgs(path), "commit", "--no-verify", "-q", "-m", message)
		if _, err := gitOut(path, args...); err != nil {
			return "", err
		}
	}
	return gitOut(path, "rev-parse", "HEAD")
}

func parseNumstat(out string) []ProposalFile {
	var files []ProposalFile
	for _, line := range strings.Split(out, "\n") {
		parts := strings.SplitN(line, "\t", 3)
		if len(parts) != 3 {
			continue
		}
		add, _ := strconv.Atoi(parts[0]) // "-" for binary files
		del, _ := strconv.Atoi(parts[1])
		files = append(files, ProposalFile{Path: parts[2], Add: add, Del: del})
	}
	return files
}

// proposalFiles lists what the branch changes compared with the integration
// branch, from their common ancestor.
func proposalFiles(dir, integration, rev string) ([]ProposalFile, error) {
	out, err := gitOut(dir, "diff", "--numstat", integration+"..."+rev)
	if err != nil {
		return nil, err
	}
	return parseNumstat(out), nil
}

func boundedDiff(dir string, max int, args ...string) (string, bool, error) {
	cmd := gitCmd(dir, append([]string{"diff", "--no-color", "--no-ext-diff"}, args...)...)
	out, err := cmd.Output()
	if err != nil {
		return "", false, fmt.Errorf("git diff : %w", err)
	}
	if len(out) > max {
		cut := out[:max]
		if i := bytes.LastIndexByte(cut, '\n'); i > 0 {
			cut = cut[:i]
		}
		return string(cut), true, nil
	}
	return string(out), false, nil
}

// checkedOutAt reports the worktree where branch is checked out, if any.
func checkedOutAt(projectDir, branch string) string {
	out, err := gitOut(projectDir, "worktree", "list", "--porcelain")
	if err != nil {
		return ""
	}
	current := ""
	for _, line := range strings.Split(out, "\n") {
		if strings.HasPrefix(line, "worktree ") {
			current = strings.TrimPrefix(line, "worktree ")
		}
		if line == "branch refs/heads/"+branch {
			return current
		}
	}
	return ""
}

// mergeIntoIntegration creates a merge commit of branch into integration
// without any checkout, then moves the integration ref only if nobody moved it
// meanwhile.
func mergeIntoIntegration(projectDir, integration, branch, message string) (string, error) {
	unlock := lockRepo(projectDir)
	defer unlock()
	if where := checkedOutAt(projectDir, integration); where != "" {
		return "", fmt.Errorf("%w: la branche %s est ouverte dans %s ; change de branche dans ce dossier avant d’accepter", ErrConflict, integration, where)
	}
	old, err := gitOut(projectDir, "rev-parse", "refs/heads/"+integration)
	if err != nil {
		return "", fmt.Errorf("branche %s introuvable : %w", integration, err)
	}
	tip, err := gitOut(projectDir, "rev-parse", "refs/heads/"+branch)
	if err != nil {
		return "", fmt.Errorf("branche %s introuvable : %w", branch, err)
	}
	mergeCmd := gitCmd(projectDir, "merge-tree", "--write-tree", "--no-messages", old, tip)
	var mergeErr bytes.Buffer
	mergeCmd.Stderr = &mergeErr
	treeOut, err := mergeCmd.Output()
	if err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
			return "", errMergeConflict
		}
		return "", fmt.Errorf("fusion de %s : %s", branch, strings.TrimSpace(mergeErr.String()))
	}
	tree := strings.SplitN(strings.TrimSpace(string(treeOut)), "\n", 2)[0]
	commitCmd := gitCmd(projectDir, "commit-tree", tree, "-p", old, "-p", tip, "-m", message)
	commitCmd.Env = append(commitCmd.Env, identityEnv(projectDir)...)
	var stderr bytes.Buffer
	commitCmd.Stderr = &stderr
	out, err := commitCmd.Output()
	if err != nil {
		return "", fmt.Errorf("création du commit de fusion : %s", strings.TrimSpace(stderr.String()))
	}
	commit := strings.TrimSpace(string(out))
	if _, err := gitOut(projectDir, "update-ref", "-m", "tmuxatlas: "+message, "refs/heads/"+integration, commit, old); err != nil {
		return "", fmt.Errorf("%w: la branche %s a changé pendant la fusion, réessaie", ErrConflict, integration)
	}
	return commit, nil
}

func removeWorktree(projectDir, path string) {
	if path == "" {
		return
	}
	unlock := lockRepo(projectDir)
	defer unlock()
	_, _ = gitOut(projectDir, "worktree", "remove", "--force", path)
	_ = os.RemoveAll(path)
	_, _ = gitOut(projectDir, "worktree", "prune")
}

func deleteBranch(projectDir, branch string) {
	if branch == "" {
		return
	}
	unlock := lockRepo(projectDir)
	defer unlock()
	_, _ = gitOut(projectDir, "branch", "-D", branch)
}

// discardChanges removes whatever a read-only agent left in a worktree.
func discardChanges(path string) {
	if mergeInProgress(path) {
		_, _ = gitOut(path, "merge", "--abort")
	}
	_, _ = gitOut(path, "reset", "--hard", "-q", "HEAD")
	_, _ = gitOut(path, "clean", "-fdq")
}
