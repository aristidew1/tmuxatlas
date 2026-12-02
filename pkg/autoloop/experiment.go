package autoloop

import (
	"context"
	"fmt"
	"strings"
)

// Experiment compares the same user-configured scenario on two revisions.
type Experiment struct {
	Command   string `json:"command"`
	Base      string `json:"base"`
	Candidate string `json:"candidate,omitempty"`
	Before    *Check `json:"before,omitempty"`
	After     *Check `json:"after,omitempty"`
	Outcome   string `json:"outcome"`
	Message   string `json:"message,omitempty"`
}

func validateObjectiveCheck(raw string) (string, error) {
	command := strings.TrimSpace(raw)
	if len(command) > 2000 || strings.ContainsAny(command, "\n\r\x00") {
		return "", fmt.Errorf("%w : scénario ciblé invalide", ErrInvalid)
	}
	return command, nil
}

func objectiveApplies(l *Loop, t *Task) bool {
	if l.ObjectiveCheck == "" || t.FoundBy == SourceAtlas || t.Reverts != "" {
		return false
	}
	if l.Mode == ModeBuild {
		for _, other := range l.Tasks {
			if other.Order > t.Order {
				return false
			}
		}
	}
	return true
}

func (m *Manager) measureObjective(ctx context.Context, l *Loop, t *Task, ref string) *Experiment {
	if !objectiveApplies(l, t) {
		return nil
	}
	result := &Experiment{Command: l.ObjectiveCheck, Outcome: "uncertain"}
	base, err := revParse(l.Project, ref)
	if err != nil {
		result.Message = err.Error()
		return result
	}
	result.Base = base
	ws := m.wsPath(l.ID, "experiment-"+t.ID)
	defer removeWorkspace(l.Project, ws)
	if err := ensureWorkspace(l.Project, ws, base); err != nil {
		result.Message = err.Error()
		return result
	}
	result.Before = runCheck(ctx, ws, result.Command, m.opts.CheckTimeout)
	switch {
	case ctx.Err() != nil:
		result.Outcome = "interrupted"
	case result.Before.Passed:
		result.Outcome = "already_satisfied"
	case result.Before.ExitCode == 1:
		result.Outcome = "pending"
	default:
		result.Message = "Le contrôle de référence n’a pas renvoyé un verdict utilisable."
	}
	return result
}

func (m *Manager) finishObjectiveBaseline(loopID, taskID string, exp *Experiment) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l := m.loops[loopID]
	if l == nil {
		return
	}
	t := l.task(taskID)
	if t == nil || t.State != TaskCoding {
		return
	}
	t.recordExperiment(exp)
	t.Updated = m.opts.Now()
	switch exp.Outcome {
	case "interrupted":
		t.State = TaskApproved
	case "already_satisfied":
		t.State = TaskDropped
		t.Summary = "Le scénario réussit déjà sur la référence."
		m.predictDeliveryLocked(l, t)
	default:
		t.State = TaskFailed
		t.Note = exp.Message
	}
	_ = m.saveLocked()
}

func (t *Task) recordExperiment(exp *Experiment) {
	if t.Experiment != nil {
		history := append(t.ExperimentHistory, *t.Experiment)
		t.ExperimentHistory = history[max(0, len(history)-8):]
	}
	t.Experiment = exp
}

// A focused fix loop starts by trying to reproduce its goal, before spending an
// agent pass discovering tasks.
func (m *Manager) startObjectiveLocked(ctx context.Context, l *Loop, run *loopRun) {
	if run.checkingObjective {
		return
	}
	run.checkingObjective = true
	m.changed()
	l.StateNote = "Atlas vérifie l’objectif sur la référence"
	snapshot := cloneLoop(l)
	run.wg.Add(1)
	go func() {
		defer run.wg.Done()
		id := newID()
		exp := m.measureObjective(ctx, snapshot, &Task{ID: id}, "refs/heads/"+snapshot.Base)
		m.mu.Lock()
		defer m.mu.Unlock()
		run.checkingObjective = false
		m.changed()
		cur := m.loops[snapshot.ID]
		if ctx.Err() != nil || cur == nil || m.runs[snapshot.ID] != run ||
			cur.ObjectiveCheck != snapshot.ObjectiveCheck || cur.Objective != snapshot.Objective || len(cur.Tasks) != 0 {
			return
		}
		now := m.opts.Now()
		task := &Task{
			ID: id, Number: cur.NextNumber, Kind: "bug", Title: shortText(cur.Objective, 140), Problem: cur.Objective,
			FoundBy: "objective", SeenBy: []string{SourceAtlas}, Experiment: exp, Base: exp.Base,
			Importance: 4, Why: "Scénario de réussite choisi par l’utilisateur.", Created: now, Updated: now,
		}
		switch exp.Outcome {
		case "pending":
			task.State = TaskLead
			task.Proof = "Le scénario ciblé échoue sur la référence."
		case "already_satisfied":
			task.State = TaskDropped
			task.Summary = "Le scénario réussit déjà sur la référence."
			cur.State, cur.StateNote = LoopFinished, task.Summary
			m.predictDeliveryLocked(cur, task)
		default:
			task.State = TaskFailed
			task.Note = exp.Message
			cur.State, cur.StateNote = LoopFinished, "Le scénario de référence demande une vérification"
		}
		cur.Tasks = append(cur.Tasks, task)
		cur.NextNumber++
		_ = m.saveLocked()
		m.wakeLocked(cur.ID)
	}()
}
