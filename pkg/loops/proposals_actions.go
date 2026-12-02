package loops

import (
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"
)

// ProposalActionRequest is a user decision on one proposal.
type ProposalActionRequest struct {
	LoopID     string `json:"loop_id"`
	ProposalID string `json:"proposal_id"`
	// Action is approve, ignore, accept, reject, retouch, pause, resume or importance.
	Action     string `json:"action"`
	Note       string `json:"note,omitempty"`
	Importance int    `json:"importance,omitempty"`
}

// ProposalSettingsRequest changes the settings a running loop can take live.
type ProposalSettingsRequest struct {
	ID              string `json:"id"`
	AutoAcceptLeads *int   `json:"auto_accept_leads,omitempty"`
	MaxWaiting      *int   `json:"max_waiting,omitempty"`
	CrossReview     *bool  `json:"cross_review,omitempty"`
	MaxParallel     *int   `json:"max_parallel,omitempty"`
}

// ProposalDiffResponse is the full change of one proposal.
type ProposalDiffResponse struct {
	LoopID     string `json:"loop_id"`
	ProposalID string `json:"proposal_id"`
	Diff       string `json:"diff"`
	Truncated  bool   `json:"truncated,omitempty"`
}

func (m *Manager) gitLock(loopID string) *sync.Mutex {
	m.gitMu.Lock()
	defer m.gitMu.Unlock()
	if m.gitLocks == nil {
		m.gitLocks = map[string]*sync.Mutex{}
	}
	l := m.gitLocks[loopID]
	if l == nil {
		l = &sync.Mutex{}
		m.gitLocks[loopID] = l
	}
	return l
}

func (m *Manager) proposalLoopLocked(loopID, ownerID string, isAdmin bool) (*Loop, error) {
	loop, ok := m.loops[loopID]
	if !ok {
		return nil, ErrNotFound
	}
	if !canAccess(loop, ownerID, isAdmin) {
		return nil, ErrForbidden
	}
	if loop.Mode != ModeProposals || loop.Proposal == nil {
		return nil, fmt.Errorf("%w: cette boucle ne fonctionne pas par propositions", ErrInvalid)
	}
	return loop, nil
}

func remember(loop *Loop, line string) {
	loop.Memory = boundedMemory(strings.TrimSpace(loop.Memory + "\n" + line))
}

// ProposalAction applies a user decision. Accepting merges the proposal into
// the loop's integration branch; nothing is pushed.
func (m *Manager) ProposalAction(req ProposalActionRequest, ownerID string, isAdmin bool) (*Loop, error) {
	action := strings.TrimSpace(req.Action)
	note := strings.TrimSpace(req.Note)
	if len(note) > maxProposalText {
		return nil, fmt.Errorf("%w: note trop longue", ErrInvalid)
	}
	if action == "accept" {
		return m.acceptProposal(req, ownerID, isAdmin)
	}

	m.mu.Lock()
	loop, err := m.proposalLoopLocked(req.LoopID, ownerID, isAdmin)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	p := findProposal(loop, req.ProposalID)
	if p == nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: proposition introuvable", ErrNotFound)
	}
	now := time.Now()
	run := m.active[loop.ID]
	var handle *actionHandle
	if run != nil {
		handle = run.actions[p.ID]
	}
	isActive := handle != nil
	if p.Status != ProposalPending {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: cette proposition est déjà traitée", ErrConflict)
	}
	var cleanup func()
	switch action {
	case "approve":
		if p.Stage != StageFound {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w: seule une piste repérée peut partir en correction", ErrConflict)
		}
		p.Stage = StageFixing
		p.Paused = false
		p.PausedReason = ""
	case "ignore", "reject":
		if p.Stage == StageFound {
			p.Status = ProposalIgnored
		} else {
			p.Status = ProposalRejected
		}
		p.Stage = StageDone
		p.Paused = false
		p.RejectReason = note
		p.DecidedAt = &now
		line := "Refusée par l’utilisateur : " + p.Title
		if note != "" {
			line += " — " + note
		}
		remember(loop, line)
		if isActive {
			// The runner removes the branch once the agent has stopped.
			handle.abandoned = true
			handle.cancel()
		} else if p.Branch != "" {
			cleanup = m.cleanupProposalFn(loop.ProjectDir, p)
		}
	case "retouch":
		if p.Stage != StageDecide {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w: seule une proposition à décider peut être retouchée", ErrConflict)
		}
		if note == "" {
			note = "Reprends ce correctif : l’utilisateur ne l’a pas accepté tel quel."
		}
		p.Stage = StageFixing
		p.RetouchNote = note
		p.Reviews = nil
		p.ReviewRejections = 0
		p.FixAttempts = 0
		p.Failures = 0
		p.Paused = false
		p.PausedReason = ""
	case "pause":
		if p.Stage != StageFound && p.Stage != StageFixing && p.Stage != StageReview {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w: seule une action en attente ou en cours peut être mise en pause", ErrConflict)
		}
		p.Paused = true
		p.PausedReason = "user"
		if isActive {
			handle.paused = true
			handle.cancel()
		}
	case "resume":
		if !p.Paused {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w: cette proposition n’est pas en pause", ErrConflict)
		}
		p.Paused = false
		p.PausedReason = ""
		p.Failures = 0
		p.LastError = ""
	case "importance":
		if req.Importance < 1 || req.Importance > 5 {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w: l’importance va de 1 à 5", ErrInvalid)
		}
		p.Importance = req.Importance
		p.ImportanceByUser = true
	default:
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: action inconnue (%s)", ErrInvalid, action)
	}
	p.UpdatedAt = now
	applyAutoApproveLocked(loop, now)
	loop.UpdatedAt = now
	if err := m.saveLocked(); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	signalWake(run)
	res := cloneLoop(loop, run)
	restart := run == nil && givesWork(action) && endedByItself(loop)
	m.mu.Unlock()
	if cleanup != nil {
		cleanup()
	}
	if restart {
		return m.restartForWork(req.LoopID, ownerID, isAdmin, &res)
	}
	return &res, nil
}

func givesWork(action string) bool {
	return action == "approve" || action == "retouch" || action == "resume"
}

// endedByItself is true when the loop stopped because it had nothing left to
// do. A loop the user stopped or paused stays as it is.
func endedByItself(loop *Loop) bool {
	return loop.Status == StatusCompleted && loop.Outcome == "waiting_work"
}

// restartForWork restarts a loop that ended for lack of work once a decision
// gives it something to do again.
func (m *Manager) restartForWork(id, ownerID string, isAdmin bool, fallback *Loop) (*Loop, error) {
	started, err := m.Start(id, ownerID, isAdmin)
	if err != nil {
		return fallback, nil
	}
	return started, nil
}

func (m *Manager) acceptProposal(req ProposalActionRequest, ownerID string, isAdmin bool) (*Loop, error) {
	lock := m.gitLock(req.LoopID)
	lock.Lock()
	defer lock.Unlock()

	m.mu.Lock()
	loop, err := m.proposalLoopLocked(req.LoopID, ownerID, isAdmin)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	p := findProposal(loop, req.ProposalID)
	if p == nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: proposition introuvable", ErrNotFound)
	}
	if p.Status != ProposalPending || p.Stage != StageDecide {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: seule une proposition à décider peut être acceptée", ErrConflict)
	}
	projectDir := loop.ProjectDir
	integration := loop.Proposal.IntegrationBranch
	branch := p.Branch
	message := fmt.Sprintf("atlas : accepte #%d %s", p.Number, p.Title)
	m.mu.Unlock()

	if branch == "" || !branchExists(projectDir, branch) {
		return nil, fmt.Errorf("%w: la branche de cette proposition n’existe plus", ErrConflict)
	}
	commit, mergeErr := mergeIntoIntegration(projectDir, integration, branch, message)

	m.mu.Lock()
	loop, err = m.proposalLoopLocked(req.LoopID, ownerID, isAdmin)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	p = findProposal(loop, req.ProposalID)
	if p == nil {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: proposition introuvable", ErrNotFound)
	}
	now := time.Now()
	run := m.active[loop.ID]
	if mergeErr != nil {
		if errors.Is(mergeErr, errMergeConflict) {
			// Another accepted proposal touched the same lines: the next agent
			// merges the integration branch and resolves the conflict.
			p.Stage = StageFixing
			p.NeedsSync = true
			p.RetouchNote = "La fusion dans " + integration + " est en conflit avec des propositions déjà acceptées : intègre-les et garde les deux intentions."
			p.Reviews = nil
			p.ReviewRejections = 0
			p.FixAttempts = 0
			p.UpdatedAt = now
			loop.UpdatedAt = now
			_ = m.saveLocked()
			signalWake(run)
			restart := run == nil && endedByItself(loop)
			m.mu.Unlock()
			if restart {
				_, _ = m.restartForWork(req.LoopID, ownerID, isAdmin, nil)
			}
			return nil, fmt.Errorf("%w: conflit avec des propositions déjà acceptées, la proposition repart en correction", ErrConflict)
		}
		m.mu.Unlock()
		return nil, mergeErr
	}
	p.Stage = StageDone
	p.Status = ProposalAccepted
	p.MergeCommit = commit
	p.DecidedAt = &now
	p.UpdatedAt = now
	remember(loop, "Acceptée par l’utilisateur : "+p.Title)
	cleanup := m.cleanupProposalFn(projectDir, p)
	loop.UpdatedAt = now
	saveErr := m.saveLocked()
	signalWake(run)
	res := cloneLoop(loop, run)
	m.mu.Unlock()
	cleanup()
	if saveErr != nil {
		return nil, saveErr
	}
	return &res, nil
}

// UpdateProposalSettings changes settings while the loop runs.
func (m *Manager) UpdateProposalSettings(req ProposalSettingsRequest, ownerID string, isAdmin bool) (*Loop, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	loop, err := m.proposalLoopLocked(req.ID, ownerID, isAdmin)
	if err != nil {
		return nil, err
	}
	cfg := *loop.Proposal
	if req.AutoAcceptLeads != nil {
		cfg.AutoAcceptLeads = *req.AutoAcceptLeads
	}
	if req.MaxWaiting != nil {
		cfg.MaxWaiting = *req.MaxWaiting
		if cfg.MaxWaiting == 0 {
			return nil, fmt.Errorf("%w: nombre de propositions en attente invalide (1 à %d)", ErrInvalid, maxMaxWaiting)
		}
	}
	if req.CrossReview != nil {
		cfg.CrossReview = *req.CrossReview
	}
	if req.MaxParallel != nil {
		cfg.MaxParallel = *req.MaxParallel
	}
	if err := validateProposalConfig(&cfg); err != nil {
		return nil, err
	}
	now := time.Now()
	loop.Proposal = &cfg
	applyAutoApproveLocked(loop, now)
	loop.UpdatedAt = now
	if err := m.saveLocked(); err != nil {
		return nil, err
	}
	run := m.active[loop.ID]
	signalWake(run)
	res := cloneLoop(loop, run)
	return &res, nil
}

// ProposalDiff returns the full diff of a proposal against the integration
// branch, or the merged change once accepted.
func (m *Manager) ProposalDiff(loopID, proposalID, ownerID string, isAdmin bool) (ProposalDiffResponse, error) {
	m.mu.Lock()
	loop, err := m.proposalLoopLocked(loopID, ownerID, isAdmin)
	if err != nil {
		m.mu.Unlock()
		return ProposalDiffResponse{}, err
	}
	p := findProposal(loop, proposalID)
	if p == nil {
		m.mu.Unlock()
		return ProposalDiffResponse{}, fmt.Errorf("%w: proposition introuvable", ErrNotFound)
	}
	projectDir, integration := loop.ProjectDir, loop.Proposal.IntegrationBranch
	branch, merge := p.Branch, p.MergeCommit
	m.mu.Unlock()

	resp := ProposalDiffResponse{LoopID: loopID, ProposalID: proposalID}
	var diff string
	var truncated bool
	switch {
	case merge != "":
		diff, truncated, err = boundedDiff(projectDir, maxProposalDiffBytes, merge+"^1", merge)
	case branch != "" && branchExists(projectDir, branch):
		diff, truncated, err = boundedDiff(projectDir, maxProposalDiffBytes, integration+"..."+branch)
	default:
		return resp, nil
	}
	if err != nil {
		return resp, err
	}
	resp.Diff, resp.Truncated = diff, truncated
	return resp, nil
}

// prepareProposalCreate fills a new proposals loop from its settings.
func prepareProposalCreate(req *CreateRequest) error {
	if req.Proposal == nil {
		return fmt.Errorf("%w: réglages des propositions requis", ErrInvalid)
	}
	cfg := *req.Proposal
	cfg.Missions = append([]string(nil), req.Proposal.Missions...)
	if err := validateProposalConfig(&cfg); err != nil {
		return err
	}
	// Bookkeeping fields belong to the server.
	cfg.IntegrationBranch, cfg.BaseRef = "", ""
	cfg.NextNumber, cfg.DiscoveryRuns, cfg.EmptyDiscoveries = 0, 0, 0
	req.Proposal = &cfg
	req.Mode = ModeProposals
	req.Prompt = proposalPrompt(&cfg)
	switch req.RotationMode {
	case "":
		req.RotationMode = "each"
	case "each", "quota":
	default:
		return fmt.Errorf("%w: mode de relais inconnu", ErrInvalid)
	}
	f := false
	req.StopWhenDone = &f
	req.UseWorktree = false
	return nil
}

// applyProposalUpdateLocked edits the settings of an inactive proposals loop.
func applyProposalUpdateLocked(loop *Loop, req UpdateRequest) error {
	if req.Proposal != nil {
		cfg := *req.Proposal
		cfg.Missions = append([]string(nil), req.Proposal.Missions...)
		if err := validateProposalConfig(&cfg); err != nil {
			return err
		}
		prev := loop.Proposal
		cfg.IntegrationBranch, cfg.BaseRef = prev.IntegrationBranch, prev.BaseRef
		cfg.NextNumber, cfg.DiscoveryRuns = prev.NextNumber, prev.DiscoveryRuns
		cfg.EmptyDiscoveries = 0
		loop.Proposal = &cfg
		loop.Prompt = proposalPrompt(&cfg)
	}
	switch req.RotationMode {
	case "":
	case "each", "quota":
		loop.RotationMode = req.RotationMode
	default:
		return fmt.Errorf("%w: mode de relais inconnu", ErrInvalid)
	}
	loop.VerifyCommand = strings.TrimSpace(req.VerifyCommand)
	loop.TimeLimitMinutes = req.TimeLimitMinutes
	return nil
}
