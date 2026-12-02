package autoloop

import (
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

/* ---------- Vues ---------- */

// AgentView is an agent with what it does now.
type AgentView struct {
	AgentSpec
	Family string `json:"family"`
	// Status is working, idle, paused or limited.
	Status       string     `json:"status"`
	Action       *actionRun `json:"action,omitempty"`
	LimitedUntil *time.Time `json:"limited_until,omitempty"`
	// RetryAt: the agent failed and waits before its next action.
	RetryAt *time.Time `json:"retry_at,omitempty"`
	// Context is the size of the session the current action resumed (tokens).
	Context     int64         `json:"context,omitempty"`
	LimitReason string        `json:"limit_reason,omitempty"`
	Quotas      []agent.Quota `json:"quotas,omitempty"`
}

// LoopView is what the page shows of a loop.
type LoopView struct {
	Priority         int         `json:"priority,omitempty"`
	GlobalBudget     int64       `json:"global_budget,omitempty"`
	GlobalSpent      int64       `json:"global_spent,omitempty"`
	ID               string      `json:"id"`
	Name             string      `json:"name"`
	Project          string      `json:"project"`
	ProjectName      string      `json:"project_name"`
	Base             string      `json:"base"`
	Objective        string      `json:"objective"`
	Expert           *LoopExpert `json:"expert,omitempty"`
	DeliveryMode     string      `json:"delivery_mode,omitempty"`
	DeliveryKind     string      `json:"delivery_kind,omitempty"`
	DeliveryStrategy string      `json:"delivery_strategy,omitempty"`
	ObjectiveCheck   string      `json:"objective_check,omitempty"`
	CheckCommand     string      `json:"check_command,omitempty"`
	// CheckProposal: a candidate check being tried, adopted or set aside.
	CheckProposal  *CheckProposal `json:"check_proposal,omitempty"`
	Parallel       int            `json:"parallel"`
	MaxWaiting     int            `json:"max_waiting"`
	AutoStart      bool           `json:"auto_start"`
	DailyBudget    int64          `json:"daily_budget,omitempty"`
	Mode           string         `json:"mode"`
	PlanStatus     string         `json:"plan_status,omitempty"`
	PlanSummary    string         `json:"plan_summary,omitempty"`
	PlanNote       string         `json:"plan_note,omitempty"`
	AllowTestEdits bool           `json:"allow_test_edits"`
	Forbidden      []string       `json:"forbidden"`
	MaxFiles       int            `json:"max_files,omitempty"`
	Metrics        []Metric       `json:"metrics"`
	Models         []ModelStat    `json:"models"`
	State          string         `json:"state"`
	StateNote      string         `json:"state_note,omitempty"`
	OwnerName      string         `json:"owner_name,omitempty"`
	Agents         []AgentView    `json:"agents"`
	Tasks          []Task         `json:"tasks"`
	Checking       bool           `json:"checking"`
	Spent          Spending       `json:"spent"`
	SpentToday     int64          `json:"spent_today"`
	Created        time.Time      `json:"created"`
	Updated        time.Time      `json:"updated"`
}

func (m *Manager) viewLocked(l *Loop) LoopView {
	now := m.opts.Now()
	v := LoopView{
		Priority: l.Priority, GlobalBudget: m.budgets[l.Owner], GlobalSpent: m.spentByOwnerLocked(l.Owner, now),
		ID: l.ID, Name: l.Name, Project: l.Project, ProjectName: projectName(l.Project), Base: l.Base,
		Objective: l.Objective, DeliveryKind: l.DeliveryKind, DeliveryMode: l.DeliveryMode, DeliveryStrategy: l.DeliveryStrategy, ObjectiveCheck: l.ObjectiveCheck, CheckCommand: l.CheckCommand, Parallel: l.Parallel, MaxWaiting: l.MaxWaiting,
		AutoStart: l.AutoStart, DailyBudget: l.DailyBudget, State: l.State, StateNote: l.StateNote, OwnerName: l.OwnerName,
		Spent: l.Spent, SpentToday: l.Spent.dayWeighted(now), Created: l.Created, Updated: l.Updated,
		Mode: firstNonEmpty(l.Mode, ModeFix), PlanStatus: l.PlanStatus, PlanSummary: l.PlanSummary, PlanNote: l.PlanNote,
		AllowTestEdits: l.AllowTestEdits, Forbidden: append([]string{}, l.Forbidden...), MaxFiles: l.MaxFiles,
		Metrics: append([]Metric{}, l.Metrics...), Models: l.modelStats(),
	}
	if l.Expert != nil {
		e := *l.Expert
		// The skill's text goes to the agents, not with every change of the loops.
		e.SkillText = ""
		v.Expert = &e
	}
	if l.CheckProposal != nil && l.CheckProposal.Status != ProposalDeclined {
		p := *l.CheckProposal
		v.CheckProposal = &p
	}
	run := m.runs[l.ID]
	if run != nil {
		v.Checking = run.checking || run.checkingObjective
	}
	for _, a := range l.Agents {
		av := AgentView{AgentSpec: a, Family: a.Family(), Status: "idle"}
		if st := m.limits[a.AccountKey()]; st != nil {
			av.Quotas = append([]agent.Quota(nil), st.Quotas...)
			if st.Until.After(now) {
				until := st.Until
				av.LimitedUntil = &until
				av.LimitReason = st.Reason
			}
		}
		_, blocked := m.headroomLocked(a)
		if at := m.retryAtLocked(l.ID, a.ID); !at.IsZero() {
			av.RetryAt = &at
		}
		switch {
		case run != nil && run.actions[a.ID] != nil:
			ar := *run.actions[a.ID]
			ar.Live = append([]string(nil), ar.Live...)
			av.Action = &ar
			av.Status = "working"
			if sess, ok := l.Sessions[sessionKey(a.ID, sessionRole(ar.Kind))]; ok {
				av.Context = sess.Context
			}
		case a.Paused:
			av.Status = "paused"
		case blocked:
			av.Status = "limited"
		case av.RetryAt != nil:
			av.Status = "retry"
		}
		v.Agents = append(v.Agents, av)
	}
	holds := mergeHolds(l)
	v.Tasks = make([]Task, 0, len(l.Tasks))
	for _, t := range l.Tasks {
		task := *t
		task.OutsideAll = t.OutsideOnly() && (t.State == TaskLead || t.State == TaskApproved || t.State == TaskFailed)
		if _, held := holds[t.ID]; held {
			task.Disputed, task.HeldBy = t.Contested(), 0
			if !task.Disputed {
				task.HeldBy = holds[t.ID]
			}
		}
		v.Tasks = append(v.Tasks, task)
	}
	return v
}

// List returns the loops the caller can see, most recently created first.
func (m *Manager) List(c Caller) []LoopView {
	m.mu.Lock()
	defer m.mu.Unlock()
	var out []LoopView
	for _, l := range m.loops {
		if canAccess(l, c) {
			out = append(out, m.viewLocked(l))
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Created.After(out[j].Created) })
	return out
}

// Get returns one loop.
func (m *Manager) Get(id string, c Caller) (*LoopView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.getLocked(id, c)
	if err != nil {
		return nil, err
	}
	v := m.viewLocked(l)
	return &v, nil
}

/* ---------- Marche / arrêt ---------- */

// Start runs a loop.
func (m *Manager) Start(id string, c Caller) (*LoopView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.getLocked(id, c)
	if err != nil {
		return nil, err
	}
	m.startLoopLocked(l)
	if err := m.saveLocked(); err != nil {
		return nil, err
	}
	v := m.viewLocked(l)
	return &v, nil
}

func (m *Manager) startLoopLocked(l *Loop) {
	if l.State != LoopRunning {
		l.State, l.StateNote = LoopRunning, ""
		// A restart deserves a fresh look by every family.
		l.EmptyScouts = map[string]int{}
		l.Updated = m.opts.Now()
	}
	m.startLocked(l.ID)
	m.wakeLocked(l.ID)
}

// Stop stops a loop now. Tasks being coded go back in the queue with their partial
// work kept on their branch.
func (m *Manager) Stop(id string, c Caller) (*LoopView, error) {
	m.mu.Lock()
	l, err := m.getLocked(id, c)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	run := m.stopLoopLocked(l)
	m.mu.Unlock()
	if run != nil {
		run.stop()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	_ = m.saveLocked()
	v := m.viewLocked(l)
	return &v, nil
}

func (m *Manager) stopLoopLocked(l *Loop) *loopRun {
	l.State, l.StateNote = LoopStopped, ""
	l.Updated = m.opts.Now()
	run := m.runs[l.ID]
	delete(m.runs, l.ID)
	return run
}

// SetProject starts or stops every loop of a project the caller can access.
func (m *Manager) SetProject(project string, on bool, c Caller) ([]LoopView, error) {
	project = strings.TrimSpace(project)
	m.mu.Lock()
	var runs []*loopRun
	var touched []*Loop
	for _, l := range m.loops {
		if l.Project != project || !canAccess(l, c) {
			continue
		}
		touched = append(touched, l)
		if on {
			m.startLoopLocked(l)
		} else if run := m.stopLoopLocked(l); run != nil {
			runs = append(runs, run)
		}
	}
	m.mu.Unlock()
	if len(touched) == 0 {
		return nil, ErrNotFound
	}
	var wg sync.WaitGroup
	for _, r := range runs {
		wg.Add(1)
		go func(r *loopRun) { defer wg.Done(); r.stop() }(r)
	}
	wg.Wait()
	m.mu.Lock()
	defer m.mu.Unlock()
	_ = m.saveLocked()
	out := make([]LoopView, 0, len(touched))
	for _, l := range touched {
		out = append(out, m.viewLocked(l))
	}
	return out, nil
}

/* ---------- Agents ---------- */

// AgentRequest pauses, resumes, removes, adds or configures an agent.
type AgentRequest struct {
	LoopID  string `json:"loop_id"`
	AgentID string `json:"agent_id,omitempty"`
	Action  string `json:"action"` // pause, resume, remove, add, configure
	AgentInput
}

// AgentAction changes the agents of a loop live.
func (m *Manager) AgentAction(req AgentRequest, c Caller) (*LoopView, error) {
	m.mu.Lock()
	l, err := m.getLocked(req.LoopID, c)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	var cancelled *actionRun
	if run := m.runs[l.ID]; run != nil {
		cancelled = run.actions[req.AgentID]
	}
	switch req.Action {
	case "add":
		specs, err := buildAgents([]AgentInput{req.AgentInput})
		if err != nil {
			m.mu.Unlock()
			return nil, err
		}
		if l.agentSpec(specs[0].ID) != nil {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w : cet agent travaille déjà sur la boucle", ErrConflict)
		}
		l.Agents = append(l.Agents, specs[0])
		l.Parallel++
		cancelled = nil
	case "configure":
		a := l.agentSpec(req.AgentID)
		if a == nil {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w : agent inconnu", ErrInvalid)
		}
		model, effort, err := validateAgentConfig(req.Model, req.Effort)
		if err != nil {
			m.mu.Unlock()
			return nil, err
		}
		changed := a.Model != model || a.Effort != effort
		a.Model = model
		a.Effort = effort
		// Never abort an in-flight turn: the next turn picks up the new model/effort.
		cancelled = nil
		if changed {
			desc := "défaut du compte"
			if model != "" {
				desc = model
			}
			if effort != "" {
				desc += " (" + effort + ")"
			}
			m.decide(l.ID, "réglage", fmt.Sprintf("%s passe sur %s.", agentName(*a), desc), 0)
		}
	case "pause", "resume":
		a := l.agentSpec(req.AgentID)
		if a == nil {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w : agent inconnu", ErrInvalid)
		}
		a.Paused = req.Action == "pause"
		if !a.Paused {
			cancelled = nil
		}
	case "remove":
		if l.agentSpec(req.AgentID) == nil {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w : agent inconnu", ErrInvalid)
		}
		if len(l.Agents) == 1 {
			m.mu.Unlock()
			return nil, fmt.Errorf("%w : une boucle garde au moins un agent", ErrConflict)
		}
		kept := l.Agents[:0]
		for _, a := range l.Agents {
			if a.ID != req.AgentID {
				kept = append(kept, a)
			}
		}
		l.Agents = kept
		l.Parallel = clampInt(l.Parallel, 1, len(l.Agents))
		l.Sessions.ForgetAgent(req.AgentID)
		go removeWorkspace(l.Project, m.wsPath(l.ID, req.AgentID))
	default:
		m.mu.Unlock()
		return nil, fmt.Errorf("%w : action inconnue", ErrInvalid)
	}
	l.Updated = m.opts.Now()
	if cancelled != nil && cancelled.cancel != nil {
		cancelled.cancel()
	}
	err = m.saveLocked()
	m.wakeLocked(l.ID)
	v := m.viewLocked(l)
	m.mu.Unlock()
	return &v, err
}

/* ---------- Tâches ---------- */

// TaskRequest is a decision on a task.
type TaskRequest struct {
	LoopID string `json:"loop_id"`
	TaskID string `json:"task_id"`
	// Action is approve, reject, merge, rework, retry or restore.
	Action   string `json:"action"`
	Note     string `json:"note,omitempty"`
	Reserved bool   `json:"reserved,omitempty"`
}

// TaskAction applies the user's decision on a task.
func (m *Manager) TaskAction(req TaskRequest, c Caller) (*LoopView, error) {
	if req.Action == "replay_evaluation" {
		return m.replayEvaluation(req, c)
	}
	if req.Action == "recheck" || req.Action == "prepare_revert" {
		return m.followUp(req, c)
	}
	if req.Action == "merge" {
		return m.merge(req.LoopID, []string{req.TaskID}, c)
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.getLocked(req.LoopID, c)
	if err != nil {
		return nil, err
	}
	t := l.task(req.TaskID)
	if t == nil {
		return nil, fmt.Errorf("%w : tâche introuvable", ErrNotFound)
	}
	now := m.opts.Now()
	note := shortText(strings.TrimSpace(req.Note), 1500)
	run := m.runs[l.ID]
	switch req.Action {
	case "approve":
		if t.State != TaskLead {
			return nil, fmt.Errorf("%w : cette piste n’attend pas de feu vert", ErrConflict)
		}
		checkFiles(l)
		if t.OutsideOnly() {
			return nil, outsideError(t)
		}
		t.State = TaskApproved
		if note != "" {
			t.Note = "Précision de l’utilisateur : " + note
		}
	case "evaluation_merge", "evaluation_ask", "evaluation_stop":
		if t.Evaluation != nil {
			return nil, fmt.Errorf("%w : ce cas est déjà enregistré", ErrConflict)
		}
		base, candidate := t.Base, t.Candidate
		command := ""
		if t.Experiment != nil {
			base, candidate, command = t.Experiment.Base, t.Experiment.Candidate, t.Experiment.Command
		}
		for label, hash := range map[string]string{"base": base, "candidate": candidate} {
			if hash != "" {
				if commit, err := revParse(l.Project, hash); err == nil {
					if _, err := git(l.Project, "update-ref", "refs/atlas/evaluation/"+l.ID+"/"+t.ID+"/"+label, commit); err != nil {
						return nil, err
					}
				}
			}
		}
		t.Evaluation = &EvaluationCase{
			Command:  command,
			Expected: strings.TrimPrefix(req.Action, "evaluation_"), Note: note, At: now,
			Base: base, Candidate: candidate, Reserved: req.Reserved,
			Decisions: []StrategyDecision{decideStrategy(l, t, StrategyStandard, now), decideStrategy(l, t, StrategyDouble, now)},
		}
	case "confirmed", "regression":
		if t.State != TaskMerged {
			return nil, fmt.Errorf("%w : la tâche doit avoir été fusionnée", ErrConflict)
		}
		head, _ := revParse(l.Project, "refs/heads/"+l.Base)
		t.Observations = append(t.Observations, DeliveryObservation{Outcome: req.Action, Note: note, Commit: head, At: now})
	case "reject":
		if !t.Open() || t.State == TaskCoding {
			if t.State == TaskCoding && run != nil {
				for _, a := range run.actions {
					if a.TaskID == t.ID && a.cancel != nil {
						a.cancel()
					}
				}
			} else if !t.Open() {
				return nil, fmt.Errorf("%w : tâche déjà close", ErrConflict)
			}
		}
		if t.CoderModel != "" {
			l.modelStat(ActFix, cliOf(t.CodedBy), t.CoderModel).Rejected++
		}
		t.State = TaskRejected
		t.HumanDecision = "reject"
		t.RejectReason = note
		if t.FoundBy == SourceAtlas {
			l.CheckSnoozed = l.CheckedHead
		}
		if note != "" {
			l.RefusedHints = append(l.RefusedHints, t.Title+" : "+note)
			if len(l.RefusedHints) > 30 {
				l.RefusedHints = l.RefusedHints[len(l.RefusedHints)-30:]
			}
		}
		if t.Branch != "" {
			go deleteBranch(l.Project, t.Branch)
		}
	case "rework":
		if t.State != TaskReady && t.State != TaskFailed {
			return nil, fmt.Errorf("%w : seule une tâche terminée peut être retouchée", ErrConflict)
		}
		if note == "" {
			return nil, fmt.Errorf("%w : dis ce qu’il faut changer", ErrInvalid)
		}
		t.State = TaskApproved
		t.Attempts = 0
		t.HumanDecision = "ask"
		t.Note = "Retouche demandée par l’utilisateur : " + note
	case "retry":
		if t.State != TaskFailed {
			return nil, fmt.Errorf("%w : seule une tâche en échec peut être relancée", ErrConflict)
		}
		t.State = TaskApproved
		t.Attempts = 0
	case "restore":
		if t.State != TaskRejected && t.State != TaskDropped {
			return nil, fmt.Errorf("%w : rien à rétablir", ErrConflict)
		}
		t.State = TaskLead
		t.RejectReason = ""
		t.Branch = ""
	default:
		return nil, fmt.Errorf("%w : action inconnue", ErrInvalid)
	}
	t.Updated = now
	if t.State == TaskApproved && l.State == LoopFinished {
		l.State = LoopRunning
		m.startLocked(l.ID)
	}
	autoApprove(l, now)
	if err := m.saveLocked(); err != nil {
		return nil, err
	}
	m.wakeLocked(l.ID)
	v := m.viewLocked(l)
	return &v, nil
}

// MergeAll merges the ready tasks of a loop, in their order. A task the reviewers
// refused twice is also "ready", for the user to decide: it is left out, with the
// steps built on it, so that a lot never merges what a reviewer refused.
func (m *Manager) MergeAll(loopID string, c Caller) (*LoopView, error) {
	m.mu.Lock()
	l, err := m.getLocked(loopID, c)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	holds := mergeHolds(l)
	var ready []*Task
	for _, t := range l.Tasks {
		if _, held := holds[t.ID]; t.State == TaskReady && !held {
			ready = append(ready, t)
		}
	}
	sort.SliceStable(ready, func(i, j int) bool {
		oi, oj := ready[i].Order, ready[j].Order
		if oi > 0 && oj > 0 && oi != oj {
			return oi < oj
		}
		return false
	})
	ids := make([]string, 0, len(ready))
	for _, t := range ready {
		ids = append(ids, t.ID)
	}
	m.mu.Unlock()
	if len(ids) == 0 {
		if len(holds) > 0 {
			return nil, fmt.Errorf("%w : les tâches prêtes sont contestées par un relecteur, ou construites sur une tâche contestée. Décide-les une par une", ErrConflict)
		}
		return nil, fmt.Errorf("%w : aucune tâche prête", ErrConflict)
	}
	return m.merge(loopID, ids, c)
}

// Diff returns a task's change against its base.
func (m *Manager) Diff(loopID, taskID string, c Caller) (stat, patch string, truncated bool, err error) {
	m.mu.Lock()
	l, err := m.getLocked(loopID, c)
	if err != nil {
		m.mu.Unlock()
		return "", "", false, err
	}
	t := l.task(taskID)
	if t == nil {
		m.mu.Unlock()
		return "", "", false, fmt.Errorf("%w : tâche introuvable", ErrNotFound)
	}
	project, base, branch, mergeCommit := l.Project, l.Base, t.Branch, t.MergeCommit
	taskBase, candidate := t.Base, t.Candidate
	m.mu.Unlock()
	if mergeCommit != "" && taskBase != "" && containsCommit(project, mergeCommit, candidate) {
		stat, patch, truncated = diffOf(project, taskBase, candidate, 256*1024)
		return stat, patch, truncated, nil
	}
	if mergeCommit != "" {
		stat, _ = git(project, "show", "--stat=100", "--format=", "-m", "--first-parent", mergeCommit)
		patch, _ = git(project, "show", "--format=", "-m", "--first-parent", mergeCommit)
		if len(patch) > 256*1024 {
			return stat, patch[:256*1024], true, nil
		}
		return stat, patch, false, nil
	}
	if branch == "" || !branchExists(project, branch) {
		return "", "", false, nil
	}
	stat, patch, truncated = diffOf(project, base, branch, 256*1024)
	return stat, patch, truncated, nil
}

func cliOf(agentID string) string {
	if i := strings.IndexByte(agentID, ':'); i > 0 {
		return agentID[:i]
	}
	return agentID
}
