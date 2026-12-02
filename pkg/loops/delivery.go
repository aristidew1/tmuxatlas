package loops

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"os/exec"
	"path/filepath"
	"strings"
	"time"
)

// Delivery merges the accepted proposals (the integration branch) into the
// project's own branch, the one the loop started from. A conflict never
// touches the user's folder: an agent resolves it in a separate worktree,
// Atlas runs the checks, and the merge then completes by itself.

// ActionIntegrate resolves a conflict between accepted work and the project branch.
const ActionIntegrate = "integrate"

// Delivery states.
const (
	DeliveryResolving = "resolving" // an agent resolves a conflict
	DeliveryFailed    = "failed"    // the resolution did not pass the checks
)

// DeliveryState is the merge of accepted work into the project branch.
type DeliveryState struct {
	Target    string        `json:"target"`
	State     string        `json:"state,omitempty"`
	Message   string        `json:"message,omitempty"`
	Conflicts []string      `json:"conflicts,omitempty"`
	Merged    string        `json:"merged,omitempty"` // last integration commit merged
	MergedAt  *time.Time    `json:"merged_at,omitempty"`
	Checks    *Verification `json:"checks,omitempty"`
	Attempts  int           `json:"attempts,omitempty"`
}

func cloneDelivery(d *DeliveryState) *DeliveryState {
	if d == nil {
		return nil
	}
	c := *d
	c.Conflicts = append([]string(nil), d.Conflicts...)
	c.MergedAt = cloneTimePtr(d.MergedAt)
	if d.Checks != nil {
		checks := *d.Checks
		c.Checks = &checks
	}
	return &c
}

// deliveryTarget is the project branch the loop started from.
func deliveryTarget(loop *Loop) (string, error) {
	if loop.Proposal == nil {
		return "", fmt.Errorf("%w: cette boucle ne fonctionne pas par propositions", ErrInvalid)
	}
	target := loop.Proposal.BaseRef
	if target == "" || !branchExists(loop.ProjectDir, target) {
		return "", fmt.Errorf("%w: la boucle est partie d’un commit sans branche ; crée une branche dans le projet pour pouvoir fusionner", ErrInvalid)
	}
	return target, nil
}

// mergeTreeConflicts simulates a merge without touching anything; it returns
// the merged tree OID when clean, or the conflicting files when not.
func mergeTreeConflicts(dir, ours, theirs string) (string, bool, []string, error) {
	cmd := gitCmd(dir, "-c", "core.quotepath=false", "merge-tree", "--write-tree", "--name-only", "--no-messages", ours, theirs)
	var stderr bytes.Buffer
	cmd.Stderr = &stderr
	out, err := cmd.Output()
	lines := strings.Split(strings.TrimSpace(string(out)), "\n")
	if err == nil {
		tree := ""
		if len(lines) > 0 {
			tree = strings.TrimSpace(lines[0])
		}
		return tree, false, nil, nil
	}
	var exitErr *exec.ExitError
	if errors.As(err, &exitErr) && exitErr.ExitCode() == 1 {
		var files []string
		for _, l := range lines[1:] {
			if l = strings.TrimSpace(l); l != "" {
				files = append(files, l)
			}
		}
		return "", true, files, nil
	}
	return "", false, nil, fmt.Errorf("simulation de fusion : %s", strings.TrimSpace(stderr.String()))
}

func splitNonEmptyLines(raw string) []string {
	var out []string
	for _, line := range strings.Split(raw, "\n") {
		line = strings.TrimRight(line, "\r")
		if line != "" {
			out = append(out, line)
		}
	}
	return out
}

func mergeChangedPaths(projectDir, targetTip, mergedTree string) ([]string, error) {
	out, err := gitOut(projectDir, "-c", "core.quotepath=false", "diff-tree", "-r", "--name-only", "--no-commit-id", targetTip, mergedTree)
	if err != nil {
		return nil, err
	}
	return splitNonEmptyLines(out), nil
}

func overlappingLocalFiles(where string, mergePaths []string) ([]string, error) {
	touched := make(map[string]bool, len(mergePaths))
	for _, p := range mergePaths {
		touched[p] = true
	}
	seen := make(map[string]bool)
	var overlap []string
	for _, args := range [][]string{
		{"-c", "core.quotepath=false", "diff", "--name-only"},
		{"-c", "core.quotepath=false", "ls-files", "--others", "--exclude-standard"},
	} {
		out, err := gitOut(where, args...)
		if err != nil {
			return nil, err
		}
		for _, p := range splitNonEmptyLines(out) {
			if touched[p] && !seen[p] {
				seen[p] = true
				overlap = append(overlap, p)
			}
		}
	}
	return overlap, nil
}

func isAncestor(dir, a, b string) bool {
	_, err := gitOut(dir, "merge-base", "--is-ancestor", a, b)
	return err == nil
}

// Deliver merges the accepted proposals into the project branch, or starts
// the resolution of a conflict.
func (m *Manager) Deliver(id, ownerID string, isAdmin bool) (*Loop, error) {
	lock := m.gitLock(id)
	lock.Lock()
	defer lock.Unlock()

	m.mu.Lock()
	loop, err := m.proposalLoopLocked(id, ownerID, isAdmin)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	target, err := deliveryTarget(loop)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	if loop.Delivery != nil && loop.Delivery.State == DeliveryResolving {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: un agent résout déjà un conflit avec %s", ErrConflict, target)
	}
	projectDir, integration := loop.ProjectDir, loop.Proposal.IntegrationBranch
	name := loop.Name
	m.mu.Unlock()

	commit, conflicts, err := mergeIntoTarget(projectDir, integration, target, "atlas : intègre les propositions acceptées ("+name+")")

	m.mu.Lock()
	defer m.mu.Unlock()
	loop, ok := m.loops[id]
	if !ok {
		return nil, ErrNotFound
	}
	if loop.Delivery == nil {
		loop.Delivery = &DeliveryState{}
	}
	d := loop.Delivery
	d.Target = target
	now := time.Now()
	run := m.active[id]
	switch {
	case err != nil:
		return nil, err
	case conflicts != nil:
		// The agents resolve it; the loop is started if it was not running.
		d.State, d.Conflicts, d.Message, d.Checks = DeliveryResolving, conflicts, "", nil
		d.Attempts++
		loop.UpdatedAt = now
		_ = m.saveLocked()
		signalWake(run)
		res := cloneLoop(loop, run)
		if run == nil {
			go func() { _, _ = m.Start(id, ownerID, isAdmin) }()
		}
		return &res, nil
	}
	d.State, d.Message, d.Conflicts, d.Attempts = "", "", nil, 0
	d.Merged = commit
	d.MergedAt = &now
	markDelivered(loop, target)
	remember(loop, "Propositions acceptées fusionnées dans "+target)
	loop.UpdatedAt = now
	if err := m.saveLocked(); err != nil {
		return nil, err
	}
	res := cloneLoop(loop, run)
	return &res, nil
}

// markDelivered flags the accepted proposals now contained in target.
func markDelivered(loop *Loop, target string) {
	for i := range loop.Proposals {
		p := &loop.Proposals[i]
		if p.Status == ProposalAccepted && !p.Delivered && p.MergeCommit != "" && isAncestor(loop.ProjectDir, p.MergeCommit, target) {
			p.Delivered = true
		}
	}
}

// mergeIntoTarget merges integration into target. It returns the conflicting
// files instead of merging when the two have diverged on the same lines.
func mergeIntoTarget(projectDir, integration, target, message string) (string, []string, error) {
	unlock := lockRepo(projectDir)
	defer unlock()
	integTip, err := gitOut(projectDir, "rev-parse", "refs/heads/"+integration)
	if err != nil {
		return "", nil, fmt.Errorf("branche %s introuvable", integration)
	}
	targetTip, err := gitOut(projectDir, "rev-parse", "refs/heads/"+target)
	if err != nil {
		return "", nil, fmt.Errorf("branche %s introuvable", target)
	}
	if isAncestor(projectDir, integTip, targetTip) {
		return targetTip, nil, nil // already there
	}
	mergedTree, conflict, files, err := mergeTreeConflicts(projectDir, targetTip, integTip)
	if err != nil {
		return "", nil, err
	}
	if conflict {
		if files == nil {
			files = []string{}
		}
		return "", files, nil
	}
	if where := checkedOutAt(projectDir, target); where != "" {
		// Staged changes would be folded into the merge commit itself.
		if staged, err := gitOut(where, "-c", "core.quotepath=false", "diff", "--cached", "--name-only"); err != nil {
			return "", nil, err
		} else if staged != "" {
			return "", nil, fmt.Errorf("%w: %s a des modifications indexées (git add) sur %s ; commite-les ou retire-les de l’index (git reset), puis réessaie", ErrConflict, where, target)
		}
		// Unstaged / untracked local edits are safe to keep as long as they
		// do not overlap any file touched by the merge.
		mergePaths, err := mergeChangedPaths(projectDir, targetTip, mergedTree)
		if err != nil {
			return "", nil, err
		}
		overlap, err := overlappingLocalFiles(where, mergePaths)
		if err != nil {
			return "", nil, err
		}
		if len(overlap) > 0 {
			return "", nil, fmt.Errorf("%w: %s a des modifications locales sur des fichiers touchés par la fusion (%s) ; commite-les ou mets-les de côté (git stash), puis réessaie", ErrConflict, where, strings.Join(overlap, ", "))
		}
		args := append(identityArgs(where), "merge", "--no-ff", "--no-edit", "-q", "-m", message, integration)
		cmd := gitCmd(where, args...)
		if out, err := cmd.CombinedOutput(); err != nil {
			if mergeInProgress(where) {
				_, _ = gitOut(where, "merge", "--abort")
			}
			return "", nil, fmt.Errorf("fusion dans %s refusée par git : %s", where, strings.TrimSpace(string(out)))
		}
		head, err := gitOut(where, "rev-parse", "HEAD")
		return head, nil, err
	}
	commitCmd := gitCmd(projectDir, "commit-tree", mergedTree, "-p", targetTip, "-p", integTip, "-m", message)
	commitCmd.Env = append(commitCmd.Env, identityEnv(projectDir)...)
	out, err := commitCmd.Output()
	if err != nil {
		return "", nil, fmt.Errorf("création du commit de fusion : %v", err)
	}
	commit := strings.TrimSpace(string(out))
	if _, err := gitOut(projectDir, "update-ref", "-m", "tmuxatlas: "+message, "refs/heads/"+target, commit, targetTip); err != nil {
		return "", nil, fmt.Errorf("%w: la branche %s a changé pendant la fusion, réessaie", ErrConflict, target)
	}
	return commit, nil, nil
}

func (m *Manager) integrationPath(id string) string {
	return filepath.Join(m.loopWorktreesDir(id), "integration")
}

func integrationSyncBranch(integration string) string {
	return strings.TrimSuffix(integration, "/acceptees") + "/integration"
}

func buildIntegratePrompt(loop Loop, target string, conflicts []string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "[Boucle Atlas — fusion des propositions acceptées dans %s]\n", target)
	fmt.Fprintf(&sb, "Ce dossier contient les propositions acceptées par l’utilisateur. Atlas vient d’y fusionner la branche %s du projet, qui a avancé entre-temps : des fichiers contiennent des marqueurs de conflit (<<<<<<<, =======, >>>>>>>).\n", target)
	if len(conflicts) > 0 {
		fmt.Fprintf(&sb, "Fichiers en conflit : %s\n", strings.Join(conflicts, ", "))
	}
	writeDirectives(&sb, loop)
	sb.WriteString("\nRésous chaque conflit en gardant les deux intentions : le travail de la branche du projet et celui des propositions acceptées. Ne change rien d’autre. Lance les tests pertinents. Ne fais pas de commit : Atlas s’en charge.\n")
	sb.WriteString("Termine ta réponse par une ligne qui commence par ATLAS_FIX, suivie sur la même ligne d’un objet JSON avec les champs change, checks et limitations.\n")
	return sb.String()
}

// executeIntegrate merges the project branch into a copy of the accepted
// work, lets an agent resolve the conflicts, checks the result, then moves
// the integration branch onto it.
func (m *Manager) executeIntegrate(ctx context.Context, loop Loop, logNum int, h *actionHandle) actionResult {
	integration := loop.Proposal.IntegrationBranch
	target := ""
	var conflicts []string
	if loop.Delivery != nil {
		target, conflicts = loop.Delivery.Target, loop.Delivery.Conflicts
	}
	if target == "" {
		return actionResult{exitCode: 1, errMsg: "branche du projet inconnue"}
	}
	path := m.integrationPath(loop.ID)
	branch := integrationSyncBranch(integration)
	removeWorktree(loop.ProjectDir, path)
	deleteBranch(loop.ProjectDir, branch)
	startTip, err := gitOut(loop.ProjectDir, "rev-parse", "refs/heads/"+integration)
	if err != nil {
		return actionResult{exitCode: 1, errMsg: err.Error()}
	}
	if err := addWorktree(loop.ProjectDir, path, "-b", branch, path, startTip); err != nil {
		return actionResult{exitCode: 1, errMsg: err.Error()}
	}
	cleanup := func() {
		removeWorktree(loop.ProjectDir, path)
		deleteBranch(loop.ProjectDir, branch)
	}
	conflicted, err := syncWithIntegration(path, target)
	if err != nil {
		cleanup()
		return actionResult{exitCode: 1, errMsg: err.Error()}
	}
	res := actionResult{}
	if conflicted {
		res = m.runAgent(ctx, loop, path, buildIntegratePrompt(loop, target, conflicts), logNum, h)
		if res.errMsg != "" || ctx.Err() != nil {
			cleanup()
			return res
		}
		if files := unresolvedConflicts(path); len(files) > 0 {
			cleanup()
			res.errMsg = "conflit non résolu dans " + strings.Join(files, ", ")
			return res
		}
		res.fix = parseFixReport(res.output)
	}
	head, err := commitProposal(path, "atlas : résout la fusion avec "+target)
	if err != nil {
		cleanup()
		res.errMsg = "commit de la résolution : " + err.Error()
		return res
	}
	if command := verifyCommandFor(&loop, 5); command != "" {
		m.setActionPhase(loop.ID, h, PhaseVerifying)
		res.checks = runVerification(ctx, path, command, proposalVerifyTimeout)
		if !res.checks.Passed {
			cleanup()
			res.summary = "La résolution du conflit avec " + target + " ne passe pas les tests."
			return res
		}
	}
	// Move the integration branch onto the resolution, unless accepted work
	// arrived meanwhile: then merge it in first (no conflict expected).
	for attempt := 0; attempt < 3; attempt++ {
		unlock := lockRepo(loop.ProjectDir)
		current, _ := gitOut(loop.ProjectDir, "rev-parse", "refs/heads/"+integration)
		if current == startTip || isAncestor(loop.ProjectDir, current, head) {
			_, err = gitOut(loop.ProjectDir, "update-ref", "refs/heads/"+integration, head, current)
			unlock()
			if err == nil {
				break
			}
		} else {
			unlock()
			if c, mergeErr := syncWithIntegration(path, integration); mergeErr != nil || c {
				cleanup()
				res.errMsg = "de nouvelles propositions acceptées sont en conflit avec la résolution ; relance la fusion"
				return res
			}
			if head, err = commitProposal(path, "atlas : résout la fusion avec "+target); err != nil {
				cleanup()
				res.errMsg = err.Error()
				return res
			}
			startTip = current
		}
	}
	cleanup()
	if err != nil {
		res.errMsg = "mise à jour de " + integration + " : " + err.Error()
		return res
	}
	res.head = head
	res.summary = "Conflit avec " + target + " résolu."
	return res
}

// applyIntegrateLocked records the resolution; the merge then completes.
func (m *Manager) applyIntegrateLocked(loop *Loop, res actionResult, interrupted bool, now time.Time) bool {
	d := loop.Delivery
	if d == nil || interrupted || res.rateLimited || res.accountLost {
		return false
	}
	d.Checks = res.checks
	switch {
	case res.errMsg != "":
		d.State, d.Message = DeliveryFailed, res.errMsg
	case res.checks != nil && !res.checks.Passed:
		d.State, d.Message = DeliveryFailed, res.summary
	case res.head != "":
		d.State, d.Message = "", ""
		return true // merge into the project branch now
	}
	return false
}
