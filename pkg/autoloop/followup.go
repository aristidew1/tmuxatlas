package autoloop

import (
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

func (m *Manager) followUp(req TaskRequest, c Caller) (*LoopView, error) {
	m.mu.Lock()
	l, err := m.getLocked(req.LoopID, c)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	snapshot := cloneLoop(l)
	m.mu.Unlock()
	task := snapshot.task(req.TaskID)
	if task == nil || task.State != TaskMerged || task.MergeCommit == "" {
		return nil, fmt.Errorf("%w : la tâche doit avoir été fusionnée", ErrConflict)
	}
	project, base := snapshot.Project, snapshot.Base
	value, _ := deliveryLocks.LoadOrStore(project, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	head, err := revParse(project, "refs/heads/"+base)
	if err != nil {
		return nil, err
	}
	ws := m.wsPath(snapshot.ID, "follow-up")
	defer removeWorkspace(project, ws)
	if err := ensureWorkspace(project, ws, head); err != nil {
		return nil, err
	}
	if err := cleanTo(ws, head); err != nil {
		return nil, err
	}

	if req.Action == "recheck" {
		command := snapshot.CheckCommand
		if task.Experiment != nil {
			command = task.Experiment.Command
		}
		if task.Delivery != nil && task.Delivery.Objective != nil {
			command = task.Delivery.Objective.Command
		}
		if command == "" {
			return nil, fmt.Errorf("%w : aucun scénario à rejouer", ErrInvalid)
		}
		check := runCheck(m.ctx, ws, command, m.opts.CheckTimeout)
		m.mu.Lock()
		defer m.mu.Unlock()
		l, err := m.getLocked(req.LoopID, c)
		if err != nil {
			return nil, err
		}
		t := l.task(req.TaskID)
		result := "recheck_failed"
		if check.Passed {
			result = "recheck_passed"
		}
		t.Observations = append(t.Observations, DeliveryObservation{Outcome: result, Commit: head, Check: check, At: m.opts.Now()})
		if err := m.saveLocked(); err != nil {
			return nil, err
		}
		v := m.viewLocked(l)
		return &v, nil
	}

	if task.Delivery == nil || task.Delivery.Base == task.Delivery.Candidate {
		return nil, fmt.Errorf("%w : cette livraison ne contient pas les révisions nécessaires au retour arrière", ErrConflict)
	}
	for _, t := range snapshot.Tasks {
		if t.Reverts != "" && t.Open() {
			original := snapshot.task(t.Reverts)
			if original != nil && original.MergeCommit == task.MergeCommit {
				return nil, fmt.Errorf("%w : le retour arrière #%d est déjà préparé", ErrConflict, t.Number)
			}
		}
	}
	if !containsCommit(project, head, task.MergeCommit) {
		return nil, fmt.Errorf("%w : la livraison ne se trouve plus sur la branche cible", ErrConflict)
	}
	if snapshot.CheckCommand == "" {
		return nil, fmt.Errorf("%w : configure un contrôle de non-régression avant de préparer le retour arrière", ErrInvalid)
	}
	dir, err := os.MkdirTemp("", "atlas-revert-")
	if err != nil {
		return nil, err
	}
	defer os.RemoveAll(dir)
	file := filepath.Join(dir, "delivery.patch")
	if _, err := git(project, "diff", "--binary", "--full-index", "--output="+file, task.Delivery.Base, task.Delivery.Candidate, "--"); err != nil {
		return nil, err
	}
	if _, err := git(ws, "apply", "--reverse", "--3way", "--index", file); err != nil {
		return nil, fmt.Errorf("%w : le retour arrière entre en conflit avec des changements ultérieurs : %v", ErrConflict, err)
	}
	title := fmt.Sprintf("Revenir sur la livraison %s", shortHash(task.MergeCommit))
	if committed, err := commitAll(ws, title); err != nil || !committed {
		return nil, fmt.Errorf("%w : aucun changement de retour arrière applicable", ErrConflict)
	}
	candidate, err := revParse(ws, "HEAD")
	if err != nil {
		return nil, err
	}
	check := runCheck(m.ctx, ws, snapshot.CheckCommand, m.opts.CheckTimeout)
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err = m.getLocked(req.LoopID, c)
	if err != nil {
		return nil, err
	}
	if current, _ := revParse(project, "refs/heads/"+l.Base); l.Base != base || current != head || l.CheckCommand != snapshot.CheckCommand {
		return nil, fmt.Errorf("%w : la cible ou le contrôle a changé, relance la préparation", ErrConflict)
	}
	id := newID()
	branch := "atlas/revert-" + id
	if _, err := git(project, "branch", branch, candidate); err != nil {
		return nil, err
	}
	now := m.opts.Now()
	state, verdict := TaskReady, VerdictVerified
	if !check.Passed {
		state, verdict = TaskFailed, VerdictRefuted
	}
	l.Tasks = append(l.Tasks, &Task{
		ID: id, Number: l.NextNumber, Kind: "revert", Title: title, Reverts: task.ID,
		Problem: fmt.Sprintf("Annuler les changements de la livraison des tâches %v.", task.Delivery.Numbers),
		Branch:  branch, Base: head, Candidate: candidate, LastCheck: check, State: state, Verdict: verdict,
		SeenBy: []string{SourceAtlas}, FoundBy: SourceAtlas, Created: now, Updated: now,
	})
	l.NextNumber++
	if err := m.saveLocked(); err != nil {
		l.Tasks = l.Tasks[:len(l.Tasks)-1]
		l.NextNumber--
		deleteBranch(project, branch)
		return nil, err
	}
	v := m.viewLocked(l)
	return &v, nil
}
