package autoloop

import (
	"context"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

/* ---------- Plan (boucles « construire ») ---------- */

const maxPlanSteps = 12

type planAnswer struct {
	Summary      string `json:"summary"`
	CheckCommand string `json:"check_command"`
	Steps        []struct {
		Kind       string   `json:"kind"`
		Title      string   `json:"title"`
		Problem    string   `json:"problem"`
		Change     string   `json:"change"`
		Files      []string `json:"files"`
		DependsOn  []int    `json:"depends_on"`
		Importance int      `json:"importance"`
	} `json:"steps"`
}

var planSchema = mustJSON(object(map[string]any{
	"summary":       str,
	"check_command": str,
	"steps": map[string]any{"type": "array", "minItems": 1, "maxItems": maxPlanSteps, "items": object(map[string]any{
		"kind":  map[string]any{"type": "string", "enum": []string{"fonctionnalité", "amélioration", "tests", "ux", "performance", "sécurité", "bug"}},
		"title": str, "problem": str, "change": str,
		"files":      map[string]any{"type": "array", "items": str},
		"depends_on": map[string]any{"type": "array", "items": map[string]any{"type": "integer", "minimum": 1}},
		"importance": map[string]any{"type": "integer", "minimum": 1, "maximum": 5},
	})},
}))

func planMessage(l *Loop) string {
	var sb strings.Builder
	sb.WriteString("[Plan de la fonctionnalité · lecture seule]\n")
	sb.WriteString("Ne modifie aucun fichier. Découpe l’objectif en petites étapes vérifiables. Des agents peuvent travailler en parallèle sur des étapes indépendantes. Donne dans depends_on les numéros des étapes précédentes dont le résultat est nécessaire ou qui modifient les mêmes fichiers. Utilise [] pour les étapes indépendantes. Fais dépendre les vérifications d’intégration de toutes les étapes qu’elles couvrent.\n")
	if l.CheckCommand != "" {
		fmt.Fprintf(&sb, "Atlas lancera « %s » après chaque étape.\n", l.CheckCommand)
	}
	if l.PlanNote != "" {
		sb.WriteString("\nL’utilisateur demande de revoir le plan : " + l.PlanNote + "\n")
		var current []string
		for _, t := range l.Tasks {
			if t.Order > 0 && t.State == TaskLead {
				current = append(current, fmt.Sprintf("%d. %s", t.Order, t.Title))
			}
		}
		if len(current) > 0 {
			sb.WriteString("Plan actuel :\n" + strings.Join(current, "\n") + "\n")
		}
	}
	fmt.Fprintf(&sb, "\nRends au plus %d étapes. Pour chacune : kind, title court en français, problem (ce que l’étape apporte et pourquoi), change (comment la faire), files (fichiers probables ; ce qui se règle hors de ce dépôt s’écrit « hors dépôt : » suivi de ce que c’est), depends_on (numéros, première étape = 1), importance (5 = indispensable, 1 = confort). summary : le plan en deux phrases pour l’utilisateur.\n", maxPlanSteps)
	sb.WriteString(checkAsk(l))
	return sb.String()
}

func (m *Manager) runPlan(ctx context.Context, l *Loop, ar *actionRun, spec AgentSpec, ws string) {
	head, err := revParse(l.Project, "refs/heads/"+l.Base)
	if err == nil {
		err = cleanTo(ws, head)
	}
	if err != nil {
		m.failAction(l.ID, assignment{}, spec, "plan impossible : "+err.Error())
		return
	}
	m.refreshMap(l, ws, head)
	res, _ := m.callAgent(ctx, l, ar, spec, ws, ActPlan, planMessage(l), agent.Request{
		ReadOnly: true, Effort: "high", MaxTurns: 60, Timeout: 30 * time.Minute, Schema: planSchema,
	})
	_ = cleanTo(ws, head)

	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.loops[l.ID]
	if !ok || cur.PlanStatus != PlanDrafting {
		return
	}
	var ans planAnswer
	if !res.OK() || res.Decode(&ans) != nil || len(ans.Steps) == 0 {
		if res.OK() {
			m.failedLocked(cur.ID, spec.ID)
		}
		_ = m.saveLocked()
		return
	}
	now := m.opts.Now()
	// The new plan replaces the steps not accepted yet.
	order := 0
	for _, t := range cur.Tasks {
		if t.Order > 0 && t.State == TaskLead {
			t.State = TaskDropped
			t.Summary = "Remplacée par le plan revu."
			t.Updated = now
		} else if t.Order > order {
			order = t.Order
		}
	}
	numbers := make([]int, len(ans.Steps))
	for i, st := range ans.Steps {
		if i >= maxPlanSteps || strings.TrimSpace(st.Title) == "" {
			continue
		}
		order++
		cur.Tasks = append(cur.Tasks, &Task{
			ID: newID(), Number: cur.NextNumber, Kind: normalizeKind(st.Kind), Title: shortText(st.Title, 140),
			Problem: shortText(st.Problem, 1200), Change: shortText(st.Change, 1200), Files: limitFiles(st.Files),
			Importance: clampInt(st.Importance, 1, 5), SeenBy: []string{spec.Family()}, FoundBy: spec.ID,
			State: TaskLead, Order: order, DependsOn: planDependencies(st.DependsOn, numbers[:i]), Created: now, Updated: now,
		})
		numbers[i] = cur.NextNumber
		cur.NextNumber++
	}
	m.proposeCheckLocked(cur, agentName(spec), false, ans.CheckCommand)
	cur.PlanStatus = PlanProposed
	cur.PlanSummary = shortText(ans.Summary, 600)
	cur.PlanNote = ""
	m.decide(cur.ID, "plan", fmt.Sprintf("%s propose un plan en %d étapes.", agentName(spec), len(ans.Steps)), 0)
	m.alertLocked(cur, "plan", "Plan prêt", fmt.Sprintf("« %s » : %d étapes proposées, à toi d’accepter ou de demander une révision.", cur.Name, len(ans.Steps)))
	_ = m.saveLocked()
}

func planDependencies(steps, numbers []int) []int {
	dependencies := make([]int, 0, len(steps))
	for _, step := range steps {
		if step < 1 || step > len(numbers) || numbers[step-1] == 0 {
			steps = nil
			break
		}
		dependencies = append(dependencies, numbers[step-1])
	}
	if steps != nil {
		return dependencies
	}
	// Fall back to all preceding steps when the plan omitted valid dependencies.
	dependencies = dependencies[:0]
	for _, number := range numbers {
		if number != 0 {
			dependencies = append(dependencies, number)
		}
	}
	return dependencies
}

// PlanAction accepts the plan or asks for a revision.
func (m *Manager) PlanAction(loopID, action, note string, c Caller) (*LoopView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.getLocked(loopID, c)
	if err != nil {
		return nil, err
	}
	if l.Mode != ModeBuild {
		return nil, fmt.Errorf("%w : cette boucle n’a pas de plan", ErrConflict)
	}
	now := m.opts.Now()
	switch action {
	case "accept":
		if l.PlanStatus != PlanProposed {
			return nil, fmt.Errorf("%w : aucun plan à accepter", ErrConflict)
		}
		n := 0
		for _, t := range l.Tasks {
			if t.Order > 0 && t.State == TaskLead {
				t.State = TaskApproved
				t.Updated = now
				n++
			}
		}
		l.PlanStatus = PlanAccepted
		m.decide(l.ID, "plan", fmt.Sprintf("Plan accepté : %d étapes à traiter selon leurs dépendances.", n), 0)
	case "revise":
		note = strings.TrimSpace(note)
		if note == "" || len(note) > 4000 {
			return nil, fmt.Errorf("%w : dis ce qu’il faut changer dans le plan", ErrInvalid)
		}
		if l.PlanStatus == PlanAccepted {
			return nil, fmt.Errorf("%w : le plan est déjà accepté", ErrConflict)
		}
		l.PlanStatus = PlanDrafting
		l.PlanNote = note
	default:
		return nil, fmt.Errorf("%w : action inconnue", ErrInvalid)
	}
	if l.State == LoopFinished {
		l.State = LoopRunning
	}
	l.Updated = now
	if err := m.saveLocked(); err != nil {
		return nil, err
	}
	if l.State == LoopRunning {
		m.startLocked(l.ID)
	}
	m.wakeLocked(l.ID)
	v := m.viewLocked(l)
	return &v, nil
}

/* ---------- Relais entre comptes Claude ---------- */

// relayLocked moves a Claude agent whose account is exhausted onto another Claude
// account, in the same folder and with the same conversation: Atlas copies the
// session files into the new account's configuration, as Claude Code resumes a
// session by its ID. Only the accounts the loop's owner may use are candidates, so a
// loop never spends another person's account. Returns true when an agent moved.
func (m *Manager) relayLocked(l *Loop, run *loopRun) bool {
	if m.opts.Persons == nil {
		return false
	}
	moved := false
	// Read once, and only when an agent has to move.
	var allowed func(person string) bool
	var ownerErr error
	ownerRead := false
	for i := range l.Agents {
		a := &l.Agents[i]
		if a.CLI != agent.Claude || a.Paused || run.actions[a.ID] != nil {
			continue
		}
		if _, blocked := m.headroomLocked(*a); !blocked || !m.retryAtLocked(l.ID, a.ID).IsZero() {
			continue
		}
		if !ownerRead {
			ownerRead = true
			if m.opts.OwnerPersons != nil {
				allowed, ownerErr = m.opts.OwnerPersons(l.Owner)
			}
		}
		if ownerErr != nil {
			// Unknown rights: better no relay than another person's account.
			continue
		}
		for _, p := range m.opts.Persons(a.CLI) {
			if p == "" || p == a.Person || m.personBusyLocked(l, a, p) {
				continue
			}
			if allowed != nil && !allowed(p) {
				continue
			}
			cand := *a
			cand.Person = p
			if _, blocked := m.headroomLocked(cand); blocked {
				continue
			}
			old := a.Person
			kept := m.copyClaudeSessions(l, a.ID, old, p)
			if a.HomePerson == "" {
				a.HomePerson = old
			}
			a.Person = p
			if a.HomePerson == p {
				a.HomePerson = ""
			}
			conv := "conversations gardées"
			if !kept {
				l.Sessions.ForgetAgent(a.ID)
				conv = "nouvelle session"
			}
			m.decide(l.ID, "relais", fmt.Sprintf("Claude · %s épuisé : l’agent continue sur Claude · %s (%s).", old, p, conv), 0)
			moved = true
			break
		}
	}
	return moved
}

func (m *Manager) personBusyLocked(l *Loop, a *AgentSpec, person string) bool {
	for _, o := range l.Agents {
		if o.ID != a.ID && o.CLI == a.CLI && o.Person == person {
			return true
		}
	}
	return false
}

// copyClaudeSessions copies an agent's session files from one account to another.
func (m *Manager) copyClaudeSessions(l *Loop, agentID, from, to string) bool {
	if m.opts.ConfigDir == nil {
		return false
	}
	src, dst := m.opts.ConfigDir(agent.Claude, from), m.opts.ConfigDir(agent.Claude, to)
	if src == "" || dst == "" {
		return false
	}
	ok := true
	for key, s := range l.Sessions {
		if !strings.HasPrefix(key, agentID+"|") || s.ID == "" {
			continue
		}
		matches, _ := filepath.Glob(filepath.Join(src, "projects", "*", s.ID+".jsonl"))
		if len(matches) == 0 {
			ok = false
			continue
		}
		target := filepath.Join(dst, "projects", filepath.Base(filepath.Dir(matches[0])), s.ID+".jsonl")
		if err := copyFile(matches[0], target); err != nil {
			ok = false
		}
	}
	return ok
}

func copyFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	if err := os.MkdirAll(filepath.Dir(dst), 0o700); err != nil {
		return err
	}
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o600)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		out.Close()
		return err
	}
	return out.Close()
}

/* ---------- Alerte d'arrêt ---------- */

// stallAlertLocked warns when actions run without any sign of life for StallAfter.
func (m *Manager) stallAlertLocked(l *Loop, run *loopRun, now time.Time) {
	if len(run.actions) == 0 {
		return
	}
	last := l.LastActivity
	for _, a := range run.actions {
		for _, t := range []time.Time{a.Started, a.LastEvent} {
			if t.After(last) {
				last = t
			}
		}
	}
	if now.Sub(last) > m.opts.StallAfter {
		m.alertLocked(l, "stall", "Une boucle n’avance plus", fmt.Sprintf("« %s » : aucun signe de vie de ses agents depuis %d minutes.", l.Name, int(now.Sub(last).Minutes())))
	}
}
