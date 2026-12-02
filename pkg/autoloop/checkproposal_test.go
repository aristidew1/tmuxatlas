package autoloop

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

func TestDetectCheckReadsRootThenSubfolders(t *testing.T) {
	isolateGit(t)
	withTest := `{"scripts":{"test":"jest"}}`
	cases := []struct {
		name  string
		files map[string]string
		want  string
	}{
		{"go at the root", map[string]string{"go.mod": "module x\n", "web/package.json": withTest}, "go test ./..."},
		{"npm at the root, with a lock file", map[string]string{"package.json": withTest, "package-lock.json": "{}"}, "npm ci && npm test"},
		{"npm at the root, no lock file", map[string]string{"package.json": withTest}, "npm install && npm test"},
		{"pnpm", map[string]string{"package.json": withTest, "pnpm-lock.yaml": ""}, "pnpm install --frozen-lockfile && pnpm test"},
		{"tests in one subfolder", map[string]string{"README.md": "x", "frontend/package.json": withTest, "frontend/package-lock.json": "{}"}, "cd frontend && npm ci && npm test"},
		{"tests in two subfolders", map[string]string{"backend/go.mod": "module x\n", "frontend/package.json": withTest, "frontend/yarn.lock": ""},
			"(cd backend && go test ./...) && (cd frontend && yarn install --frozen-lockfile && yarn test)"},
		{"the script npm init writes proves nothing", map[string]string{"package.json": `{"scripts":{"test":"echo \"Error: no test specified\" && exit 1"}}`}, ""},
		{"no test script", map[string]string{"package.json": `{"scripts":{"build":"vite build"}}`}, ""},
		{"dependencies are not the project", map[string]string{"README.md": "x", "vendor/go.mod": "module v\n", "node_modules/package.json": withTest}, ""},
		{"nothing", map[string]string{"README.md": "x"}, ""},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			repo := newRepo(t, tc.files)
			if got := detectCheck(repo, mustGit(t, repo, "rev-parse", "HEAD")); got != tc.want {
				t.Errorf("detectCheck = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestProposalProblem(t *testing.T) {
	for _, ok := range []string{
		"go test ./...", "cd web && npm ci && npm test", "npm test 2>/dev/null", "(cd a && go test ./...) && (cd b && npm test)",
		"make test", "echo start && npm test", "pytest -q tests/",
	} {
		if problem := proposalProblem(ok); problem != "" {
			t.Errorf("%q refused: %s", ok, problem)
		}
	}
	for _, bad := range []string{
		"", "true", ":", "exit 0", "echo ok",
		// Seen in a real run: an agent's tests leaned on a folder of its machine.
		"NODE_PATH=/root/Project/Other/node_modules npx jest", "cd /srv/app && npm test", "~/bin/run-tests", "$HOME/run.sh",
		"cd ../other && make test", "cat ../../secret; npm test", "npm test\nrm -rf x", strings.Repeat("x", 301),
	} {
		if proposalProblem(bad) == "" {
			t.Errorf("%q accepted", bad)
		}
	}
}

// notifyingManager returns a manager and a race-free reader of its notifications.
func notifyingManager(t *testing.T, runner Runner) (*Manager, func() string) {
	t.Helper()
	var mu sync.Mutex
	var titles []string
	m, err := NewManager(t.TempDir(), Options{
		Runner: runner, Tick: 20 * time.Millisecond, CheckTimeout: 20 * time.Second,
		Notify: func(title, body string) { mu.Lock(); titles = append(titles, title); mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	return m, func() string {
		mu.Lock()
		defer mu.Unlock()
		return strings.Join(titles, "|")
	}
}

func journalTexts(t *testing.T, m *Manager, id string) string {
	t.Helper()
	decisions, err := m.Journal(id, Caller{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	var sb strings.Builder
	for _, d := range decisions {
		sb.WriteString(d.Kind + ": " + d.Text + "\n")
	}
	return sb.String()
}

// A check found in the project's files is only a candidate: Atlas tries it on the
// base. Passed, it becomes the loop's check; failed, it is set aside and never
// becomes a lead, as a guessed command proves nothing about the project.
func TestDetectedCheckIsTriedOnTheBaseBeforeAdoption(t *testing.T) {
	isolateGit(t)
	c := Caller{Admin: true}
	agents := []AgentInput{{CLI: "claude", Person: "A"}}

	t.Run("passes: adopted", func(t *testing.T) {
		repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
		m, notified := notifyingManager(t, (&fakeAgents{}).run)
		v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: agents, CheckProposal: "test -f app.txt", Start: true}, c)
		if err != nil {
			t.Fatal(err)
		}
		if v.CheckCommand != "" || v.CheckProposal == nil || v.CheckProposal.Status != ProposalPending || !v.CheckProposal.Detected {
			t.Fatalf("at creation: check %q, proposal %+v", v.CheckCommand, v.CheckProposal)
		}
		waitFor(t, "the adoption", func() bool {
			got, _ := m.Get(v.ID, c)
			return got.CheckCommand == "test -f app.txt"
		})
		m.Stop(v.ID, c)
		got, _ := m.Get(v.ID, c)
		if p := got.CheckProposal; p == nil || p.Status != ProposalAdopted || p.Head == "" {
			t.Errorf("proposal = %+v", p)
		}
		if journal := journalTexts(t, m, v.ID); !strings.Contains(journal, "contrôle: Contrôle adopté : « test -f app.txt », proposé par Atlas (fichiers du projet), réussi sur main") {
			t.Errorf("journal:\n%s", journal)
		}
		waitFor(t, "the notification", func() bool { return strings.Contains(notified(), "Contrôle adopté") })
	})

	t.Run("fails: set aside, no lead", func(t *testing.T) {
		repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
		m, notified := notifyingManager(t, (&fakeAgents{}).run)
		v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: agents, CheckProposal: "echo broken install; test -f missing.txt", Start: true}, c)
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the try", func() bool {
			got, _ := m.Get(v.ID, c)
			return got.CheckProposal != nil && got.CheckProposal.Status == ProposalFailed
		})
		m.Stop(v.ID, c)
		got, _ := m.Get(v.ID, c)
		if got.CheckCommand != "" || !strings.Contains(got.CheckProposal.Output, "broken install") {
			t.Errorf("check %q, proposal %+v", got.CheckCommand, got.CheckProposal)
		}
		for _, task := range got.Tasks {
			if task.FoundBy == SourceAtlas {
				t.Errorf("a guessed command became a lead: %q", task.Title)
			}
		}
		if journal := journalTexts(t, m, v.ID); !strings.Contains(journal, "écarté : il échoue sur main") {
			t.Errorf("journal:\n%s", journal)
		}
		waitFor(t, "the notification", func() bool { return strings.Contains(notified(), "Aucun contrôle sur cette boucle") })
	})

	t.Run("a command the user typed is never a candidate", func(t *testing.T) {
		repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
		m, _ := newTestManager(t, (&fakeAgents{}).run)
		v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: agents, CheckCommand: "test -f app.txt", CheckProposal: "test -f other"}, c)
		if err != nil {
			t.Fatal(err)
		}
		if v.CheckCommand != "test -f app.txt" || v.CheckProposal != nil {
			t.Errorf("check %q, proposal %+v", v.CheckCommand, v.CheckProposal)
		}
	})

	t.Run("a command that leaves the project is not tried", func(t *testing.T) {
		repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
		m, _ := newTestManager(t, (&fakeAgents{}).run)
		v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: agents, CheckProposal: "cd /tmp && true"}, c)
		if err != nil {
			t.Fatal(err)
		}
		if v.CheckProposal != nil {
			t.Errorf("proposal = %+v", v.CheckProposal)
		}
		if journal := journalTexts(t, m, v.ID); !strings.Contains(journal, "non essayé (elle sort du dossier du projet)") {
			t.Errorf("journal:\n%s", journal)
		}
	})
}

// Without a check, the scouts and the planner are asked for one. No task is coded
// while a candidate is being tried, so that the first tasks are checked too.
func TestAgentsProposeTheCheck(t *testing.T) {
	isolateGit(t)
	c := Caller{Admin: true}

	t.Run("a scout", func(t *testing.T) {
		repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
		var mu sync.Mutex
		var prompts []string
		runner := func(ctx context.Context, req agent.Request) agent.Result {
			mu.Lock()
			prompts = append(prompts, req.Prompt)
			n := len(prompts)
			mu.Unlock()
			answer := `{"check_command":"","confirm":[],"leads":[]}`
			if n == 1 {
				answer = `{"check_command":"test -f app.txt","confirm":[],"leads":[]}`
			}
			return agent.Result{Structured: json.RawMessage(answer), SessionID: "s"}
		}
		m, _ := newTestManager(t, runner)
		v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "codex", Person: "A"}}, Start: true}, c)
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the adoption and a second scout", func() bool {
			got, _ := m.Get(v.ID, c)
			mu.Lock()
			defer mu.Unlock()
			return got.CheckCommand == "test -f app.txt" && len(prompts) >= 2
		})
		m.Stop(v.ID, c)
		got, _ := m.Get(v.ID, c)
		if p := got.CheckProposal; p == nil || p.Status != ProposalAdopted || p.By != "Codex · A" || p.Detected {
			t.Errorf("proposal = %+v", p)
		}
		mu.Lock()
		defer mu.Unlock()
		if !strings.Contains(prompts[0], "ce projet n’a pas de contrôle") {
			t.Errorf("the first scout was not asked for a check:\n%s", prompts[0])
		}
		last := prompts[len(prompts)-1]
		if strings.Contains(last, "ce projet n’a pas de contrôle") || !strings.Contains(last, "check_command : laisse une chaîne vide.") {
			t.Errorf("a scout is still asked for a check once one is adopted:\n%s", last)
		}
	})

	t.Run("the planner", func(t *testing.T) {
		repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
		runner := func(ctx context.Context, req agent.Request) agent.Result {
			return agent.Result{SessionID: "p", Structured: json.RawMessage(`{"summary":"Une étape.","check_command":"test -f app.txt","steps":[{"kind":"fonctionnalité","title":"Tout faire","problem":"p","change":"c","files":[],"depends_on":[],"importance":4}]}`)}
		}
		m, _ := newTestManager(t, runner)
		v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Mode: ModeBuild, Agents: []AgentInput{{CLI: "claude", Person: "A"}}, Start: true}, c)
		if err != nil {
			t.Fatal(err)
		}
		waitFor(t, "the adoption", func() bool {
			got, _ := m.Get(v.ID, c)
			return got.CheckCommand == "test -f app.txt" && got.PlanStatus == PlanProposed
		})
		m.Stop(v.ID, c)
	})

	t.Run("no coding while a candidate is tried", func(t *testing.T) {
		l := &Loop{State: LoopRunning, Parallel: 2, Agents: []AgentSpec{{ID: "a", CLI: "claude"}, {ID: "b", CLI: "codex"}},
			Tasks:         []*Task{{ID: "t", State: TaskApproved, Importance: 5}},
			CheckProposal: &CheckProposal{Command: "npm test", Status: ProposalPending}, MaxWaiting: 3,
			EmptyScouts: map[string]int{}, LastScout: map[string]time.Time{}}
		for _, as := range plan(l, planInput{}) {
			if as.Kind == ActFix {
				t.Errorf("a task is coded before the check is settled: %+v", as)
			}
		}
		l.CheckProposal.Status = ProposalFailed
		fixes := 0
		for _, as := range plan(l, planInput{}) {
			if as.Kind == ActFix {
				fixes++
			}
		}
		if fixes != 1 {
			t.Errorf("once the candidate is settled the task must be coded: %d fix", fixes)
		}
	})

	t.Run("three candidates at most, and none once the user removed the check", func(t *testing.T) {
		l := &Loop{Base: "main"}
		if !l.wantsCheckProposal() || !strings.Contains(checkAsk(l), "ce projet n’a pas de contrôle") {
			t.Error("a loop without a check must ask for one")
		}
		l.CheckProposal, l.CheckRefused = &CheckProposal{Status: ProposalFailed}, []string{"make test"}
		if ask := checkAsk(l); !strings.Contains(ask, "Déjà essayées, en échec sur main : « make test »") {
			t.Errorf("the failed candidate is not named: %s", ask)
		}
		// The reason of the failure goes with it: without it, the next candidates fail
		// on the same cause.
		l.CheckProposal = &CheckProposal{Command: "make test", Status: ProposalFailed, Output: "ERR_PNPM_OUTDATED_LOCKFILE\n" + strings.Repeat("x", 3000) + "\nfin de la sortie"}
		ask := checkAsk(l)
		if !strings.Contains(ask, "Fin de la sortie de « make test »") || !strings.Contains(ask, "fin de la sortie\n```") {
			t.Errorf("the reason of the failure is not given: %s", ask)
		}
		if len(ask) > 2600 {
			t.Errorf("the output is not bounded: %d bytes", len(ask))
		}
		l.CheckProposal = &CheckProposal{Command: "make test", Status: ProposalAdopted, Output: "ancienne sortie"}
		if strings.Contains(checkAsk(l), "ancienne sortie") {
			t.Error("an output is shown for a candidate that did not fail")
		}
		l.CheckProposal = &CheckProposal{Status: ProposalFailed}
		l.CheckRefused = []string{"a", "b", "c"}
		if l.wantsCheckProposal() {
			t.Error("a fourth candidate would be asked")
		}
		l.CheckRefused, l.CheckProposal = nil, &CheckProposal{Status: ProposalDeclined}
		if l.wantsCheckProposal() {
			t.Error("the user removed the check: nothing must be proposed again")
		}
	})
}

func TestSettingsMakeTheCheckTheUsers(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	m, _ := newTestManager(t, (&fakeAgents{}).run)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "claude", Person: "A"}}, CheckProposal: "test -f app.txt"}, c)
	if err != nil {
		t.Fatal(err)
	}
	typed := "test -s app.txt"
	got, err := m.Update(SettingsRequest{ID: v.ID, CheckCommand: &typed}, c)
	if err != nil {
		t.Fatal(err)
	}
	if got.CheckCommand != typed || got.CheckProposal != nil {
		t.Errorf("after typing: check %q, proposal %+v", got.CheckCommand, got.CheckProposal)
	}
	none := ""
	if got, err = m.Update(SettingsRequest{ID: v.ID, CheckCommand: &none}, c); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	wants := m.loops[v.ID].wantsCheckProposal()
	m.mu.Unlock()
	if got.CheckCommand != "" || got.CheckProposal != nil || wants {
		t.Errorf("after removal: check %q, proposal %+v, asks again = %v", got.CheckCommand, got.CheckProposal, wants)
	}
}
