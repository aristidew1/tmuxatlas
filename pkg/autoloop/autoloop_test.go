package autoloop

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// isolateGit keeps tests away from the user's git configuration.
func isolateGit(t *testing.T) {
	t.Helper()
	home := t.TempDir()
	t.Setenv("HOME", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, "gitconfig"))
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("TMUX", "")
}

func mustGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	out, err := git(dir, args...)
	if err != nil {
		t.Fatalf("git %v: %v", args, err)
	}
	return out
}

// newRepo creates a repository on branch main with the given files committed.
func newRepo(t *testing.T, files map[string]string) string {
	t.Helper()
	dir := t.TempDir()
	cmd := exec.Command("git", "init", "-q", "-b", "main", dir)
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	mustGit(t, dir, "config", "user.name", "Test")
	mustGit(t, dir, "config", "user.email", "test@example.com")
	for name, content := range files {
		writeFile(t, filepath.Join(dir, name), content)
	}
	mustGit(t, dir, "add", "-A")
	mustGit(t, dir, "commit", "-q", "-m", "initial")
	real, _ := filepath.EvalSymlinks(dir)
	return real
}

func writeFile(t *testing.T, path, content string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		t.Fatal(err)
	}
}

func readFile(t *testing.T, path string) string {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

/* ---------- Planification ---------- */

func testLoop(agents ...AgentSpec) *Loop {
	l := &Loop{ID: "l", State: LoopRunning, Agents: agents, Parallel: len(agents), MaxWaiting: 3, AutoStart: true}
	normalizeLoop(l)
	return l
}

func spec(cli, person string) AgentSpec {
	return AgentSpec{ID: agentID(cli, person, ""), CLI: cli, Person: person}
}

func TestPlanReviewGoesToAnotherFamily(t *testing.T) {
	claude, codex := spec("claude", "A"), spec("codex", "B")
	l := testLoop(claude, codex)
	l.Tasks = []*Task{{ID: "t1", Number: 1, State: TaskReviewing, Importance: 3, CodedBy: claude.ID, CoderFamily: "anthropic", Version: 1}}
	got := plan(l, planInput{})
	if len(got) == 0 || got[0].Kind != ActReview || got[0].AgentID != codex.ID {
		t.Fatalf("plan = %+v, want the Codex agent to review", got)
	}
	// Claude must not review its own family's work: it scouts instead.
	if len(got) != 2 || got[1].Kind != ActScout || got[1].AgentID != claude.ID {
		t.Errorf("second assignment = %+v", got)
	}
}

func TestPlanSameFamilyReviewWhenAlone(t *testing.T) {
	a, b := spec("claude", "A"), spec("claude", "B")
	l := testLoop(a, b)
	l.Tasks = []*Task{{ID: "t1", Number: 1, State: TaskReviewing, Importance: 3, CodedBy: a.ID, CoderFamily: "anthropic", Version: 1}}
	got := plan(l, planInput{})
	if got[0].Kind != ActReview || got[0].AgentID != b.ID || !got[0].SameFamily {
		t.Fatalf("plan = %+v, want B to review, marked same family", got)
	}
}

func TestReviewCompleteKeepsIndependentSecondReview(t *testing.T) {
	coder, reviewer, second := spec("codex", "A"), spec("agy", "B"), spec("claude", "C")
	l := testLoop(coder, reviewer, second)
	now := time.Now()
	m := &Manager{opts: Options{Now: func() time.Time { return now }}, limits: map[string]*accountState{}}
	task := &Task{Importance: 5, CoderFamily: coder.Family(), Version: 2,
		Reviews: []Review{
			{Family: reviewer.Family(), Approve: true, Round: 2},
			{Family: second.Family(), Approve: true, Round: 1},
		}}
	if m.reviewCompleteLocked(l, task) {
		t.Fatal("a second independent approval is possible and must be from the current version")
	}
	m.limits[second.AccountKey()] = &accountState{Until: now.Add(time.Hour)}
	if !m.reviewCompleteLocked(l, task) {
		t.Fatal("a reviewer with an exhausted quota should not block manual validation")
	}
	delete(m.limits, second.AccountKey())
	task.Reviews[1].Round = 2
	if !m.reviewCompleteLocked(l, task) {
		t.Fatal("two current independent approvals should complete the review")
	}
}

func TestPlanImportanceFirstAndWarmCoderKeepsItsTask(t *testing.T) {
	a, b := spec("claude", "A"), spec("codex", "B")
	l := testLoop(a, b)
	l.Tasks = []*Task{
		{ID: "low", Number: 1, State: TaskApproved, Importance: 2},
		{ID: "high", Number: 2, State: TaskApproved, Importance: 5, CodedBy: b.ID},
	}
	got := plan(l, planInput{})
	if len(got) != 2 || got[0].TaskID != "high" || got[0].AgentID != b.ID || got[1].TaskID != "low" {
		t.Fatalf("plan = %+v", got)
	}
}

func TestPlanRespectsParallelPauseAndQuota(t *testing.T) {
	a, b, c := spec("claude", "A"), spec("codex", "B"), spec("agy", "C")
	b.Paused = true
	l := testLoop(a, b, c)
	l.Parallel = 1
	l.Tasks = []*Task{{ID: "t", State: TaskApproved, Importance: 3}, {ID: "u", State: TaskApproved, Importance: 3}}
	headroom := func(s AgentSpec) (float64, bool) { return 1, s.ID == a.ID }
	got := plan(l, planInput{Headroom: headroom})
	if len(got) != 1 || got[0].AgentID != c.ID {
		t.Fatalf("plan = %+v, want only the agy agent (A limited, B paused, one slot)", got)
	}
	if got := plan(l, planInput{Busy: map[string]bool{c.ID: true}, Headroom: headroom}); len(got) != 0 {
		t.Errorf("no slot left, got %+v", got)
	}
}

func TestPlanScoutRotationAndStop(t *testing.T) {
	a, b := spec("claude", "A"), spec("codex", "B")
	l := testLoop(a, b)
	l.LastScout["anthropic"] = time.Now()
	got := plan(l, planInput{})
	if len(got) != 1 || got[0].Kind != ActScout || got[0].AgentID != b.ID {
		t.Fatalf("plan = %+v, want the family that scouted least recently", got)
	}
	if got := plan(l, planInput{Scouting: true}); len(got) != 0 {
		t.Errorf("only one scout at a time, got %+v", got)
	}
	for i := 0; i < 3; i++ {
		l.Tasks = append(l.Tasks, &Task{ID: string(rune('x' + i)), State: TaskLead, SeenBy: []string{"anthropic", "openai"}})
	}
	if got := plan(l, planInput{}); len(got) != 0 {
		t.Errorf("three leads wait for the user: no scout, got %+v", got)
	}
	l.Tasks = nil
	l.EmptyScouts = map[string]int{"anthropic": 2, "openai": 2}
	if got := plan(l, planInput{}); len(got) != 0 {
		t.Errorf("every family found nothing twice: no scout, got %+v", got)
	}
	reason, finished := idleReason(l, false)
	if !finished || reason == "" {
		t.Errorf("idleReason = %q, %v, want finished", reason, finished)
	}
}

func TestAutoApproveNeedsTwoFamiliesOrAtlas(t *testing.T) {
	l := testLoop(spec("claude", "A"))
	l.Tasks = []*Task{
		{ID: "one", State: TaskLead, Importance: 5, SeenBy: []string{"anthropic"}},
		{ID: "two", State: TaskLead, Importance: 4, SeenBy: []string{"anthropic", "openai"}},
		{ID: "small", State: TaskLead, Importance: 3, SeenBy: []string{"anthropic", "openai"}},
		{ID: "atlas", State: TaskLead, Importance: 4, SeenBy: []string{SourceAtlas}},
	}
	autoApprove(l, time.Now())
	want := map[string]string{"one": TaskLead, "two": TaskApproved, "small": TaskLead, "atlas": TaskApproved}
	for _, task := range l.Tasks {
		if task.State != want[task.ID] {
			t.Errorf("%s: state %s, want %s", task.ID, task.State, want[task.ID])
		}
	}
	l.AutoStart = false
	l.Tasks[0].SeenBy = append(l.Tasks[0].SeenBy, "openai")
	if started := autoApprove(l, time.Now()); len(started) != 0 {
		t.Error("auto start off must never approve")
	}
}

/* ---------- Sessions ---------- */

func TestSessionPolicy(t *testing.T) {
	now := time.Now()
	b := SessionBook{}
	if id, _ := b.Resumable("a", "fix", "", now); id != "" {
		t.Fatal("no session yet")
	}
	b.Record("a", "fix", "", "s1", 30_000, false, now)
	if id, _ := b.Resumable("a", "fix", "", now.Add(10*time.Minute)); id != "s1" {
		t.Errorf("warm session not resumed")
	}
	if id, why := b.Resumable("a", "fix", "", now.Add(time.Hour)); id != "" || why == "" {
		t.Errorf("cold session resumed (%q)", why)
	}
	if id, _ := b.Resumable("a", "fix", "opus", now); id != "" {
		t.Error("session resumed with another model")
	}
	if id, _ := b.Resumable("a", "scout", "", now); id != "" {
		t.Error("roles must not share sessions")
	}
	b.Record("a", "fix", "", "s1", sessionMaxContext+1, true, now)
	if id, why := b.Resumable("a", "fix", "", now); id != "" || why == "" {
		t.Error("oversized session resumed")
	}
	b.Record("a", "scout", "", "s2", 1, false, now)
	b.ForgetAgent("a")
	if len(b) != 0 {
		t.Errorf("ForgetAgent left %v", b)
	}
}

/* ---------- Dédoublonnage ---------- */

func TestFindDuplicate(t *testing.T) {
	l := testLoop()
	l.Tasks = []*Task{{ID: "1", Title: "Le retry ne s’arrête jamais sur une erreur 400", Files: []string{"src/sync/retry.ts"}, State: TaskLead}}
	if findDuplicate(l, "Le retry ne s'arrête jamais sur les erreurs 400", nil) == nil {
		t.Error("near-identical title not detected")
	}
	if findDuplicate(l, "Retry infini sur une erreur 400", []string{"./src/sync/retry.ts"}) == nil {
		t.Error("same file, close title not detected")
	}
	if findDuplicate(l, "Ajouter un bouton de synchro", []string{"src/sync/retry.ts"}) != nil {
		t.Error("different subject taken as a duplicate")
	}
}

/* ---------- Git ---------- */

func mergeInto(project, base, branch, message string) (string, error) {
	old, err := revParse(project, base)
	if err != nil {
		return "", err
	}
	head, err := revParse(project, branch)
	if err != nil {
		return "", err
	}
	next, err := integrateCommit(project, old, head, message)
	if err != nil {
		return "", err
	}
	return next, publishCandidate(project, base, old, next)
}

func TestMergeIntoBranchCheckedOutNowhere(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a.txt": "1\n"})
	mustGit(t, repo, "checkout", "-q", "-b", "other")
	mustGit(t, repo, "checkout", "-q", "-b", "task", "main")
	writeFile(t, filepath.Join(repo, "b.txt"), "new\n")
	mustGit(t, repo, "add", "-A")
	mustGit(t, repo, "commit", "-q", "-m", "task")
	mustGit(t, repo, "checkout", "-q", "other")
	commit, err := mergeInto(repo, "main", "task", "Fusion")
	if err != nil {
		t.Fatal(err)
	}
	if got := mustGit(t, repo, "rev-parse", "main"); got != commit {
		t.Errorf("main = %s, want the merge commit %s", got, commit)
	}
	if out := mustGit(t, repo, "show", "main:b.txt"); out != "new" {
		t.Errorf("b.txt on main = %q", out)
	}
	if got := mustGit(t, repo, "symbolic-ref", "--short", "HEAD"); got != "other" {
		t.Error("the user's checkout moved")
	}
}

func TestMergeIntoCheckedOutBranchKeepsLocalChanges(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a.txt": "1\n", "notes.txt": "x\n"})
	mustGit(t, repo, "checkout", "-q", "-b", "task")
	writeFile(t, filepath.Join(repo, "a.txt"), "2\n")
	mustGit(t, repo, "commit", "-qam", "task")
	mustGit(t, repo, "checkout", "-q", "main")
	writeFile(t, filepath.Join(repo, "notes.txt"), "local edit\n") // unrelated, uncommitted
	if _, err := mergeInto(repo, "main", "task", "Fusion"); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(repo, "a.txt")) != "2\n" || readFile(t, filepath.Join(repo, "notes.txt")) != "local edit\n" {
		t.Error("merge lost the task or the local edit")
	}

	// A local edit on the same file: git refuses, nothing is lost.
	mustGit(t, repo, "checkout", "-q", "-b", "task2", "main")
	mustGit(t, repo, "checkout", "-q", "main")
	mustGit(t, repo, "checkout", "-q", "task2")
	writeFile(t, filepath.Join(repo, "a.txt"), "3\n")
	mustGit(t, repo, "commit", "-qam", "task2")
	mustGit(t, repo, "checkout", "-q", "main")
	writeFile(t, filepath.Join(repo, "a.txt"), "mine\n")
	_, err := mergeInto(repo, "main", "task2", "Fusion")
	if err == nil || !strings.Contains(err.Error(), "modifications en cours") {
		t.Fatalf("err = %v, want a refusal", err)
	}
	if readFile(t, filepath.Join(repo, "a.txt")) != "mine\n" {
		t.Error("the user's edit was lost")
	}
}

func TestMergeIntoConflict(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a.txt": "1\n"})
	mustGit(t, repo, "checkout", "-q", "-b", "task")
	writeFile(t, filepath.Join(repo, "a.txt"), "task\n")
	mustGit(t, repo, "commit", "-qam", "task")
	mustGit(t, repo, "checkout", "-q", "main")
	writeFile(t, filepath.Join(repo, "a.txt"), "main\n")
	mustGit(t, repo, "commit", "-qam", "main moves")
	head := mustGit(t, repo, "rev-parse", "main")
	if _, err := mergeInto(repo, "main", "task", "Fusion"); err != ErrMergeConflict {
		t.Fatalf("err = %v, want ErrMergeConflict", err)
	}
	if mustGit(t, repo, "rev-parse", "main") != head || mergeInProgress(repo) {
		t.Error("a conflict changed the base or left a merge")
	}
}

func TestWorkspaceLifecycle(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a.txt": "1\n", ".gitignore": "deps/\n"})
	ws := filepath.Join(t.TempDir(), "ws", "agent")
	if err := ensureWorkspace(repo, ws, "main"); err != nil {
		t.Fatal(err)
	}
	if err := ensureWorkspace(repo, ws, "main"); err != nil {
		t.Fatal("second ensure must be a no-op:", err)
	}
	if err := checkoutTask(ws, "atlas/t1", "main"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(ws, "deps", "cache"), "kept\n")
	writeFile(t, filepath.Join(ws, "a.txt"), "fixed\n")
	if committed, err := commitAll(ws, "atlas: #1"); err != nil || !committed {
		t.Fatalf("commitAll = %v, %v", committed, err)
	}
	if !hasChanges(ws, "main", "atlas/t1") {
		t.Error("the task branch has no change")
	}
	if err := cleanTo(ws, "atlas/t1"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ws, "deps", "cache")); err != nil {
		t.Error("ignored files (dependencies) must survive a clean")
	}
	// The branch is free: it can be merged while the workspace stays detached on it.
	if _, err := mergeInto(repo, "main", "atlas/t1", "Fusion"); err != nil {
		t.Fatal(err)
	}
	if readFile(t, filepath.Join(repo, "a.txt")) != "fixed\n" {
		t.Error("main checkout not updated")
	}
}

func TestProjectMap(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{
		"package.json":         `{"scripts":{"test":"vitest run","build":"vite build"}}`,
		"CLAUDE.md":            "# règles\n",
		"src/app/main.ts":      "x",
		"src/app/util.ts":      "x",
		"docs/architecture.md": "x",
		"Makefile":             "build:\n\tgo build\n.PHONY: build\ntest:\n\tgo test\n",
	})
	m := buildProjectMap(repo, "Rendre l’app plus rapide")
	for _, want := range []string{"npm run test → vitest run", "make : build, test", "- CLAUDE.md", "docs/architecture.md", "src/ 2", "src/app/ 2", "Rendre l’app plus rapide", "initial"} {
		if !strings.Contains(m, want) {
			t.Errorf("map misses %q:\n%s", want, m)
		}
	}
	if len(m) > 6000 {
		t.Errorf("map too long: %d bytes", len(m))
	}
	// The commands are named with the project's own package manager.
	for lock, want := range map[string]string{"pnpm-lock.yaml": "- pnpm run test → vitest run", "yarn.lock": "- yarn run test → vitest run"} {
		other := newRepo(t, map[string]string{"package.json": `{"scripts":{"test":"vitest run"}}`, lock: "", "web/package.json": `{"scripts":{"build":"vite build"}}`})
		got := buildProjectMap(other, "x")
		if !strings.Contains(got, want) || strings.Contains(got, "npm run build") && !strings.Contains(got, "pnpm run build") {
			t.Errorf("with %s the map names the wrong tool:\n%s", lock, got)
		}
	}
}

func TestSlugAndBuildAgents(t *testing.T) {
	if got := slug("Écran « hors ligne » cassé !", 40); got != "ecran-hors-ligne-casse" {
		t.Errorf("slug = %q", got)
	}
	if _, err := buildAgents([]AgentInput{{CLI: "claude", Person: "A; rm -rf /"}}); err == nil {
		t.Error("shell characters accepted in a person")
	}
	specs, err := buildAgents([]AgentInput{{CLI: "claude", Person: "A"}, {CLI: "claude", Person: "A"}, {CLI: "agy", Person: "A", Model: "claude-sonnet-5-5-medium"}})
	if err != nil || len(specs) != 2 || specs[1].Family() != "anthropic" {
		t.Errorf("specs = %+v, %v", specs, err)
	}
}
