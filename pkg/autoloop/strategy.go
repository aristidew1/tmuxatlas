package autoloop

import (
	"fmt"
	"os"
	"path/filepath"
	"time"
)

const (
	StrategyStandard = "review"
	StrategyDouble   = "double_review"
)

type StrategyDecision struct {
	Proof    *DeliveryProof `json:"proof,omitempty"`
	Version  int            `json:"version"`
	Strategy string         `json:"strategy"`
	Action   string         `json:"action"`
	Reason   string         `json:"reason"`
	At       time.Time      `json:"at"`
}

type EvaluationCase struct {
	Replays   []string           `json:"replays,omitempty"`
	Command   string             `json:"command,omitempty"`
	Replay    *Experiment        `json:"replay,omitempty"`
	Expected  string             `json:"expected"`
	Note      string             `json:"note,omitempty"`
	At        time.Time          `json:"at"`
	Reserved  bool               `json:"reserved,omitempty"`
	Candidate string             `json:"candidate,omitempty"`
	Base      string             `json:"base,omitempty"`
	Decisions []StrategyDecision `json:"decisions"`
}

type DeliveryObservation struct {
	Outcome string    `json:"outcome"`
	Note    string    `json:"note,omitempty"`
	Commit  string    `json:"commit,omitempty"`
	Check   *Check    `json:"check,omitempty"`
	At      time.Time `json:"at"`
}

func decideStrategy(l *Loop, t *Task, strategy string, now time.Time) StrategyDecision {
	d := StrategyDecision{Version: t.Version, Strategy: strategy, Action: "ask", At: now}
	switch {
	case t.State == TaskDropped:
		d.Action, d.Reason = "stop", "La tâche a été clôturée sans correctif."
	case !objectiveDemonstrated(l, t):
		d.Reason = "Le gain ciblé reste à démontrer."
	case t.LastCheck == nil || !t.LastCheck.Passed || t.LastCheck.Command != l.CheckCommand:
		d.Reason = "Les contrôles généraux restent à confirmer."
	default:
		families := map[string]bool{}
		for _, r := range t.Reviews {
			if r.Round != t.Version {
				continue
			}
			if !r.Approve {
				d.Reason = "Une relecture a demandé une retouche."
				return d
			}
			if !r.SameFamily && r.Family != t.CoderFamily {
				families[r.Family] = true
			}
		}
		required := t.RequiredReviews()
		if strategy == StrategyDouble {
			required = 2
		}
		if len(families) < required {
			d.Reason = fmt.Sprintf("%d relecture(s) indépendante(s) sur %d.", len(families), required)
		} else {
			d.Action, d.Reason = "merge", "Gain ciblé, contrôle général vert et relectures indépendantes."
		}
	}
	return d
}

func policyMatches(l *Loop, t *Task) bool {
	return l.DeliveryKind == t.Kind && t.Kind != "" && t.Kind != "revert"
}

// Called with the manager lock held. The delivery worker independently checks the
// policy again before staging and immediately before applying a tested commit.
func (m *Manager) predictDeliveryLocked(l *Loop, t *Task) {
	if l.DeliveryMode == "" || l.DeliveryMode == "manual" || !policyMatches(l, t) {
		return
	}
	strategy := firstNonEmpty(l.DeliveryStrategy, StrategyStandard)
	decision := decideStrategy(l, t, strategy, m.opts.Now())
	intent := deliveryIntent(l.DeliveryMode)
	if decision.Action != "merge" {
		t.Prediction = &decision
		return
	}
	if intent == predictDelivery {
		decision.Action, decision.Reason = "pending", "Atlas vérifie la combinaison sans déplacer la cible."
	}
	t.Prediction = &decision
	loopID, taskID, owner, version := l.ID, t.ID, l.Owner, t.Version
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		if _, err := m.mergeTasks(loopID, []string{taskID}, Caller{ID: owner}, intent); err != nil {
			if intent == predictDelivery {
				m.mu.Lock()
				defer m.mu.Unlock()
				if loop := m.loops[loopID]; loop != nil {
					task := loop.task(taskID)
					if task != nil && task.State == TaskReady && task.Version == version && task.HumanDecision == "" && task.Prediction != nil && task.Prediction.Action == "pending" {
						task.Prediction = &StrategyDecision{Version: version, Strategy: strategy, Action: "ask", Reason: err.Error(), At: m.opts.Now()}
						_ = m.saveLocked()
					}
				}
			} else {
				m.decide(loopID, "fusion automatique", err.Error(), 0)
			}
		}
	}()
}

// Replay uses the case's frozen revisions, leaving strategy decisions and human
// labels available for comparison even when a historical scenario is missing.
func (m *Manager) replayEvaluation(req TaskRequest, c Caller) (*LoopView, error) {
	m.mu.Lock()
	l, err := m.getLocked(req.LoopID, c)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	snapshot := cloneLoop(l)
	m.mu.Unlock()
	t := snapshot.task(req.TaskID)
	if t == nil || t.Evaluation == nil || t.Evaluation.Command == "" || t.Evaluation.Base == "" {
		return nil, fmt.Errorf("%w : aucun scénario historisé pour ce cas", ErrInvalid)
	}
	ev := t.Evaluation
	result := &Experiment{Command: ev.Command, Base: ev.Base, Candidate: ev.Candidate, Outcome: "uncertain"}
	dir, err := os.MkdirTemp(m.dir, "evaluation-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	ws := filepath.Join(dir, "worktree")
	defer removeWorkspace(snapshot.Project, ws)
	if err := ensureWorkspace(snapshot.Project, ws, ev.Base); err != nil {
		return nil, err
	}
	result.Before = runCheck(m.ctx, ws, ev.Command, m.opts.CheckTimeout)
	if result.Before.Passed {
		result.Outcome = "already_satisfied"
	} else if ev.Candidate != "" {
		if err := cleanTo(ws, ev.Candidate); err != nil {
			return nil, err
		}
		result.After = runCheck(m.ctx, ws, ev.Command, m.opts.CheckTimeout)
		if result.Before.ExitCode == 1 {
			switch {
			case result.After.Passed:
				result.Outcome = "gain"
			case result.After.ExitCode == 1:
				result.Outcome = "no_gain"
			}
		}
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err = m.getLocked(req.LoopID, c)
	if err != nil {
		return nil, err
	}
	t = l.task(req.TaskID)
	if t == nil || t.Evaluation == nil {
		return nil, ErrNotFound
	}
	copy := *t.Evaluation
	copy.Replay = result
	runs := append(append([]string{}, copy.Replays...), result.Outcome)
	copy.Replays = runs[max(0, len(runs)-12):]
	t.Evaluation = &copy
	if err := m.saveLocked(); err != nil {
		return nil, err
	}
	v := m.viewLocked(l)
	return &v, nil
}

// reviewCompleteLocked decides when a task can be presented for manual validation.
// Automatic delivery still checks its own review requirements in decideStrategy.
func (m *Manager) reviewCompleteLocked(l *Loop, t *Task) bool {
	approved := approvalsThisRound(t)
	delete(approved, t.CoderFamily)
	if len(approved) != 1 {
		return len(approved) >= 2
	}
	doubleReview := l.DeliveryStrategy == StrategyDouble && l.DeliveryMode != "manual" && policyMatches(l, t)
	if t.RequiredReviews() == 1 && !doubleReview {
		return true
	}
	// Keep waiting for another independent family if its account can still work.
	// A busy or retrying reviewer keeps their place; a paused or exhausted one does not.
	for _, a := range l.Agents {
		if family := a.Family(); a.Paused || family == t.CoderFamily || approved[family] {
			continue
		}
		if _, limited := m.headroomLocked(a); !limited {
			return false
		}
	}
	return true
}

func objectiveDemonstrated(l *Loop, t *Task) bool {
	if l.ObjectiveCheck != "" {
		return t.Experiment != nil && t.Experiment.Outcome == "gain" &&
			t.Experiment.Command == l.ObjectiveCheck && t.Experiment.Candidate == t.Candidate
	}
	for _, configured := range l.Metrics {
		if configured.MinGain == nil {
			continue
		}
		for _, measured := range t.Metrics {
			if measured.Protocol == metricProtocol(configured) && measured.Candidate == t.Candidate &&
				measured.GoalMet != nil && *measured.GoalMet && measured.Error == "" {
				return true
			}
		}
	}
	return false
}

func validateDeliveryPolicy(mode, kind, strategy string) error {
	validMode := mode == "manual" || mode == "shadow" || mode == "auto"
	validKind := len(kind) <= 40 && (mode == "manual" || kind != "")
	validStrategy := strategy == StrategyStandard || strategy == StrategyDouble
	if !validMode || !validKind || !validStrategy {
		return fmt.Errorf("%w : politique de livraison invalide", ErrInvalid)
	}
	return nil
}
