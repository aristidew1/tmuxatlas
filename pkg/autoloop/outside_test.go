package autoloop

import (
	"context"
	"encoding/json"
	"errors"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

// suiteRepo is a project that lives inside a larger folder, beside another one:
// <root>/Suite/Project/App is the project, <root>/Suite/Site is not.
func suiteRepo(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	repo := filepath.Join(root, "Suite", "Project", "App")
	writeFile(t, filepath.Join(repo, "README.md"), "App\n")
	writeFile(t, filepath.Join(repo, "src", "app.ts"), "export const a = 1\n")
	writeFile(t, filepath.Join(repo, "docs", "guide.md"), "Guide\n")
	writeFile(t, filepath.Join(root, "Suite", "Site", "src", "page.tsx"), "export default null\n")
	if out, err := exec.Command("git", "init", "-q", "-b", "main", repo).CombinedOutput(); err != nil {
		t.Fatalf("git init: %v %s", err, out)
	}
	mustGit(t, repo, "config", "user.name", "Test")
	mustGit(t, repo, "config", "user.email", "test@example.com")
	mustGit(t, repo, "add", "-A")
	mustGit(t, repo, "commit", "-q", "-m", "initial")
	return repo
}

func TestIsOutside(t *testing.T) {
	isolateGit(t)
	repo := suiteRepo(t)
	roots, err := repoRoots(repo, "refs/heads/main")
	if err != nil {
		t.Fatal(err)
	}
	inside := []string{
		"src/app.ts", "./src/app.ts", "src/new/b.ts", "docs/guide.md:12", "docs/guide.md:12-30", "README.md", "`src/app.ts`",
		"README.md (section Publier)", "README.md : la section Publier", "src/app.ts, fonction a", // a path, then words
		"CHANGELOG.md",       // a file to create at the root
		"tests/test_app.py",  // a folder to create
		"legal/privacy.md",   // the same, with nothing beside the project by that name
		"App/src/app.ts",     // the project named by its own folder
		repo + "/src/app.ts", // absolute, in the project
		"/data/autoloop/loops/L1/ws/codex_A/src/app.ts", // absolute, in an agent's folder
		"Project/readme.txt",                            // one name of a folder above is not enough
		"",
	}
	for _, f := range inside {
		if isOutside(repo, "L1", roots, f) {
			t.Errorf("%q is taken for something outside the project", f)
		}
	}
	outside := []string{
		"Suite/Site", "Suite/Site/src/page.tsx", "Suite/Site/src/new.tsx", // beside the project, on this machine
		"../Site/src/page.tsx", "../../x", "/etc/nginx/nginx.conf", "~/notes.md",
		"/data/autoloop/loops/AUTRE/ws/codex_A/src/app.ts", // another loop's folder
		"hors dépôt : le site public", "Hors depot: Suite/Site", "(hors dépôt) hébergeur", "hors du dépôt : la sauvegarde",
		"configuration de sauvegarde de l’hôte, si elle manque", // a sentence, not a path
	}
	for _, f := range outside {
		if !isOutside(repo, "L1", roots, f) {
			t.Errorf("%q is taken for a file of the project", f)
		}
	}
}

// A lead with nothing in the project is given to no agent, whatever the door; one that
// only cites something outside waits for the user, and its coder is told what is not
// its own.
func TestOutsideLeadsAreNotGivenToAgents(t *testing.T) {
	isolateGit(t)
	repo := suiteRepo(t)
	leads := `{"confirm":[],"leads":[
		{"kind":"amélioration","title":"Page d’offre absente","problem":"Aucune page ne présente l’offre.","proof":"-","change":"Ajouter la page au site.","files":["Suite/Site"],"importance":5,"importance_why":"-"},
		{"kind":"amélioration","title":"Lien vers la notice","problem":"Le profil ne renvoie pas à la notice.","proof":"-","change":"Ajouter le lien, et la notice sur le site.","files":["src/app.ts","Suite/Site"],"importance":5,"importance_why":"-"},
		{"kind":"bug","title":"Corriger le lien du compte","problem":"Le lien est relatif.","proof":"-","change":"Mettre l’adresse complète.","files":["src/app.ts"],"importance":5,"importance_why":"-"}]}`
	fake := &fakeAgents{scoutAnswers: map[string][]string{agent.FamilyAnthropic: {leads}}}
	m, _ := newTestManager(t, func(ctx context.Context, req agent.Request) agent.Result {
		// The other family confirms whatever waits for it.
		if req.CLI == agent.Codex && strings.Contains(req.Prompt, "[Recherche de pistes") && strings.Contains(req.Prompt, "(à confirmer)") {
			_ = fake.run(ctx, req)
			return agent.Result{SessionID: "s-codex", Structured: json.RawMessage(`{"confirm":[1,2,3],"leads":[]}`)}
		}
		return fake.run(ctx, req)
	})
	c := Caller{Admin: true}
	auto := true
	v, err := m.Create(CreateRequest{
		Project: repo, Objective: "Préparer la vente",
		Agents: []AgentInput{{CLI: "claude", Person: "A"}, {CLI: "codex", Person: "B"}}, Parallel: 2, MaxWaiting: 6, AutoStart: &auto, Start: true,
	}, c)
	if err != nil {
		t.Fatal(err)
	}
	get := func() *LoopView { v, _ := m.Get(v.ID, c); return v }
	t.Cleanup(func() {
		if t.Failed() {
			for _, task := range get().Tasks {
				t.Logf("#%d %s %q vue par %v, hors dépôt %v", task.Number, task.State, task.Title, task.SeenBy, task.Outside)
			}
			t.Logf("état : %s / %s", get().State, get().StateNote)
		}
	})
	waitFor(t, "the lead of the project to start alone", func() bool {
		task := taskByTitle(get(), "Corriger le lien")
		return task != nil && task.AutoApproved
	})
	got := get()
	all, mixed := taskByTitle(got, "Page d’offre"), taskByTitle(got, "Lien vers la notice")
	if all.State != TaskLead || !all.OutsideAll || len(all.Outside) != 1 || !all.Confirmed() {
		t.Fatalf("the lead outside the project = %+v", all)
	}
	if mixed.State != TaskLead || mixed.OutsideAll || len(mixed.Outside) != 1 || mixed.Outside[0] != "Suite/Site" || !mixed.Confirmed() {
		t.Fatalf("the lead that cites something outside must wait for the user: %+v", mixed)
	}
	if inside := taskByTitle(got, "Corriger le lien"); len(inside.Outside) != 0 || inside.OutsideAll {
		t.Errorf("a lead of the project is marked outside: %+v", inside)
	}

	_, err = m.TaskAction(TaskRequest{LoopID: v.ID, TaskID: all.ID, Action: "approve"}, c)
	if !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "rien de cette piste n’est dans ce dépôt (Suite/Site)") {
		t.Fatalf("go-ahead on a lead outside the project: %v", err)
	}
	if _, err := m.TaskAction(TaskRequest{LoopID: v.ID, TaskID: mixed.ID, Action: "approve"}, c); err != nil {
		t.Fatal(err)
	}
	var prompt string
	waitFor(t, "the coder of the mixed lead", func() bool {
		for _, req := range fake.snapshot() {
			if strings.Contains(req.Prompt, "[Tâche") && strings.Contains(req.Prompt, "Lien vers la notice") {
				prompt = req.Prompt
				return true
			}
		}
		return false
	})
	for _, want := range []string{"N’écris que dans ton dossier de travail", "Hors de ce dépôt, donc pas pour toi : Suite/Site.", "status « blocked »"} {
		if !strings.Contains(prompt, want) {
			t.Errorf("the coder is not told %q:\n%s", want, prompt)
		}
	}
	for _, req := range fake.snapshot() {
		if strings.Contains(req.Prompt, "[Tâche") && strings.Contains(req.Prompt, "Page d’offre") {
			t.Fatal("an agent was sent on the lead outside the project")
		}
		if strings.Contains(req.Prompt, "[Recherche de pistes") && !strings.Contains(req.Prompt, "« hors dépôt : »") {
			t.Fatalf("scouts are not told how to name what is outside:\n%s", req.Prompt)
		}
	}
	// Let the coders finish and their branches go before the folder is removed.
	waitFor(t, "the coders to finish", func() bool {
		for _, task := range get().Tasks {
			if task.State == TaskApproved || task.State == TaskCoding || task.State == TaskReviewing {
				return false
			}
		}
		out, _ := git(repo, "branch", "--list", "atlas/*")
		return strings.TrimSpace(out) == ""
	})
	// Every coder gets the rule, as Atlas cannot know everything a lead points to.
	for _, req := range fake.snapshot() {
		if strings.Contains(req.Prompt, "[Tâche") && !strings.Contains(req.Prompt, "N’écris que dans ton dossier de travail") {
			t.Fatalf("a coder works without the rule:\n%s", req.Prompt)
		}
	}
}

// The last door: a task accepted before Atlas sorted files (or a plan step) fails with
// its reason, and no agent is called.
func TestAcceptedTaskOutsideTheProjectFailsWithoutAnAgent(t *testing.T) {
	isolateGit(t)
	repo := suiteRepo(t)
	l := testLoop(spec("codex", "A"), spec("claude", "B"))
	l.Project, l.Base, l.Objective, l.AutoStart, l.MaxWaiting = repo, "main", "Préparer la vente", false, 1
	l.Tasks = []*Task{
		{ID: "t1", Number: 1, State: TaskApproved, Importance: 5, Title: "Page d’offre absente", Problem: "-", Files: []string{"Suite/Site", "hors dépôt : l’hébergeur"}},
		{ID: "t2", Number: 2, State: TaskLead, Importance: 2, Title: "Autre piste", Problem: "-", Files: []string{"src/app.ts"}},
	}
	l.NextNumber = 3
	data, err := json.Marshal(stateFile{Loops: []*Loop{l}})
	if err != nil {
		t.Fatal(err)
	}
	dir := t.TempDir()
	writeFile(t, filepath.Join(dir, "state.json"), string(data))
	m, err := NewManager(dir, Options{Runner: func(_ context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "[Tâche") {
			t.Error("an agent was sent on a task outside the project")
		}
		return agent.Result{Err: "aucun agent attendu"}
	}})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	c := Caller{Admin: true}
	waitFor(t, "the task to fail with its reason", func() bool {
		v, err := m.Get(l.ID, c)
		return err == nil && v.Tasks[0].State == TaskFailed
	})
	v, _ := m.Get(l.ID, c)
	if task := v.Tasks[0]; !strings.Contains(task.Summary, "Aucun agent lancé") || !strings.Contains(task.Summary, "Suite/Site") || !task.OutsideAll {
		t.Errorf("the failed task does not say why: %+v", task)
	}
	journal, _ := m.Journal(l.ID, c)
	found := false
	for _, d := range journal {
		found = found || d.Kind == "hors dépôt"
	}
	if !found {
		t.Error("the journal does not say why no agent was sent")
	}
	// A retry comes back to the same answer.
	if _, err := m.TaskAction(TaskRequest{LoopID: l.ID, TaskID: "t1", Action: "retry"}, c); err != nil {
		t.Fatal(err)
	}
	waitFor(t, "the retried task to fail again", func() bool {
		v, err := m.Get(l.ID, c)
		return err == nil && v.Tasks[0].State == TaskFailed
	})
}
