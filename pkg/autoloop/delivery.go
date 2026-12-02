package autoloop

import (
	"fmt"
	"reflect"
	"slices"
	"strings"
	"sync"
	"time"
)

// DeliveryProof records the actual candidate, including failed checks.
type DeliveryProof struct {
	Base      string         `json:"base"`
	Candidate string         `json:"candidate"`
	Numbers   []int          `json:"numbers"`
	Check     *Check         `json:"check,omitempty"`
	Objective *Check         `json:"objective,omitempty"`
	Metrics   []MetricResult `json:"metrics,omitempty"`
}

type pendingDelivery struct {
	Automatic bool           `json:"automatic,omitempty"`
	IDs       []string       `json:"ids"`
	Proof     *DeliveryProof `json:"proof"`
}

// Git operations on the same repository are serialized even across loops.
var deliveryLocks sync.Map

func containsCommit(dir, tip, commit string) bool {
	if tip == "" || commit == "" {
		return false
	}
	_, err := git(dir, "merge-base", "--is-ancestor", commit, tip)
	return err == nil
}

func integrateCommit(project, tip, head, message string) (string, error) {
	if containsCommit(project, tip, head) {
		return tip, nil
	}
	tree, conflict, err := mergeTree(project, tip, head)
	if err != nil {
		return "", err
	}
	if conflict {
		return "", ErrMergeConflict
	}
	return git(project, commitArgs(project, "commit-tree", tree, "-p", tip, "-p", head, "-m", message)...)
}

type deliveryIntent string

const (
	deliverManually      deliveryIntent = ""
	deliverAutomatically deliveryIntent = "auto"
	predictDelivery      deliveryIntent = "shadow"
)

func (m *Manager) merge(loopID string, ids []string, c Caller) (*LoopView, error) {
	return m.mergeTasks(loopID, ids, c, deliverManually)
}

func (m *Manager) mergeTasks(loopID string, ids []string, c Caller, intent deliveryIntent) (*LoopView, error) {
	m.mu.Lock()
	l, err := m.getLocked(loopID, c)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	project := l.Project
	m.mu.Unlock()
	value, _ := deliveryLocks.LoadOrStore(project, &sync.Mutex{})
	lock := value.(*sync.Mutex)
	lock.Lock()
	defer lock.Unlock()

	m.mu.Lock()
	l, err = m.getLocked(loopID, c)
	if err != nil {
		m.mu.Unlock()
		return nil, err
	}
	if err := m.reconcileDeliveryLocked(l); err != nil {
		m.mu.Unlock()
		return nil, err
	}
	snapshot := cloneLoop(l)
	m.mu.Unlock()
	target := "refs/heads/" + snapshot.Base
	base, err := revParse(project, target)
	if err != nil {
		return nil, err
	}
	tip := base
	var verifyObjective bool
	heads := make(map[string]string, len(ids))
	proof := &DeliveryProof{Base: base}
	for _, id := range ids {
		t := snapshot.task(id)
		if t != nil && t.State == TaskMerged {
			continue
		}
		if t == nil || t.State != TaskReady || t.Branch == "" {
			return nil, fmt.Errorf("%w : tâche pas prête à fusionner", ErrConflict)
		}
		if intent != deliverManually && !policyAllowsDelivery(snapshot, t, intent, m.opts.Now()) {
			return nil, fmt.Errorf("%w : les conditions de fusion automatique ne sont plus réunies", ErrConflict)
		}
		head, err := revParse(project, "refs/heads/"+t.Branch)
		if err != nil {
			return nil, err
		}
		if t.Candidate != "" && t.Candidate != head {
			return nil, fmt.Errorf("%w : la branche de la tâche #%d a changé depuis sa relecture", ErrConflict, t.Number)
		}
		// An earlier step may be part of this branch's history. Require its latest version
		// to be on the target (already merged or integrated earlier in this batch).
		for _, earlier := range snapshot.Tasks {
			if earlier.Order <= 0 || earlier.Order >= t.Order {
				continue
			}
			parent := prerequisiteHead(project, earlier)
			if t.DependsOn != nil && planPrerequisite(t, earlier) && earlier.State != TaskRejected && earlier.State != TaskDropped {
				if earlier.State != TaskReady && earlier.State != TaskMerged {
					return nil, fmt.Errorf("%w : la tâche #%d dépend de l’étape #%d, encore en cours", ErrConflict, t.Number, earlier.Number)
				}
				if parent != "" && !containsCommit(project, tip, parent) {
					return nil, fmt.Errorf("%w : la tâche #%d dépend de l’étape #%d. Fusionne d’abord cette étape", ErrConflict, t.Number, earlier.Number)
				}
			}
			if earlier.State == TaskMerged {
				continue
			}
			if (earlier.Branch != "" && earlier.Branch == t.Parent || containsCommit(project, head, parent)) && !containsCommit(project, tip, parent) {
				return nil, fmt.Errorf("%w : la tâche #%d embarque l’étape #%d. Fusionne d’abord cette étape ou demande une retouche", ErrConflict, t.Number, earlier.Number)
			}
		}
		if objectiveApplies(snapshot, t) {
			verifyObjective = true
			if exp := t.Experiment; exp == nil || exp.Command != snapshot.ObjectiveCheck || exp.Outcome != "gain" || exp.Candidate != head {
				return nil, fmt.Errorf("%w : rejoue le scénario ciblé pour la tâche #%d avant la fusion", ErrConflict, t.Number)
			}
		}
		ruleBase := t.Base
		if ruleBase == "" {
			ruleBase, _ = git(project, "merge-base", base, head)
		}
		if t.Reverts == "" && ruleBase != "" {
			files := changedFiles(project, ruleBase, head)
			violations := policyViolations(snapshot, files)
			if !snapshot.AllowTestEdits {
				violations = append(violations, protectedViolations(project, ruleBase, head, snapshot.CheckCommand, files)...)
			}
			if len(violations) > 0 {
				return nil, fmt.Errorf("%w : tâche #%d : %s", ErrConflict, t.Number, strings.Join(violations, " · "))
			}
		}
		next, err := integrateCommit(project, tip, head, fmt.Sprintf("Atlas : tâche #%d, %s", t.Number, t.Title))
		if err == ErrMergeConflict {
			if intent == predictDelivery {
				return nil, ErrMergeConflict
			}
			m.mu.Lock()
			if cur := m.loops[loopID]; cur != nil {
				if task := cur.task(id); task != nil && task.State == TaskReady && task.Version == t.Version {
					task.State, task.NeedsSync, task.Attempts = TaskApproved, true, 0
					task.Note = "La fusion est en conflit. Intègre la branche cible et vérifie à nouveau."
					if cur.State == LoopFinished {
						cur.State = LoopRunning
						m.startLocked(loopID)
					}
					m.wakeLocked(loopID)
					_ = m.saveLocked()
				}
			}
			m.mu.Unlock()
			return nil, fmt.Errorf("%w : conflit sur la tâche #%d, renvoyée à l’agent", ErrConflict, t.Number)
		}
		if err != nil {
			return nil, err
		}
		tip = next
		heads[id] = head
		proof.Numbers = append(proof.Numbers, t.Number)
	}
	if len(heads) == 0 {
		return m.Get(loopID, c)
	}
	proof.Candidate = tip
	var failed string
	if snapshot.CheckCommand != "" || verifyObjective || len(snapshot.Metrics) > 0 {
		ws := m.wsPath(loopID, "delivery")
		defer removeWorkspace(project, ws)
		if err := ensureWorkspace(project, ws, tip); err != nil {
			return nil, err
		}
		if err := cleanTo(ws, tip); err != nil {
			return nil, err
		}
		if snapshot.CheckCommand != "" {
			proof.Check = runCheck(m.ctx, ws, snapshot.CheckCommand, m.opts.CheckTimeout)
			if !proof.Check.Passed {
				failed = "le contrôle de non-régression échoue sur la fusion candidate"
			}
		}
		if failed == "" && verifyObjective {
			proof.Objective = runCheck(m.ctx, ws, snapshot.ObjectiveCheck, m.opts.CheckTimeout)
			if !proof.Objective.Passed {
				failed = "le scénario de réussite échoue sur la fusion candidate"
			}
		}
		if failed == "" && len(snapshot.Metrics) > 0 {
			cache := &metricBaselines{path: m.loopDir(loopID) + "/metric-baselines.json"}
			proof.Metrics = measureMetrics(m.ctx, ws, base, tip, snapshot.Metrics, cache, m.opts.CheckTimeout)
			failed = strings.Join(metricViolations(snapshot.Metrics, proof.Metrics), " · ")
		}
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	l, err = m.getLocked(loopID, c)
	if err != nil {
		return nil, err
	}
	if l.Base != snapshot.Base || l.CheckCommand != snapshot.CheckCommand || l.ObjectiveCheck != snapshot.ObjectiveCheck || !reflect.DeepEqual(l.Metrics, snapshot.Metrics) ||
		l.AllowTestEdits != snapshot.AllowTestEdits || l.MaxFiles != snapshot.MaxFiles || !slices.Equal(l.Forbidden, snapshot.Forbidden) {
		return nil, fmt.Errorf("%w : les réglages ont changé, relance la vérification", ErrConflict)
	}
	for id, head := range heads {
		t, old := l.task(id), snapshot.task(id)
		if t == nil || t.State != TaskReady || t.Version != old.Version || t.Branch != old.Branch {
			return nil, fmt.Errorf("%w : une tâche a changé pendant la vérification", ErrConflict)
		}
		if intent != deliverManually && !policyAllowsDelivery(l, t, intent, m.opts.Now()) {
			return nil, fmt.Errorf("%w : la politique de fusion a changé", ErrConflict)
		}
		if current, _ := revParse(project, "refs/heads/"+t.Branch); current != head {
			return nil, fmt.Errorf("%w : une branche candidate a changé", ErrConflict)
		}
	}
	if current, _ := revParse(project, target); current != base {
		return nil, fmt.Errorf("%w : la cible a avancé. Relance pour vérifier sa nouvelle version", ErrConflict)
	}
	if intent == predictDelivery {
		for id := range heads {
			t := l.task(id)
			decision := decideStrategy(l, t, firstNonEmpty(l.DeliveryStrategy, StrategyStandard), m.opts.Now())
			if failed != "" {
				decision.Action, decision.Reason = "ask", failed
			} else {
				decision.Reason = "La combinaison candidate passe les contrôles de livraison."
			}
			decision.Proof = proof
			t.Prediction = &decision
		}
		if err := m.saveLocked(); err != nil {
			return nil, err
		}
		v := m.viewLocked(l)
		return &v, nil
	}
	for id := range heads {
		l.task(id).Delivery = proof
	}
	if failed != "" {
		if err := m.saveLocked(); err != nil {
			return nil, err
		}
		v := m.viewLocked(l)
		return &v, fmt.Errorf("%w : %s. La cible reste intacte", ErrConflict, failed)
	}
	delivery := &pendingDelivery{Proof: proof, Automatic: intent == deliverAutomatically}
	for _, id := range ids {
		if _, ok := heads[id]; ok {
			delivery.IDs = append(delivery.IDs, id)
		}
	}
	l.PendingDelivery = delivery
	if err := m.saveLocked(); err != nil {
		l.PendingDelivery = nil
		return nil, err
	}
	if err := publishCandidate(project, l.Base, base, tip); err != nil {
		if recoveryErr := m.reconcileDeliveryLocked(l); recoveryErr != nil {
			return nil, fmt.Errorf("%w : échec de publication (%v), reprise en attente : %v", ErrConflict, err, recoveryErr)
		}
		view := m.viewLocked(l)
		return &view, fmt.Errorf("%w : Git a signalé un problème pendant la publication : %v", ErrConflict, err)
	}
	if err := m.reconcileDeliveryLocked(l); err != nil {
		return nil, err
	}
	m.wakeLocked(loopID)
	v := m.viewLocked(l)
	return &v, nil
}

// A crash between Git and the state file is resolved by inspecting the target.
func (m *Manager) reconcileDeliveryLocked(l *Loop) error {
	p := l.PendingDelivery
	if p == nil {
		return nil
	}
	tip, err := revParse(l.Project, "refs/heads/"+l.Base)
	if err != nil {
		return err
	}
	applied := containsCommit(l.Project, tip, p.Proof.Candidate)
	if applied {
		for _, id := range p.IDs {
			t := l.task(id)
			if t == nil || t.State == TaskMerged {
				continue
			}
			t.State, t.MergeCommit, t.Updated = TaskMerged, p.Proof.Candidate, m.opts.Now()
			if !p.Automatic {
				t.HumanDecision = "merge"
			}
			if original := l.task(t.Reverts); original != nil {
				for _, related := range l.Tasks {
					if related.MergeCommit == original.MergeCommit {
						related.Observations = append(related.Observations, DeliveryObservation{Outcome: "reverted", Commit: t.MergeCommit, At: t.Updated})
					}
				}
			}
			if t.CoderModel != "" {
				l.modelStat(ActFix, cliOf(t.CodedBy), t.CoderModel).Merged++
			}
		}
	}
	l.PendingDelivery = nil
	if err := m.saveLocked(); err != nil {
		l.PendingDelivery = p
		return err
	}
	if applied {
		for _, t := range l.Tasks {
			if slices.Contains(p.IDs, t.ID) && t.Branch != "" {
				deleteBranch(l.Project, t.Branch)
			}
		}
	}
	return nil
}

func policyAllowsDelivery(l *Loop, t *Task, intent deliveryIntent, now time.Time) bool {
	return l.State != LoopStopped && l.DeliveryMode == string(intent) && policyMatches(l, t) &&
		l.CheckCommand != "" && !l.AllowTestEdits && t.Candidate != "" &&
		decideStrategy(l, t, firstNonEmpty(l.DeliveryStrategy, StrategyStandard), now).Action == "merge"
}
