package autoloop

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

// Errors mapped to HTTP statuses.
var (
	ErrNotFound  = errors.New("boucle introuvable")
	ErrForbidden = errors.New("accès refusé")
	ErrInvalid   = errors.New("demande invalide")
	ErrConflict  = errors.New("action impossible maintenant")
)

// Runner runs one agent action; tests replace it.
type Runner func(ctx context.Context, req agent.Request) agent.Result

// Options configure a Manager.
type Options struct {
	// Notify tells the user that something waits for them (push, ntfy).
	Notify func(title, body string)
	Runner Runner
	Now    func() time.Time
	// Tick is the scheduling period (default 2 s).
	Tick time.Duration
	// CheckTimeout bounds Atlas's checks (default 15 min).
	CheckTimeout time.Duration
	// SensorEvery bounds how often Atlas re-checks an unchanged base (default 30 min).
	SensorEvery time.Duration
	// Persons lists the accounts of a CLI (Claude relay between accounts).
	Persons func(cli string) []string
	// OwnerPersons says which accounts (CLI persons) a loop's owner may use: the relay
	// never moves an agent onto any other. A nil answer allows every account (a loop
	// without owner); an error stops the relay. Unset, every account is allowed.
	OwnerPersons func(owner string) (func(person string) bool, error)
	// ConfigDir returns an account's CLI configuration folder, where Claude keeps its
	// sessions; empty when unknown (no relay with the conversation then).
	ConfigDir func(cli, person string) string
	// StallAfter is the silence before a stall alert (default 30 min).
	StallAfter time.Duration
	// Changed is called each time something a loop view shows may have changed, so
	// that open pages read it again. It runs under the manager's lock: it must
	// return at once and never call the manager back.
	Changed func()
}

// Manager owns the loops of one TmuxAtlas server.
type Manager struct {
	mu      sync.Mutex
	dir     string
	opts    Options
	loops   map[string]*Loop
	runs    map[string]*loopRun
	limits  map[string]*accountState
	budgets map[string]int64
	// cooldowns hold back an agent after failed actions (loopID|agentID).
	cooldowns map[string]*cooldown
	alerted   map[string]time.Time
	pidMu     sync.Mutex
	ctx       context.Context
	cancel    context.CancelFunc
	wg        sync.WaitGroup
	seq       int
}

// accountState is what Atlas knows about an account's quotas.
type accountState struct {
	Until   time.Time     `json:"until,omitempty"`
	Reason  string        `json:"reason,omitempty"`
	Quotas  []agent.Quota `json:"quotas,omitempty"`
	Updated time.Time     `json:"updated"`
}

// NewManager loads the loops saved in dir and restarts those that were running.
func NewManager(dir string, opts Options) (*Manager, error) {
	if opts.Runner == nil {
		opts.Runner = agent.Run
	}
	if opts.Now == nil {
		opts.Now = time.Now
	}
	if opts.Tick <= 0 {
		opts.Tick = 2 * time.Second
	}
	if opts.CheckTimeout <= 0 {
		opts.CheckTimeout = 15 * time.Minute
	}
	if opts.SensorEvery <= 0 {
		opts.SensorEvery = 30 * time.Minute
	}
	if opts.StallAfter <= 0 {
		opts.StallAfter = 30 * time.Minute
	}
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	ctx, cancel := context.WithCancel(context.Background())
	m := &Manager{dir: dir, opts: opts, loops: map[string]*Loop{}, runs: map[string]*loopRun{}, limits: map[string]*accountState{}, budgets: map[string]int64{}, cooldowns: map[string]*cooldown{}, alerted: map[string]time.Time{}, ctx: ctx, cancel: cancel}
	if err := m.load(); err != nil {
		cancel()
		return nil, err
	}
	// Agents an earlier hub left running would duplicate the work about to restart.
	m.cleanupOrphans()
	m.mu.Lock()
	for id, l := range m.loops {
		if err := m.reconcileDeliveryLocked(l); err != nil {
			l.StateNote = "Reprise de livraison : " + err.Error()
		}
		// Finished loops restart too: Atlas keeps checking their base for free.
		if l.State == LoopRunning || l.State == LoopBudget || l.State == LoopFinished {
			m.startLocked(id)
		}
	}
	m.mu.Unlock()
	return m, nil
}

// Shutdown stops every loop goroutine; loops keep their state and restart on the next
// start of the server.
func (m *Manager) Shutdown() {
	m.cancel()
	m.wg.Wait()
}

/* ---------- Persistance ---------- */

type stateFile struct {
	Budgets map[string]int64         `json:"budgets,omitempty"`
	Loops   []*Loop                  `json:"loops"`
	Limits  map[string]*accountState `json:"limits,omitempty"`
}

func (m *Manager) statePath() string { return filepath.Join(m.dir, "state.json") }

func (m *Manager) load() error {
	data, err := os.ReadFile(m.statePath())
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	var st stateFile
	if err := json.Unmarshal(data, &st); err != nil {
		return fmt.Errorf("état des boucles illisible : %w", err)
	}
	for owner, budget := range st.Budgets {
		m.budgets[owner] = budget
	}
	now := m.opts.Now()
	for _, l := range st.Loops {
		if l == nil || l.ID == "" {
			continue
		}
		normalizeLoop(l)
		// Nothing runs after a restart: a task cut in the middle goes back in the queue,
		// with its partial work kept on its branch.
		for _, t := range l.Tasks {
			if t.Prediction != nil && t.Prediction.Action == "pending" {
				t.Prediction.Action = "ask"
				t.Prediction.Reason = "La vérification a été interrompue avant la décision."
				t.Prediction.At = now
			}
			if t.State == TaskCoding {
				t.State = TaskApproved
				t.Interrupted = true
				t.Updated = now
			}
		}
		m.loops[l.ID] = l
	}
	for k, v := range st.Limits {
		if v != nil && v.Until.After(now) {
			m.limits[k] = v
		}
	}
	return nil
}

func normalizeLoop(l *Loop) {
	if l.EmptyScouts == nil {
		l.EmptyScouts = map[string]int{}
	}
	if l.LastScout == nil {
		l.LastScout = map[string]time.Time{}
	}
	if l.Sessions == nil {
		l.Sessions = SessionBook{}
	}
	if l.Tasks == nil {
		l.Tasks = []*Task{}
	}
	for _, t := range l.Tasks {
		if t.SeenBy == nil {
			t.SeenBy = []string{}
		}
	}
}

// changed tells open pages that a loop view moved (a save, an action starting or
// ending, a line of an agent's output).
func (m *Manager) changed() {
	if m.opts.Changed != nil {
		m.opts.Changed()
	}
}

// saveLocked writes the state atomically. Callers hold m.mu.
func (m *Manager) saveLocked() error {
	m.changed()
	st := stateFile{Limits: m.limits, Budgets: m.budgets}
	ids := make([]string, 0, len(m.loops))
	for id := range m.loops {
		ids = append(ids, id)
	}
	sort.Strings(ids)
	for _, id := range ids {
		st.Loops = append(st.Loops, m.loops[id])
	}
	data, err := json.MarshalIndent(st, "", " ")
	if err != nil {
		return err
	}
	tmp, err := os.CreateTemp(m.dir, "state-*.json")
	if err != nil {
		return err
	}
	if _, err := tmp.Write(data); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	if err := tmp.Sync(); err != nil {
		tmp.Close()
		os.Remove(tmp.Name())
		return err
	}
	tmp.Close()
	return os.Rename(tmp.Name(), m.statePath())
}

func (m *Manager) loopDir(id string) string { return filepath.Join(m.dir, "loops", id) }

// loopSkills holds the skills a loop froze when it was created. A loop whose copy is
// missing (folder lost) falls back to the embedded catalogue.
func (m *Manager) loopSkills(l *Loop) fs.FS {
	dir := filepath.Join(m.loopDir(l.ID), "skills")
	if e := l.Expert; e != nil && e.Skill != "" {
		if _, err := os.Stat(filepath.Join(dir, e.Skill, "SKILL.md")); err == nil {
			return os.DirFS(dir)
		}
	}
	fsys, _ := builtinSkills()
	return fsys
}

func (m *Manager) wsPath(loopID, agentID string) string {
	return filepath.Join(m.loopDir(loopID), "ws", safeName(agentID))
}

func (m *Manager) mapPath(loopID string) string {
	return filepath.Join(m.loopDir(loopID), "carte.md")
}

func safeName(s string) string {
	var b strings.Builder
	for _, r := range s {
		switch {
		case r >= 'a' && r <= 'z', r >= 'A' && r <= 'Z', r >= '0' && r <= '9', r == '-', r == '_', r == '.':
			b.WriteRune(r)
		default:
			b.WriteByte('_')
		}
	}
	return b.String()
}

func newID() string {
	var b [6]byte
	_, _ = rand.Read(b[:])
	return hex.EncodeToString(b[:])
}

/* ---------- Accès ---------- */

// Caller identifies who asks.
type Caller struct {
	ID    string
	Name  string
	Admin bool
}

func canAccess(l *Loop, c Caller) bool { return c.Admin || l.Owner == "" || l.Owner == c.ID }

func (m *Manager) getLocked(id string, c Caller) (*Loop, error) {
	l, ok := m.loops[id]
	if !ok {
		return nil, ErrNotFound
	}
	if !canAccess(l, c) {
		return nil, ErrForbidden
	}
	return l, nil
}

/* ---------- Création et réglages ---------- */

// AgentInput chooses an account (and optionally a model and effort) for a loop.
type AgentInput struct {
	CLI    string `json:"cli"`
	Person string `json:"person,omitempty"`
	Model  string `json:"model,omitempty"`
	Effort string `json:"effort,omitempty"`
}

// CreateRequest creates a loop.
type CreateRequest struct {
	UseProjectPolicy bool         `json:"use_project_policy,omitempty"`
	Name             string       `json:"name"`
	Project          string       `json:"project"`
	Base             string       `json:"base,omitempty"`
	Objective        string       `json:"objective"`
	CheckCommand     string       `json:"check_command,omitempty"`
	ObjectiveCheck   string       `json:"objective_check,omitempty"`
	Agents           []AgentInput `json:"agents"`
	Parallel         int          `json:"parallel,omitempty"`
	MaxWaiting       int          `json:"max_waiting,omitempty"`
	AutoStart        *bool        `json:"auto_start,omitempty"`
	DailyBudget      int64        `json:"daily_budget,omitempty"`
	// Mode is "fix" (default) or "build" (a plan first).
	Mode           string   `json:"mode,omitempty"`
	AllowTestEdits bool     `json:"allow_test_edits,omitempty"`
	Forbidden      []string `json:"forbidden,omitempty"`
	MaxFiles       int      `json:"max_files,omitempty"`
	Metrics        []Metric `json:"metrics,omitempty"`
	Start          bool     `json:"start"`
	// Expert is the id of a ready-made expert (see experts.json). It fills what the
	// request leaves unset: objective, type of loop, go-ahead and diff rules.
	Expert string `json:"expert,omitempty"`
	// CheckProposal is a check found in the project's files that nobody tried: Atlas
	// runs it on the base and adopts it only if it passes. Ignored with CheckCommand.
	CheckProposal string `json:"check_proposal,omitempty"`
}

func validateRules(forbidden []string, maxFiles int) ([]string, error) {
	if len(forbidden) > 30 || maxFiles < 0 || maxFiles > 10000 {
		return nil, fmt.Errorf("%w : règles du diff invalides", ErrInvalid)
	}
	var out []string
	for _, f := range forbidden {
		f = strings.TrimSpace(f)
		if f == "" {
			continue
		}
		if len(f) > 300 || strings.ContainsAny(f, "\n\r\x00") {
			return nil, fmt.Errorf("%w : chemin interdit invalide", ErrInvalid)
		}
		out = append(out, f)
	}
	return out, nil
}

func validateAgentConfig(model, effort string) (string, string, error) {
	model = strings.TrimSpace(model)
	effort = strings.ToLower(strings.TrimSpace(effort))
	if len(model) > 120 || strings.ContainsAny(model, " \t\n\r'\"`$;|&<>") {
		return "", "", fmt.Errorf("%w : modèle invalide", ErrInvalid)
	}
	if effort != "" && !agent.ValidEffort(effort) {
		return "", "", fmt.Errorf("%w : niveau d’effort invalide %q", ErrInvalid, effort)
	}
	return model, effort, nil
}

func buildAgents(in []AgentInput) ([]AgentSpec, error) {
	if len(in) == 0 {
		return nil, fmt.Errorf("%w : choisis au moins un compte", ErrInvalid)
	}
	seen := map[string]bool{}
	var out []AgentSpec
	for _, a := range in {
		a.CLI = strings.TrimSpace(a.CLI)
		a.Person = strings.TrimSpace(a.Person)
		if !agent.ValidCLI(a.CLI) {
			return nil, fmt.Errorf("%w : CLI inconnu %q", ErrInvalid, a.CLI)
		}
		if strings.ContainsAny(a.Person, " \t\n\r'\"`$;|&<>") {
			return nil, fmt.Errorf("%w : compte invalide", ErrInvalid)
		}
		model, effort, err := validateAgentConfig(a.Model, a.Effort)
		if err != nil {
			return nil, err
		}
		id := agentID(a.CLI, a.Person, model)
		if seen[id] {
			continue
		}
		seen[id] = true
		out = append(out, AgentSpec{ID: id, CLI: a.CLI, Person: a.Person, Model: model, Effort: effort})
	}
	return out, nil
}

// Create validates and saves a new loop.
func (m *Manager) Create(req CreateRequest, c Caller) (*LoopView, error) {
	project, err := validateProject(req.Project)
	if err != nil {
		return nil, err
	}
	var expert *Expert
	if id := strings.TrimSpace(req.Expert); id != "" {
		e, ok := expertByID(id)
		if !ok {
			return nil, fmt.Errorf("%w : expert inconnu", ErrInvalid)
		}
		expert = &e
	}
	objective := strings.TrimSpace(req.Objective)
	ownGoal := objective != ""
	if expert != nil && !ownGoal {
		if expert.NeedsGoal {
			return nil, fmt.Errorf("%w : décris ce que l’expert « %s » doit construire", ErrInvalid, expert.Name)
		}
		objective = expert.Mission
	}
	if objective == "" || len(objective) > 8000 {
		return nil, fmt.Errorf("%w : décris l’objectif (8 000 caractères au plus)", ErrInvalid)
	}
	if len(req.CheckCommand) > 2000 || strings.ContainsAny(req.CheckCommand, "\n\r") {
		return nil, fmt.Errorf("%w : commande de contrôle invalide", ErrInvalid)
	}
	if len(req.CheckProposal) > 2000 {
		return nil, fmt.Errorf("%w : commande de contrôle invalide", ErrInvalid)
	}
	agents, err := buildAgents(req.Agents)
	if err != nil {
		return nil, err
	}
	base := strings.TrimSpace(req.Base)
	if base == "" {
		base = currentBranch(project)
	}
	if base == "" {
		return nil, fmt.Errorf("%w : le projet n’est sur aucune branche (HEAD détachée)", ErrInvalid)
	}
	if !branchExists(project, base) {
		return nil, fmt.Errorf("%w : branche %s introuvable", ErrInvalid, base)
	}
	name := strings.TrimSpace(req.Name)
	if name == "" && expert != nil && !ownGoal {
		name = expert.Name
	}
	if name == "" {
		name = shortText(objective, 48)
	}
	parallel := clampInt(req.Parallel, 1, len(agents))
	if req.Parallel == 0 {
		parallel = 1
	}
	maxWaiting := req.MaxWaiting
	if maxWaiting <= 0 && expert != nil {
		maxWaiting = expert.MaxWaiting
	}
	if maxWaiting <= 0 {
		maxWaiting = 3
	}
	auto := true
	if expert != nil {
		auto = expert.AutoStart
	}
	if req.AutoStart != nil {
		auto = *req.AutoStart
	}
	mode := ModeFix
	if req.Mode == "" && expert != nil {
		mode = expert.Mode
	} else if req.Mode == ModeBuild {
		mode = ModeBuild
	} else if req.Mode != "" && req.Mode != ModeFix {
		return nil, fmt.Errorf("%w : type de boucle inconnu", ErrInvalid)
	}
	forbidden, err := validateRules(req.Forbidden, req.MaxFiles)
	if err != nil {
		return nil, err
	}
	maxFiles, allowTestEdits := req.MaxFiles, req.AllowTestEdits
	if expert != nil {
		// The expert's diff rules apply only when the request sets none.
		if len(forbidden) == 0 && maxFiles == 0 {
			forbidden, maxFiles = append([]string(nil), expert.Forbidden...), expert.MaxFiles
		}
		allowTestEdits = allowTestEdits || expert.AllowTestEdits
	}
	metrics, err := validateMetrics(req.Metrics)
	if err != nil {
		return nil, err
	}
	objectiveCheck, err := validateObjectiveCheck(req.ObjectiveCheck)
	if err != nil {
		return nil, err
	}
	now := m.opts.Now()
	l := &Loop{
		ID: newID(), Owner: c.ID, OwnerName: c.Name, Name: shortText(name, 80), Project: project, Base: base,
		Objective: objective, ObjectiveCheck: objectiveCheck, CheckCommand: strings.TrimSpace(req.CheckCommand), Agents: agents,
		Parallel: parallel, MaxWaiting: clampInt(maxWaiting, 1, 20), AutoStart: auto, DailyBudget: max64(0, req.DailyBudget),
		State: LoopStopped, NextNumber: 1, Created: now, Updated: now,
		Mode: mode, AllowTestEdits: allowTestEdits, Forbidden: forbidden, MaxFiles: maxFiles, Metrics: metrics,
	}
	if expert != nil {
		l.Expert = expert.snapshot()
	}
	if mode == ModeBuild {
		l.PlanStatus = PlanDrafting
	}
	normalizeLoop(l)
	m.mu.Lock()
	defer m.mu.Unlock()
	if req.UseProjectPolicy {
		list := m.loadProjectListsLocked()[ownerKey(c)]
		if list == nil {
			return nil, fmt.Errorf("%w : politique de projet introuvable", ErrNotFound)
		}
		profile, ok := list.Profiles[project]
		if !ok {
			return nil, fmt.Errorf("%w : politique de projet introuvable", ErrNotFound)
		}
		l.DeliveryMode, l.DeliveryKind, l.DeliveryStrategy = profile.DeliveryMode, profile.DeliveryKind, profile.DeliveryStrategy
	}
	if e := l.Expert; e != nil && e.Skill != "" {
		fsys, err := builtinSkills()
		if err == nil {
			// The loop's folder holds its logs: private, as appendLedger makes it.
			err = os.MkdirAll(m.loopDir(l.ID), 0o700)
		}
		if err == nil {
			err = freezeSkill(fsys, e.Skill, filepath.Join(m.loopDir(l.ID), "skills"))
		}
		if err != nil {
			_ = os.RemoveAll(m.loopDir(l.ID))
			return nil, fmt.Errorf("skill %s impossible à copier : %w", e.Skill, err)
		}
	}
	m.loops[l.ID] = l
	if req.Start {
		l.State = LoopRunning
	}
	if err := m.saveLocked(); err != nil {
		delete(m.loops, l.ID)
		_ = os.RemoveAll(m.loopDir(l.ID))
		return nil, err
	}
	m.proposeCheckLocked(l, "Atlas (fichiers du projet)", true, req.CheckProposal)
	if l.CheckProposal != nil {
		_ = m.saveLocked()
	}
	if req.Start {
		m.startLocked(l.ID)
	}
	v := m.viewLocked(l)
	return &v, nil
}

func validateProject(raw string) (string, error) {
	dir := strings.TrimSpace(raw)
	if dir == "" || !filepath.IsAbs(dir) {
		return "", fmt.Errorf("%w : chemin de projet absolu requis", ErrInvalid)
	}
	dir = filepath.Clean(dir)
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	st, err := os.Stat(dir)
	if err != nil || !st.IsDir() {
		return "", fmt.Errorf("%w : dossier introuvable", ErrInvalid)
	}
	top, err := git(dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return "", fmt.Errorf("%w : ce dossier n’est pas un dépôt git", ErrInvalid)
	}
	if _, err := revParse(dir, "HEAD"); err != nil {
		return "", fmt.Errorf("%w : le dépôt n’a encore aucun commit", ErrInvalid)
	}
	return top, nil
}

// SettingsRequest changes a loop's settings; nil fields stay.
type SettingsRequest struct {
	Priority         *int      `json:"priority,omitempty"`
	GlobalBudget     *int64    `json:"global_budget,omitempty"`
	DeliveryMode     *string   `json:"delivery_mode,omitempty"`
	DeliveryKind     *string   `json:"delivery_kind,omitempty"`
	DeliveryStrategy *string   `json:"delivery_strategy,omitempty"`
	ID               string    `json:"id"`
	Name             *string   `json:"name,omitempty"`
	Objective        *string   `json:"objective,omitempty"`
	CheckCommand     *string   `json:"check_command,omitempty"`
	ObjectiveCheck   *string   `json:"objective_check,omitempty"`
	Parallel         *int      `json:"parallel,omitempty"`
	MaxWaiting       *int      `json:"max_waiting,omitempty"`
	AutoStart        *bool     `json:"auto_start,omitempty"`
	DailyBudget      *int64    `json:"daily_budget,omitempty"`
	AllowTestEdits   *bool     `json:"allow_test_edits,omitempty"`
	Forbidden        *[]string `json:"forbidden,omitempty"`
	MaxFiles         *int      `json:"max_files,omitempty"`
	Metrics          *[]Metric `json:"metrics,omitempty"`
}

// Update changes settings; running agents see them at their next action.
func (m *Manager) Update(req SettingsRequest, c Caller) (*LoopView, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	l, err := m.getLocked(req.ID, c)
	if err != nil {
		return nil, err
	}
	mode, kind, strategy := firstNonEmpty(l.DeliveryMode, "manual"), l.DeliveryKind, firstNonEmpty(l.DeliveryStrategy, StrategyStandard)
	if req.DeliveryMode != nil {
		mode = *req.DeliveryMode
	}
	if req.DeliveryKind != nil {
		kind = strings.TrimSpace(*req.DeliveryKind)
	}
	if req.DeliveryStrategy != nil {
		strategy = *req.DeliveryStrategy
	}
	if err := validateDeliveryPolicy(mode, kind, strategy); err != nil {
		return nil, err
	}
	if req.Objective != nil {
		o := strings.TrimSpace(*req.Objective)
		if o == "" || len(o) > 8000 {
			return nil, fmt.Errorf("%w : objectif vide ou trop long", ErrInvalid)
		}
		if o != l.Objective {
			l.Objective = o
			// A new objective deserves new scouts, and the sessions carry the old one.
			l.EmptyScouts = map[string]int{}
			l.Sessions = SessionBook{}
		}
	}
	if req.Name != nil && strings.TrimSpace(*req.Name) != "" {
		l.Name = shortText(strings.TrimSpace(*req.Name), 80)
	}
	if req.CheckCommand != nil {
		cmd := strings.TrimSpace(*req.CheckCommand)
		if len(cmd) > 2000 || strings.ContainsAny(cmd, "\n\r") {
			return nil, fmt.Errorf("%w : commande de contrôle invalide", ErrInvalid)
		}
		if cmd != l.CheckCommand {
			// The check is now the user's: typed, or removed on purpose. A removed
			// check is not proposed again.
			l.CheckProposal = nil
			if cmd == "" {
				l.CheckProposal = &CheckProposal{Status: ProposalDeclined, At: m.opts.Now()}
			}
		}
		l.CheckCommand = cmd
		l.CheckedHead = ""
	}
	if req.ObjectiveCheck != nil {
		command, err := validateObjectiveCheck(*req.ObjectiveCheck)
		if err != nil {
			return nil, err
		}
		l.ObjectiveCheck = command
	}
	if req.Parallel != nil {
		l.Parallel = clampInt(*req.Parallel, 1, max(1, len(l.Agents)))
	}
	if req.MaxWaiting != nil {
		l.MaxWaiting = clampInt(*req.MaxWaiting, 1, 20)
	}
	if req.AutoStart != nil {
		l.AutoStart = *req.AutoStart
		autoApprove(l, m.opts.Now())
	}
	if req.AllowTestEdits != nil {
		l.AllowTestEdits = *req.AllowTestEdits
	}
	if req.Forbidden != nil || req.MaxFiles != nil {
		forbidden, maxFiles := l.Forbidden, l.MaxFiles
		if req.Forbidden != nil {
			forbidden = *req.Forbidden
		}
		if req.MaxFiles != nil {
			maxFiles = *req.MaxFiles
		}
		clean, err := validateRules(forbidden, maxFiles)
		if err != nil {
			return nil, err
		}
		l.Forbidden, l.MaxFiles = clean, maxFiles
	}
	if req.Metrics != nil {
		metrics, err := validateMetrics(*req.Metrics)
		if err != nil {
			return nil, err
		}
		l.Metrics = metrics
	}
	if req.DailyBudget != nil {
		l.DailyBudget = max64(0, *req.DailyBudget)
		if l.State == LoopBudget {
			l.State = LoopRunning
			l.StateNote = ""
		}
	}
	if req.Priority != nil {
		l.Priority = clampInt(*req.Priority, 0, 4)
	}
	if req.GlobalBudget != nil {
		if m.budgets == nil {
			m.budgets = map[string]int64{}
		}
		m.budgets[l.Owner] = max64(0, *req.GlobalBudget)
	}
	l.DeliveryMode, l.DeliveryKind, l.DeliveryStrategy = mode, kind, strategy
	l.Updated = m.opts.Now()
	if err := m.saveLocked(); err != nil {
		return nil, err
	}
	m.wakeLocked(l.ID)
	v := m.viewLocked(l)
	return &v, nil
}

// Delete stops a loop and removes its folders and unmerged branches. Merged work stays.
func (m *Manager) Delete(id string, c Caller) error {
	m.mu.Lock()
	l, err := m.getLocked(id, c)
	if err != nil {
		m.mu.Unlock()
		return err
	}
	run := m.runs[id]
	delete(m.runs, id)
	m.mu.Unlock()
	if run != nil {
		run.stop()
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, a := range l.Agents {
		removeWorkspace(l.Project, m.wsPath(id, a.ID))
	}
	removeWorkspace(l.Project, m.wsPath(id, "atlas"))
	for _, t := range l.Tasks {
		if t.Branch != "" && t.State != TaskMerged {
			deleteBranch(l.Project, t.Branch)
		}
	}
	delete(m.loops, id)
	_ = os.RemoveAll(m.loopDir(id))
	return m.saveLocked()
}

func clampInt(v, lo, hi int) int {
	if hi < lo {
		hi = lo
	}
	if v < lo {
		return lo
	}
	if v > hi {
		return hi
	}
	return v
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
