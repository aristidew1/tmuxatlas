//go:build realcli

package autoloop

// Smoke test with the real CLIs. It spends a few thousand tokens, so it only runs on
// demand:
//
//	AUTOLOOP_REAL_AGENTS="claude:Aris:haiku,codex:Aris" go test -tags realcli -run TestRealCLIs -v ./pkg/autoloop/
//
// Each agent is cli:person[:model]. Run it after a CLI update: it checks that the
// three steps still work end to end (Atlas's check → coder → check → review by
// another family) and that sessions, tokens and the ledger are recorded.

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestRealCLIs(t *testing.T) {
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
	repo := newRepo(t, map[string]string{
		"calc.py":      "def add(a, b):\n    return a - b\n",
		"test_calc.py": "import unittest\nfrom calc import add\n\nclass T(unittest.TestCase):\n    def test_add(self):\n        self.assertEqual(add(2, 3), 5)\n\nif __name__ == '__main__':\n    unittest.main()\n",
		"README.md":    "Petite calculatrice.\n",
	})
	m, err := NewManager(t.TempDir(), Options{Tick: time.Second, CheckTimeout: time.Minute})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	c := Caller{Admin: true}
	auto := true
	v, err := m.Create(CreateRequest{
		Project: repo, Objective: "Faire passer les tests et garder le code simple.", CheckCommand: "python3 -m unittest -q",
		Agents: agents, Parallel: 1, MaxWaiting: 1, AutoStart: &auto, Start: true,
	}, c)
	if err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(15 * time.Minute)
	var last string
	for time.Now().Before(deadline) {
		got, _ := m.Get(v.ID, c)
		task := taskByTitle(got, "échoue")
		state := got.State + " / " + got.StateNote
		if task != nil {
			state += " / tâche " + task.State
		}
		for _, a := range got.Agents {
			if a.Action != nil && len(a.Action.Live) > 0 {
				state += " / " + a.ID + " : " + a.Action.Live[len(a.Action.Live)-1]
			}
		}
		if state != last {
			t.Log(state)
			last = state
		}
		if task != nil && (task.State == TaskReady || task.State == TaskFailed) {
			break
		}
		time.Sleep(2 * time.Second)
	}
	got, _ := m.Get(v.ID, c)
	task := taskByTitle(got, "échoue")
	if task == nil || task.State != TaskReady {
		t.Fatalf("la tâche du contrôle n’est pas prête : %+v", task)
	}
	if !task.LastCheck.Passed || len(task.Reviews) == 0 {
		t.Errorf("contrôle %v, relectures %d", task.LastCheck.Passed, len(task.Reviews))
	}
	t.Logf("résumé du codeur : %s", task.Summary)
	for _, r := range task.Reviews {
		t.Logf("relecture %s (%s) : approuve=%v %s", r.AgentID, r.Family, r.Approve, r.Note)
	}
	t.Logf("tokens : %+v (pondérés aujourd’hui %d, %d actions dont %d reprises)", got.Spent.Total, got.SpentToday, got.Spent.Actions, got.Spent.Resumed)
	ledger, _ := os.ReadFile(m.loopDir(v.ID) + "/ledger.jsonl")
	t.Logf("journal :\n%s", ledger)
	if _, err := m.Stop(v.ID, c); err != nil {
		t.Fatal(err)
	}
}
