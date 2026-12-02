package autoloop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

func TestFocusedLoopTestsBeforeSpendingAndKeepsProjectDecisionsIndependent(t *testing.T) {
	isolateGit(t)
	repoA := newRepo(t, map[string]string{"app.txt": "BUG\n"})
	repoB := newRepo(t, map[string]string{"status": "ready\n"})
	fake := &fakeAgents{}
	m, _ := newTestManager(t, func(ctx context.Context, req agent.Request) agent.Result {
		if _, err := os.Stat(filepath.Join(req.Dir, "status")); err == nil {
			t.Error("a model was called for an objective that already passed")
			return agent.Result{Structured: json.RawMessage(`{}`)}
		}
		return fake.run(ctx, req)
	})
	c := Caller{ID: "owner"}
	workers := []AgentInput{{CLI: agent.Claude, Person: "shared"}, {CLI: agent.Codex, Person: "shared"}}
	manual := false
	a, err := m.Create(CreateRequest{Project: repoA, Objective: "Corriger le comportement", Agents: workers, AutoStart: &manual, Start: true,
		ObjectiveCheck: `grep -qx ok app.txt`, CheckCommand: `test -f app.txt`}, c)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "confirmed baseline on project A", func() bool {
		v, _ := m.Get(a.ID, c)
		return len(v.Tasks) == 1 && v.Tasks[0].State == TaskLead && v.Tasks[0].Experiment.Outcome == "pending"
	})
	b, err := m.Create(CreateRequest{Project: repoB, Objective: "Le service répond", Agents: workers, Start: true,
		ObjectiveCheck: `grep -qx ready status`, CheckCommand: `test -f status`}, c)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "project B proves no change is needed", func() bool {
		v, _ := m.Get(b.ID, c)
		return v.State == LoopFinished && len(v.Tasks) == 1 && v.Tasks[0].State == TaskDropped && v.Tasks[0].Experiment.Outcome == "already_satisfied"
	})
	if v, _ := m.Get(a.ID, c); v.Tasks[0].State != TaskLead || len(fake.snapshot()) != 0 {
		t.Fatal("waiting project should not spend an agent pass")
	}
	mode, kind := "shadow", "bug"
	if _, err := m.Update(SettingsRequest{ID: a.ID, DeliveryMode: &mode, DeliveryKind: &kind}, c); err != nil {
		t.Fatal(err)
	}
	view, _ := m.Get(a.ID, c)
	task := view.Tasks[0]
	base := mustGit(t, repoA, "rev-parse", "main")
	if _, err := m.TaskAction(TaskRequest{LoopID: a.ID, TaskID: task.ID, Action: "approve", Note: "Le scénario échoue"}, c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "shadow delivery", func() bool {
		v, _ := m.Get(a.ID, c)
		p := v.Tasks[0].Prediction
		return p != nil && p.Action == "merge" && p.Proof != nil
	})
	if head := mustGit(t, repoA, "rev-parse", "main"); head != base {
		t.Fatal("shadow delivery moved the branch")
	}
	v, err := m.TaskAction(TaskRequest{LoopID: a.ID, TaskID: task.ID, Action: "evaluation_merge", Reserved: true}, c)
	if err != nil || !v.Tasks[0].Evaluation.Reserved {
		t.Fatalf("save evaluation: %v", err)
	}
	v, err = m.TaskAction(TaskRequest{LoopID: a.ID, TaskID: task.ID, Action: "replay_evaluation"}, c)
	if err != nil || v.Tasks[0].Evaluation.Replay.Outcome != "gain" {
		t.Fatalf("replay: %v", err)
	}
	exp := v.Tasks[0].Evaluation
	if len(exp.Decisions) != 2 || exp.Decisions[0].Action != "merge" || exp.Decisions[1].Action != "ask" {
		t.Fatalf("the strategies did not compare the same evidence: %+v", exp.Decisions)
	}
	if _, err := m.TaskAction(TaskRequest{LoopID: a.ID, TaskID: task.ID, Action: "merge"}, c); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(repoA, "app.txt"), "BUG\n")
	mustGit(t, repoA, "commit", "-qam", "later regression")
	v, err = m.TaskAction(TaskRequest{LoopID: a.ID, TaskID: task.ID, Action: "recheck"}, c)
	if err != nil {
		t.Fatal(err)
	}
	observations := v.Tasks[0].Observations
	if len(observations) == 0 || observations[len(observations)-1].Outcome != "recheck_failed" ||
		!strings.Contains(v.Tasks[0].Experiment.Outcome, "gain") {
		t.Fatal("historical gain and later regression were not kept separately")
	}
}

func TestProjectPolicyRequiresOptInAndCanDeliver(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "BUG\n"})
	m, _ := newTestManager(t, (&fakeAgents{}).run)
	c := Caller{ID: "owner"}
	check := `test -f app.txt`
	if _, _, err := m.ProjectAction(ProjectRequest{Action: "save_profile", Path: repo, Profile: &ProjectProfile{
		Base: "main", CheckCommand: check, DeliveryMode: "auto", DeliveryKind: "bug", DeliveryStrategy: StrategyStandard,
	}}, c); err != nil {
		t.Fatal(err)
	}
	req := CreateRequest{
		Project: repo, Objective: "Corriger le comportement", ObjectiveCheck: `grep -qx ok app.txt`, CheckCommand: check,
		Agents: []AgentInput{{CLI: agent.Claude}, {CLI: agent.Codex}},
	}
	manual, err := m.Create(req, c)
	if err != nil || manual.DeliveryMode == "auto" {
		t.Fatalf("project profile granted delivery by default: %v", err)
	}
	req.Start, req.UseProjectPolicy = true, true
	auto, err := m.Create(req, c)
	if err != nil || auto.DeliveryMode != "auto" {
		t.Fatalf("opt-in failed: %v", err)
	}
	waitFor(t, "automatic checked delivery", func() bool {
		v, _ := m.Get(auto.ID, c)
		return len(v.Tasks) == 1 && v.Tasks[0].State == TaskMerged
	})
	if value := mustGit(t, repo, "show", "main:app.txt"); value != "ok" {
		t.Fatalf("unexpected target contents %q", value)
	}
}
