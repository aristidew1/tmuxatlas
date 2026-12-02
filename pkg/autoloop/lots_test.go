package autoloop

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"testing"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

/* ---------- Règles du diff ---------- */

func TestProtectedTestsAndPolicy(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{
		"src/app.go":       "package app\n",
		"src/app_test.go":  "package app\n",
		"package.json":     `{"scripts":{"test":"vitest run","build":"vite build"}}`,
		"migrations/1.sql": "x",
	})
	mustGit(t, repo, "checkout", "-q", "-b", "task")
	writeFile(t, filepath.Join(repo, "src/app.go"), "package app // fixed\n")
	writeFile(t, filepath.Join(repo, "src/new_test.go"), "package app\n")
	mustGit(t, repo, "add", "-A")
	mustGit(t, repo, "commit", "-qm", "ok")
	files := changedFiles(repo, "main", "task")
	if v := protectedViolations(repo, "main", "task", "npm test", files); len(v) != 0 {
		t.Errorf("a code change and a new test were refused: %v", v)
	}

	writeFile(t, filepath.Join(repo, "src/app_test.go"), "package app // weakened\n")
	writeFile(t, filepath.Join(repo, "package.json"), `{"scripts":{"test":"exit 0","build":"vite build"}}`)
	writeFile(t, filepath.Join(repo, "migrations/2.sql"), "y")
	mustGit(t, repo, "add", "-A")
	mustGit(t, repo, "commit", "-qm", "cheat")
	files = changedFiles(repo, "main", "task")
	v := protectedViolations(repo, "main", "task", "npm test", files)
	if len(v) != 2 || !strings.Contains(strings.Join(v, "|"), "src/app_test.go") || !strings.Contains(strings.Join(v, "|"), "scripts de test") {
		t.Errorf("violations = %v, want the weakened test and the test script", v)
	}
	l := &Loop{Forbidden: []string{"migrations/**"}, MaxFiles: 2}
	pv := policyViolations(l, files)
	if len(pv) != 2 || !strings.Contains(pv[0], "migrations/2.sql") || !strings.Contains(pv[1], "fichiers changés") {
		t.Errorf("policy = %v", pv)
	}
	if matchGlob("*.lock", "web/package-lock.json") || !matchGlob("*.lock", "yarn.lock") || !matchGlob("docs/*.md", "docs/a.md") {
		t.Error("matchGlob")
	}
}

func TestCoderThatRewritesATestIsRefused(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "BUG\n", "app_test.py": "assert True\n"})
	var mu sync.Mutex
	attempts := 0
	runner := func(ctx context.Context, req agent.Request) agent.Result {
		switch {
		case strings.Contains(req.Prompt, "[Tâche #"):
			mu.Lock()
			attempts++
			n := attempts
			mu.Unlock()
			if n == 1 {
				// First version: "fixes" the check by touching the test as well.
				_ = os.WriteFile(filepath.Join(req.Dir, "app_test.py"), []byte("pass\n"), 0o644)
			}
			_ = os.WriteFile(filepath.Join(req.Dir, "app.txt"), []byte("ok\n"), 0o644)
			return agent.Result{Structured: json.RawMessage(`{"status":"done","summary":"ok","tests_run":"","risks":"","notes":"Les tests vivent à la racine."}`), SessionID: "w"}
		case strings.Contains(req.Prompt, "[Relecture"):
			return agent.Result{Structured: json.RawMessage(`{"approve":true,"note":"","risks":"","pattern":"Vérifier que app_test.py n’est pas affaibli."}`), SessionID: "r"}
		}
		return agent.Result{Structured: json.RawMessage(`{"confirm":[],"leads":[]}`), SessionID: "s"}
	}
	m, _ := newTestManager(t, runner)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", CheckCommand: "! grep -q BUG app.txt",
		Agents: []AgentInput{{CLI: "claude", Person: "A"}, {CLI: "codex", Person: "B"}}, Parallel: 1, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the task to be ready", func() bool {
		got, _ := m.Get(v.ID, c)
		task := taskByTitle(got, "échoue")
		return task != nil && task.State == TaskReady
	})
	got, _ := m.Get(v.ID, c)
	task := taskByTitle(got, "échoue")
	// Atlas put the weakened test back itself: no second coder pass.
	if task.Version != 1 || task.Verdict != VerdictVerified || len(task.Violations) != 0 || len(task.RestoredTests) != 1 {
		t.Errorf("task = version %d, verdict %q, violations %v, restored %v", task.Version, task.Verdict, task.Violations, task.RestoredTests)
	}
	if out := mustGit(t, repo, "show", task.Branch+":app_test.py"); out != "assert True" {
		t.Errorf("the merged-to-be branch still weakens the test: %q", out)
	}
	notes, memory, _ := m.TeamNotes(v.ID, c)
	if !strings.Contains(notes, "Les tests vivent à la racine.") || !strings.Contains(memory, "app_test.py") {
		t.Errorf("notes = %q, memory = %q", notes, memory)
	}
	journal, _ := m.Journal(v.ID, c)
	found := false
	for _, d := range journal {
		if d.Kind == "tests" && strings.Contains(d.Text, "app_test.py") {
			found = true
		}
	}
	if !found {
		t.Errorf("journal misses the refusal: %+v", journal)
	}
	var coder *ModelStat
	for i, s := range got.Models {
		if s.Role == ActFix {
			coder = &got.Models[i]
		}
	}
	if coder == nil || coder.Actions != 1 || coder.Verified != 1 {
		t.Errorf("coder stats = %+v", coder)
	}
}

func TestMetricsAgainstTheBase(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"size.txt": "100\n"})
	mustGit(t, repo, "checkout", "-q", "-b", "task")
	writeFile(t, filepath.Join(repo, "size.txt"), "130\n")
	mustGit(t, repo, "commit", "-qam", "bigger")
	counter := filepath.Join(t.TempDir(), "runs")
	cmd := "echo run >> " + counter + "; echo taille: $(cat size.txt) ko"
	cache := &metricBaselines{path: filepath.Join(t.TempDir(), "b.json")}
	metrics := []Metric{{Name: "taille", Command: cmd, Lower: true, MaxRegression: 10}}
	res := measureMetrics(context.Background(), repo, "main", "task", metrics, cache, time.Minute)
	if len(res) != 1 || res[0].Base != 100 || res[0].Value != 130 || res[0].OK || res[0].Change != -30 {
		t.Fatalf("results = %+v", res)
	}
	if v := metricViolations(metrics, res); len(v) != 1 || !strings.Contains(v[0], "30.0 %") {
		t.Errorf("violations = %v", v)
	}
	if b := mustGit(t, repo, "rev-parse", "--abbrev-ref", "HEAD"); b != "HEAD" && b != "task" {
		t.Errorf("workspace left on %s", b)
	}
	// The base is measured once: a second measure only runs the task.
	_ = measureMetrics(context.Background(), repo, "main", "task", metrics, cache, time.Minute)
	runs, _ := os.ReadFile(counter)
	if n := strings.Count(string(runs), "run"); n != 3 {
		t.Errorf("%d runs, want 3 (task, base, task)", n)
	}
	if _, err := validateMetrics([]Metric{{Name: "x"}}); err == nil {
		t.Error("a metric without command was accepted")
	}
}

/* ---------- Agents orphelins ---------- */

func TestCleanupOrphansStopsOnlyRecordedLiveAgents(t *testing.T) {
	dir := t.TempDir()
	m := &Manager{dir: dir}
	start := func() *exec.Cmd {
		c := exec.Command("sleep", "30")
		c.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
		if err := c.Start(); err != nil {
			t.Fatal(err)
		}
		return c
	}
	orphan, stranger := start(), start()
	defer stranger.Process.Kill()
	pids := map[string]pidEntry{
		strconv.Itoa(orphan.Process.Pid):   {CLI: "sleep", Start: procStart(orphan.Process.Pid), Hub: 1},
		strconv.Itoa(stranger.Process.Pid): {CLI: "sleep", Start: "1", Hub: 1}, // recycled PID: other start time
		"999999":                           {CLI: "sleep", Start: "1", Hub: 1},
	}
	m.writePIDs(pids)
	if n := m.cleanupOrphans(); n != 1 {
		t.Errorf("killed %d, want 1", n)
	}
	done := make(chan error, 1)
	go func() { done <- orphan.Wait() }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("the orphan still runs")
	}
	if procStart(stranger.Process.Pid) == "" {
		t.Error("a process with another start time was killed")
	}
	if left := m.readPIDs(); len(left) != 0 {
		t.Errorf("pid file keeps %v", left)
	}
}

/* ---------- Compaction et relais ---------- */

func TestClaudeSessionIsCompactedInsteadOfDropped(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	var mu sync.Mutex
	var prompts []string
	runner := func(ctx context.Context, req agent.Request) agent.Result {
		mu.Lock()
		prompts = append(prompts, req.Prompt)
		mu.Unlock()
		if strings.HasPrefix(req.Prompt, "/compact") {
			return agent.Result{SessionID: req.Resume, Text: ""}
		}
		// A conversation past compactAt after every answer.
		return agent.Result{Structured: json.RawMessage(`{"confirm":[],"leads":[]}`), SessionID: "big", Context: 150_000}
	}
	m, _ := newTestManager(t, runner)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "claude", Person: "A"}}, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a compaction", func() bool {
		mu.Lock()
		defer mu.Unlock()
		for _, p := range prompts {
			if strings.HasPrefix(p, "/compact") {
				return true
			}
		}
		return false
	})
	mu.Lock()
	idx := -1
	for i, p := range prompts {
		if strings.HasPrefix(p, "/compact") {
			idx = i
			break
		}
	}
	next := ""
	if idx+1 < len(prompts) {
		next = prompts[idx+1]
	}
	mu.Unlock()
	if next != "" && strings.Contains(next, "Tu travailles dans une boucle") {
		t.Error("after a compaction the session restarted instead of resuming")
	}
	m.Stop(v.ID, c)
}

func TestClaudeRelayKeepsTheConversation(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	cfg := t.TempDir()
	configDir := func(cli, person string) string { return filepath.Join(cfg, person) }
	// A's session file, as Claude Code stores it.
	writeFile(t, filepath.Join(cfg, "A", "projects", "-ws-agent", "sess-1.jsonl"), "{}\n")
	var mu sync.Mutex
	var persons []string
	runner := func(ctx context.Context, req agent.Request) agent.Result {
		mu.Lock()
		persons = append(persons, req.Person+"|"+req.Resume)
		mu.Unlock()
		return agent.Result{Structured: json.RawMessage(`{"confirm":[],"leads":[]}`), SessionID: "sess-1"}
	}
	m, err := NewManager(t.TempDir(), Options{Runner: runner, Tick: 20 * time.Millisecond,
		Persons: func(string) []string { return []string{"A", "B"} }, ConfigDir: configDir})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "claude", Person: "A"}}}, c)
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	l := m.loops[v.ID]
	l.Sessions.Record(l.Agents[0].ID, "read", "", "sess-1", 1000, false, time.Now())
	m.limitAccountLocked(l.Agents[0], time.Now().Add(2*time.Hour), "limite")
	m.mu.Unlock()
	if _, err := m.Start(v.ID, c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "an action on account B", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return len(persons) > 0
	})
	mu.Lock()
	first := persons[0]
	mu.Unlock()
	if first != "B|sess-1" {
		t.Errorf("first action = %q, want B resuming sess-1", first)
	}
	if _, err := os.Stat(filepath.Join(cfg, "B", "projects", "-ws-agent", "sess-1.jsonl")); err != nil {
		t.Error("the session file was not copied to B")
	}
	got, _ := m.Get(v.ID, c)
	if got.Agents[0].Person != "B" || got.Agents[0].HomePerson != "A" {
		t.Errorf("agent = %+v", got.Agents[0].AgentSpec)
	}
}

// The relay only moves an agent onto an account the loop's owner may use: C belongs
// to someone else, even when it is the only free Claude account of the machine.
func TestClaudeRelayStaysOnTheOwnersAccounts(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	var ownerErr error
	m, err := NewManager(t.TempDir(), Options{Runner: (&fakeAgents{}).run, Tick: time.Hour,
		// C comes first: the machine lists every account, in any order.
		Persons: func(string) []string { return []string{"C", "A", "B"} },
		OwnerPersons: func(owner string) (func(string) bool, error) {
			if owner != "u1" {
				t.Errorf("rights asked for %q, want the loop's owner u1", owner)
			}
			return func(person string) bool { return person == "A" || person == "B" }, ownerErr
		}})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	c := Caller{ID: "u1", Name: "u1"}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "claude", Person: "A"}}}, c)
	if err != nil {
		t.Fatal(err)
	}
	relay := func() (bool, string) {
		m.mu.Lock()
		defer m.mu.Unlock()
		l := m.loops[v.ID]
		moved := m.relayLocked(l, &loopRun{})
		return moved, l.Agents[0].Person
	}
	m.mu.Lock()
	m.limitAccountLocked(m.loops[v.ID].Agents[0], time.Now().Add(2*time.Hour), "limite")
	m.mu.Unlock()
	if moved, person := relay(); !moved || person != "B" {
		t.Fatalf("relay from A: moved %v onto %q, want B", moved, person)
	}

	// B is exhausted too: only C is left, and it is not the owner's.
	m.mu.Lock()
	m.limitAccountLocked(m.loops[v.ID].Agents[0], time.Now().Add(2*time.Hour), "limite")
	m.mu.Unlock()
	if moved, person := relay(); moved || person != "B" {
		t.Fatalf("relay from B with only C free: moved %v onto %q, want no move", moved, person)
	}

	// Rights that cannot be read stop the relay rather than allow every account.
	m.mu.Lock()
	m.limits = map[string]*accountState{}
	m.limitAccountLocked(m.loops[v.ID].Agents[0], time.Now().Add(2*time.Hour), "limite")
	m.mu.Unlock()
	ownerErr = errors.New("indisponible")
	if moved, person := relay(); moved || person != "B" {
		t.Fatalf("relay with unreadable rights: moved %v onto %q, want no move", moved, person)
	}
}

/* ---------- Mode construction ---------- */

func TestBuildLoopRunsIndependentStepsInParallel(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "base\n"})
	started := make(chan string, 2)
	release := make(chan struct{})
	runner := func(ctx context.Context, req agent.Request) agent.Result {
		switch {
		case strings.Contains(req.Prompt, "[Plan de la fonctionnalité"):
			return agent.Result{Structured: json.RawMessage(`{"summary":"Trois étapes","steps":[
				{"kind":"ux","title":"Alpha","files":["a.txt"],"importance":5,"depends_on":[]},
				{"kind":"ux","title":"Beta","files":["b.txt"],"importance":4,"depends_on":[]},
				{"kind":"tests","title":"Intégration","files":["c.txt"],"importance":3,"depends_on":[1,2]}
			]}`)}
		case strings.Contains(req.Prompt, "[Relecture"):
			return agent.Result{Structured: json.RawMessage(`{"approve":true}`)}
		}
		file := "c.txt"
		switch {
		case strings.Contains(req.Prompt, "Titre : Alpha"):
			file = "a.txt"
		case strings.Contains(req.Prompt, "Titre : Beta"):
			file = "b.txt"
		}
		if file != "c.txt" {
			started <- file
			select {
			case <-release:
			case <-ctx.Done():
				return agent.Result{Interrupted: true}
			}
		} else {
			for _, dependency := range []string{"a.txt", "b.txt"} {
				if _, err := os.Stat(filepath.Join(req.Dir, dependency)); err != nil {
					t.Errorf("integration step cannot see %s: %v", dependency, err)
				}
			}
		}
		if err := os.WriteFile(filepath.Join(req.Dir, file), []byte("ok\n"), 0o644); err != nil {
			return agent.Result{Err: err.Error()}
		}
		return agent.Result{Structured: json.RawMessage(`{"status":"done"}`)}
	}
	m, _ := newTestManager(t, runner)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "Réaliser trois étapes", Mode: ModeBuild,
		Agents: []AgentInput{{CLI: "claude", Person: "A"}, {CLI: "codex", Person: "B"}}, Parallel: 2, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	get := func() *LoopView { result, _ := m.Get(v.ID, c); return result }
	waitFor(t, "the plan", func() bool { return get().PlanStatus == PlanProposed })
	if _, err := m.PlanAction(v.ID, "accept", "", c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both independent actions to start", func() bool { return len(started) == 2 })
	if first, second := <-started, <-started; first == second {
		t.Fatalf("both agents started the same task: %s", first)
	}
	if state := taskByTitle(get(), "Intégration").State; state != TaskApproved {
		t.Fatalf("integration state = %s before dependencies finish", state)
	}
	close(release)
	waitFor(t, "the integration step to be ready", func() bool { return taskByTitle(get(), "Intégration").State == TaskReady })
	if _, err := m.MergeAll(v.ID, c); err != nil {
		t.Fatal(err)
	}
	for _, file := range []string{"a.txt", "b.txt", "c.txt"} {
		if _, err := os.Stat(filepath.Join(repo, file)); err != nil {
			t.Errorf("merged branch lacks %s: %v", file, err)
		}
	}
}

func TestBuildLoopPlansThenCodesStepByStep(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "v0\n"})
	var mu sync.Mutex
	var order []string
	runner := func(ctx context.Context, req agent.Request) agent.Result {
		switch {
		case strings.Contains(req.Prompt, "[Plan de la fonctionnalité"):
			if strings.Contains(req.Prompt, "revoir le plan") {
				return agent.Result{Structured: json.RawMessage(`{"summary":"Deux étapes.","steps":[{"kind":"fonctionnalité","title":"Étape un","problem":"p","change":"c","files":["one.txt"],"importance":5},{"kind":"tests","title":"Étape deux","problem":"p","change":"c","files":["two.txt"],"importance":3}]}`), SessionID: "plan"}
			}
			return agent.Result{Structured: json.RawMessage(`{"summary":"Une étape.","steps":[{"kind":"fonctionnalité","title":"Tout faire","problem":"p","change":"c","files":[],"importance":4}]}`), SessionID: "plan"}
		case strings.Contains(req.Prompt, "[Tâche #"):
			name := "one.txt"
			if strings.Contains(req.Prompt, "Étape deux") {
				name = "two.txt"
				if _, err := os.Stat(filepath.Join(req.Dir, "one.txt")); err != nil {
					return agent.Result{Err: "step two does not see step one"}
				}
			}
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			_ = os.WriteFile(filepath.Join(req.Dir, name), []byte("x\n"), 0o644)
			return agent.Result{Structured: json.RawMessage(`{"status":"done","summary":"ok","tests_run":"","risks":"","notes":""}`), SessionID: "w"}
		case strings.Contains(req.Prompt, "[Relecture"):
			return agent.Result{Structured: json.RawMessage(`{"approve":true,"note":"","risks":"","pattern":""}`), SessionID: "r"}
		}
		return agent.Result{Err: "unexpected prompt"}
	}
	m, _ := newTestManager(t, runner)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "Ajouter deux fichiers", Mode: ModeBuild,
		Agents: []AgentInput{{CLI: "claude", Person: "A"}, {CLI: "codex", Person: "B"}}, Parallel: 2, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	get := func() *LoopView { got, _ := m.Get(v.ID, c); return got }
	waitFor(t, "a first plan", func() bool { return get().PlanStatus == PlanProposed })
	if _, err := m.PlanAction(v.ID, "revise", "Coupe en deux étapes", c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the revised plan", func() bool { return get().PlanStatus == PlanProposed && taskByTitle(get(), "Étape deux") != nil })
	if st := taskByTitle(get(), "Tout faire").State; st != TaskDropped {
		t.Errorf("the replaced step is %s, want dropped", st)
	}
	if _, err := m.PlanAction(v.ID, "accept", "", c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both steps ready", func() bool {
		g := get()
		return taskByTitle(g, "Étape un").State == TaskReady && taskByTitle(g, "Étape deux").State == TaskReady
	})
	mu.Lock()
	if strings.Join(order, ",") != "one.txt,two.txt" {
		t.Errorf("coding order = %v", order)
	}
	mu.Unlock()
	g := get()
	one := taskByTitle(g, "Étape un")
	if len(one.Reviews) != 1 || one.Reviews[0].Family == one.CoderFamily {
		t.Fatalf("step one reviews = %+v, want one independent approval", one.Reviews)
	}
	two := taskByTitle(g, "Étape deux")
	if two.Base == "" || two.Base != one.Candidate {
		t.Errorf("step two base = %q, want %q", two.Base, one.Candidate)
	}
	if _, err := m.MergeAll(v.ID, c); err != nil {
		t.Fatal(err)
	}
	for _, f := range []string{"one.txt", "two.txt"} {
		if _, err := os.Stat(filepath.Join(repo, f)); err != nil {
			t.Errorf("%s not merged", f)
		}
	}
	for _, task := range get().Tasks {
		if task.Order > 0 && task.State != TaskMerged && task.State != TaskDropped {
			t.Errorf("step %q is %s", task.Title, task.State)
		}
	}
	waitFor(t, "the loop to finish", func() bool { return get().State == LoopFinished })
}

func TestBuildLoopMergeAllAfterUpstreamReworkNoConflict(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"base.txt": "v0\n"})
	runner := func(ctx context.Context, req agent.Request) agent.Result {
		switch {
		case strings.Contains(req.Prompt, "[Plan de la fonctionnalité"):
			return agent.Result{Structured: json.RawMessage(`{"summary":"Trois étapes","steps":[
				{"kind":"fonctionnalité","title":"Étape un","files":["a.txt"],"importance":5,"depends_on":[]},
				{"kind":"fonctionnalité","title":"Étape deux","files":["b.txt"],"importance":4,"depends_on":[1]},
				{"kind":"tests","title":"Étape trois","files":["c.txt"],"importance":3,"depends_on":[2]}
			]}`)}
		case strings.Contains(req.Prompt, "[Relecture"):
			return agent.Result{Structured: json.RawMessage(`{"approve":true}`)}
		case strings.Contains(req.Prompt, "Titre : Étape un"):
			if err := os.WriteFile(filepath.Join(req.Dir, "a.txt"), []byte("v1\n"), 0o644); err != nil {
				return agent.Result{Err: err.Error()}
			}
			if strings.Contains(req.Prompt, "Ajoute a2.txt") {
				if err := os.WriteFile(filepath.Join(req.Dir, "a2.txt"), []byte("v2\n"), 0o644); err != nil {
					return agent.Result{Err: err.Error()}
				}
			}
			return agent.Result{Structured: json.RawMessage(`{"status":"done"}`)}
		case strings.Contains(req.Prompt, "Titre : Étape deux"):
			if err := os.WriteFile(filepath.Join(req.Dir, "b.txt"), []byte("b\n"), 0o644); err != nil {
				return agent.Result{Err: err.Error()}
			}
			return agent.Result{Structured: json.RawMessage(`{"status":"done"}`)}
		case strings.Contains(req.Prompt, "Titre : Étape trois"):
			if err := os.WriteFile(filepath.Join(req.Dir, "c.txt"), []byte("c\n"), 0o644); err != nil {
				return agent.Result{Err: err.Error()}
			}
			return agent.Result{Structured: json.RawMessage(`{"status":"done"}`)}
		}
		return agent.Result{Err: "unexpected prompt"}
	}
	m, _ := newTestManager(t, runner)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "Enchaîner trois étapes", Mode: ModeBuild,
		Agents: []AgentInput{{CLI: "claude", Person: "A"}, {CLI: "codex", Person: "B"}}, Parallel: 2, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	get := func() *LoopView { got, _ := m.Get(v.ID, c); return got }
	waitFor(t, "the plan", func() bool { return get().PlanStatus == PlanProposed })
	if _, err := m.PlanAction(v.ID, "accept", "", c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "all three steps ready", func() bool {
		g := get()
		return taskByTitle(g, "Étape un").State == TaskReady &&
			taskByTitle(g, "Étape deux").State == TaskReady &&
			taskByTitle(g, "Étape trois").State == TaskReady &&
			g.State == LoopFinished
	})

	step1 := taskByTitle(get(), "Étape un")
	if _, err := m.TaskAction(TaskRequest{LoopID: v.ID, TaskID: step1.ID, Action: "rework", Note: "Ajoute a2.txt"}, c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "step one v2 ready", func() bool {
		g := get()
		s1 := taskByTitle(g, "Étape un")
		return s1.State == TaskReady && s1.Version == 2 && g.State == LoopFinished
	})

	g := get()
	step2 := taskByTitle(g, "Étape deux")
	step3 := taskByTitle(g, "Étape trois")
	if step2.Version != 1 || step2.State != TaskReady || step3.Version != 1 || step3.State != TaskReady {
		t.Fatalf("non-conflicting dependents should stay ready at v1: step2=(%s v%d), step3=(%s v%d)",
			step2.State, step2.Version, step3.State, step3.Version)
	}
	if _, err := m.TaskAction(TaskRequest{LoopID: v.ID, TaskID: step2.ID, Action: "merge"}, c); !errors.Is(err, ErrConflict) {
		t.Fatalf("merging step2 alone before step1 v2 should fail with ErrConflict, got %v", err)
	}
	if _, err := m.TaskAction(TaskRequest{LoopID: v.ID, TaskID: step1.ID, Action: "merge"}, c); err != nil {
		t.Fatalf("merging reworked step1 v2 failed: %v", err)
	}
	if _, err := m.MergeAll(v.ID, c); err != nil {
		t.Fatalf("MergeAll after merged upstream rework failed: %v", err)
	}
	for _, file := range []string{"a.txt", "a2.txt", "b.txt", "c.txt"} {
		if _, err := os.Stat(filepath.Join(repo, file)); err != nil {
			t.Errorf("merged main lacks %s: %v", file, err)
		}
	}
}

func TestBuildLoopAutoResyncsDependentOnUpstreamConflict(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"shared.txt": "base\n"})
	var mu sync.Mutex
	step2Runs := 0
	runner := func(ctx context.Context, req agent.Request) agent.Result {
		switch {
		case strings.Contains(req.Prompt, "[Plan de la fonctionnalité"):
			return agent.Result{Structured: json.RawMessage(`{"summary":"Deux étapes","steps":[
				{"kind":"fonctionnalité","title":"Étape un","files":["shared.txt"],"importance":5,"depends_on":[]},
				{"kind":"fonctionnalité","title":"Étape deux","files":["shared.txt"],"importance":4,"depends_on":[1]}
			]}`)}
		case strings.Contains(req.Prompt, "[Relecture"):
			return agent.Result{Structured: json.RawMessage(`{"approve":true}`)}
		case strings.Contains(req.Prompt, "Titre : Étape un"):
			content := "upstream-v1\n"
			if strings.Contains(req.Prompt, "Modifier shared.txt pour conflit") {
				content = "upstream-v2\n"
			}
			if err := os.WriteFile(filepath.Join(req.Dir, "shared.txt"), []byte(content), 0o644); err != nil {
				return agent.Result{Err: err.Error()}
			}
			return agent.Result{Structured: json.RawMessage(`{"status":"done"}`)}
		case strings.Contains(req.Prompt, "Titre : Étape deux"):
			mu.Lock()
			step2Runs++
			run := step2Runs
			mu.Unlock()
			raw, _ := os.ReadFile(filepath.Join(req.Dir, "shared.txt"))
			text := string(raw)
			if run == 1 {
				if err := os.WriteFile(filepath.Join(req.Dir, "shared.txt"), []byte("step2-only\n"), 0o644); err != nil {
					return agent.Result{Err: err.Error()}
				}
			} else {
				if !strings.Contains(text, "<<<<<<<") {
					return agent.Result{Err: fmt.Sprintf("expected conflict markers during auto-resync, got %q", text)}
				}
				if err := os.WriteFile(filepath.Join(req.Dir, "shared.txt"), []byte("upstream-v2+step2\n"), 0o644); err != nil {
					return agent.Result{Err: err.Error()}
				}
			}
			return agent.Result{Structured: json.RawMessage(`{"status":"done"}`)}
		}
		return agent.Result{Err: "unexpected prompt"}
	}
	m, _ := newTestManager(t, runner)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "Résoudre un conflit amont", Mode: ModeBuild,
		Agents: []AgentInput{{CLI: "claude", Person: "A"}, {CLI: "codex", Person: "B"}}, Parallel: 2, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	get := func() *LoopView { got, _ := m.Get(v.ID, c); return got }
	waitFor(t, "the plan", func() bool { return get().PlanStatus == PlanProposed })
	if _, err := m.PlanAction(v.ID, "accept", "", c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "both initial steps ready", func() bool {
		g := get()
		return taskByTitle(g, "Étape un").State == TaskReady &&
			taskByTitle(g, "Étape deux").State == TaskReady &&
			g.State == LoopFinished
	})

	step1 := taskByTitle(get(), "Étape un")
	if _, err := m.TaskAction(TaskRequest{LoopID: v.ID, TaskID: step1.ID, Action: "rework", Note: "Modifier shared.txt pour conflit"}, c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "step one v2 and auto-resynced step two v2 ready", func() bool {
		g := get()
		s1 := taskByTitle(g, "Étape un")
		s2 := taskByTitle(g, "Étape deux")
		return s1.State == TaskReady && s1.Version == 2 &&
			s2.State == TaskReady && s2.Version == 2 &&
			g.State == LoopFinished
	})

	if _, err := m.MergeAll(v.ID, c); err != nil {
		t.Fatalf("MergeAll after auto-resync failed: %v", err)
	}
	got, err := os.ReadFile(filepath.Join(repo, "shared.txt"))
	if err != nil {
		t.Fatal(err)
	}
	if string(got) != "upstream-v2+step2\n" {
		t.Fatalf("shared.txt = %q, want %q", string(got), "upstream-v2+step2\n")
	}
}

/* ---------- Alerte d'arrêt ---------- */

func TestStallAlert(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	hang := func(ctx context.Context, req agent.Request) agent.Result {
		<-ctx.Done()
		return agent.Result{Interrupted: true, Err: "interrompu"}
	}
	var mu sync.Mutex
	var titles []string
	m, err := NewManager(t.TempDir(), Options{Runner: hang, Tick: 20 * time.Millisecond, StallAfter: 100 * time.Millisecond,
		Notify: func(title, body string) { mu.Lock(); titles = append(titles, title); mu.Unlock() }})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()
	if _, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "claude", Person: "A"}}, Start: true}, Caller{Admin: true}); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "a stall alert", func() bool {
		mu.Lock()
		defer mu.Unlock()
		return strings.Contains(fmt.Sprint(titles), "n’avance plus")
	})
}
