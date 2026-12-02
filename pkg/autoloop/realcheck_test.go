//go:build realcli

package autoloop

// A real loop on a throwaway project, with the real CLIs, to see what tests with fake
// agents cannot show: that agents propose a check Atlas can adopt, that the tasks
// then come out verified, that sessions are measured and resumed, and that a lot
// never merges a task a reviewer refused. It spends real tokens, so it only runs on
// demand:
//
//	AUTOLOOP_REAL_AGENTS="claude:Aris:haiku,codex:Aris,agy:Aris" go test -tags realcli -run TestRealLoopBehaviours -v -timeout 40m ./pkg/autoloop/
//
// AUTOLOOP_REAL_KEEP=<folder> keeps the loop's ledger, journal and raw outputs.

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

// A check found in the project's files is tried with the project's real tools. No
// agent is needed to see it: the agents of this loop never answer.
func TestRealDetectedCheckIsTried(t *testing.T) {
	if os.Getenv("AUTOLOOP_REAL_AGENTS") == "" {
		t.Skip("AUTOLOOP_REAL_AGENTS non défini")
	}
	if _, err := exec.LookPath("npm"); err != nil {
		t.Skip("npm introuvable")
	}
	t.Setenv("TMUX", "")
	repo := newRepo(t, map[string]string{
		"README.md":         "Une interface dans web/.\n",
		"web/package.json":  `{"name":"web","private":true,"scripts":{"test":"node --test"}}` + "\n",
		"web/sum.js":        "exports.sum = (a, b) => a + b\n",
		"web/sum.test.js":   "const test = require('node:test')\nconst assert = require('node:assert')\nconst { sum } = require('./sum')\ntest('sum', () => assert.strictEqual(sum(2, 3), 5))\n",
		"web/.gitignore":    "node_modules\n",
		"docs/package.json": `{"scripts":{"test":"exit 1"}}` + "\n",
	})
	head := mustGit(t, repo, "rev-parse", "HEAD")
	found := detectCheck(repo, head)
	t.Logf("contrôle trouvé dans les fichiers : %q", found)
	if found != "cd web && npm install && npm test" {
		t.Fatalf("détection inattendue : %q", found)
	}
	silent := func(ctx context.Context, req agent.Request) agent.Result {
		<-ctx.Done()
		return agent.Result{Interrupted: true}
	}
	m, err := NewManager(t.TempDir(), Options{Runner: silent, Tick: 200 * time.Millisecond, CheckTimeout: 3 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "claude", Person: "x"}}, CheckProposal: found, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(4 * time.Minute)
	for time.Now().Before(deadline) {
		got, _ := m.Get(v.ID, c)
		if got.CheckProposal != nil && got.CheckProposal.Status != ProposalPending {
			break
		}
		time.Sleep(300 * time.Millisecond)
	}
	got, _ := m.Get(v.ID, c)
	t.Logf("proposition : %+v", got.CheckProposal)
	if got.CheckCommand != found || got.CheckProposal.Status != ProposalAdopted {
		t.Fatalf("le contrôle détecté n’a pas été adopté : contrôle %q", got.CheckCommand)
	}
	if status := mustGit(t, repo, "status", "--porcelain"); status != "" {
		t.Errorf("l’essai a sali le projet de l’utilisateur :\n%s", status)
	}
	_, _ = m.Stop(v.ID, c)
}

func TestRealLoopBehaviours(t *testing.T) {
	spec := os.Getenv("AUTOLOOP_REAL_AGENTS")
	if spec == "" {
		t.Skip("AUTOLOOP_REAL_AGENTS non défini")
	}
	var agents []AgentInput
	for _, part := range strings.Split(spec, ",") {
		f := strings.SplitN(strings.TrimSpace(part), ":", 3)
		a := AgentInput{CLI: f[0]}
		if len(f) > 1 {
			a.Person = f[1]
		}
		if len(f) > 2 {
			a.Model = f[2]
		}
		agents = append(agents, a)
	}
	t.Setenv("TMUX", "")
	// The tests live in a subfolder and are green; detection knows nothing of Python,
	// so the check must come from the agents. Three defects are not covered by a test.
	repo := newRepo(t, map[string]string{
		"README.md":         "# Calculatrice\n\nLe code et ses tests sont dans `calc/`. Lancer les tests : voir `calc/`.\n",
		"calc/__init__.py":  "",
		"calc/ops.py":       "def add(a, b):\n    return a + b\n\n\ndef sub(a, b):\n    return a + b\n\n\ndef div(a, b):\n    return a / b\n\n\ndef mean(values):\n    return sum(values) / len(values)\n",
		"calc/test_ops.py":  "import unittest\n\nfrom ops import add\n\n\nclass AddTest(unittest.TestCase):\n    def test_add(self):\n        self.assertEqual(add(2, 3), 5)\n\n\nif __name__ == '__main__':\n    unittest.main()\n",
		"calc/README.md":    "Tests : `python3 -m unittest -q` depuis ce dossier.\n",
		"docs/behaviour.md": "- `sub(a, b)` rend a moins b.\n- `div(a, b)` lève `ValueError` quand b vaut 0.\n- `mean([])` rend 0.\n",
	})
	if found := detectCheck(repo, mustGit(t, repo, "rev-parse", "HEAD")); found != "" {
		t.Fatalf("la détection ne devait rien trouver ici : %q", found)
	}
	data := t.TempDir()
	m, err := NewManager(data, Options{Tick: time.Second, CheckTimeout: 2 * time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	c := Caller{Admin: true}
	auto := true
	v, err := m.Create(CreateRequest{
		Project: repo, Objective: "Rendre calc/ops.py conforme à docs/behaviour.md, avec un test par comportement corrigé.",
		Agents: agents, Parallel: 2, MaxWaiting: 3, AutoStart: &auto, DailyBudget: 6_000_000, Start: true,
	}, c)
	if err != nil {
		t.Fatal(err)
	}
	keep := func() {
		if dir := os.Getenv("AUTOLOOP_REAL_KEEP"); dir != "" {
			_ = os.RemoveAll(dir)
			_ = exec.Command("cp", "-r", m.loopDir(v.ID), dir).Run()
		}
	}
	defer keep()

	const maxTasks = 3
	approved := map[string]bool{}
	deadline := time.Now().Add(30 * time.Minute)
	var last string
	settled := func(got *LoopView) (done, open int) {
		for _, task := range got.Tasks {
			switch task.State {
			case TaskReady, TaskFailed, TaskMerged, TaskDropped:
				if approved[task.ID] || task.AutoApproved {
					done++
				}
			case TaskApproved, TaskCoding, TaskReviewing:
				open++
			}
		}
		return
	}
	for time.Now().Before(deadline) {
		got, _ := m.Get(v.ID, c)
		// The user's part: a go-ahead for the first leads, as on the page.
		for _, task := range got.Tasks {
			if task.State == TaskLead && len(approved) < maxTasks {
				if _, err := m.TaskAction(TaskRequest{LoopID: v.ID, TaskID: task.ID, Action: "approve"}, c); err == nil {
					approved[task.ID] = true
					t.Logf("feu vert : #%d %s (importance %d, vue par %v)", task.Number, task.Title, task.Importance, task.SeenBy)
				}
			}
		}
		done, open := settled(got)
		state := fmt.Sprintf("%s / %s / contrôle %q / %d faites, %d en cours", got.State, got.StateNote, got.CheckCommand, done, open)
		for _, a := range got.Agents {
			if a.Action != nil {
				state += fmt.Sprintf(" / %s %s", a.ID, a.Action.Kind)
			}
		}
		if state != last {
			t.Log(state)
			last = state
		}
		if done >= 2 && open == 0 && len(approved) > 0 {
			break
		}
		if got.State == LoopFinished || got.State == LoopBudget {
			break
		}
		time.Sleep(2 * time.Second)
	}
	if _, err := m.Stop(v.ID, c); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Get(v.ID, c)

	/* ---------- 1. Contrôle proposé, essayé, adopté ---------- */
	decisions, _ := m.Journal(v.ID, c)
	t.Log("=== 1. CONTRÔLE ===")
	for _, d := range decisions {
		if d.Kind == "contrôle" {
			t.Logf("journal : %s", d.Text)
		}
	}
	t.Logf("contrôle de la boucle : %q ; proposition : %+v", got.CheckCommand, got.CheckProposal)
	if got.CheckCommand == "" || got.CheckProposal == nil || got.CheckProposal.Status != ProposalAdopted || got.CheckProposal.Detected {
		t.Errorf("aucun contrôle proposé par un agent n’a été adopté")
	}

	/* ---------- 2. Tâches vérifiées, relectures, contestations ---------- */
	t.Log("=== 2. TÂCHES ===")
	verified, disputed, lot := 0, 0, 0
	for _, task := range got.Tasks {
		var reviews []string
		for _, r := range task.Reviews {
			reviews = append(reviews, fmt.Sprintf("%s v%d %v", r.Family, r.Round, r.Approve))
		}
		check := "aucun"
		if task.LastCheck != nil {
			check = fmt.Sprintf("%q réussi=%v", task.LastCheck.Command, task.LastCheck.Passed)
		}
		t.Logf("#%d [%s] %s | verdict %s | contrôle %s | codeur %s v%d | relectures %v | contestée=%v tenue par #%d | premier coup=%v",
			task.Number, task.State, task.Title, task.Verdict, check, task.CoderFamily, task.Version, reviews, task.Disputed, task.HeldBy, task.FirstPass())
		if task.State != TaskReady {
			continue
		}
		if task.Verdict == VerdictVerified && task.LastCheck != nil && task.LastCheck.Command == got.CheckCommand {
			verified++
		}
		if task.Disputed || task.HeldBy != 0 {
			disputed++
		} else {
			lot++
		}
		if task.Disputed != task.Contested() {
			t.Errorf("#%d : drapeau contestée=%v, relectures disent %v", task.Number, task.Disputed, task.Contested())
		}
	}
	if verified == 0 && got.CheckCommand != "" {
		t.Errorf("aucune tâche prête n’est sortie vérifiée par le contrôle adopté")
	}

	/* ---------- 3. Sessions : taille mesurée et reprises ---------- */
	t.Log("=== 3. SESSIONS ===")
	m.mu.Lock()
	sessions := SessionBook{}
	for k, s := range m.loops[v.ID].Sessions {
		sessions[k] = s
	}
	m.mu.Unlock()
	keys := make([]string, 0, len(sessions))
	for k := range sessions {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		s := sessions[k]
		t.Logf("session %-28s taille %7d tokens, %d appel(s)", k, s.Context, s.Calls)
		if s.Context > 400_000 {
			t.Errorf("session %s : %d tokens, c’est le total d’une action, pas la taille d’une conversation", k, s.Context)
		}
	}
	type row struct {
		n               int
		weighted, total int64
	}
	stats := map[string]*row{}
	raw, _ := os.ReadFile(filepath.Join(m.loopDir(v.ID), "ledger.jsonl"))
	resumedByCLI := map[string]int{}
	type ledgerRow struct {
		agent, role string
		ok          bool
		usage       agent.Usage
	}
	var ledgerRows []ledgerRow
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var e struct {
			Role, CLI, Agent string
			Resumed          bool
			OK               bool `json:"ok"`
			Usage            agent.Usage
			Weighted         int64
		}
		if json.Unmarshal([]byte(line), &e) != nil {
			continue
		}
		ledgerRows = append(ledgerRows, ledgerRow{e.Agent, e.Role, e.OK, e.Usage})
		t.Logf("action %-6s %-22s reprise=%-5v réussie=%-5v pondéré %7d | hors cache %6d, écrit en cache %6d, lu en cache %7d, sortie %5d",
			e.Role, e.Agent, e.Resumed, e.OK, e.Weighted, e.Usage.Input, e.Usage.CacheWrite, e.Usage.CacheRead, e.Usage.Output)
		if !e.OK || e.Role == "compact" {
			continue
		}
		mode := "à froid"
		if e.Resumed {
			mode = "reprise"
			resumedByCLI[e.CLI]++
		}
		key := fmt.Sprintf("%-6s %-6s %s", e.CLI, e.Role, mode)
		if stats[key] == nil {
			stats[key] = &row{}
		}
		stats[key].n++
		stats[key].weighted += e.Weighted
		stats[key].total += e.Usage.Input + e.Usage.CacheWrite + e.Usage.CacheRead
	}
	keys = keys[:0]
	for k := range stats {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	for _, k := range keys {
		r := stats[k]
		t.Logf("%s : %d action(s), %7d tokens pondérés en moyenne, %8d tokens d’entrée en moyenne", k, r.n, r.weighted/int64(r.n), r.total/int64(r.n))
	}
	t.Logf("reprises par CLI : %v ; total %d actions dont %d reprises ; %d tokens pondérés", resumedByCLI, got.Spent.Actions, got.Spent.Resumed, got.SpentToday)
	if got.Spent.Resumed == 0 {
		t.Errorf("aucune session reprise sur %d actions", got.Spent.Actions)
	}
	// Every token once. A CLI that counts its whole conversation would make a resumed
	// action count the earlier ones again: what the ledger holds for a conversation
	// must be what the CLI's own counter says of it (Codex keeps that counter).
	for key, s := range sessions {
		if (s.Total == agent.Usage{}) {
			continue
		}
		var sum agent.Usage
		rows := 0
		for _, e := range ledgerRows {
			if e.ok && sessionKey(e.agent, sessionRole(e.role)) == key {
				sum = sum.Add(e.usage)
				rows++
			}
		}
		if rows != s.Calls {
			t.Logf("session %s : %d appels pour %d lignes du registre (session renouvelée), non comparée", key, s.Calls, rows)
			continue
		}
		t.Logf("session %s : le registre fait %+v, le compteur du CLI %+v", key, sum, s.Total)
		if sum != s.Total {
			t.Errorf("session %s : le registre ne vaut pas le compteur du CLI", key)
		}
	}
	for _, a := range agents {
		if a.CLI == "agy" && got.Spent.Total.Input == 0 {
			t.Errorf("l’entrée hors cache est encore comptée à zéro")
		}
	}

	/* ---------- 4. « Tout fusionner » ---------- */
	t.Log("=== 4. FUSION EN LOT ===")
	t.Logf("%d tâche(s) prête(s) dans le lot, %d contestée(s) ou tenue(s)", lot, disputed)
	if lot > 0 {
		view, err := m.MergeAll(v.ID, c)
		if err != nil {
			t.Errorf("fusion en lot : %v", err)
		} else {
			for _, task := range view.Tasks {
				if (task.Disputed || task.HeldBy != 0) && task.State == TaskMerged {
					t.Errorf("#%d contestée a été fusionnée par le lot", task.Number)
				}
				if task.State == TaskMerged {
					t.Logf("fusionnée : #%d %s", task.Number, task.Title)
				}
				if task.State == TaskReady {
					t.Logf("laissée à l’utilisateur : #%d %s", task.Number, task.Title)
				}
			}
			final := runCheck(context.Background(), repo, got.CheckCommand, 2*time.Minute)
			t.Logf("contrôle adopté sur main après fusion : réussi=%v", final.Passed)
			t.Logf("calc/ops.py sur main :\n%s", mustGit(t, repo, "show", "main:calc/ops.py"))
		}
	}
}
