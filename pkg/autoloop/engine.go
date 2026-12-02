package autoloop

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

// loopRun is the live part of a running loop.
type loopRun struct {
	LastDispatch      time.Time
	cancel            context.CancelFunc
	wake              chan struct{}
	actions           map[string]*actionRun // by agent ID
	checking          bool
	checkingObjective bool
	lastSensor        time.Time // last time the sensor goroutine was started
	checkedAt         time.Time // last time the check really ran
	notified          string    // last idle reason notified, so each is sent once
	wg                sync.WaitGroup
}

func (r *loopRun) stop() {
	r.cancel()
	r.wg.Wait()
}

// actionRun is an action in progress.
type actionRun struct {
	Kind    string    `json:"kind"`
	AgentID string    `json:"agent_id"`
	TaskID  string    `json:"task_id,omitempty"`
	Started time.Time `json:"started"`
	Resumed bool      `json:"resumed"`
	Live    []string  `json:"live"`
	// LastEvent is the latest sign of life (stall alert).
	LastEvent time.Time `json:"last_event"`
	cancel    context.CancelFunc
}

const liveLines = 8

func (a *actionRun) push(line string) {
	a.Live = append(a.Live, line)
	if len(a.Live) > liveLines {
		a.Live = a.Live[len(a.Live)-liveLines:]
	}
}

// startLocked starts the goroutine of a loop. Callers hold m.mu.
func (m *Manager) startLocked(id string) {
	if m.runs[id] != nil {
		return
	}
	ctx, cancel := context.WithCancel(m.ctx)
	run := &loopRun{cancel: cancel, wake: make(chan struct{}, 1), actions: map[string]*actionRun{}}
	m.runs[id] = run
	m.wg.Add(1)
	go func() {
		defer m.wg.Done()
		m.runLoop(ctx, id, run)
	}()
}

func (m *Manager) wakeLocked(id string) {
	m.changed()
	if run := m.runs[id]; run != nil {
		select {
		case run.wake <- struct{}{}:
		default:
		}
	}
}

func (m *Manager) runLoop(ctx context.Context, id string, run *loopRun) {
	ticker := time.NewTicker(m.opts.Tick)
	defer ticker.Stop()
	for {
		m.step(ctx, id, run)
		select {
		case <-ctx.Done():
			run.wg.Wait()
			return
		case <-run.wake:
		case <-ticker.C:
		}
	}
}

// step plans and starts the next actions of a loop.
func (m *Manager) step(ctx context.Context, id string, run *loopRun) {
	if ctx.Err() != nil {
		return
	}
	m.reconcileDependentConflicts(id, run)
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.loops[id]
	if !ok || m.runs[id] != run {
		return
	}
	now := m.opts.Now()

	budgetReason := m.budgetReasonLocked(l, now)
	if l.State == LoopBudget && budgetReason == "" {
		l.State, l.StateNote = LoopRunning, ""
		_ = m.saveLocked()
	}
	if l.State == LoopFinished {
		// Nothing left to do, but Atlas keeps checking the base for free: a new failure
		// wakes the loop up.
		m.maybeSensorLocked(ctx, id, run, l, now)
		return
	}
	if l.State != LoopRunning && l.State != LoopBudget {
		return
	}
	if budgetReason != "" {
		if l.State == LoopBudget && l.StateNote == budgetReason {
			return
		}
		l.State = LoopBudget
		l.StateNote = budgetReason
		_ = m.saveLocked()
		m.notifyOnce(run, l, "Budget du jour atteint", fmt.Sprintf("« %s » s’arrête jusqu’à demain.", l.Name))
		return
	}

	if l.Mode != ModeBuild && l.ObjectiveCheck != "" && len(l.Tasks) == 0 {
		m.startObjectiveLocked(ctx, l, run)
		return
	}

	if started := autoApprove(l, now); len(started) > 0 {
		for _, t := range started {
			why := "confirmée par " + strings.Join(t.SeenBy, " et ")
			if t.Seen(SourceAtlas) {
				why = "contrôle d’Atlas rouge"
			}
			m.decide(l.ID, "feu vert", fmt.Sprintf("« %s » part seule en code : priorité 1, %s.", t.Title, why), t.Number)
		}
		_ = m.saveLocked()
	}
	checkFiles(l)
	if m.blockOutsideLocked(l) {
		_ = m.saveLocked()
	}
	if m.relayLocked(l, run) {
		_ = m.saveLocked()
	}
	m.reconcileReviewsLocked(l, run, now)
	m.stallAlertLocked(l, run, now)

	m.maybeProposalLocked(ctx, id, run, l)
	if l.Mode == ModeBuild || l.ObjectiveCheck == "" {
		m.maybeSensorLocked(ctx, id, run, l, now)
	}

	headroom := func(a AgentSpec) (float64, bool) { return m.workerHeadroomLocked(l, a) }
	plans := m.plansLocked(l, run, now)
	dispatched := false
	for _, p := range plans {
		spec := l.agentSpec(p.AgentID)
		if spec == nil || !m.accountTurnLocked(l, run, spec.AccountKey(), now) {
			continue
		}
		dispatched = true
		run.LastDispatch = now
		actx, cancel := context.WithCancel(ctx)
		ar := &actionRun{Kind: p.Kind, AgentID: p.AgentID, TaskID: p.TaskID, Started: now, cancel: cancel}
		run.actions[p.AgentID] = ar
		m.changed()
		if t := l.task(p.TaskID); t != nil && p.Kind == ActFix {
			t.State = TaskCoding
			t.Updated = now
		}
		run.wg.Add(1)
		go func(p assignment, spec AgentSpec) {
			defer run.wg.Done()
			defer cancel()
			m.execute(actx, id, run, ar, p, spec)
		}(p, *spec)
	}
	if dispatched {
		run.notified = ""
		l.StateNote = ""
		_ = m.saveLocked()
		return
	}
	if len(plans) > 0 {
		l.StateNote = "attend un compte utilisé par un autre projet"
		return
	}
	if len(run.actions) == 0 {
		available := 0
		for _, a := range l.Agents {
			if _, blocked := headroom(a); !a.Paused && !blocked {
				available++
			}
		}
		if available == 0 {
			// Say why nothing moves: the user must not come back to a silent loop.
			if note := "aucun agent disponible : quota épuisé, erreur ou pause"; l.StateNote != note {
				l.StateNote = note
				_ = m.saveLocked()
			}
			return
		}
	}
	if reason, finished := idleReason(l, len(run.actions) > 0 || run.checking); reason != "" {
		if l.StateNote != reason {
			l.StateNote = reason
			_ = m.saveLocked()
		}
		ready := l.countState(TaskReady)
		switch {
		case finished:
			l.State = LoopFinished
			_ = m.saveLocked()
			m.notifyOnce(run, l, "Boucle terminée", fmt.Sprintf("« %s » : %d tâche(s) prête(s) à fusionner.", l.Name, ready))
		default:
			m.notifyOnce(run, l, "Les agents attendent tes choix", fmt.Sprintf("« %s » : %d piste(s) à décider, %d tâche(s) prête(s).", l.Name, l.countState(TaskLead), ready))
		}
	}
}

// maybeSensorLocked starts Atlas's own check, free: on start, when the base moved,
// and every SensorEvery. The sensor goroutine decides whether a run is due.
func (m *Manager) maybeSensorLocked(ctx context.Context, id string, run *loopRun, l *Loop, now time.Time) {
	if l.CheckCommand == "" || run.checking || now.Sub(run.lastSensor) <= time.Minute {
		return
	}
	run.checking = true
	m.changed()
	run.lastSensor = now
	run.wg.Add(1)
	go func() {
		defer run.wg.Done()
		m.sensor(ctx, id, run)
	}()
}

func (m *Manager) notifyOnce(run *loopRun, l *Loop, title, body string) {
	key := title + body
	if run.notified == key || m.opts.Notify == nil {
		return
	}
	run.notified = key
	go m.opts.Notify(title, body)
}

/* ---------- Pauses après échec ---------- */

// cooldown holds back an agent whose actions keep failing: a broken CLI or an
// unreadable answer must not be retried every two seconds while the user is away.
type cooldown struct {
	Fails int
	Until time.Time
}

func cooldownKey(loopID, agentID string) string { return loopID + "|" + agentID }

// failedLocked delays the agent's next action: 1, 2, 4… minutes, at most 30.
func (m *Manager) failedLocked(loopID, agentID string) {
	key := cooldownKey(loopID, agentID)
	cd := m.cooldowns[key]
	if cd == nil {
		cd = &cooldown{}
		m.cooldowns[key] = cd
	}
	cd.Fails++
	wait := time.Minute << min(cd.Fails-1, 5)
	if wait > 30*time.Minute {
		wait = 30 * time.Minute
	}
	cd.Until = m.opts.Now().Add(wait)
	m.changed()
	if l := m.loops[loopID]; l != nil {
		if spec := l.agentSpec(agentID); spec != nil {
			m.decide(loopID, "pause", fmt.Sprintf("%s a échoué %d fois de suite : prochain essai à %s.", agentName(*spec), cd.Fails, cd.Until.Format("15:04")), 0)
			if cd.Fails == 3 {
				m.alertLocked(l, "fails-"+agentID, "Un agent échoue à répétition", fmt.Sprintf("« %s » : %s a échoué 3 fois de suite.", l.Name, agentName(*spec)))
			}
		}
	}
}

func (m *Manager) succeededLocked(loopID, agentID string) {
	delete(m.cooldowns, cooldownKey(loopID, agentID))
	m.changed()
}

// retryAtLocked returns when a held-back agent may work again (zero when it may now).
func (m *Manager) retryAtLocked(loopID, agentID string) time.Time {
	if cd := m.cooldowns[cooldownKey(loopID, agentID)]; cd != nil && cd.Until.After(m.opts.Now()) {
		return cd.Until
	}
	return time.Time{}
}

/* ---------- Comptes et quotas ---------- */

// headroomLocked returns the quota left on an agent's account (1 when unknown) and
// whether it is blocked. A window above 97 % counts as blocked until its reset: the
// next action would hit the limit in the middle of the work.
func (m *Manager) headroomLocked(a AgentSpec) (float64, bool) {
	st := m.limits[a.AccountKey()]
	if st == nil {
		return 1, false
	}
	now := m.opts.Now()
	if st.Until.After(now) {
		return 0, true
	}
	left := 1.0
	for _, q := range st.Quotas {
		if q.Used < 0 || (!q.ResetsAt.IsZero() && q.ResetsAt.Before(now)) {
			continue
		}
		if q.Used >= 0.97 {
			return 0, true
		}
		if 1-q.Used < left {
			left = 1 - q.Used
		}
	}
	return left, false
}

func (m *Manager) recordQuotaLocked(a AgentSpec, q agent.Quota) {
	st := m.limits[a.AccountKey()]
	if st == nil {
		st = &accountState{}
		m.limits[a.AccountKey()] = st
	}
	replaced := false
	for i := range st.Quotas {
		if st.Quotas[i].Window == q.Window {
			st.Quotas[i] = q
			replaced = true
		}
	}
	if !replaced {
		st.Quotas = append(st.Quotas, q)
	}
	st.Updated = m.opts.Now()
	m.changed()
}

func (m *Manager) limitAccountLocked(a AgentSpec, until time.Time, reason string) {
	now := m.opts.Now()
	if until.Before(now.Add(time.Minute)) {
		until = now.Add(30 * time.Minute)
	}
	st := m.limits[a.AccountKey()]
	if st == nil {
		st = &accountState{}
		m.limits[a.AccountKey()] = st
	}
	st.Until, st.Reason, st.Updated = until, reason, now
	m.changed()
}

/* ---------- Exécution d'une action ---------- */

// execute runs an action outside the lock, then applies its result under the lock.
func (m *Manager) execute(ctx context.Context, loopID string, run *loopRun, ar *actionRun, p assignment, spec AgentSpec) {
	defer func() {
		m.mu.Lock()
		if run.actions[p.AgentID] == ar {
			delete(run.actions, p.AgentID)
		}
		m.wakeLocked(loopID)
		m.mu.Unlock()
	}()

	m.mu.Lock()
	l, ok := m.loops[loopID]
	if !ok {
		m.mu.Unlock()
		return
	}
	snap := cloneLoop(l)
	ws := m.wsPath(loopID, spec.ID)
	m.mu.Unlock()

	if err := ensureWorkspace(snap.Project, ws, snap.Base); err != nil {
		m.failAction(loopID, p, spec, "dossier de l’agent impossible à préparer : "+err.Error())
		return
	}
	if e := snap.Expert; e != nil && e.Skill != "" {
		// The agent works without the copy if it fails: an imposed skill is already
		// in its session header, only the reference files are missing.
		if err := mountSkills(m.loopSkills(snap), ws, []string{e.Skill}); err != nil {
			m.decide(loopID, "skill", fmt.Sprintf("Skill « %s » non copiée dans le dossier de %s : %v.", e.Skill, agentName(spec), err), 0)
		}
	}
	switch p.Kind {
	case ActScout:
		m.runScout(ctx, snap, run, ar, spec, ws)
	case ActFix:
		m.runFix(ctx, snap, run, ar, spec, ws, p.TaskID)
	case ActReview:
		m.runReview(ctx, snap, run, ar, spec, ws, p.TaskID, p.SameFamily)
	case ActPlan:
		m.runPlan(ctx, snap, ar, spec, ws)
	}
}

// failAction reports an error that happened before the agent ran.
func (m *Manager) failAction(loopID string, p assignment, spec AgentSpec, msg string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok := m.loops[loopID]
	if !ok {
		return
	}
	if t := l.task(p.TaskID); t != nil && t.State == TaskCoding {
		t.State = TaskApproved
		t.Note = msg
		t.Updated = m.opts.Now()
	}
	l.StateNote = msg
	_ = m.saveLocked()
}

// callAgent runs the agent with a warm session when one is available. A resume that
// fails is retried once with a fresh session.
func (m *Manager) callAgent(ctx context.Context, l *Loop, ar *actionRun, spec AgentSpec, ws, role, message string, req agent.Request) (agent.Result, bool) {
	m.mu.Lock()
	canCompact := spec.CLI == agent.Claude
	resume, _ := l.Sessions.Resumable(spec.ID, sessionRole(role), spec.Model, m.opts.Now(), canCompact)
	compact := resume != "" && canCompact && l.Sessions.NeedsCompaction(spec.ID, sessionRole(role))
	m.mu.Unlock()

	mapPath := m.mapPath(l.ID)
	header := sessionHeader(l, ws, mapPath, imposeSkill(spec)) + teamContext(m.notesPath(l.ID), readText(m.memoryPath(l.ID)), role)
	req.CLI, req.Person, req.Model, req.Dir = spec.CLI, spec.Person, spec.Model, ws
	// The effort set on the agent replaces the role's default (search, fix, review, plan).
	if spec.Effort != "" {
		req.Effort = spec.Effort
	}
	req.LogPath = filepath.Join(m.loopDir(l.ID), "logs", fmt.Sprintf("%s-%s-%s.log", m.opts.Now().Format("20060102-150405"), role, safeName(spec.ID)))
	req.OnEvent = func(line string) {
		m.mu.Lock()
		ar.push(line)
		ar.LastEvent = m.opts.Now()
		m.changed()
		m.mu.Unlock()
	}
	req.OnQuota = func(q agent.Quota) {
		m.mu.Lock()
		m.recordQuotaLocked(spec, q)
		m.mu.Unlock()
	}
	var pids []int
	req.OnStart = func(pid int) {
		pids = append(pids, pid)
		m.registerPID(pid, spec.CLI)
	}
	defer func() {
		for _, pid := range pids {
			m.unregisterPID(pid)
		}
	}()
	if compact {
		// The conversation grew past compactAt: compact it rather than start over, so
		// the agent keeps what it learnt of the project.
		c := req
		c.Resume, c.Schema, c.ReadOnly, c.MaxTurns, c.Effort = resume, nil, false, 0, ""
		c.Prompt = "/compact Garde l’objectif de la boucle, les conventions du projet et ce qui reste à faire."
		c.Timeout = 10 * time.Minute
		c.OnEvent = nil
		res := m.opts.Runner(ctx, c)
		m.recordAction(l.ID, spec, "compact", res, true)
		m.mu.Lock()
		if cur := m.loops[l.ID]; cur != nil && res.OK() {
			cur.Sessions.Compacted(spec.ID, sessionRole(role), m.opts.Now())
		}
		m.mu.Unlock()
		if res.OK() {
			m.decide(l.ID, "compaction", fmt.Sprintf("Session de %s compactée au lieu d’être recommencée.", agentName(spec)), 0)
		} else {
			resume = ""
		}
	}
	attempt := func(resumeID string) agent.Result {
		r := req
		r.Resume = resumeID
		if resumeID == "" {
			r.Prompt = header + message
		} else {
			r.Prompt = message
		}
		m.mu.Lock()
		ar.Resumed = resumeID != ""
		m.mu.Unlock()
		return m.opts.Runner(ctx, r)
	}
	// perAction makes the usage that of this action alone, before anything counts it
	// (spending, budget, ledger, the task's cost): Codex reports the totals of its
	// thread, so a resumed action would count every action before it again. It
	// returns the running total to remember once the action is recorded.
	perAction := func(res *agent.Result, resumeID string) (agent.Usage, bool) {
		if !res.RunningTotal {
			return agent.Usage{}, false
		}
		total := res.Usage
		if resumeID != "" && res.SessionID == resumeID {
			m.mu.Lock()
			if cur := m.loops[l.ID]; cur != nil {
				res.Usage = cur.Sessions.PerAction(spec.ID, sessionRole(role), res.SessionID, total)
			}
			m.mu.Unlock()
		}
		return total, total != agent.Usage{}
	}
	res := attempt(resume)
	resumed := resume != ""
	total, known := perAction(&res, resume)
	if resumed && !res.OK() && !res.RateLimited && !res.Interrupted && ctx.Err() == nil {
		// The session may be gone (folder rebuilt, CLI updated): start a fresh one.
		m.recordAction(l.ID, spec, role, res, true)
		res = attempt("")
		resumed = false
		total, known = perAction(&res, "")
	}
	m.recordAction(l.ID, spec, role, res, resumed)
	if known {
		m.mu.Lock()
		if cur := m.loops[l.ID]; cur != nil {
			cur.Sessions.SetTotal(spec.ID, sessionRole(role), res.SessionID, total)
		}
		m.mu.Unlock()
	}
	return res, resumed
}

// sessionRole groups roles that can share a conversation. Scouts and reviewers both
// read with the same tools, so a review resumes the scout's warm session (and its
// prompt cache); a coder has edit tools, which changes the prompt prefix.
func sessionRole(role string) string {
	if role == ActFix {
		return "write"
	}
	return "read"
}

// recordAction books the tokens, the session and the quota signals of an action.
func (m *Manager) recordAction(loopID string, spec AgentSpec, role string, res agent.Result, resumed bool) {
	m.mu.Lock()
	defer m.mu.Unlock()
	now := m.opts.Now()
	l, ok := m.loops[loopID]
	if !ok {
		return
	}
	l.Spent.add(res.Usage, resumed, now)
	l.LastActivity = now
	st := l.modelStat(role, spec.CLI, firstNonEmpty(res.Model, spec.Model))
	st.Actions++
	st.Weighted += res.Usage.Weighted()
	if resumed {
		st.Resumed++
	}
	if !res.OK() && !res.Interrupted {
		st.Failed++
	}
	if role == "compact" {
		return
	}
	// The size of the conversation, not the action's usage: usage sums every model
	// call, which made every session look too long to resume after one action.
	// Without a reading of the last prompt (Codex), the conversation grows by what the
	// action sent uncached and wrote.
	added := res.Usage.Input + res.Usage.CacheWrite + res.Usage.Output
	ctxTokens := l.Sessions.ContextAfter(spec.ID, sessionRole(role), res.SessionID, res.Context, added)
	if res.OK() || res.SessionID != "" && !res.Interrupted {
		l.Sessions.Record(spec.ID, sessionRole(role), spec.Model, res.SessionID, ctxTokens, resumed, now)
	} else if !res.OK() && resumed {
		l.Sessions.Forget(spec.ID, sessionRole(role))
	}
	switch {
	case res.OK():
		m.succeededLocked(loopID, spec.ID)
	case !res.Interrupted && !res.RateLimited:
		m.failedLocked(loopID, spec.ID)
	}
	if res.RateLimited {
		m.limitAccountLocked(spec, res.ResetAt, res.Err)
		m.decide(loopID, "quota", fmt.Sprintf("Compte %s épuisé jusqu’à %s : mis de côté.", accountName(spec), res.ResetAt.Format("15:04")), 0)
	}
	for _, q := range res.Quotas {
		m.recordQuotaLocked(spec, q)
	}
	appendLedger(m.loopDir(loopID), ledgerEntry{
		At: now, Role: role, Agent: spec.ID, CLI: spec.CLI, Model: firstNonEmpty(res.Model, spec.Model),
		Resumed: resumed, Usage: res.Usage, Weighted: res.Usage.Weighted(), DurationMs: res.Duration.Milliseconds(),
		OK: res.OK(), Error: res.Err, Skill: skillMode(l, spec),
	})
}

func firstNonEmpty(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

/* ---------- Recherche ---------- */

func (m *Manager) runScout(ctx context.Context, l *Loop, run *loopRun, ar *actionRun, spec AgentSpec, ws string) {
	head, err := revParse(l.Project, "refs/heads/"+l.Base)
	if err == nil {
		err = cleanTo(ws, head)
	}
	if err != nil {
		m.failAction(l.ID, assignment{}, spec, "recherche impossible : "+err.Error())
		return
	}
	m.refreshMap(l, ws, head)
	family := spec.Family()
	// "low" is the default: callAgent replaces it with the agent's effort when one is set.
	res, _ := m.callAgent(ctx, l, ar, spec, ws, ActScout, scoutMessage(l, family), agent.Request{
		ReadOnly: true, Effort: "low", MaxTurns: 40, Timeout: 20 * time.Minute, Schema: scoutSchema,
	})
	_ = cleanTo(ws, head) // a scout never leaves changes behind

	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.loops[l.ID]
	if !ok {
		return
	}
	now := m.opts.Now()
	if !res.OK() {
		if !res.Interrupted && !res.RateLimited {
			cur.StateNote = "recherche échouée : " + res.Err
		}
		_ = m.saveLocked()
		return
	}
	var ans scoutAnswer
	if err := res.Decode(&ans); err != nil {
		cur.StateNote = "réponse de recherche illisible"
		m.failedLocked(cur.ID, spec.ID)
		_ = m.saveLocked()
		return
	}
	cur.LastScout[family] = now
	m.proposeCheckLocked(cur, agentName(spec), false, ans.CheckCommand)
	for _, n := range ans.Confirm {
		for _, t := range cur.Tasks {
			if t.Number == n && t.State == TaskLead && !t.Seen(family) {
				t.SeenBy = append(t.SeenBy, family)
				t.Updated = now
			}
		}
	}
	added := 0
	for _, lead := range ans.Leads {
		title := strings.TrimSpace(lead.Title)
		if title == "" || strings.TrimSpace(lead.Problem) == "" {
			continue
		}
		if dup := findDuplicateAt(cur, title, lead.Files, head); dup != nil {
			if !dup.Seen(family) {
				dup.SeenBy = append(dup.SeenBy, family)
				dup.Updated = now
			}
			continue
		}
		t := &Task{
			ID: newID(), Number: cur.NextNumber, Kind: normalizeKind(lead.Kind), Title: shortText(title, 140),
			Problem: shortText(lead.Problem, 1200), Proof: shortText(lead.Proof, 1200), Change: shortText(lead.Change, 1200),
			Files: limitFiles(lead.Files), Importance: clampInt(lead.Importance, 1, 5), Why: shortText(lead.ImportanceWhy, 300),
			SeenBy: []string{family}, FoundBy: spec.ID, State: TaskLead, Created: now, Updated: now,
		}
		cur.NextNumber++
		cur.Tasks = append(cur.Tasks, t)
		added++
	}
	if added == 0 {
		cur.EmptyScouts[family]++
	} else {
		cur.EmptyScouts[family] = 0
		if cur.State == LoopFinished {
			cur.State = LoopRunning
		}
	}
	autoApprove(cur, now)
	_ = m.saveLocked()
}

func (m *Manager) refreshMap(l *Loop, ws, head string) {
	path := m.mapPath(l.ID)
	if data, err := os.ReadFile(path); err == nil && bytes.Contains(data, []byte(shortHash(head))) {
		return
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte(buildProjectMap(ws, l.Objective)), 0o600)
}

func shortHash(h string) string {
	if len(h) > 7 {
		return h[:7]
	}
	return h
}

func normalizeKind(k string) string {
	switch k = strings.ToLower(strings.TrimSpace(k)); k {
	case "bug", "amélioration", "sécurité", "tests", "performance", "ux", "fonctionnalité":
		return k
	}
	return "amélioration"
}

func limitFiles(files []string) []string {
	var out []string
	for _, f := range files {
		if f = strings.TrimSpace(f); f != "" && len(out) < 20 {
			out = append(out, shortText(f, 200))
		}
	}
	return out
}

// findDuplicate finds an open task with the same subject: a close title, or the same
// files with a close title. Duplicates confirm the existing lead instead.
func findDuplicate(l *Loop, title string, files []string) *Task {
	return findDuplicateAt(l, title, files, "")
}

func findDuplicateAt(l *Loop, title string, files []string, head string) *Task {
	norm := normTitle(title)
	for _, t := range l.Tasks {
		if t.State == TaskDropped && (t.Experiment == nil || t.Experiment.Base != head || t.Experiment.Command != l.ObjectiveCheck) {
			continue
		}
		other := normTitle(t.Title)
		sim := similarity(norm, other)
		if sim >= 0.75 || (sim >= 0.45 && overlap(files, t.Files)) {
			return t
		}
	}
	return nil
}

// stopWords carry no subject: two titles that differ only by them are the same lead.
var stopWords = map[string]bool{
	"les": true, "des": true, "une": true, "sur": true, "dans": true, "pour": true, "par": true, "avec": true,
	"sans": true, "pas": true, "est": true, "sont": true, "aux": true, "qui": true, "que": true, "plus": true,
	"the": true, "and": true, "for": true, "with": true, "not": true, "when": true, "from": true,
}

// normTitle returns the meaningful words of a title, accents folded, plurals cut.
func normTitle(s string) []string {
	var words []string
	for _, w := range strings.FieldsFunc(foldAccents(s), func(r rune) bool { return !(r >= 'a' && r <= 'z' || r >= '0' && r <= '9') }) {
		if len(w) <= 2 || stopWords[w] {
			continue
		}
		if len(w) > 4 && (strings.HasSuffix(w, "s") || strings.HasSuffix(w, "x")) {
			w = w[:len(w)-1]
		}
		words = append(words, w)
	}
	return words
}

// similarity is the Jaccard index of two word sets.
func similarity(a, b []string) float64 {
	if len(a) == 0 || len(b) == 0 {
		return 0
	}
	set := map[string]bool{}
	for _, w := range a {
		set[w] = true
	}
	inter, union := 0, len(set)
	seen := map[string]bool{}
	for _, w := range b {
		if seen[w] {
			continue
		}
		seen[w] = true
		if set[w] {
			inter++
		} else {
			union++
		}
	}
	return float64(inter) / float64(union)
}

func overlap(a, b []string) bool {
	set := map[string]bool{}
	for _, f := range a {
		set[filepath.Clean(f)] = true
	}
	for _, f := range b {
		if set[filepath.Clean(f)] {
			return true
		}
	}
	return false
}

/* ---------- Correctif ---------- */

func (m *Manager) runFix(ctx context.Context, l *Loop, run *loopRun, ar *actionRun, spec AgentSpec, ws, taskID string) {
	t := l.task(taskID)
	if t == nil {
		return
	}
	if t.Branch == "" {
		// The loop's ID keeps two loops of one project from naming a branch alike.
		t.Branch = fmt.Sprintf("atlas/%s-%s-%d-%s", slug(projectName(l.Project), 20), shortHash(l.ID), t.Number, slug(t.Title, 32))
		// A plan step builds on the previous step while that one is not merged yet.
		if t.Order > 0 && t.DependsOn == nil {
			t.Parent = previousStepBranch(l, t)
		}
	}
	from := taskBase(l, t, ws)
	if t.Order > 0 && t.DependsOn != nil {
		if !previousStepsDone(l, t) {
			m.failAction(l.ID, assignment{TaskID: taskID}, spec, "Une étape préalable est de nouveau en cours.")
			return
		}
		base, err := planStepBase(l, t, ws)
		if err != nil {
			m.mu.Lock()
			if current := m.loops[l.ID]; current != nil {
				if task := current.task(taskID); task != nil && task.State == TaskCoding {
					task.State, task.Updated = TaskFailed, m.opts.Now()
					task.Note = "Impossible de combiner les étapes préalables : " + err.Error()
					_ = m.saveLocked()
				}
			}
			m.mu.Unlock()
			return
		}
		from = base
	}
	err := checkoutTask(ws, t.Branch, from)
	if err == nil && t.Order > 0 && t.DependsOn != nil {
		var conflict bool
		conflict, err = syncWithBase(ws, from)
		t.NeedsSync = conflict
	} else if err == nil && t.NeedsSync {
		_, err = syncWithBase(ws, l.Base)
	}
	if err != nil {
		m.failAction(l.ID, assignment{TaskID: taskID}, spec, "branche impossible à préparer : "+err.Error())
		return
	}
	base, _ := git(ws, "merge-base", "HEAD", from)
	if t.Order > 0 && t.DependsOn != nil {
		base = from
	}
	experiment := m.measureObjective(ctx, l, t, from)
	if experiment != nil && experiment.Outcome != "pending" {
		m.finishObjectiveBaseline(l.ID, t.ID, experiment)
		return
	}
	effort := "medium"
	if t.Attempts > 0 || t.Importance >= 5 {
		effort = "high"
	}
	res, _ := m.callAgent(ctx, l, ar, spec, ws, ActFix, fixMessage(l, t), agent.Request{
		Effort: effort, MaxTurns: 120, Timeout: 50 * time.Minute, Schema: fixSchema,
	})
	var ans fixAnswer
	decodeErr := res.Decode(&ans)
	msg := fmt.Sprintf("atlas: #%d %s", t.Number, t.Title)
	if res.Interrupted || !res.OK() {
		msg += " (travail partiel)"
	}
	committed, commitErr := commitAll(ws, msg)
	changed := hasChanges(ws, from, t.Branch)
	done := res.OK() && commitErr == nil && decodeErr == nil && changed && ans.Status != "nothing" && ans.Status != "blocked"

	// Atlas judges the version itself, for free: diff rules first (a version that
	// rewrote its tests is refused whatever its check says), then the check, then the
	// metrics against the base.
	var violations []string
	var restored []string
	var check *Check
	var metrics []MetricResult
	baseRed := false
	if done {
		files := changedFiles(ws, from, t.Branch)
		if !l.AllowTestEdits {
			if paths, err := restoreProtected(ws, from, files); err == nil && len(paths) > 0 {
				restored = paths
				files = changedFiles(ws, from, t.Branch)
				changed = hasChanges(ws, from, t.Branch)
			}
			violations = append(violations, protectedViolations(ws, from, t.Branch, l.CheckCommand, files)...)
		}
		violations = append(violations, policyViolations(l, files)...)
	}
	if done && len(violations) == 0 && experiment != nil && ctx.Err() == nil {
		experiment.Candidate, _ = revParse(ws, "HEAD")
		experiment.After = runCheck(ctx, ws, l.ObjectiveCheck, m.opts.CheckTimeout)
		switch {
		case experiment.After.Passed:
			experiment.Outcome = "gain"
		case experiment.After.ExitCode == 1:
			experiment.Outcome = "no_gain"
			violations = append(violations, "le scénario ciblé échoue encore")
		default:
			experiment.Outcome = "uncertain"
			violations = append(violations, "le scénario ciblé n’a pas donné de résultat exploitable")
		}
	}
	if done && len(violations) == 0 && l.CheckCommand != "" {
		check = runCheck(ctx, ws, l.CheckCommand, m.opts.CheckTimeout)
		// A red check is only the task's fault if the base passes it. Atlas's own check
		// task must turn the check green.
		if !check.Passed && t.FoundBy != SourceAtlas && base != "" && ctx.Err() == nil {
			if cleanTo(ws, base) == nil {
				baseRed = !runCheck(ctx, ws, l.CheckCommand, m.opts.CheckTimeout).Passed
			}
			_ = cleanTo(ws, t.Branch)
		}
	}
	if done && len(violations) == 0 && len(l.Metrics) > 0 && (check == nil || check.Passed || baseRed) && ctx.Err() == nil {
		cache := &metricBaselines{path: filepath.Join(m.loopDir(l.ID), "metric-baselines.json")}
		metrics = measureMetrics(ctx, ws, from, t.Branch, l.Metrics, cache, m.opts.CheckTimeout)
		violations = append(violations, metricViolations(l.Metrics, metrics)...)
	}
	candidate, _ := revParse(ws, t.Branch)
	stat := ""
	if changed {
		stat = shortStat(ws, from, t.Branch)
	}
	_ = cleanTo(ws, t.Branch) // detach: the branch must stay free for merges and reviews

	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.loops[l.ID]
	if !ok {
		return
	}
	task := cur.task(taskID)
	if task == nil {
		return
	}
	now := m.opts.Now()
	task.Spent = task.Spent.Add(res.Usage)
	if task.State != TaskCoding {
		// The user decided while the agent worked (a refusal cancels the action): their
		// decision stands, and a refused task's branch goes away.
		if task.State == TaskRejected {
			go deleteBranch(cur.Project, t.Branch)
		}
		_ = m.saveLocked()
		return
	}
	task.Updated = now
	task.Branch, task.Parent = t.Branch, t.Parent
	task.Candidate = candidate
	if experiment != nil && experiment.Outcome == "pending" {
		experiment.Outcome = "uncertain"
	}
	task.recordExperiment(experiment)
	task.Prediction = nil
	task.HumanDecision = ""
	task.Delivery = nil
	task.CodedBy, task.CoderFamily = spec.ID, spec.Family()
	task.CoderModel = modelLabel(firstNonEmpty(res.Model, spec.Model))
	if base != "" {
		task.Base = base
	}
	task.DiffStat = stat
	retry := func(note string) {
		task.Attempts++
		task.Note = note
		task.State = TaskApproved
		task.Verdict = VerdictRefuted
		if task.Attempts >= maxFixAttempts {
			task.State = TaskFailed
		}
	}
	switch {
	case res.Interrupted:
		task.State = TaskApproved
		task.Interrupted = committed || changed
	case res.RateLimited:
		task.State = TaskApproved
		task.Interrupted = committed || changed
		task.Note = ""
	case !res.OK() || decodeErr != nil || commitErr != nil:
		reason := res.Err
		if reason == "" && commitErr != nil {
			reason = commitErr.Error()
		}
		if reason == "" {
			reason = "réponse illisible"
		}
		task.Interrupted = committed || changed
		retry("La passe précédente a échoué : " + shortText(reason, 400))
		task.Verdict = ""
	case ans.Status == "blocked":
		// The coder cannot do it alone: the user decides, no more tokens are spent.
		task.State = TaskFailed
		task.Summary = shortText(firstNonEmpty(ans.Summary, "Le codeur est bloqué."), 800)
		task.Note = ""
		task.Interrupted = committed || changed
	case ans.Status == "nothing" || !changed:
		task.State = TaskDropped
		m.predictDeliveryLocked(cur, task)
		task.Summary = shortText(firstNonEmpty(ans.Summary, "Rien à changer."), 600)
		task.Interrupted = false
		go deleteBranch(cur.Project, task.Branch)
	default:
		task.Summary = shortText(ans.Summary, 800)
		task.Risks = shortText(ans.Risks, 600)
		task.TestsRun = shortText(ans.TestsRun, 400)
		task.Interrupted, task.NeedsSync = false, false
		task.Version++
		task.LastCheck = check
		task.BaseRed = baseRed
		task.Violations = violations
		task.Metrics = metrics
		task.RestoredTests = restored
		if len(restored) > 0 {
			m.decide(cur.ID, "tests", fmt.Sprintf("Version %d de « %s » : Atlas a remis les tests comme sur la base (%s).", task.Version, task.Title, strings.Join(restored, ", ")), task.Number)
			appendBounded(m.memoryPath(cur.ID), fmt.Sprintf("Un codeur a modifié des tests existants (%s) pour passer : Atlas les a remis.", strings.Join(restored, ", ")), maxReviewerMemory)
		}
		if n := strings.TrimSpace(ans.Notes); n != "" {
			appendBounded(m.notesPath(cur.ID), fmt.Sprintf("#%d %s : %s", task.Number, task.Title, shortText(n, 500)), maxTeamNotes)
		}
		switch {
		case len(violations) > 0:
			hint := ""
			for _, v := range violations {
				if strings.Contains(v, "test") {
					hint = " Corrige le code, pas les tests existants : ne les modifie, ne les déplace ni ne les supprime (en ajouter est permis)."
					break
				}
			}
			retry("Atlas refuse cette version : " + strings.Join(violations, " ; ") + "." + hint)
			m.decide(cur.ID, "règles", fmt.Sprintf("Version %d de « %s » refusée : %s.", task.Version, task.Title, strings.Join(violations, " ; ")), task.Number)
		case check != nil && !check.Passed && !baseRed:
			retry("Le contrôle « " + check.Command + " » échoue après ton changement. Fin de sa sortie :\n" + tailText(check.Output, 3000))
		default:
			task.Note = ""
			task.State = TaskReviewing
			task.Verdict = VerdictUnchecked
			if (check != nil && check.Passed) || (check == nil && len(metrics) > 0) {
				task.Verdict = VerdictVerified
				cur.modelStat(ActFix, spec.CLI, firstNonEmpty(res.Model, spec.Model)).Verified++
			}
		}
	}
	_ = m.saveLocked()
}

// taskBase is what a task's branch starts from and is compared with: the previous
// plan step while it is not merged, the loop's base otherwise.
func taskBase(l *Loop, t *Task, dir string) string {
	if t.DependsOn != nil && t.Base != "" {
		return t.Base
	}
	if t.Parent != "" && branchExists(dir, t.Parent) && hasChanges(dir, l.Base, t.Parent) {
		return t.Parent
	}
	return l.Base
}

// prerequisiteHead returns the latest commit of an earlier plan step.
func prerequisiteHead(project string, earlier *Task) string {
	if earlier.State == TaskMerged {
		if earlier.Candidate != "" {
			return earlier.Candidate
		}
		return earlier.MergeCommit
	}
	if earlier.Branch != "" {
		if tip, err := revParse(project, "refs/heads/"+earlier.Branch); err == nil && tip != "" {
			return tip
		}
	}
	return earlier.Candidate
}

func stalePrerequisiteBase(l *Loop, t *Task, dir string) bool {
	if t.Base == "" {
		return true
	}
	for _, earlier := range l.Tasks {
		if !planPrerequisite(t, earlier) || (earlier.State != TaskReady && earlier.State != TaskMerged) {
			continue
		}
		if head := prerequisiteHead(dir, earlier); head != "" && !containsCommit(dir, t.Base, head) {
			return true
		}
	}
	return false
}

// planStepBase assembles the prerequisite commits without moving the project branch.
func planStepBase(l *Loop, t *Task, dir string) (string, error) {
	tip := t.Base
	if tip == "" || t.NeedsSync || stalePrerequisiteBase(l, t, dir) {
		base, err := revParse(dir, "refs/heads/"+l.Base)
		if err != nil {
			return "", err
		}
		tip = base
	}
	for _, earlier := range l.Tasks {
		if !planPrerequisite(t, earlier) || (earlier.State != TaskReady && earlier.State != TaskMerged) {
			continue
		}
		head := prerequisiteHead(dir, earlier)
		if head == "" {
			continue
		}
		if containsCommit(dir, head, tip) {
			tip = head
			continue
		}
		var err error
		tip, err = integrateCommit(dir, tip, head, fmt.Sprintf("Atlas : prérequis #%d pour #%d", earlier.Number, t.Number))
		if err != nil {
			return "", err
		}
	}
	return tip, nil
}

func formatTaskRefs(nums []int) string {
	parts := make([]string, len(nums))
	for i, n := range nums {
		parts[i] = fmt.Sprintf("#%d", n)
	}
	return strings.Join(parts, ", ")
}

type staleConflict struct {
	taskID  string
	version int
	prereqs []int
}

// reconcileDependentConflicts sends ready plan steps back for sync when a modified
// prerequisite creates an actual Git merge conflict against their branch.
func (m *Manager) reconcileDependentConflicts(id string, run *loopRun) {
	m.mu.Lock()
	l, ok := m.loops[id]
	if !ok || m.runs[id] != run || l.State != LoopRunning || l.Mode != ModeBuild {
		m.mu.Unlock()
		return
	}
	busy := make(map[string]bool, len(run.actions))
	for _, action := range run.actions {
		busy[action.TaskID] = true
	}
	hasCandidate := false
	for _, t := range l.Tasks {
		if t.State == TaskReady && t.Order > 0 && t.DependsOn != nil && t.Branch != "" && t.Candidate != "" && !busy[t.ID] && previousStepsDone(l, t) {
			hasCandidate = true
			break
		}
	}
	if !hasCandidate {
		m.mu.Unlock()
		return
	}
	snapshot := cloneLoop(l)
	m.mu.Unlock()

	baseTip, err := revParse(snapshot.Project, "refs/heads/"+snapshot.Base)
	if err != nil {
		return
	}
	var candidates []*Task
	for _, t := range snapshot.Tasks {
		if t.State == TaskReady && t.Order > 0 && t.DependsOn != nil && t.Branch != "" && t.Candidate != "" && !busy[t.ID] && previousStepsDone(snapshot, t) {
			candidates = append(candidates, t)
		}
	}
	slices.SortStableFunc(candidates, func(a, b *Task) int {
		switch {
		case a.Order < b.Order:
			return -1
		case a.Order > b.Order:
			return 1
		default:
			return 0
		}
	})

	var conflicts []staleConflict
	for _, t := range candidates {
		head, err := revParse(snapshot.Project, "refs/heads/"+t.Branch)
		if err != nil || head != t.Candidate {
			continue
		}
		var missing []int
		for _, earlier := range snapshot.Tasks {
			if !planPrerequisite(t, earlier) || (earlier.State != TaskReady && earlier.State != TaskMerged) {
				continue
			}
			if parent := prerequisiteHead(snapshot.Project, earlier); parent != "" && !containsCommit(snapshot.Project, head, parent) {
				missing = append(missing, earlier.Number)
			}
		}
		if len(missing) == 0 {
			continue
		}
		combinedTip := baseTip
		prereqsClean := true
		for _, earlier := range snapshot.Tasks {
			if !planPrerequisite(t, earlier) || (earlier.State != TaskReady && earlier.State != TaskMerged) {
				continue
			}
			parent := prerequisiteHead(snapshot.Project, earlier)
			if parent == "" {
				continue
			}
			combinedTip, err = integrateCommit(snapshot.Project, combinedTip, parent, fmt.Sprintf("Atlas : prérequis #%d", earlier.Number))
			if err != nil {
				prereqsClean = false
				break
			}
		}
		if !prereqsClean {
			continue
		}
		if _, conflict, err := mergeTree(snapshot.Project, combinedTip, head); err == nil && conflict {
			conflicts = append(conflicts, staleConflict{taskID: t.ID, version: t.Version, prereqs: missing})
		}
	}
	if len(conflicts) == 0 {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok = m.loops[id]
	if !ok || m.runs[id] != run {
		return
	}
	busyNow := make(map[string]bool, len(run.actions))
	for _, action := range run.actions {
		busyNow[action.TaskID] = true
	}
	now := m.opts.Now()
	changed := false
	for _, c := range conflicts {
		task := l.task(c.taskID)
		if task == nil || task.State != TaskReady || task.Version != c.version || busyNow[task.ID] {
			continue
		}
		refs := formatTaskRefs(c.prereqs)
		task.State = TaskApproved
		task.NeedsSync = true
		task.Attempts = 0
		task.Note = fmt.Sprintf("L’étape préalable %s a évolué et entre en conflit avec cette branche. Intègre la dernière version des prérequis et vérifie à nouveau.", refs)
		task.Updated = now
		m.decide(l.ID, "synchro", fmt.Sprintf("« %s » repart en synchronisation : conflit avec la nouvelle version de %s.", task.Title, refs), task.Number)
		changed = true
	}
	if changed {
		_ = m.saveLocked()
	}
}

// previousStepBranch returns the branch of the closest earlier plan step that is
// coded but not merged, or "".
func previousStepBranch(l *Loop, t *Task) string {
	var best *Task
	for _, o := range l.Tasks {
		if o.Order > 0 && o.Order < t.Order && o.Branch != "" && (o.State == TaskReady || o.State == TaskReviewing) {
			if best == nil || o.Order > best.Order {
				best = o
			}
		}
	}
	if best == nil {
		return ""
	}
	return best.Branch
}

/* ---------- Relecture ---------- */

// Reuse current approvals when resuming a loop or when its reviewers change.
func (m *Manager) reconcileReviewsLocked(l *Loop, run *loopRun, now time.Time) {
	busy := make(map[string]bool, len(run.actions))
	for _, action := range run.actions {
		busy[action.TaskID] = true
	}
	changed := false
	for _, task := range l.Tasks {
		if task.State == TaskReviewing && !busy[task.ID] && m.reviewCompleteLocked(l, task) {
			task.State, task.Updated = TaskReady, now
			m.predictDeliveryLocked(l, task)
			changed = true
		}
	}
	if changed {
		_ = m.saveLocked()
	}
}

func (m *Manager) runReview(ctx context.Context, l *Loop, run *loopRun, ar *actionRun, spec AgentSpec, ws, taskID string, sameFamily bool) {
	t := l.task(taskID)
	if t == nil || t.Branch == "" {
		return
	}
	if err := cleanTo(ws, t.Branch); err != nil {
		m.failAction(l.ID, assignment{}, spec, "relecture impossible : "+err.Error())
		return
	}
	stat, patch, truncated := diffOf(ws, taskBase(l, t, ws), t.Branch, 40*1024)
	res, _ := m.callAgent(ctx, l, ar, spec, ws, ActReview, reviewMessage(l, t, t.CoderFamily, stat, patch, truncated), agent.Request{
		ReadOnly: true, Effort: "medium", MaxTurns: 30, Timeout: 20 * time.Minute, Schema: reviewSchema,
	})
	_ = cleanTo(ws, t.Branch)

	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.loops[l.ID]
	if !ok {
		return
	}
	task := cur.task(taskID)
	if task == nil || task.State != TaskReviewing {
		return
	}
	now := m.opts.Now()
	task.Spent = task.Spent.Add(res.Usage)
	var ans reviewAnswer
	if !res.OK() || res.Decode(&ans) != nil {
		if res.OK() {
			m.failedLocked(cur.ID, spec.ID)
		}
		_ = m.saveLocked()
		return
	}
	if p := strings.TrimSpace(ans.Pattern); p != "" {
		appendBounded(m.memoryPath(cur.ID), shortText(p, 300), maxReviewerMemory)
	}
	task.Reviews = append(task.Reviews, Review{
		AgentID: spec.ID, Family: spec.Family(), Approve: ans.Approve, Note: shortText(ans.Note, 1500),
		Risks: shortText(ans.Risks, 800), SameFamily: sameFamily, Round: task.Version, At: now,
	})
	task.Updated = now
	if ans.Approve {
		if sameFamily || m.reviewCompleteLocked(cur, task) {
			task.State = TaskReady
		}
	} else {
		task.ReviewRounds++
		if task.ReviewRounds >= maxReviewRounds {
			// Two rejections: the user decides, with both opinions on the card.
			task.State = TaskReady
			m.alertLocked(cur, "disagree-"+task.ID, "Les IA ne sont pas d’accord", fmt.Sprintf("« %s » : la tâche #%d a été refusée deux fois en relecture, à toi de trancher.", cur.Name, task.Number))
			m.decide(cur.ID, "désaccord", fmt.Sprintf("« %s » refusée deux fois en relecture : décision laissée à l’utilisateur.", task.Title), task.Number)
		} else {
			task.State = TaskApproved
			task.Note = "Le relecteur (" + familyLabel(spec.Family()) + ") demande : " + shortText(ans.Note, 1500)
		}
	}
	if task.State == TaskReady {
		m.predictDeliveryLocked(cur, task)
	}
	_ = m.saveLocked()
}

/* ---------- Contrôles d'Atlas ---------- */

// runCheck runs the project's check in dir, bounded in time and output.
func runCheck(ctx context.Context, dir, command string, timeout time.Duration) *Check {
	cctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(cctx, "sh", "-c", command)
	cmd.Dir = dir
	cmd.Env = append(os.Environ(), "CI=1")
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	cmd.Cancel = func() error { return syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL) }
	cmd.WaitDelay = 3 * time.Second
	out := &boundedBuffer{max: 64 * 1024}
	cmd.Stdout, cmd.Stderr = out, out
	started := time.Now()
	err := cmd.Run()
	c := &Check{Command: command, Passed: err == nil, Output: tailText(out.String(), 8000), DurationMs: time.Since(started).Milliseconds(), At: time.Now()}
	if err != nil {
		c.ExitCode = -1
		if cmd.ProcessState != nil && cctx.Err() == nil {
			c.ExitCode = cmd.ProcessState.ExitCode()
		}
	}
	if cctx.Err() == context.DeadlineExceeded {
		c.Passed = false
		c.Output += fmt.Sprintf("\n[Atlas] délai dépassé (%s)", timeout)
	}
	return c
}

type boundedBuffer struct {
	max  int
	data []byte
}

func (b *boundedBuffer) Write(p []byte) (int, error) {
	b.data = append(b.data, p...)
	if len(b.data) > b.max {
		b.data = b.data[len(b.data)-b.max:]
	}
	return len(p), nil
}

func (b *boundedBuffer) String() string { return string(b.data) }

func tailText(s string, n int) string {
	s = strings.TrimSpace(s)
	if len(s) <= n {
		return s
	}
	return "…" + strings.ToValidUTF8(s[len(s)-n:], "")
}

// sensor runs the check on the base when it moved (or every SensorEvery). A failure
// becomes a lead with its proof, confirmed by Atlas itself.
func (m *Manager) sensor(ctx context.Context, loopID string, run *loopRun) {
	defer func() {
		m.mu.Lock()
		run.checking = false
		m.wakeLocked(loopID)
		m.mu.Unlock()
	}()
	m.mu.Lock()
	l, ok := m.loops[loopID]
	if !ok {
		m.mu.Unlock()
		return
	}
	project, base, command, checked := l.Project, l.Base, l.CheckCommand, l.CheckedHead
	checkedAt := run.checkedAt
	m.mu.Unlock()

	head, err := revParse(project, "refs/heads/"+base)
	if err != nil || command == "" {
		return
	}
	if head == checked && !checkedAt.IsZero() && m.opts.Now().Sub(checkedAt) < m.opts.SensorEvery {
		return
	}
	ws := m.wsPath(loopID, "atlas")
	if err := ensureWorkspace(project, ws, head); err != nil {
		return
	}
	if err := cleanTo(ws, head); err != nil {
		return
	}
	c := runCheck(ctx, ws, command, m.opts.CheckTimeout)
	if ctx.Err() != nil {
		return
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok = m.loops[loopID]
	if !ok {
		return
	}
	if l.CheckCommand != command || l.Base != base {
		return
	}
	now := m.opts.Now()
	if !c.Passed {
		for _, task := range l.Tasks {
			if task.State != TaskMerged || task.MergeCommit != head {
				continue
			}
			alreadyRecorded := false
			for _, ob := range task.Observations {
				if ob.Commit == head && ob.Outcome == "sensor_failed" && ob.Check != nil && ob.Check.Command == command {
					alreadyRecorded = true
					break
				}
			}
			if !alreadyRecorded {
				task.Observations = append(task.Observations, DeliveryObservation{Outcome: "sensor_failed", Commit: head, Check: c, At: now})
			}
		}
	}
	l.CheckedHead = head
	run.checkedAt = now
	var open *Task
	for _, t := range l.Tasks {
		if t.Seen(SourceAtlas) && t.FoundBy == SourceAtlas && t.Open() {
			open = t
		}
	}
	if !c.Passed && open == nil && head != l.CheckSnoozed {
		t := &Task{
			ID: newID(), Number: l.NextNumber, Kind: "bug", Title: "Le contrôle « " + shortText(command, 60) + " » échoue",
			Problem:    "Atlas a lancé « " + command + " » sur " + base + " (" + shortHash(head) + ") : la commande échoue.",
			Proof:      tailText(c.Output, 2500),
			Change:     "Trouver la cause de l’échec et la corriger, sans désactiver de test.",
			Importance: 4, Why: "Le contrôle du projet est rouge : chaque autre tâche serait vérifiée sur une base cassée.",
			SeenBy: []string{SourceAtlas}, FoundBy: SourceAtlas, State: TaskLead, LastCheck: c, Created: now, Updated: now,
		}
		l.NextNumber++
		l.Tasks = append(l.Tasks, t)
		if l.State == LoopFinished {
			l.State = LoopRunning
		}
		autoApprove(l, now)
	}
	if c.Passed && open != nil && open.State == TaskLead {
		open.State = TaskDropped
		open.Summary = "Le contrôle est de nouveau vert."
		open.Updated = now
	}
	_ = m.saveLocked()
}

/* ---------- Journal des tokens ---------- */

type ledgerEntry struct {
	At         time.Time   `json:"at"`
	Role       string      `json:"role"`
	Agent      string      `json:"agent"`
	CLI        string      `json:"cli"`
	Model      string      `json:"model,omitempty"`
	Resumed    bool        `json:"resumed"`
	Usage      agent.Usage `json:"usage"`
	Weighted   int64       `json:"weighted"`
	DurationMs int64       `json:"duration_ms"`
	OK         bool        `json:"ok"`
	Error      string      `json:"error,omitempty"`
	// Skill says how the agent had the expert's skill: "header" (its text in the
	// session header) or "folder" (only named), to compare the two on real loops.
	Skill string `json:"skill,omitempty"`
}

func skillMode(l *Loop, spec AgentSpec) string {
	switch {
	case l.Expert == nil || l.Expert.Skill == "":
		return ""
	case imposeSkill(spec) && l.Expert.SkillText != "":
		return "header"
	}
	return "folder"
}

func appendLedger(dir string, e ledgerEntry) {
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(filepath.Join(dir, "ledger.jsonl"), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(e)
	_, _ = f.Write(append(b, '\n'))
}

/* ---------- Copies ---------- */

// cloneLoop deep-copies what actions read outside the lock.
func cloneLoop(l *Loop) *Loop {
	c := *l
	c.Agents = append([]AgentSpec(nil), l.Agents...)
	c.RefusedHints = append([]string(nil), l.RefusedHints...)
	c.Tasks = make([]*Task, len(l.Tasks))
	for i, t := range l.Tasks {
		tc := *t
		tc.SeenBy = append([]string(nil), t.SeenBy...)
		tc.Files = append([]string(nil), t.Files...)
		tc.DependsOn = slices.Clone(t.DependsOn)
		tc.Reviews = append([]Review(nil), t.Reviews...)
		c.Tasks[i] = &tc
	}
	c.EmptyScouts = map[string]int{}
	for k, v := range l.EmptyScouts {
		c.EmptyScouts[k] = v
	}
	c.LastScout = map[string]time.Time{}
	for k, v := range l.LastScout {
		c.LastScout[k] = v
	}
	c.Sessions = SessionBook{}
	for k, v := range l.Sessions {
		c.Sessions[k] = v
	}
	return &c
}

func (m *Manager) spentByOwnerLocked(owner string, now time.Time) int64 {
	var total int64
	for _, l := range m.loops {
		if l.Owner == owner {
			total += l.Spent.dayWeighted(now)
		}
	}
	return total
}

func (m *Manager) budgetReasonLocked(l *Loop, now time.Time) string {
	if l.DailyBudget > 0 && l.Spent.dayWeighted(now) >= l.DailyBudget {
		return "budget de la boucle atteint : reprise demain"
	}
	if limit := m.budgets[l.Owner]; limit > 0 && m.spentByOwnerLocked(l.Owner, now) >= limit {
		return "budget de tous les projets atteint : reprise demain"
	}
	return ""
}

func (m *Manager) workerHeadroomLocked(l *Loop, a AgentSpec) (float64, bool) {
	if !m.retryAtLocked(l.ID, a.ID).IsZero() {
		return 0, true
	}
	return m.headroomLocked(a)
}

func (m *Manager) plansLocked(l *Loop, run *loopRun, now time.Time) []assignment {
	busy := map[string]bool{}
	tasks := map[string]bool{}
	scouting := false
	for id, action := range run.actions {
		busy[id] = true
		if action.TaskID != "" {
			tasks[action.TaskID] = true
		}
		scouting = scouting || action.Kind == ActScout || action.Kind == ActPlan
	}
	return plan(l, planInput{Busy: busy, BusyTasks: tasks, Scouting: scouting, Now: now, Headroom: func(a AgentSpec) (float64, bool) {
		return m.workerHeadroomLocked(l, a)
	}})
}

// Share each account across loops in turns. Waiting time eventually outranks
// a user-set priority, and loops with no runnable work hold no place in line.
func (m *Manager) accountTurnLocked(l *Loop, run *loopRun, account string, now time.Time) bool {
	for id, otherRun := range m.runs {
		other := m.loops[id]
		if other == nil || id == l.ID {
			continue
		}
		for agentID := range otherRun.actions {
			if spec := other.agentSpec(agentID); spec != nil && spec.AccountKey() == account {
				return false
			}
		}
		if other.State != LoopRunning || m.budgetReasonLocked(other, now) != "" {
			continue
		}
		rank := schedulingRank(l, run)
		otherRank := schedulingRank(other, otherRun)
		if otherRank.After(rank) || otherRank.Equal(rank) && id > l.ID {
			continue
		}
		for _, p := range m.plansLocked(other, otherRun, now) {
			if spec := other.agentSpec(p.AgentID); spec != nil && spec.AccountKey() == account {
				return false
			}
		}
	}
	return true
}

func schedulingRank(l *Loop, run *loopRun) time.Time {
	at := run.LastDispatch
	if at.IsZero() {
		at = l.Created
	}
	return at.Add(-time.Duration(l.Priority) * 30 * time.Second)
}
