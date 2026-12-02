package autoloop

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func readyChange(t *testing.T, project, branch, base, name, content string, number int) *Task {
	t.Helper()
	mustGit(t, project, "checkout", "-qb", branch, base)
	writeFile(t, filepath.Join(project, name), content)
	mustGit(t, project, "add", "--", name)
	mustGit(t, project, "commit", "-qm", name)
	head := mustGit(t, project, "rev-parse", "HEAD")
	mustGit(t, project, "checkout", "-q", "main")
	return &Task{ID: branch, Branch: branch, Candidate: head, Base: base, Number: number, Title: name, State: TaskReady}
}

func TestDeliveryVerifiesCombinedCandidateAndCanRevert(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a": "0\n", "b": "0\n"})
	base := mustGit(t, repo, "rev-parse", "HEAD")
	a := readyChange(t, repo, "atlas/a", base, "a", "1\n", 1)
	b := readyChange(t, repo, "atlas/b", base, "b", "1\n", 2)
	check := `test "$(cat a)$(cat b)" != 11`
	m, _ := newTestManager(t, nil)
	loop := &Loop{ID: "delivery", Project: repo, Base: "main", CheckCommand: check, Tasks: []*Task{a, b}, NextNumber: 3}
	m.loops[loop.ID] = loop
	for _, task := range loop.Tasks {
		ws := filepath.Join(t.TempDir(), "worktree")
		if err := ensureWorkspace(repo, ws, task.Candidate); err != nil {
			t.Fatal(err)
		}
		if result := runCheck(context.Background(), ws, check, time.Second); !result.Passed {
			t.Fatalf("task #%d should pass in isolation", task.Number)
		}
		removeWorkspace(repo, ws)
	}
	caller := Caller{Admin: true}
	view, err := m.MergeAll(loop.ID, caller)
	if err == nil || view == nil || view.Tasks[0].Delivery == nil || view.Tasks[0].Delivery.Check.Passed {
		t.Fatalf("expected stored failure for the combined revision, got %v", err)
	}
	if got := mustGit(t, repo, "rev-parse", "main"); got != base {
		t.Fatal("failed delivery moved main")
	}
	if _, err := m.TaskAction(TaskRequest{LoopID: loop.ID, TaskID: b.ID, Action: "rework", Note: "avoid 11"}, caller); err != nil {
		t.Fatal(err)
	}
	mustGit(t, repo, "branch", "-D", b.Branch)
	*b = *readyChange(t, repo, "atlas/b", base, "b", "2\n", 2)
	view, err = m.MergeAll(loop.ID, caller)
	if err != nil {
		t.Fatal(err)
	}
	head := mustGit(t, repo, "rev-parse", "main")
	if head != view.Tasks[0].Delivery.Candidate || head != view.Tasks[1].MergeCommit {
		t.Fatal("delivered commit differs from the tested candidate")
	}
	writeFile(t, filepath.Join(repo, "later"), "preserve\n")
	mustGit(t, repo, "add", "later")
	mustGit(t, repo, "commit", "-qm", "unrelated later work")
	view, err = m.TaskAction(TaskRequest{LoopID: loop.ID, TaskID: a.ID, Action: "prepare_revert"}, caller)
	if err != nil {
		t.Fatal(err)
	}
	revert := view.Tasks[len(view.Tasks)-1]
	if revert.State != TaskReady || revert.LastCheck == nil || !revert.LastCheck.Passed {
		t.Fatalf("rollback was not verified: %+v", revert)
	}
	if _, err := m.TaskAction(TaskRequest{LoopID: loop.ID, TaskID: revert.ID, Action: "merge"}, caller); err != nil {
		t.Fatal(err)
	}
	for path, want := range map[string]string{"a": "0", "b": "0", "later": "preserve"} {
		if got := mustGit(t, repo, "show", "main:"+path); got != want {
			t.Errorf("%s: got %q, want %q", path, got, want)
		}
	}
}

func TestDeliveryRecoveryAndRejectedAncestor(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a": "0\n"})
	base := mustGit(t, repo, "rev-parse", "main")
	parent := readyChange(t, repo, "atlas/a", base, "a", "1\n", 1)
	child := readyChange(t, repo, "atlas/b", parent.Candidate, "b", "2\n", 2)
	parent.Order, child.Order = 1, 2
	parent.State, child.Parent = TaskRejected, parent.Branch
	m, _ := newTestManager(t, nil)
	loop := &Loop{ID: "delivery", Project: repo, Base: "main", Tasks: []*Task{parent, child}}
	m.loops[loop.ID] = loop
	mustGit(t, repo, "branch", "-D", parent.Branch)
	if _, err := m.MergeAll(loop.ID, Caller{Admin: true}); err == nil {
		t.Fatal("an unapproved parent slipped into the target")
	}
	// Simulate a crash after Git applies a commit, before writing the final task state.
	tip, err := integrateCommit(repo, base, child.Candidate, "delivery")
	if err != nil {
		t.Fatal(err)
	}
	child.Delivery = &DeliveryProof{Base: base, Candidate: tip, Numbers: []int{2}}
	loop.PendingDelivery = &pendingDelivery{IDs: []string{child.ID}, Proof: child.Delivery}
	if err := m.saveLocked(); err != nil {
		t.Fatal(err)
	}
	mustGit(t, repo, "merge", "--ff-only", tip)
	restarted, err := NewManager(m.dir, Options{})
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Shutdown()
	v, err := restarted.TaskAction(TaskRequest{LoopID: loop.ID, TaskID: child.ID, Action: "merge"}, Caller{Admin: true})
	if err != nil || v.Tasks[1].State != TaskMerged || v.Tasks[1].MergeCommit != tip {
		t.Fatalf("retry after restart did not recover the delivery: %+v, %v", v, err)
	}
}

func TestMetricProtocolAndZeroReference(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"score": "0\n"})
	base := mustGit(t, repo, "rev-parse", "main")
	task := readyChange(t, repo, "atlas/metric", base, "score", "2\n", 1)
	ws := filepath.Join(t.TempDir(), "worktree")
	if err := ensureWorkspace(repo, ws, task.Candidate); err != nil {
		t.Fatal(err)
	}
	defer removeWorkspace(repo, ws)
	cache := &metricBaselines{path: filepath.Join(t.TempDir(), "cache.json")}
	tests := []struct {
		command  string
		base     float64
		ok       bool
		absolute bool
	}{
		{"cat score", 0, false, true},
		{"expr 10 + $(cat score)", 10, true, false},
	}
	for _, tt := range tests {
		m := Metric{Name: "score", Command: tt.command, Lower: true, MaxRegression: 45}
		got := measureMetrics(context.Background(), ws, base, task.Candidate, []Metric{m}, cache, time.Second)[0]
		if got.Base != tt.base || got.OK != tt.ok || got.Absolute != tt.absolute || got.Error != "" {
			t.Errorf("%s: %+v", tt.command, got)
		}
	}
	for _, s := range []string{"12 ms\n13 ms", "NaN"} {
		if _, ok := parseMetric(s); ok {
			t.Errorf("ambiguous metric accepted: %q", s)
		}
	}
}

func TestDeliveryRejectsAnOldTarget(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a": "0\n"})
	base := mustGit(t, repo, "rev-parse", "main")
	task := readyChange(t, repo, "atlas/a", base, "a", "1\n", 1)
	syncDir := t.TempDir()
	started, release := filepath.Join(syncDir, "started"), filepath.Join(syncDir, "release")
	check := fmt.Sprintf("touch '%s'; while ! test -f '%s'; do sleep .01; done; test \"$(cat a)\" = 1", started, release)
	m, _ := newTestManager(t, nil)
	loop := &Loop{ID: "delivery", Project: repo, Base: "main", CheckCommand: check, Tasks: []*Task{task}}
	m.loops[loop.ID] = loop
	done := make(chan error, 1)
	go func() {
		_, err := m.MergeAll(loop.ID, Caller{Admin: true})
		done <- err
	}()
	waitFor(t, "verification start", func() bool {
		_, err := os.Stat(started)
		return err == nil
	})
	writeFile(t, filepath.Join(repo, "later"), "new\n")
	mustGit(t, repo, "add", "later")
	mustGit(t, repo, "commit", "-qm", "target advanced")
	newHead := mustGit(t, repo, "rev-parse", "main")
	writeFile(t, release, "go\n")
	if err := <-done; err == nil || !strings.Contains(err.Error(), "cible a avancé") {
		t.Fatalf("expected a stale-proof rejection, got %v", err)
	}
	if got := mustGit(t, repo, "rev-parse", "main"); got != newHead {
		t.Fatal("stale delivery overwrote the target")
	}
	if v, err := m.MergeAll(loop.ID, Caller{Admin: true}); err != nil || v.Tasks[0].Delivery.Base != newHead {
		t.Fatalf("retry skipped the new baseline: %v", err)
	}
}

// Two refusals make a task "ready" for the user to decide. « Tout fusionner » must not
// merge it, nor the steps that would carry it, and must still merge the others.
func TestMergeAllLeavesContestedTasksToTheUser(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a": "0\n"})
	base := mustGit(t, repo, "rev-parse", "main")
	refused := func(task *Task) {
		task.Version = 2
		task.Reviews = []Review{{Family: "openai", Approve: false, Round: 1}, {Family: "openai", Approve: false, Round: 2}}
	}
	approved := func(task *Task) {
		task.Version = 1
		task.Reviews = []Review{{Family: "google", Approve: true, Round: 1}}
	}
	// A plan: 1 is approved, 2 is contested, 3 is stacked on 2, 4 declares 3, 5 is free.
	one := readyChange(t, repo, "atlas/one", base, "one", "1\n", 1)
	two := readyChange(t, repo, "atlas/two", base, "two", "2\n", 2)
	three := readyChange(t, repo, "atlas/three", two.Candidate, "three", "3\n", 3)
	four := readyChange(t, repo, "atlas/four", three.Candidate, "four", "4\n", 4)
	five := readyChange(t, repo, "atlas/five", base, "five", "5\n", 5)
	for i, task := range []*Task{one, two, three, four, five} {
		task.Order, task.DependsOn = i+1, []int{}
		approved(task)
	}
	refused(two)
	three.Parent = two.Branch
	four.DependsOn = []int{3}
	m, _ := newTestManager(t, nil)
	loop := &Loop{ID: "contested", Project: repo, Base: "main", Mode: ModeBuild, Tasks: []*Task{one, two, three, four, five}, NextNumber: 6}
	m.loops[loop.ID] = loop
	caller := Caller{Admin: true}

	view, err := m.Get(loop.ID, caller)
	if err != nil {
		t.Fatal(err)
	}
	for i, want := range []struct {
		disputed bool
		heldBy   int
	}{{false, 0}, {true, 0}, {false, 2}, {false, 2}, {false, 0}} {
		if got := view.Tasks[i]; got.Disputed != want.disputed || got.HeldBy != want.heldBy {
			t.Errorf("task #%d: disputed = %v, held by %d, want %v and %d", got.Number, got.Disputed, got.HeldBy, want.disputed, want.heldBy)
		}
	}

	view, err = m.MergeAll(loop.ID, caller)
	if err != nil {
		t.Fatalf("the uncontested tasks must merge: %v", err)
	}
	states := map[int]string{}
	for _, task := range view.Tasks {
		states[task.Number] = task.State
	}
	if states[1] != TaskMerged || states[5] != TaskMerged {
		t.Errorf("free tasks not merged: %v", states)
	}
	if states[2] != TaskReady || states[3] != TaskReady || states[4] != TaskReady {
		t.Errorf("a contested task, or a step built on it, was merged in the lot: %v", states)
	}
	for _, name := range []string{"two", "three", "four"} {
		if _, err := git(repo, "cat-file", "-e", "main:"+name); err == nil {
			t.Errorf("%s reached main through the lot", name)
		}
	}
	// Nothing else can go in a lot: the answer says why.
	if _, err := m.MergeAll(loop.ID, caller); err == nil || !strings.Contains(err.Error(), "contestées") {
		t.Errorf("merge-all with only contested tasks: %v", err)
	}
	// The user decides the contested task; the steps built on it are then free.
	if _, err := m.TaskAction(TaskRequest{LoopID: loop.ID, TaskID: two.ID, Action: "merge"}, caller); err != nil {
		t.Fatal(err)
	}
	if view, err = m.MergeAll(loop.ID, caller); err != nil {
		t.Fatalf("steps built on a decided task must merge: %v", err)
	}
	for _, task := range view.Tasks {
		if task.State != TaskMerged || task.Disputed || task.HeldBy != 0 {
			t.Errorf("task #%d: %s, disputed %v, held by %d", task.Number, task.State, task.Disputed, task.HeldBy)
		}
	}
}

// The flags must not lean on task numbers: a task without a number (older states,
// tests) is neither contested nor held when nothing contests it, and is still held
// out of the lot when its own version was refused.
func TestMergeHoldsDoNotDependOnTaskNumbers(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a": "0\n"})
	base := mustGit(t, repo, "rev-parse", "main")
	free := readyChange(t, repo, "atlas/free", base, "free", "1\n", 0)
	free.Version, free.Reviews = 1, []Review{{Approve: true, Round: 1}}
	refused := readyChange(t, repo, "atlas/refused", base, "refused", "2\n", 0)
	refused.Version, refused.Reviews = 1, []Review{{Round: 1}}
	m, _ := newTestManager(t, nil)
	loop := &Loop{ID: "numbers", Project: repo, Base: "main", Tasks: []*Task{free, refused}}
	m.loops[loop.ID] = loop
	view, err := m.Get(loop.ID, Caller{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	if view.Tasks[0].Disputed || view.Tasks[0].HeldBy != 0 {
		t.Errorf("an approved task is flagged: %+v", view.Tasks[0])
	}
	if !view.Tasks[1].Disputed {
		t.Error("a refused task without a number is not flagged")
	}
	if view, err = m.MergeAll(loop.ID, Caller{Admin: true}); err != nil {
		t.Fatal(err)
	}
	if view.Tasks[0].State != TaskMerged || view.Tasks[1].State != TaskReady {
		t.Errorf("states = %s, %s", view.Tasks[0].State, view.Tasks[1].State)
	}
}

func TestContestedAndFirstPass(t *testing.T) {
	cases := []struct {
		name                string
		task                Task
		contested, firstTry bool
	}{
		{"approved at once", Task{State: TaskReady, Version: 1, Reviews: []Review{{Approve: true, Round: 1}}}, false, true},
		{"refused then approved", Task{State: TaskReady, Version: 2, Reviews: []Review{{Round: 1}, {Approve: true, Round: 2}}}, false, false},
		{"refused twice", Task{State: TaskReady, Version: 2, Reviews: []Review{{Round: 1}, {Round: 2}}}, true, false},
		{"one family approves, another refuses", Task{State: TaskReady, Version: 1, Reviews: []Review{{Approve: true, Round: 1}, {Round: 1}}}, true, false},
		{"refused, still with the coder", Task{State: TaskApproved, Version: 1, Reviews: []Review{{Round: 1}}}, false, false},
		{"never reviewed", Task{State: TaskReady, Version: 1}, false, false},
		{"merged against the reviewer", Task{State: TaskMerged, Version: 2, Reviews: []Review{{Round: 1}, {Round: 2}}}, false, false},
	}
	for _, tc := range cases {
		if got := tc.task.Contested(); got != tc.contested {
			t.Errorf("%s: Contested = %v", tc.name, got)
		}
		if got := tc.task.FirstPass(); got != tc.firstTry {
			t.Errorf("%s: FirstPass = %v", tc.name, got)
		}
	}
}
