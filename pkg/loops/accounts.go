package loops

import (
	"context"
	"fmt"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/aiaccounts"
	"github.com/LosFurina/tmuxatlas/pkg/tmux"
)

// WorkerDisconnected: the account is registered but its CLI is logged out.
// The worker comes back by itself once the account is connected again.
const WorkerDisconnected = "disconnected"

// accountRecheck is how often login states are checked again: each check
// starts the CLI's status command.
const accountRecheck = 60 * time.Second

// accountStatusCheck asks the launcher for one profile's login state. A
// profile without a credentials file is logged out without starting a CLI.
var accountStatusCheck = func(s *aiaccounts.Store, p aiaccounts.Profile) string {
	dir, err := s.Dir(p)
	if err != nil || !hasLocalAuthFile(dir, p.Provider) {
		return aiaccounts.StatusNotLoggedIn
	}
	return s.Status(p)
}

func (m *Manager) statusCache() *aiaccounts.StatusCache {
	m.accountsOnce.Do(func() {
		m.accounts = aiaccounts.NewStatusCache(accountsDirPath(m.accountsDir), accountRecheck)
		m.accounts.Check = func(s *aiaccounts.Store, p aiaccounts.Profile) string { return accountStatusCheck(s, p) }
	})
	return m.accounts
}

// accountState is the login state of one worker (cli:person).
type accountState struct {
	connected bool
	status    string
	profileID string
}

// accountStates reads the login state of every registered account, from the
// cache when it is recent. It starts CLI processes: never call it locked.
func (m *Manager) accountStates() map[string]accountState {
	out := map[string]accountState{}
	if !accountsDirExists(m.accountsDir) {
		return out
	}
	states, err := m.statusCache().Accounts(false)
	if err != nil {
		return out
	}
	for _, st := range states {
		if st.Profile.Person == "" || !ValidCLI(st.Profile.Provider) {
			continue
		}
		out[makeWorkerID(st.Profile.Provider, st.Profile.Person)] = accountState{st.Connected, st.Status, st.Profile.ID}
	}
	return out
}

// forgetAccountStatus makes the next check ask the CLI again.
func (m *Manager) forgetAccountStatus(w *LoopWorker) {
	if w == nil || m.accounts == nil {
		return
	}
	states, err := m.accounts.Accounts(false)
	if err != nil {
		return
	}
	for _, st := range states {
		if st.Profile.Provider == w.CLI && aiaccounts.Fold(st.Profile.Person) == aiaccounts.Fold(w.Person) {
			m.accounts.Invalidate(st.Profile.ID)
		}
	}
}

func disconnectedMessage(w LoopWorker) string {
	return fmt.Sprintf("Compte %s déconnecté : reconnecte-le avec « Reconnecter » dans Boucles (ou tmuxatlas ai login).", workerDisplayLabel(w))
}

// applyAccountStatesLocked takes logged-out accounts out of the relay and
// brings them back once connected again.
func applyAccountStatesLocked(loop *Loop, states map[string]accountState, now time.Time) {
	for i := range loop.Workers {
		w := &loop.Workers[i]
		st, known := states[w.ID]
		if !known || w.Person == "" {
			continue
		}
		switch {
		case !st.connected && (w.Status == WorkerReady || w.Status == WorkerError):
			w.Status = WorkerDisconnected
			w.LastError = disconnectedMessage(*w)
		case st.connected && w.Status == WorkerDisconnected:
			w.Status = WorkerReady
			w.LastError = ""
			w.Status = normalizeWorkerStatus(*w, now)
		}
	}
}

// onlyDisconnectedLocked: every usable worker is merely logged out.
func onlyDisconnectedLocked(loop *Loop) bool {
	found := false
	for _, w := range loop.Workers {
		if !w.Enabled || w.Paused {
			continue
		}
		if w.Status != WorkerDisconnected {
			return false
		}
		found = true
	}
	return found
}

// accountLostOutput recognizes a launcher or CLI refusal for a logged-out
// account, so the worker is marked disconnected with a clear message.
var accountLostOutput = regexp.MustCompile(`(?i)(personne inconnue avec un compte|non connecté|reconnectez ce profil|not logged in|please run /login|invalid api key|oauth token has expired|authentication_error|log in to continue)`)

// AccountLoginResponse is the tmux session where a login runs.
type AccountLoginResponse = ChatResponse

// OpenAccountLogin opens a tmux session running the launcher's login for a
// person's account of a CLI, so it can be reconnected from the browser.
func (m *Manager) OpenAccountLogin(cli, person, ownerID, ownerName string) (*AccountLoginResponse, error) {
	if m.tmuxClient == nil {
		return nil, fmt.Errorf("client tmux indisponible")
	}
	if !ValidCLI(cli) {
		return nil, fmt.Errorf("%w: CLI invalide", ErrInvalid)
	}
	person = strings.TrimSpace(person)
	store := aiaccounts.ReadStore(accountsDirPath(m.accountsDir))
	profile, ok := store.ForPerson(cli, person, nil)
	if !ok {
		return nil, fmt.Errorf("%w: %s n'a pas de compte %s", ErrInvalid, person, cli)
	}
	self := launcherPath()
	if self == "" {
		return nil, fmt.Errorf("lanceur introuvable")
	}
	session := m.pickSessionName("connexion-" + cli + "-" + person)
	home := "/"
	if dir := accountsDirPath(m.accountsDir); dir != "" {
		home = filepath.Dir(dir)
	}
	if ownerID != "" {
		if err := m.tmuxClient.NewOwnedSession(session, home, ownerID, ownerName); err != nil {
			return nil, err
		}
	} else if err := m.tmuxClient.NewSessionIn(session, home); err != nil {
		return nil, err
	}
	line := shellQuote(self) + " ai --data-dir " + shellQuote(store.Root) + " login " + profile.ID + " --foreground"
	exact := tmux.ExactWindow(session, "")
	if err := m.tmuxClient.SendLiteral(exact, line); err != nil {
		return nil, err
	}
	if err := m.tmuxClient.SendEnter(exact); err != nil {
		return nil, err
	}
	m.statusCache().Invalidate(profile.ID)
	if m.onSessionCreated != nil {
		m.onSessionCreated()
	}
	return &AccountLoginResponse{HostID: m.localHostID, Session: session, Key: sessionKey(m.localHostID, session), Cwd: home, CLI: cli, Person: profile.Person}, nil
}

// launcherPath is the TmuxAtlas binary, which embeds the account launcher.
var launcherPath = func() string {
	exe, err := osExecutable()
	if err != nil {
		return ""
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved
	}
	return exe
}

// loadAccountsWithStatus lists every registered account with its login
// state, for the creation dialog. Unlike LoadAccounts, logged-out accounts
// are listed too, so they can be reconnected.
func (m *Manager) loadAccountsWithStatus(refresh bool) map[string][]Profile {
	result := map[string][]Profile{CLIClaude: {}, CLICodex: {}, CLIAgy: {}}
	if !accountsDirExists(m.accountsDir) {
		return result
	}
	states, err := m.statusCache().Accounts(refresh)
	if err != nil {
		return LoadAccounts(m.accountsDir)
	}
	for _, st := range states {
		p := st.Profile
		if !ValidCLI(p.Provider) {
			continue
		}
		connected := st.Connected
		result[p.Provider] = append(result[p.Provider], Profile{
			ID: p.ID, Provider: p.Provider, Name: p.Name, Person: p.Person, Account: p.Account,
			Connected: &connected, Status: st.Status,
		})
	}
	return result
}

// modelCache lists the models of each account; AGY's list starts the CLI.
func (m *Manager) modelCache() *aiaccounts.ModelCache {
	m.modelsOnce.Do(func() {
		m.models = &aiaccounts.ModelCache{TTL: 6 * time.Hour, Root: accountsDirPath(m.accountsDir)}
	})
	return m.models
}

// Models returns the models a person's account of a CLI can use.
func (m *Manager) Models(cli, person string) (aiaccounts.ModelCatalog, error) {
	if !ValidCLI(cli) {
		return aiaccounts.ModelCatalog{}, fmt.Errorf("%w: CLI invalide", ErrInvalid)
	}
	catalog, ok := m.modelCache().Get(cli, strings.TrimSpace(person))
	if !ok {
		return aiaccounts.ModelCatalog{}, fmt.Errorf("%w: %s n'a pas de compte %s", ErrNotFound, person, cli)
	}
	return catalog, nil
}

// InvalidateModels forgets a CLI's model lists, after an update of the CLI.
func (m *Manager) InvalidateModels(cli string) { m.modelCache().InvalidateProvider(cli) }

// recheckQuota asks the quota sources whether an agent that failed without a
// recognised limit message actually ran out. CLI wording changes with
// updates; the quota read does not depend on it. When it did run out, the
// message goes to the CLI watch so a rule can be added.
func (m *Manager) recheckQuota(ctx context.Context, loop Loop, output string) (bool, time.Time, string) {
	if m.quotaRecheck == nil || ctx.Err() != nil {
		return false, time.Time{}, ""
	}
	rctx, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	exhausted, resetAt, reason := m.quotaRecheck(rctx, loop.CLI, loop.Person, loop.Model)
	if !exhausted {
		return false, time.Time{}, ""
	}
	now := time.Now()
	if resetAt.IsZero() || !resetAt.After(now) {
		resetAt = now.Add(defaultFallbackCooldown)
	}
	if reason == "" {
		reason = "Quota épuisé"
	}
	if m.unknownLimit != nil {
		m.unknownLimit(loop.CLI, output)
	}
	return true, clampResetAt(resetAt, now), reason + " (vérifié par Atlas : message du CLI non reconnu)"
}

type quotaExhaustion struct {
	resetAt time.Time
	reason  string
}

// checkWorkerQuotas queries m.quotaCheck for a loop's enabled workers outside
// m.mu so loop scheduling never blocks on monitoring state.
func (m *Manager) checkWorkerQuotas(id string, now time.Time) map[string]quotaExhaustion {
	if m.quotaCheck == nil {
		return nil
	}
	m.mu.Lock()
	loop, ok := m.loops[id]
	if !ok {
		m.mu.Unlock()
		return nil
	}
	workers := append([]LoopWorker(nil), loop.Workers...)
	defaultModel := loop.Model
	m.mu.Unlock()

	var out map[string]quotaExhaustion
	for _, w := range workers {
		if !w.Enabled || w.Paused {
			continue
		}
		model := w.Model
		if model == "" {
			model = defaultModel
		}
		exhausted, resetAt, reason := m.quotaCheck(w.CLI, w.Person, model, now)
		if !exhausted {
			continue
		}
		if resetAt.IsZero() || !resetAt.After(now) {
			resetAt = now.Add(defaultFallbackCooldown)
		}
		if reason == "" {
			reason = "Quota épuisé"
		}
		if out == nil {
			out = make(map[string]quotaExhaustion)
		}
		out[w.ID] = quotaExhaustion{resetAt: clampResetAt(resetAt, now), reason: reason}
	}
	return out
}

func applyMonitorQuotasLocked(loop *Loop, quotas map[string]quotaExhaustion, now time.Time) {
	if len(quotas) == 0 {
		return
	}
	for i := range loop.Workers {
		w := &loop.Workers[i]
		if !w.Enabled || w.Paused || w.Status != WorkerReady {
			continue
		}
		q, ok := quotas[w.ID]
		if !ok {
			continue
		}
		nowCopy, resetCopy := now, q.resetAt
		w.RateLimitedAt = &nowCopy
		w.ResetAt = &resetCopy
		w.LastError = q.reason
		w.Status = WorkerRateLimited
	}
}
