package autoloop

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

// fakeAgents plays the three roles on a real repository, like a CLI would: scouts
// answer leads, coders edit files in their folder, reviewers approve.
type fakeAgents struct {
	mu    sync.Mutex
	calls []agent.Request
	// scoutAnswers by family: consumed in order, then empty answers.
	scoutAnswers map[string][]string
	reviewNote   func(req agent.Request) (bool, string)
}

func (f *fakeAgents) run(ctx context.Context, req agent.Request) agent.Result {
	f.mu.Lock()
	f.calls = append(f.calls, req)
	f.mu.Unlock()
	family := agent.Family(req.CLI, req.Model)
	role := "fix"
	switch {
	case strings.Contains(req.Prompt, "[Recherche de pistes"):
		role = "scout"
	case strings.Contains(req.Prompt, "[Relecture"):
		role = "review"
	}
	session := req.Resume
	if session == "" {
		session = fmt.Sprintf("s-%s-%s-%d", req.CLI, role, time.Now().UnixNano())
	}
	res := agent.Result{SessionID: session, Usage: agent.Usage{Input: 100, CacheWrite: 2000, CacheRead: 8000, Output: 50}, Duration: time.Millisecond}
	if req.Resume != "" {
		res.Usage = agent.Usage{Input: 100, CacheRead: 10000, Output: 50}
	}
	switch role {
	case "scout":
		f.mu.Lock()
		answers := f.scoutAnswers[family]
		ans := `{"confirm":[],"leads":[]}`
		if len(answers) > 0 {
			ans, f.scoutAnswers[family] = answers[0], answers[1:]
		}
		f.mu.Unlock()
		res.Structured = json.RawMessage(ans)
	case "fix":
		switch {
		case strings.Contains(req.Prompt, "README"):
			_ = os.WriteFile(filepath.Join(req.Dir, "README.md"), []byte("# Projet\n"), 0o644)
		case strings.Contains(req.Prompt, "échoue"):
			data, _ := os.ReadFile(filepath.Join(req.Dir, "app.txt"))
			_ = os.WriteFile(filepath.Join(req.Dir, "app.txt"), []byte(strings.ReplaceAll(string(data), "BUG", "ok")), 0o644)
		}
		res.Structured = json.RawMessage(`{"status":"done","summary":"Corrigé.","tests_run":"aucun","risks":""}`)
	case "review":
		approve, note := true, "Bon pour moi."
		if f.reviewNote != nil {
			approve, note = f.reviewNote(req)
		}
		b, _ := json.Marshal(map[string]any{"approve": approve, "note": note, "risks": ""})
		res.Structured = b
	}
	return res
}

func (f *fakeAgents) snapshot() []agent.Request {
	f.mu.Lock()
	defer f.mu.Unlock()
	return append([]agent.Request(nil), f.calls...)
}

func newTestManager(t *testing.T, runner Runner) (*Manager, *[]string) {
	t.Helper()
	var notes []string
	var mu sync.Mutex
	m, err := NewManager(t.TempDir(), Options{
		Runner: runner, Tick: 20 * time.Millisecond, CheckTimeout: 20 * time.Second,
		Notify: func(title, body string) { mu.Lock(); notes = append(notes, title); mu.Unlock() },
	})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	return m, &notes
}

func waitFor(t *testing.T, what string, cond func() bool) {
	t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		if cond() {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timed out waiting for %s", what)
}

func taskByTitle(v *LoopView, part string) *Task {
	for i := range v.Tasks {
		if strings.Contains(v.Tasks[i].Title, part) {
			return &v.Tasks[i]
		}
	}
	return nil
}

func TestRestartReusesApprovalForTwoAgentBuildLoop(t *testing.T) {
	coder, reviewer := spec("codex", "A"), spec("agy", "B")
	l := testLoop(coder, reviewer)
	l.Mode, l.PlanStatus = ModeBuild, PlanAccepted
	task := &Task{ID: "step", Number: 1, Order: 1, State: TaskReviewing, Importance: 5,
		CodedBy: coder.ID, CoderFamily: coder.Family(), Version: 1,
		Reviews: []Review{{AgentID: reviewer.ID, Family: reviewer.Family(), Approve: true, Round: 1}}}
	l.Tasks = []*Task{task}
	data, err := json.Marshal(stateFile{Loops: []*Loop{l}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "state.json"), string(data))
	m, err := NewManager(dir, Options{Runner: func(context.Context, agent.Request) agent.Result {
		t.Error("the resumed step already has its independent approval")
		return agent.Result{Err: "unexpected agent call"}
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	waitFor(t, "the saved approval to make the step ready", func() bool {
		v, err := m.Get(l.ID, Caller{Admin: true})
		return err == nil && v.Tasks[0].State == TaskReady && len(v.Tasks[0].Reviews) == 1
	})
}

func TestLoopEndToEnd(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "BUG\n"})
	fake := &fakeAgents{scoutAnswers: map[string][]string{
		"anthropic": {`{"confirm":[],"leads":[{"kind":"amélioration","title":"Ajouter un README","problem":"Le projet n’a pas de README.","proof":"ls","change":"Écrire README.md","files":["README.md"],"importance":2,"importance_why":"utile"}]}`},
	}}
	m, notes := newTestManager(t, fake.run)
	c := Caller{Admin: true}
	auto := true
	v, err := m.Create(CreateRequest{
		Project: repo, Objective: "Rendre le projet propre", CheckCommand: "! grep -q BUG app.txt",
		Agents: []AgentInput{{CLI: "claude", Person: "A"}, {CLI: "codex", Person: "B"}}, Parallel: 2, AutoStart: &auto, Start: true,
	}, c)
	if err != nil {
		t.Fatal(err)
	}
	id := v.ID
	get := func() *LoopView { v, _ := m.Get(id, c); return v }

	// 1. Atlas's check fails: a lead confirmed by Atlas starts by itself, is coded,
	//    checked and reviewed by the other family.
	waitFor(t, "the check task to be ready", func() bool {
		t := taskByTitle(get(), "échoue")
		return t != nil && t.State == TaskReady
	})
	checkTask := taskByTitle(get(), "échoue")
	if !checkTask.AutoApproved || !checkTask.LastCheck.Passed || len(checkTask.Reviews) != 1 {
		t.Fatalf("check task = %+v", checkTask)
	}
	if checkTask.Reviews[0].Family == checkTask.CoderFamily {
		t.Errorf("reviewed by its own family: %+v", checkTask.Reviews)
	}

	// 2. A scout's lead of importance 2 waits for the user even when confirmed.
	waitFor(t, "the README lead", func() bool { return taskByTitle(get(), "README") != nil })
	readme := taskByTitle(get(), "README")
	if readme.State != TaskLead {
		t.Fatalf("README lead state = %s", readme.State)
	}
	if _, err := m.TaskAction(TaskRequest{LoopID: id, TaskID: readme.ID, Action: "approve"}, c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the README task to be ready", func() bool { return taskByTitle(get(), "README").State == TaskReady })
	// The check was already red on main: the README task is not blamed, no pass is wasted.
	if r := taskByTitle(get(), "README"); !r.BaseRed || r.Attempts != 0 {
		t.Errorf("README task: base red %v, attempts %d; want true, 0", r.BaseRed, r.Attempts)
	}

	// 3. The loop ends by itself once every family found nothing new, twice.
	waitFor(t, "the loop to finish", func() bool { return get().State == LoopFinished })

	// 4. Merge everything into main.
	if _, err := m.MergeAll(id, c); err != nil {
		t.Fatal(err)
	}
	v = get()
	for _, task := range v.Tasks {
		if task.State != TaskMerged {
			t.Errorf("task %q state %s, want merged", task.Title, task.State)
		}
	}
	if got := readFile(t, filepath.Join(repo, "app.txt")); got != "ok\n" {
		t.Errorf("app.txt = %q", got)
	}
	if _, err := os.Stat(filepath.Join(repo, "README.md")); err != nil {
		t.Error("README.md not merged")
	}
	if out := mustGit(t, repo, "branch", "--list", "atlas/*"); out != "" {
		t.Errorf("task branches left: %s", out)
	}

	// Sessions: a second scout of a family resumes its session, without the header.
	resumed := 0
	for _, call := range fake.snapshot() {
		if call.Resume != "" {
			resumed++
			if strings.Contains(call.Prompt, "Tu travailles dans une boucle") {
				t.Error("a resumed session got the full header again")
			}
		} else if !strings.Contains(call.Prompt, "Tu travailles dans une boucle") {
			t.Error("a fresh session misses the header")
		}
		if call.Person == "" || call.Dir == "" || len(call.Schema) == 0 {
			t.Errorf("incomplete request: %+v", call)
		}
		if strings.Contains(call.Prompt, "[Recherche de pistes") && !call.ReadOnly {
			t.Error("a scout may write")
		}
	}
	if resumed == 0 || v.Spent.Resumed != resumed {
		t.Errorf("resumed = %d, spent.resumed = %d", resumed, v.Spent.Resumed)
	}
	if v.Spent.Actions != len(fake.snapshot()) || v.Spent.Total.Output == 0 {
		t.Errorf("spending = %+v", v.Spent)
	}
	ledger, err := os.ReadFile(filepath.Join(m.loopDir(id), "ledger.jsonl"))
	if err != nil || strings.Count(string(ledger), "\n") != v.Spent.Actions {
		t.Errorf("ledger has %d lines, want %d (%v)", strings.Count(string(ledger), "\n"), v.Spent.Actions, err)
	}
	if len(*notes) == 0 {
		t.Error("no notification")
	}
	if _, err := os.Stat(m.mapPath(id)); err != nil {
		t.Error("project map not written")
	}
}

func TestReviewRejectionSendsTaskBackThenUserDecides(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "BUG\n"})
	rejections := 0
	fake := &fakeAgents{scoutAnswers: map[string][]string{}, reviewNote: func(req agent.Request) (bool, string) {
		rejections++
		return false, "Ajoute un test."
	}}
	m, _ := newTestManager(t, fake.run)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", CheckCommand: "! grep -q BUG app.txt",
		Agents: []AgentInput{{CLI: "claude", Person: "A"}, {CLI: "agy", Person: "B"}}, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the task to reach the user after two rejections", func() bool {
		v, _ := m.Get(v.ID, c)
		task := taskByTitle(v, "échoue")
		return task != nil && task.State == TaskReady && task.ReviewRounds == maxReviewRounds
	})
	got, _ := m.Get(v.ID, c)
	task := taskByTitle(got, "échoue")
	if task.Version != 2 || len(task.Reviews) != 2 {
		t.Errorf("version %d, reviews %d: want a second version after the first rejection", task.Version, len(task.Reviews))
	}
	// The coder received the reviewer's note.
	sawNote := false
	for _, call := range fake.snapshot() {
		if strings.Contains(call.Prompt, "Ajoute un test.") && strings.Contains(call.Prompt, "[Tâche #") {
			sawNote = true
		}
	}
	if !sawNote {
		t.Error("the coder never saw the review note")
	}
}

func TestStopInterruptsAndRestartResumes(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "BUG\n"})
	started := make(chan struct{}, 1)
	slow := func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "[Tâche #") {
			_ = os.WriteFile(filepath.Join(req.Dir, "partial.txt"), []byte("wip\n"), 0o644)
			select {
			case started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return agent.Result{Interrupted: true, Err: "interrompu"}
		}
		return agent.Result{Structured: json.RawMessage(`{"confirm":[],"leads":[]}`), SessionID: "s"}
	}
	dir := t.TempDir()
	m, err := NewManager(dir, Options{Runner: slow, Tick: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", CheckCommand: "! grep -q BUG app.txt",
		Agents: []AgentInput{{CLI: "claude", Person: "A"}}, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	select {
	case <-started:
	case <-time.After(20 * time.Second):
		t.Fatal("the fix never started")
	}
	if _, err := m.Stop(v.ID, c); err != nil {
		t.Fatal(err)
	}
	got, _ := m.Get(v.ID, c)
	task := taskByTitle(got, "échoue")
	if got.State != LoopStopped || task.State != TaskApproved || !task.Interrupted {
		t.Fatalf("after stop: loop %s, task %+v", got.State, task)
	}
	if out := mustGit(t, repo, "show", task.Branch+":partial.txt"); out != "wip" {
		t.Errorf("partial work not kept on the branch: %q", out)
	}
	m.Shutdown()

	// A new manager on the same folder finds the loop stopped, the task queued.
	m2, err := NewManager(dir, Options{Runner: slow, Tick: 20 * time.Millisecond})
	if err != nil {
		t.Fatal(err)
	}
	defer m2.Shutdown()
	got, err = m2.Get(v.ID, c)
	if err != nil || got.State != LoopStopped || taskByTitle(got, "échoue").State != TaskApproved {
		t.Fatalf("after restart: %+v, %v", got, err)
	}
}

func TestRateLimitedAccountIsSkippedAndTaskKept(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "BUG\n"})
	var mu sync.Mutex
	fixBy := map[string]int{}
	runner := func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "[Tâche #") {
			mu.Lock()
			fixBy[req.CLI]++
			mu.Unlock()
			if req.CLI == "claude" {
				return agent.Result{RateLimited: true, Err: "You've hit your limit", ResetAt: time.Now().Add(2 * time.Hour)}
			}
			_ = os.WriteFile(filepath.Join(req.Dir, "app.txt"), []byte("ok\n"), 0o644)
			return agent.Result{Structured: json.RawMessage(`{"status":"done","summary":"ok","tests_run":"","risks":""}`), SessionID: "x"}
		}
		if strings.Contains(req.Prompt, "[Relecture") {
			return agent.Result{Structured: json.RawMessage(`{"approve":true,"note":"","risks":""}`), SessionID: "r"}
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
	waitFor(t, "the task to be coded by codex", func() bool {
		got, _ := m.Get(v.ID, c)
		task := taskByTitle(got, "échoue")
		return task != nil && (task.State == TaskReviewing || task.State == TaskReady)
	})
	got, _ := m.Get(v.ID, c)
	for _, a := range got.Agents {
		if a.CLI == "claude" && (a.Status != "limited" || a.LimitedUntil == nil) {
			t.Errorf("claude agent = %+v, want limited", a)
		}
	}
	mu.Lock()
	defer mu.Unlock()
	if fixBy["claude"] > 1 {
		t.Errorf("a limited account was asked again: %v", fixBy)
	}
}

func TestBudgetStopsTheLoop(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	fake := &fakeAgents{scoutAnswers: map[string][]string{
		"anthropic": {`{"confirm":[],"leads":[{"kind":"bug","title":"Un","problem":"p","proof":"","change":"","files":[],"importance":1,"importance_why":""}]}`},
	}}
	m, _ := newTestManager(t, fake.run)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "claude", Person: "A"}}, DailyBudget: 1000, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the budget stop", func() bool { got, _ := m.Get(v.ID, c); return got.State == LoopBudget })
	calls := len(fake.snapshot())
	time.Sleep(200 * time.Millisecond)
	if len(fake.snapshot()) != calls {
		t.Error("agents kept working past the budget")
	}
	// Raising the budget resumes the loop.
	more := int64(1_000_000)
	if _, err := m.Update(SettingsRequest{ID: v.ID, DailyBudget: &more}, c); err != nil {
		t.Fatal(err)
	}
	if got, _ := m.Get(v.ID, c); got.State != LoopRunning {
		t.Errorf("state after raising the budget = %s", got.State)
	}
}

func TestAccessAndValidation(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a": "1"})
	m, _ := newTestManager(t, (&fakeAgents{}).run)
	alice, bob := Caller{ID: "alice"}, Caller{ID: "bob"}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "claude"}}}, alice)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Get(v.ID, bob); err != ErrForbidden {
		t.Errorf("bob reads alice's loop: %v", err)
	}
	if len(m.List(bob)) != 0 || len(m.List(alice)) != 1 {
		t.Error("List leaks loops")
	}
	for _, req := range []CreateRequest{
		{Project: "relative", Objective: "o", Agents: []AgentInput{{CLI: "claude"}}},
		{Project: t.TempDir(), Objective: "o", Agents: []AgentInput{{CLI: "claude"}}},
		{Project: repo, Objective: "", Agents: []AgentInput{{CLI: "claude"}}},
		{Project: repo, Objective: "o", Agents: nil},
		{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "gpt"}}},
		{Project: repo, Objective: "o", CheckCommand: "a\nb", Agents: []AgentInput{{CLI: "claude"}}},
	} {
		if _, err := m.Create(req, alice); err == nil {
			t.Errorf("accepted invalid request %+v", req)
		}
	}
	if err := m.Delete(v.ID, alice); err != nil {
		t.Fatal(err)
	}
	if len(m.List(alice)) != 0 {
		t.Error("loop not deleted")
	}
}

func TestFailingAgentIsHeldBack(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	var mu sync.Mutex
	calls := 0
	broken := func(ctx context.Context, req agent.Request) agent.Result {
		mu.Lock()
		calls++
		mu.Unlock()
		return agent.Result{Text: "pas de JSON", SessionID: "s"} // an unreadable scout answer
	}
	m, _ := newTestManager(t, broken)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "claude", Person: "A"}}, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the first failed scout", func() bool { mu.Lock(); defer mu.Unlock(); return calls >= 1 })
	time.Sleep(300 * time.Millisecond) // 15 ticks
	mu.Lock()
	n := calls
	mu.Unlock()
	if n != 1 {
		t.Errorf("a failing agent was retried %d times in 300 ms", n)
	}
	got, _ := m.Get(v.ID, c)
	if got.Agents[0].Status != "retry" || got.Agents[0].RetryAt == nil {
		t.Errorf("agent = %+v, want status retry with a time", got.Agents[0])
	}
}

func TestRefusedCheckLeadComesBackOnlyWhenTheBaseMoves(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "BUG\n"})
	m, _ := newTestManager(t, (&fakeAgents{scoutAnswers: map[string][]string{}}).run)
	c := Caller{Admin: true}
	off := false
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", CheckCommand: "! grep -q BUG app.txt", AutoStart: &off,
		Agents: []AgentInput{{CLI: "claude", Person: "A"}}, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	get := func() *LoopView { got, _ := m.Get(v.ID, c); return got }
	waitFor(t, "the check lead", func() bool { return taskByTitle(get(), "échoue") != nil })
	if _, err := m.TaskAction(TaskRequest{LoopID: v.ID, TaskID: taskByTitle(get(), "échoue").ID, Action: "reject", Note: "je sais"}, c); err != nil {
		t.Fatal(err)
	}
	// Force a new check on the same base: no new lead.
	m.mu.Lock()
	m.runs[v.ID].checkedAt = time.Time{}
	m.runs[v.ID].lastSensor = time.Time{}
	m.mu.Unlock()
	time.Sleep(400 * time.Millisecond)
	count := func() int {
		n := 0
		for _, task := range get().Tasks {
			if task.FoundBy == SourceAtlas {
				n++
			}
		}
		return n
	}
	if n := count(); n != 1 {
		t.Fatalf("%d check leads after a refusal on the same base, want 1", n)
	}
	// The base moves (still red): Atlas proposes it again.
	writeFile(t, filepath.Join(repo, "other.txt"), "x\n")
	mustGit(t, repo, "add", "-A")
	mustGit(t, repo, "commit", "-qm", "move")
	m.mu.Lock()
	m.runs[v.ID].lastSensor = time.Time{}
	m.mu.Unlock()
	waitFor(t, "a new check lead on the new base", func() bool { return count() == 2 })
}

func TestReviewResumesTheScoutSessionAndBranchNamesAreUnique(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "BUG\n"})
	fake := &fakeAgents{scoutAnswers: map[string][]string{}}
	m, _ := newTestManager(t, fake.run)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", CheckCommand: "! grep -q BUG app.txt",
		Agents: []AgentInput{{CLI: "claude", Person: "A"}, {CLI: "codex", Person: "B"}}, Parallel: 2, Start: true}, c)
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
	if !strings.Contains(task.Branch, shortHash(v.ID)) {
		t.Errorf("branch %q misses the loop ID", task.Branch)
	}
	reviewer := task.Reviews[0].AgentID
	var scouted, reviewResumed bool
	for _, call := range fake.snapshot() {
		id := agentID(call.CLI, call.Person, call.Model)
		if id != reviewer {
			continue
		}
		if strings.Contains(call.Prompt, "[Recherche de pistes") {
			scouted = true
		}
		if strings.Contains(call.Prompt, "[Relecture") && call.Resume != "" {
			reviewResumed = true
		}
	}
	if scouted && !reviewResumed {
		t.Error("the reviewer scouted before but its review started a fresh session")
	}
}

func TestRejectWhileCodingStaysRejected(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "BUG\n"})
	started := make(chan struct{}, 1)
	slow := func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "[Tâche #") {
			_ = os.WriteFile(filepath.Join(req.Dir, "wip.txt"), []byte("x\n"), 0o644)
			select {
			case started <- struct{}{}:
			default:
			}
			<-ctx.Done()
			return agent.Result{Interrupted: true, Err: "interrompu"}
		}
		return agent.Result{Structured: json.RawMessage(`{"confirm":[],"leads":[]}`), SessionID: "s"}
	}
	m, _ := newTestManager(t, slow)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", CheckCommand: "! grep -q BUG app.txt",
		Agents: []AgentInput{{CLI: "claude", Person: "A"}}, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	<-started
	got, _ := m.Get(v.ID, c)
	task := taskByTitle(got, "échoue")
	if _, err := m.TaskAction(TaskRequest{LoopID: v.ID, TaskID: task.ID, Action: "reject", Note: "non"}, c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the agent to stop", func() bool {
		got, _ := m.Get(v.ID, c)
		return got.Agents[0].Status != "working"
	})
	got, _ = m.Get(v.ID, c)
	if st := taskByTitle(got, "échoue").State; st != TaskRejected {
		t.Fatalf("state after a refusal during coding = %s, want rejected", st)
	}
}

func TestBlockedCoderHandsTheTaskToTheUser(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "BUG\n"})
	blocked := func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "[Tâche #") {
			return agent.Result{Structured: json.RawMessage(`{"status":"blocked","summary":"Il faut une clé d’API.","tests_run":"","risks":""}`), SessionID: "s"}
		}
		return agent.Result{Structured: json.RawMessage(`{"confirm":[],"leads":[]}`), SessionID: "s"}
	}
	m, _ := newTestManager(t, blocked)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", CheckCommand: "! grep -q BUG app.txt",
		Agents: []AgentInput{{CLI: "claude", Person: "A"}}, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the blocked task", func() bool {
		got, _ := m.Get(v.ID, c)
		task := taskByTitle(got, "échoue")
		return task != nil && task.State == TaskFailed
	})
	got, _ := m.Get(v.ID, c)
	if task := taskByTitle(got, "échoue"); task.Summary != "Il faut une clé d’API." || task.Attempts != 0 {
		t.Errorf("task = %+v", task)
	}
}

// An effort set on an agent applies to its searches too; without one, a search keeps
// the low default.
func TestScoutUsesTheAgentsEffort(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	fake := &fakeAgents{}
	m, _ := newTestManager(t, fake.run)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Start: true, Parallel: 2, Agents: []AgentInput{
		{CLI: "claude", Person: "A", Effort: "high"},
		{CLI: "codex", Person: "B"},
	}}, c)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Stop(v.ID, c)
	scoutEffort := func(cli string) (string, bool) {
		for _, req := range fake.snapshot() {
			if req.CLI == cli && strings.Contains(req.Prompt, "[Recherche de pistes") {
				return req.Effort, true
			}
		}
		return "", false
	}
	waitFor(t, "a search by each agent", func() bool {
		_, claude := scoutEffort(agent.Claude)
		_, codex := scoutEffort(agent.Codex)
		return claude && codex
	})
	if effort, _ := scoutEffort(agent.Claude); effort != "high" {
		t.Errorf("search with the agent's effort = %q, want high", effort)
	}
	if effort, _ := scoutEffort(agent.Codex); effort != "low" {
		t.Errorf("search without effort set = %q, want the low default", effort)
	}
}
