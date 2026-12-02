package loops

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"syscall"
	"time"
)

// Proposal actions run by agents.
const (
	ActionDiscover = "discover"
	ActionFix      = "fix"
	ActionReview   = "review"
)

func (m *Manager) loopWorktreesDir(id string) string {
	return filepath.Join(m.worktreesDir, id)
}

func (m *Manager) scoutPath(id string) string {
	return filepath.Join(m.loopWorktreesDir(id), "exploration")
}

func (m *Manager) proposalPath(loopID string, number int) string {
	return filepath.Join(m.loopWorktreesDir(loopID), fmt.Sprintf("p%d", number))
}

// prepareProposalWorkspace creates the integration branch and the discovery
// worktree. It runs without the manager lock.
func (m *Manager) prepareProposalWorkspace(id, projectDir, integration string) (scout, baseRef string, err error) {
	if !gitIsRepo(projectDir) {
		return "", "", fmt.Errorf("%w: le mode propositions demande un dépôt git", ErrInvalid)
	}
	baseRef, err = ensureIntegrationBranch(projectDir, integration)
	if err != nil {
		return "", "", err
	}
	scout = m.scoutPath(id)
	if err := resetScout(projectDir, scout, integration); err != nil {
		return "", "", err
	}
	return scout, baseRef, nil
}

func hasOpenProposals(props []Proposal) bool {
	for i := range props {
		if props[i].Status == ProposalPending {
			return true
		}
	}
	return false
}

func enabledWorkerCount(loop *Loop) int {
	n := 0
	for _, w := range loop.Workers {
		if w.Enabled {
			n++
		}
	}
	return n
}

// applyAutoApproveLocked sends eligible leads to correction.
func applyAutoApproveLocked(loop *Loop, now time.Time) bool {
	changed := false
	for i := range loop.Proposals {
		p := &loop.Proposals[i]
		if p.Stage == StageFound && p.Status == ProposalPending && !p.Paused && autoApproves(loop.Proposal, p.Importance) {
			p.Stage = StageFixing
			p.AutoApproved = true
			p.UpdatedAt = now
			changed = true
		}
	}
	return changed
}

type plannedAction struct {
	kind       string
	proposalID string
	workerIdx  int
	sameAgent  bool
	missionID  string
}

// actionKey identifies an action in flight: the proposal it works on, or
// the discovery (one at a time, in the shared exploration worktree).
func (a plannedAction) key() string {
	if a.kind == ActionDiscover || a.kind == ActionIntegrate {
		return a.kind
	}
	return a.proposalID
}

// planProposalActionLocked picks the most important work that nobody is
// doing yet, and a free agent for it. busy is true when an agent is held by
// another loop.
func (m *Manager) planProposalActionLocked(loop *Loop, last string, now time.Time, inFlight map[string]*actionHandle, discoveryOnly bool) (plannedAction, bool, bool) {
	sticky := loop.RotationMode == "quota"
	anyBusy := false
	// A conflict with the project branch comes first: the user asked to merge.
	if loop.Delivery != nil && loop.Delivery.State == DeliveryResolving && inFlight[ActionIntegrate] == nil {
		w, busy := m.pickGlobalWorkerOptsLocked(loop, last, now, false, nil)
		if w >= 0 {
			return plannedAction{kind: ActionIntegrate, workerIdx: w}, false, true
		}
		anyBusy = anyBusy || busy
	}
	candidates := actionCandidates(loop.Proposals)
	if discoveryOnly {
		candidates = nil
	}
	for _, idx := range candidates {
		p := &loop.Proposals[idx]
		if inFlight[p.ID] != nil {
			continue
		}
		if p.Stage == StageFixing {
			w, busy := m.pickGlobalWorkerOptsLocked(loop, last, now, sticky, nil)
			anyBusy = anyBusy || busy
			if w >= 0 {
				return plannedAction{kind: ActionFix, proposalID: p.ID, workerIdx: w}, false, true
			}
			continue
		}
		exclude := map[string]bool{}
		if p.FixedBy != "" {
			exclude[p.FixedBy] = true
		}
		for _, r := range p.Reviews {
			exclude[r.By] = true
		}
		w, busy := m.pickGlobalWorkerOptsLocked(loop, last, now, false, exclude)
		anyBusy = anyBusy || busy
		if w >= 0 {
			return plannedAction{kind: ActionReview, proposalID: p.ID, workerIdx: w}, false, true
		}
		// When no other agent can review soon, the fixer reviews its own work
		// (shown as such) instead of holding the relay for hours.
		if !otherReviewerSoon(loop, exclude, now) {
			w, busy = m.pickGlobalWorkerOptsLocked(loop, last, now, false, nil)
			anyBusy = anyBusy || busy
			if w >= 0 {
				return plannedAction{kind: ActionReview, proposalID: p.ID, workerIdx: w, sameAgent: true}, false, true
			}
		}
	}
	if inFlight[ActionDiscover] != nil {
		return plannedAction{}, anyBusy, false
	}
	// Nothing else can move: look for new leads.
	return plannedAction{kind: ActionDiscover}, anyBusy, true
}

// selfReviewAfter is how long a review waits for another agent's quota.
const selfReviewAfter = 15 * time.Minute

func otherReviewerSoon(loop *Loop, exclude map[string]bool, now time.Time) bool {
	for _, wk := range loop.Workers {
		if !wk.Enabled || wk.Paused || exclude[wk.ID] || wk.Status == WorkerError || wk.Status == WorkerDisconnected {
			continue
		}
		if wk.Status == WorkerRateLimited && wk.ResetAt != nil && wk.ResetAt.Sub(now) > selfReviewAfter {
			continue
		}
		return true
	}
	return false
}

// maxParallel is how many agents of the loop may work at once.
func maxParallel(loop *Loop) int {
	n := enabledWorkerCount(loop)
	if loop.Proposal != nil && loop.Proposal.MaxParallel > 0 && loop.Proposal.MaxParallel < n {
		n = loop.Proposal.MaxParallel
	}
	if n < 1 {
		n = 1
	}
	return n
}

// runProposalLoop schedules actions: one per free agent, up to the loop's
// parallel limit, each in its own goroutine. Results are applied as soon as
// they arrive; pausing or stopping waits for the actions in flight.
func (m *Manager) runProposalLoop(ctx context.Context, id string, run *activeRun) {
	defer m.wg.Done()
	var actions sync.WaitGroup
	defer func() {
		run.cancel()
		actions.Wait()
		m.mu.Lock()
		if m.active[id] == run {
			delete(m.active, id)
		}
		if loop := m.loops[id]; loop != nil {
			loop.ActiveProposalID = ""
			loop.ActiveWorkerID = ""
			loop.Running = nil
		}
		m.mu.Unlock()
	}()

	lastWorkerID := ""
	for {
		states := m.accountStates()
		quotas := m.checkWorkerQuotas(id, time.Now())
		m.mu.Lock()
		loop, ok := m.loops[id]
		if !ok {
			m.mu.Unlock()
			return
		}
		now := time.Now()
		inFlight := len(run.actions)

		// Ending: let the actions in flight finish, then record the end.
		end, endStatus := "", ""
		switch {
		case ctx.Err() != nil:
			end, endStatus = "stop", StatusStopped
		case run.pauseRequested:
			end, endStatus = "pause", StatusPaused
		case loop.MaxIterations > 0 && loop.CurrentIteration+inFlight >= loop.MaxIterations:
			loop.Outcome, loop.LimitReason = "limit", "passes"
			end, endStatus = "limit", StatusCompleted
		case loop.TimeLimitMinutes > 0 && loop.StartedAt != nil && !now.Before(loop.StartedAt.Add(time.Duration(loop.TimeLimitMinutes)*time.Minute)):
			loop.Outcome, loop.LimitReason = "limit", "time"
			end, endStatus = "limit", StatusCompleted
		}
		if end != "" {
			if inFlight > 0 {
				m.mu.Unlock()
				m.waitWake(ctx, run, time.Second)
				continue
			}
			resetRunningWorkersLocked(loop, now)
			m.finishLocked(loop, endStatus, "")
			m.mu.Unlock()
			return
		}

		refreshExpiredRateLimitsLocked(loop, now)
		applyAccountStatesLocked(loop, states, now)
		applyMonitorQuotasLocked(loop, quotas, now)
		if applyAutoApproveLocked(loop, now) {
			_ = m.saveLocked()
		}
		cfg := loop.Proposal

		started, anyBusy := 0, false
		waitReason := ""
		for len(run.actions) < maxParallel(loop) {
			// The relay never piles up work: it waits for the user's
			// decisions, counting the fixes in flight that will reach them.
			waiting := countStage(loop.Proposals, StageDecide, true)
			resolving := loop.Delivery != nil && loop.Delivery.State == DeliveryResolving && run.actions[ActionIntegrate] == nil
			if waiting >= cfg.MaxWaiting && !resolving {
				waitReason = PhaseWaitingDecision
				break
			}
			inWork := 0
			for key := range run.actions {
				if key != ActionDiscover {
					inWork++
				}
			}
			action, busy, ok := m.planProposalActionLocked(loop, lastWorkerID, now, run.actions, waiting+inWork >= cfg.MaxWaiting)
			anyBusy = anyBusy || busy
			if !ok {
				break
			}
			if action.kind == ActionDiscover {
				leads := countStage(loop.Proposals, StageFound, false)
				if leads >= maxOpenLeads {
					waitReason = PhaseWaitingDecision
					break
				}
				rotation := missionRotation(cfg)
				if cfg.EmptyDiscoveries >= len(rotation) && cfg.EmptyDiscoveries >= 2 {
					waitReason = "exhausted"
					break
				}
				action.missionID = rotation[cfg.DiscoveryRuns%len(rotation)]
				w, b := m.pickGlobalWorkerOptsLocked(loop, lastWorkerID, now, loop.RotationMode == "quota", nil)
				anyBusy = anyBusy || b
				if w < 0 {
					break
				}
				action.workerIdx = w
			}
			lastWorkerID = loop.Workers[action.workerIdx].ID
			m.startActionLocked(ctx, loop, run, action, &actions)
			started++
		}

		if len(run.actions) > 0 || started > 0 {
			loop.Status = StatusRunning
			loop.NextResetAt = nil
			loop.Phase = PhaseWorking
			if len(run.actions) == 0 {
				loop.Phase = waitReason
			}
			_ = m.saveLocked()
			m.mu.Unlock()
			m.waitWake(ctx, run, 30*time.Second)
			continue
		}

		// Nothing runs and nothing can start.
		switch {
		case waitReason == PhaseWaitingDecision:
			m.waitLocked(ctx, loop, run, PhaseWaitingDecision, 30*time.Second)
		case waitReason == "exhausted":
			// Nothing new to find: wait while the user still has proposals
			// to handle, otherwise the work is done.
			if hasOpenProposals(loop.Proposals) {
				m.waitLocked(ctx, loop, run, PhaseWaitingDecision, 30*time.Second)
				continue
			}
			loop.Outcome = "waiting_work"
			loop.LastSummary = "Plus aucune piste sérieuse sur les missions choisies. Relance la boucle plus tard ou ajoute un choix libre."
			resetRunningWorkersLocked(loop, now)
			m.finishLocked(loop, StatusCompleted, "")
			m.mu.Unlock()
			return
		case anyBusy:
			m.waitLocked(ctx, loop, run, PhaseWaitingAccount, time.Second)
		case onlyDisconnectedLocked(loop):
			// Waits for a login instead of failing: Reconnecter in Atlas.
			m.waitLocked(ctx, loop, run, PhaseWaitingLogin, accountRecheck)
		default:
			if !m.handleNoWorkerLocked(ctx, loop, run, now) {
				return
			}
		}
	}
}

// startActionLocked reserves the agent and the proposal, then runs the
// action in its own goroutine.
func (m *Manager) startActionLocked(ctx context.Context, loop *Loop, run *activeRun, action plannedAction, actions *sync.WaitGroup) {
	cfg := loop.Proposal
	w := &loop.Workers[action.workerIdx]
	wID := w.ID
	startedAt := time.Now()
	logNum := len(loop.Iterations) + 1
	loop.AutoPaused = false
	loop.CLI, loop.Person = w.CLI, w.Person
	w.Status = WorkerRunning
	w.PauseRequested = false
	w.LastError = ""
	w.LastRunAt = &startedAt
	phase := PhaseReviewing
	switch action.kind {
	case ActionDiscover:
		phase = PhaseDiscovering
	case ActionFix:
		phase = PhaseFixing
	case ActionIntegrate:
		phase = PhaseIntegrating
	}
	loop.Iterations = append(loop.Iterations, IterationRecord{
		Number:      logNum,
		Status:      StatusRunning,
		WorkerID:    wID,
		CLI:         w.CLI,
		Person:      w.Person,
		WorkerLabel: workerDisplayLabel(*w),
		StartedAt:   startedAt,
		ProposalID:  action.proposalID,
		Action:      action.kind,
		StepID:      action.missionID,
	})
	if loop.PendingInstruction != "" {
		loop.Iterations[len(loop.Iterations)-1].Instruction = loop.PendingInstruction
		loop.PendingInstruction = ""
	}
	loop.Outcome = ""
	loop.Running = append(loop.Running, RunningAction{
		Key: action.key(), Action: action.kind, ProposalID: action.proposalID,
		WorkerID: wID, Phase: phase, Iteration: logNum, StartedAt: startedAt,
	})
	loop.ActiveWorkerID, loop.ActiveProposalID = loop.Running[0].WorkerID, loop.Running[0].ProposalID
	loop.UpdatedAt = startedAt

	actionCtx, cancel := context.WithTimeout(ctx, proposalActionTimeout)
	h := &actionHandle{key: action.key(), cancel: cancel, iteration: logNum}
	run.actions[h.key] = h
	snap := cloneLoop(loop, run)
	snap.CLI, snap.Person = w.CLI, w.Person
	if w.Model != "" {
		snap.Model = w.Model
	}
	var prop Proposal
	if p := findProposal(loop, action.proposalID); p != nil {
		if action.kind == ActionFix && p.Branch == "" {
			p.Branch = proposalBranchName(cfg.IntegrationBranch, p)
			p.Worktree = m.proposalPath(loop.ID, p.Number)
		}
		prop = cloneProposals([]Proposal{*p})[0]
	}
	_ = m.saveLocked()

	actions.Add(1)
	go func() {
		defer actions.Done()
		var res actionResult
		switch action.kind {
		case ActionDiscover:
			res = m.executeDiscovery(actionCtx, snap, action.missionID, logNum, h)
		case ActionFix:
			res = m.executeFix(actionCtx, snap, prop, logNum, h)
		case ActionIntegrate:
			res = m.executeIntegrate(actionCtx, snap, logNum, h)
		default:
			res = m.executeReview(actionCtx, snap, prop, logNum, h)
		}
		timedOut := errors.Is(actionCtx.Err(), context.DeadlineExceeded) && ctx.Err() == nil
		cancel()
		m.finishAction(ctx, loop.ID, run, h, action, wID, startedAt, res, timedOut)
	}()
}

// finishAction applies an action's result and frees its agent.
func (m *Manager) finishAction(ctx context.Context, id string, run *activeRun, h *actionHandle, action plannedAction, wID string, startedAt time.Time, res actionResult, timedOut bool) {
	m.mu.Lock()
	delete(run.actions, h.key)
	loop, ok := m.loops[id]
	if !ok {
		m.mu.Unlock()
		signalWake(run)
		return
	}
	now := time.Now()
	userPaused, abandoned := h.paused, h.abandoned
	running := loop.Running[:0]
	for _, r := range loop.Running {
		if r.Key != h.key {
			running = append(running, r)
		}
	}
	loop.Running = running
	loop.ActiveWorkerID, loop.ActiveProposalID = "", ""
	if len(loop.Running) > 0 {
		loop.ActiveWorkerID, loop.ActiveProposalID = loop.Running[0].WorkerID, loop.Running[0].ProposalID
	}
	if timedOut && res.errMsg == "" {
		res.errMsg = fmt.Sprintf("action interrompue au bout de %s", proposalActionTimeout)
	}
	var rec *IterationRecord
	for i := range loop.Iterations {
		if loop.Iterations[i].Number == h.iteration {
			rec = &loop.Iterations[i]
		}
	}
	if rec == nil {
		loop.Iterations = append(loop.Iterations, IterationRecord{Number: h.iteration, WorkerID: wID, StartedAt: startedAt})
		rec = &loop.Iterations[len(loop.Iterations)-1]
	}
	rec.FinishedAt = &now
	rec.DurationMs = now.Sub(startedAt).Milliseconds()
	rec.ExitCode = res.exitCode
	rec.LogTail = res.tail
	rec.RateLimited = res.rateLimited
	rec.Error = res.errMsg
	rec.Verification = res.checks
	rec.ChangedFiles = len(res.files)
	if res.rateLimited {
		resetCopy := res.resetAt
		rec.ResetAt = &resetCopy
	}
	wk := findWorkerByID(loop, wID)
	interrupted := ctx.Err() != nil || userPaused || abandoned
	switch {
	case interrupted:
		rec.Status = StatusStopped
		if wk != nil {
			wk.PauseRequested = false
			wk.Status = normalizeWorkerStatus(*wk, now)
		}
	case res.rateLimited:
		rec.Status = WorkerRateLimited
		if wk != nil {
			nowCopy, resetCopy := now, res.resetAt
			wk.RateLimitedAt = &nowCopy
			wk.ResetAt = &resetCopy
			wk.LastError = res.errMsg
			wk.PauseRequested = false
			wk.Status = normalizeWorkerStatus(*wk, now)
		}
	case res.accountLost:
		rec.Status = "failed"
		if wk != nil {
			wk.LastError = res.errMsg
			wk.PauseRequested = false
			wk.Status = WorkerDisconnected
		}
		m.forgetAccountStatus(wk)
	case res.cliFailed:
		rec.Status = "failed"
		if wk != nil {
			wk.LastError = res.errMsg
			wk.PauseRequested = false
			switch {
			case !wk.Enabled:
				wk.Status = WorkerDisabled
			case wk.Paused:
				wk.Status = WorkerPaused
			default:
				wk.Status = WorkerError
			}
		}
		loop.LastError = res.errMsg
	default:
		if res.errMsg != "" {
			rec.Status = "failed"
			loop.LastError = res.errMsg
		} else {
			rec.Status = StatusCompleted
			loop.LastError = ""
		}
		loop.CurrentIteration++
		if wk != nil {
			wk.RunCount++
			wk.LastError = ""
			if wk.PauseRequested {
				wk.Paused = true
				wk.PauseRequested = false
			}
			wk.Status = normalizeWorkerStatus(*wk, now)
		}
	}

	var cleanup []func()
	switch action.kind {
	case ActionIntegrate:
		if m.applyIntegrateLocked(loop, res, interrupted, now) {
			cleanup = append(cleanup, func() {
				if _, err := m.Deliver(id, "", true); err != nil {
					m.mu.Lock()
					if l := m.loops[id]; l != nil && l.Delivery != nil {
						l.Delivery.State, l.Delivery.Message = DeliveryFailed, err.Error()
						_ = m.saveLocked()
					}
					m.mu.Unlock()
				}
			})
		}
	case ActionDiscover:
		m.applyDiscoveryLocked(loop, res, wID, action.missionID, interrupted, now)
	case ActionFix:
		cleanup = m.applyFixLocked(loop, action.proposalID, res, wID, interrupted, abandoned, now)
	default:
		cleanup = m.applyReviewLocked(loop, action.proposalID, res, wID, action.sameAgent, interrupted, abandoned, now)
	}
	if res.summary != "" {
		loop.LastSummary = res.summary
	}
	loop.Proposals = trimProposals(loop.Proposals)
	loop.UpdatedAt = now
	_ = m.saveLocked()
	m.mu.Unlock()
	for _, fn := range cleanup {
		fn()
	}
	signalWake(run)
}

// waitWake sleeps until something changes (an action ends, a decision, a
// setting) or max elapses.
func (m *Manager) waitWake(ctx context.Context, run *activeRun, max time.Duration) {
	timer := time.NewTimer(max)
	defer timer.Stop()
	select {
	case <-ctx.Done():
	case <-run.wakeCh:
	case <-timer.C:
	}
}

// waitLocked sets a waiting phase, releases the lock and sleeps until woken.
func (m *Manager) waitLocked(ctx context.Context, loop *Loop, run *activeRun, phase string, max time.Duration) {
	changed := loop.Phase != phase || loop.ActiveWorkerID != ""
	loop.Phase = phase
	loop.ActiveWorkerID = ""
	loop.ActiveProposalID = ""
	loop.Status = StatusRunning
	loop.NextResetAt = nil
	if changed {
		loop.UpdatedAt = time.Now()
		_ = m.saveLocked()
	}
	m.mu.Unlock()
	m.waitWake(ctx, run, max)
}

// handleNoWorkerLocked mirrors the classic loop when no agent can work. It
// returns false when the loop goroutine must exit (the lock is released).
func (m *Manager) handleNoWorkerLocked(ctx context.Context, loop *Loop, run *activeRun, now time.Time) bool {
	earliestReset, hasRateLimited, hasPaused, lastErr := summarizeBlockedWorkersLocked(loop)
	if hasRateLimited {
		loop.Status = StatusWaitingReset
		loop.Phase = ""
		loop.ActiveWorkerID = ""
		loop.NextResetAt = &earliestReset
		loop.UpdatedAt = now
		_ = m.saveLocked()
		waitDur := earliestReset.Sub(now) + 2*time.Second
		if waitDur < time.Second {
			waitDur = time.Second
		}
		m.mu.Unlock()
		m.waitWake(ctx, run, waitDur)
		return true
	}
	if hasPaused {
		loop.AutoPaused = true
		m.finishLocked(loop, StatusPaused, "")
		m.mu.Unlock()
		return false
	}
	if lastErr != "" {
		m.finishLocked(loop, StatusError, lastErr)
		m.mu.Unlock()
		return false
	}
	m.finishLocked(loop, StatusPaused, "Aucun abonnement activé sur cette boucle.")
	m.mu.Unlock()
	return false
}

// ---- Running an agent ----

type actionResult struct {
	exitCode    int
	tail        string
	output      string
	errMsg      string
	cliFailed   bool // the CLI itself failed: the worker goes to error
	accountLost bool // the account is logged out: the worker waits for a login
	rateLimited bool
	resetAt     time.Time
	summary     string

	leads       []leadReport
	files       []ProposalFile
	head        string
	baseCommit  string
	checks      *Verification
	fix         *FixReport
	noChange    bool
	review      *reviewReport
	syncPending bool
}

// runAgent starts the worker's CLI in workDir and returns its output.
func (m *Manager) runAgent(ctx context.Context, loop Loop, workDir, prompt string, logNum int, h *actionHandle) actionResult {
	binPath, err := exec.LookPath(loop.CLI)
	if err != nil {
		return actionResult{exitCode: 127, cliFailed: true, errMsg: fmt.Sprintf("CLI introuvable (%s) : %v", loop.CLI, err)}
	}
	logDir := filepath.Join(m.logsDir, loop.ID)
	if err := os.MkdirAll(logDir, 0o700); err != nil {
		return actionResult{exitCode: 1, errMsg: err.Error()}
	}
	logPath := filepath.Join(logDir, fmt.Sprintf("iter-%d.log", logNum))
	logFile, err := os.OpenFile(logPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return actionResult{exitCode: 1, errMsg: err.Error()}
	}
	defer logFile.Close()

	runCtx, cancelRun := context.WithCancel(ctx)
	defer cancelRun()
	watcher := newRateLimitWatcher(cancelRun)
	defer watcher.Stop()

	cmd := exec.CommandContext(runCtx, binPath, buildIterationArgs(loop, workDir, prompt)...)
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 3 * time.Second
	cmd.Dir = workDir
	cmd.Env = iterationEnv(loop.CLI, loop.Person, loop.AutoApprove)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return actionResult{exitCode: 1, errMsg: err.Error()}
	}
	cmd.Stderr = cmd.Stdout
	if err := cmd.Start(); err != nil {
		return actionResult{exitCode: 1, cliFailed: true, errMsg: err.Error()}
	}
	buf := make([]byte, 4096)
	var tailBuf []byte
	for {
		n, readErr := stdout.Read(buf)
		if n > 0 {
			chunk := buf[:n]
			_, _ = logFile.Write(chunk)
			tailBuf = appendTail(tailBuf, chunk, maxLogTailBytes)
			m.mu.Lock()
			h.tail = string(tailBuf)
			m.mu.Unlock()
			watcher.Feed(chunk)
		}
		if readErr != nil {
			break
		}
	}
	waitErr := cmd.Wait()
	watcher.Stop()
	res := actionResult{tail: string(tailBuf)}
	res.output = readLogTail(logPath, 512*1024)
	if waitErr != nil {
		var exitErr *exec.ExitError
		if errors.As(waitErr, &exitErr) {
			res.exitCode = exitErr.ExitCode()
		} else {
			res.exitCode = 1
		}
		if ctx.Err() == nil {
			res.errMsg = fmt.Sprintf("%s s'est terminé avec le code %d", loop.CLI, res.exitCode)
			res.cliFailed = true
		}
	}
	if ctx.Err() == nil {
		if limited, resetAt, reason := rateLimitOutcomeFromWatcher(watcher, res.tail, time.Now()); limited {
			res.rateLimited = true
			res.resetAt = resetAt
			res.errMsg = reason
			res.cliFailed = false
		} else if limited, resetAt, reason := detectRateLimit(res.tail, res.exitCode, 0, false, time.Now()); limited {
			res.rateLimited = true
			res.resetAt = resetAt
			res.errMsg = reason
			res.cliFailed = false
		} else if res.exitCode != 0 && accountLostOutput.MatchString(res.tail) {
			// The launcher refused a logged-out account: not a broken CLI.
			res.accountLost = true
			res.cliFailed = false
			res.errMsg = disconnectedMessage(LoopWorker{CLI: loop.CLI, Person: loop.Person})
		} else if res.exitCode != 0 {
			if limited, resetAt, reason := m.recheckQuota(ctx, loop, res.tail); limited {
				res.rateLimited = true
				res.resetAt = resetAt
				res.errMsg = reason
				res.cliFailed = false
			}
		}
	}
	return res
}

func readLogTail(path string, max int64) string {
	f, err := os.Open(path)
	if err != nil {
		return ""
	}
	defer f.Close()
	info, err := f.Stat()
	if err != nil {
		return ""
	}
	offset := int64(0)
	if info.Size() > max {
		offset = info.Size() - max
	}
	buf := make([]byte, info.Size()-offset)
	n, _ := f.ReadAt(buf, offset)
	return string(buf[:n])
}

// setActionPhase shows what an action in flight is doing (tests, for example).
func (m *Manager) setActionPhase(loopID string, h *actionHandle, phase string) {
	m.mu.Lock()
	if loop := m.loops[loopID]; loop != nil {
		for i := range loop.Running {
			if loop.Running[i].Key == h.key {
				loop.Running[i].Phase = phase
			}
		}
	}
	m.mu.Unlock()
}

func (m *Manager) executeDiscovery(ctx context.Context, loop Loop, missionID string, logNum int, h *actionHandle) actionResult {
	integration := loop.Proposal.IntegrationBranch
	scout := m.scoutPath(loop.ID)
	if err := resetScout(loop.ProjectDir, scout, integration); err != nil {
		return actionResult{exitCode: 1, errMsg: err.Error()}
	}
	res := m.runAgent(ctx, loop, scout, buildDiscoveryPrompt(loop, missionID), logNum, h)
	_ = resetScout(loop.ProjectDir, scout, integration)
	if res.errMsg != "" || ctx.Err() != nil {
		return res
	}
	leads, ok := parseLeads(res.output)
	if !ok {
		res.errMsg = "réponse sans ligne ATLAS_LEADS lisible : aucune piste enregistrée"
		return res
	}
	res.leads = leads
	if len(leads) == 0 {
		res.summary = "Aucune nouvelle piste sérieuse pour « " + missionLabel(loop.Proposal, missionID) + " »."
	} else {
		res.summary = fmt.Sprintf("%d piste(s) trouvée(s) pour « %s ».", len(leads), missionLabel(loop.Proposal, missionID))
	}
	return res
}

func (m *Manager) executeFix(ctx context.Context, loop Loop, p Proposal, logNum int, h *actionHandle) actionResult {
	integration := loop.Proposal.IntegrationBranch
	base, err := ensureProposalWorktree(loop.ProjectDir, p.Worktree, p.Branch, integration)
	if err != nil {
		return actionResult{exitCode: 1, errMsg: err.Error()}
	}
	// A merge left in progress by an interrupted pass is resolved by the agent.
	if p.NeedsSync && !mergeInProgress(p.Worktree) {
		if _, err := syncWithIntegration(p.Worktree, integration); err != nil {
			return actionResult{exitCode: 1, errMsg: err.Error(), baseCommit: base}
		}
	}
	res := m.runAgent(ctx, loop, p.Worktree, buildFixPrompt(loop, p), logNum, h)
	res.baseCommit = base
	if res.errMsg != "" || ctx.Err() != nil {
		return res
	}
	if files := unresolvedConflicts(p.Worktree); len(files) > 0 {
		res.errMsg = "conflit non résolu dans " + strings.Join(files, ", ")
		return res
	}
	head, err := commitProposal(p.Worktree, fmt.Sprintf("atlas #%d : %s", p.Number, p.Title))
	if err != nil {
		res.errMsg = "commit du correctif : " + err.Error()
		return res
	}
	res.head = head
	files, err := proposalFiles(p.Worktree, integration, "HEAD")
	if err != nil {
		res.errMsg = err.Error()
		return res
	}
	res.files = files
	res.fix = parseFixReport(res.output)
	if len(files) == 0 {
		res.noChange = true
		res.summary = fmt.Sprintf("#%d : aucun changement proposé.", p.Number)
		return res
	}
	if command := verifyCommandFor(&loop, p.Importance); command != "" {
		m.setActionPhase(loop.ID, h, PhaseVerifying)
		res.checks = runVerification(ctx, p.Worktree, command, proposalVerifyTimeout)
		m.setActionPhase(loop.ID, h, PhaseFixing)
	}
	res.summary = fmt.Sprintf("#%d : correctif écrit (%d fichier(s)).", p.Number, len(files))
	return res
}

// runVerification runs a project command; its result is an observed fact.
func runVerification(ctx context.Context, dir, command string, timeout time.Duration) *Verification {
	verifyCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	check := exec.CommandContext(verifyCtx, "sh", "-c", command)
	check.Dir = dir
	check.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	check.Cancel = func() error { return syscall.Kill(-check.Process.Pid, syscall.SIGKILL) }
	check.WaitDelay = 3 * time.Second
	output := &tailWriter{}
	check.Stdout = output
	check.Stderr = output
	started := time.Now()
	err := check.Run()
	text := string(output.data)
	if errors.Is(verifyCtx.Err(), context.DeadlineExceeded) {
		text += fmt.Sprintf("\n[Arrêtée par Atlas au bout de %s]", timeout)
	}
	return &Verification{DurationMs: time.Since(started).Milliseconds(), Command: command, Output: text, Passed: err == nil}
}

func (m *Manager) executeReview(ctx context.Context, loop Loop, p Proposal, logNum int, h *actionHandle) actionResult {
	integration := loop.Proposal.IntegrationBranch
	if _, err := ensureProposalWorktree(loop.ProjectDir, p.Worktree, p.Branch, integration); err != nil {
		return actionResult{exitCode: 1, errMsg: err.Error()}
	}
	diff, truncated, err := boundedDiff(p.Worktree, maxReviewDiffBytes, integration+"...HEAD")
	if err != nil {
		return actionResult{exitCode: 1, errMsg: err.Error()}
	}
	if truncated {
		diff += "\n[Diff tronqué : lis les fichiers dans le dossier pour le reste]"
	}
	res := m.runAgent(ctx, loop, p.Worktree, buildReviewPrompt(loop, p, diff), logNum, h)
	discardChanges(p.Worktree)
	if res.errMsg != "" || ctx.Err() != nil {
		return res
	}
	review, ok := parseReview(res.output)
	if !ok {
		res.errMsg = "relecture sans ligne ATLAS_REVIEW lisible"
		return res
	}
	res.review = review
	res.summary = fmt.Sprintf("#%d relue : %s.", p.Number, review.Verdict)
	return res
}

// ---- Applying results ----

func (m *Manager) applyDiscoveryLocked(loop *Loop, res actionResult, workerID, missionID string, interrupted bool, now time.Time) {
	cfg := loop.Proposal
	if interrupted || res.rateLimited || res.cliFailed {
		return
	}
	cfg.DiscoveryRuns++
	if res.errMsg != "" {
		return
	}
	known := map[string]bool{}
	for _, p := range loop.Proposals {
		known[normalizeTitle(p.Title)] = true
	}
	// Keep the most important leads when an agent returns too many.
	leads := append([]leadReport(nil), res.leads...)
	sort.SliceStable(leads, func(i, j int) bool {
		return parseImportance(leads[i].Importance) > parseImportance(leads[j].Importance)
	})
	added := 0
	for _, lead := range leads {
		if added >= maxLeadsPerDiscovery {
			break
		}
		key := normalizeTitle(lead.Title)
		if key == "" || known[key] {
			continue
		}
		known[key] = true
		cfg.NextNumber++
		p := Proposal{
			ID:            fmt.Sprintf("p%d", cfg.NextNumber),
			Number:        cfg.NextNumber,
			Kind:          normalizeKind(lead.Kind),
			Mission:       missionID,
			Title:         lead.Title,
			Problem:       boundText(lead.Problem, maxProposalText),
			Proof:         boundText(lead.Proof, maxProposalText),
			Change:        boundText(lead.Change, maxProposalText),
			Importance:    parseImportance(lead.Importance),
			ImportanceWhy: boundText(lead.ImportanceWhy, 500),
			Stage:         StageFound,
			Status:        ProposalPending,
			FoundBy:       workerID,
			CreatedAt:     now,
			UpdatedAt:     now,
		}
		if autoApproves(cfg, p.Importance) {
			p.Stage = StageFixing
			p.AutoApproved = true
		}
		loop.Proposals = append(loop.Proposals, p)
		added++
	}
	if added == 0 {
		cfg.EmptyDiscoveries++
	} else {
		cfg.EmptyDiscoveries = 0
	}
}

func (m *Manager) cleanupProposalFn(projectDir string, p *Proposal) func() {
	worktree, branch := p.Worktree, p.Branch
	p.Worktree = ""
	return func() {
		removeWorktree(projectDir, worktree)
		deleteBranch(projectDir, branch)
	}
}

func recordFailure(p *Proposal, msg string, now time.Time) {
	p.Failures++
	p.LastError = msg
	p.Interrupted = true
	p.UpdatedAt = now
	if p.Failures >= maxActionFailures {
		p.Paused = true
		p.PausedReason = "failures"
	}
}

func (m *Manager) applyFixLocked(loop *Loop, proposalID string, res actionResult, workerID string, interrupted, abandoned bool, now time.Time) []func() {
	p := findProposal(loop, proposalID)
	if p == nil {
		return nil
	}
	if p.BaseCommit == "" && res.baseCommit != "" {
		p.BaseCommit = res.baseCommit
	}
	if p.Status != ProposalPending || p.Stage != StageFixing {
		if abandoned || p.Status == ProposalRejected {
			return []func(){m.cleanupProposalFn(loop.ProjectDir, p)}
		}
		return nil
	}
	p.UpdatedAt = now
	switch {
	case interrupted || res.rateLimited:
		p.Interrupted = true
		return nil
	case res.errMsg != "":
		recordFailure(p, res.errMsg, now)
		return nil
	case res.noChange:
		p.Stage = StageDone
		p.Status = ProposalDropped
		p.FixedBy = workerID
		p.Fix = res.fix
		reason := "L’agent n’a rien modifié."
		if res.fix != nil && res.fix.Change != "" {
			reason += " " + res.fix.Change
		}
		p.LastError = boundText(reason, maxProposalText)
		p.DecidedAt = &now
		return []func(){m.cleanupProposalFn(loop.ProjectDir, p)}
	}
	p.Failures = 0
	p.LastError = ""
	p.Interrupted = false
	p.NeedsSync = false
	p.RetouchNote = ""
	p.FixedBy = workerID
	p.Files = res.files
	p.HeadCommit = res.head
	p.Fix = res.fix
	p.Checks = res.checks
	if res.checks != nil && !res.checks.Passed {
		p.FixAttempts++
		if p.FixAttempts < maxFixAttempts {
			return nil // the next agent fixes the failure
		}
		m.toDecideLocked(loop, p, now)
		return nil
	}
	p.FixAttempts = 0
	p.Reviews = nil
	p.ReviewsNeeded = reviewsFor(loop.Proposal, p.Importance, enabledWorkerCount(loop))
	if p.ReviewsNeeded > 0 {
		p.Stage = StageReview
		return nil
	}
	m.toDecideLocked(loop, p, now)
	return nil
}

func (m *Manager) applyReviewLocked(loop *Loop, proposalID string, res actionResult, workerID string, sameAgent, interrupted, abandoned bool, now time.Time) []func() {
	p := findProposal(loop, proposalID)
	if p == nil {
		return nil
	}
	if p.Status != ProposalPending || p.Stage != StageReview {
		if abandoned || p.Status == ProposalRejected {
			return []func(){m.cleanupProposalFn(loop.ProjectDir, p)}
		}
		return nil
	}
	p.UpdatedAt = now
	switch {
	case interrupted || res.rateLimited:
		return nil
	case res.errMsg != "" || res.review == nil:
		msg := res.errMsg
		if msg == "" {
			msg = "relecture sans verdict"
		}
		recordFailure(p, msg, now)
		p.Interrupted = false
		return nil
	}
	p.Failures = 0
	p.LastError = ""
	p.Reviews = append(p.Reviews, ProposalReview{By: workerID, Verdict: res.review.Verdict, Note: res.review.Note, SameAgent: sameAgent, At: now})
	if res.review.Verdict == "reject" {
		p.ReviewRejections++
		if p.ReviewRejections < maxReviewRejections {
			label := workerID
			if w := findWorkerByID(loop, workerID); w != nil {
				label = workerDisplayLabel(*w)
			}
			p.RetouchNote = "Relecture de " + label + " : " + res.review.Note
			p.Stage = StageFixing
			p.Reviews = nil
			return nil
		}
		m.toDecideLocked(loop, p, now)
		return nil
	}
	if len(p.Reviews) >= p.ReviewsNeeded {
		m.toDecideLocked(loop, p, now)
	}
	return nil
}

func (m *Manager) toDecideLocked(loop *Loop, p *Proposal, now time.Time) {
	p.Stage = StageDecide
	p.UpdatedAt = now
	if m.notify == nil {
		return
	}
	title := fmt.Sprintf("Proposition #%d à décider · %d/5", p.Number, p.Importance)
	body := fmt.Sprintf("%s — %s", filepath.Base(loop.ProjectDir), p.Title)
	if p.Checks != nil && !p.Checks.Passed {
		body += " (les tests échouent)"
	}
	notify := m.notify
	go notify(title, body)
}
