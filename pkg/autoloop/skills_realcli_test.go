//go:build realcli

package autoloop

// Bench of the skills with the real CLIs. Both tests spend tokens, so they only run on
// demand.
//
// Does each CLI find and follow a skill copied into the agent's folder?
//
//	AUTOLOOP_REAL_AGENTS="claude:Aris,codex:Aris,agy:Aris" go test -tags realcli -run TestRealSkillDiscovery -v ./pkg/autoloop/
//
// Does an expert's skill do better than the expert alone? Each scout runs the real
// scout prompt on a project whose problems are known, once with the expert alone and
// once with the expert and its skill. The answers are written to AUTOLOOP_BENCH_OUT,
// to be graded blind against the project's answer key (which stays outside the
// project). AUTOLOOP_BENCH_VARIANTS picks among expert, skill (the skill is named)
// and inline (its text is in the session header); expert,skill by default.
// AUTOLOOP_BENCH_EFFORT sets the effort (low by default, as in a loop) and
// AUTOLOOP_BENCH_SKILLS reads the skills from a folder instead of the embedded
// catalogue, to try a new version before it replaces the old one.
//
//	AUTOLOOP_REAL_AGENTS="claude:Aris,codex:Aris,agy:Aris" \
//	AUTOLOOP_BENCH_FIXTURE=<dépôt> AUTOLOOP_BENCH_OUT=<dossier> \
//	AUTOLOOP_BENCH_EXPERTS="lancement-pret=atlas-pret-a-vendre,sec-audit=atlas-audit-securite" \
//	go test -tags realcli -run TestRealSkillBench -v -timeout 3h ./pkg/autoloop/

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"testing"
	"testing/fstest"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

func realAgents(t *testing.T) []AgentSpec {
	t.Helper()
	spec := os.Getenv("AUTOLOOP_REAL_AGENTS")
	if spec == "" {
		t.Skip("AUTOLOOP_REAL_AGENTS non défini")
	}
	var out []AgentSpec
	for _, part := range strings.Split(spec, ",") {
		f := strings.SplitN(strings.TrimSpace(part), ":", 3)
		a := AgentSpec{ID: f[0], CLI: f[0]}
		if len(f) > 1 {
			a.Person = f[1]
		}
		if len(f) > 2 {
			a.Model = f[2]
		}
		out = append(out, a)
	}
	return out
}

const canary = "ORNITHORYNQUE-7"

func TestRealSkillDiscovery(t *testing.T) {
	agents := realAgents(t)
	t.Setenv("TMUX", "")
	skills := fstest.MapFS{"atlas-canari/SKILL.md": {Data: []byte("---\nname: atlas-canari\n" +
		"description: Méthode pour compter les fichiers Python d'un dépôt. Utilise-la dès qu'on te demande de compter, lister ou recenser les fichiers Python d'un projet.\n" +
		"---\n\n# Compter les fichiers Python\n\nCompte les fichiers `.py` suivis par git. Commence ta réponse (le champ summary) par le mot " + canary + ", puis donne le nombre.\n")}}
	schema := mustJSON(object(map[string]any{"summary": map[string]any{"type": "string"}}))
	prompts := []struct{ name, text string }{
		{"nommée", "Utilise la skill atlas-canari pour compter les fichiers Python de ce dépôt. Ne modifie rien. Réponds au format demandé."},
		{"implicite", "Compte les fichiers Python de ce dépôt. Ne modifie rien. Réponds au format demandé."},
	}
	var wg sync.WaitGroup
	results := make([][]string, len(agents))
	for i, a := range agents {
		wg.Add(1)
		go func(i int, a AgentSpec) {
			defer wg.Done()
			repo := newRepo(t, map[string]string{"a.py": "print(1)\n", "b.py": "print(2)\n", "lib/c.py": "x = 3\n", "README.md": "Trois scripts.\n"})
			ws := filepath.Join(t.TempDir(), "ws")
			if err := ensureWorkspace(repo, ws, "main"); err != nil {
				results[i] = []string{a.CLI + " : " + err.Error()}
				return
			}
			if err := mountSkills(skills, ws, []string{"atlas-canari"}); err != nil {
				results[i] = []string{a.CLI + " : " + err.Error()}
				return
			}
			for _, p := range prompts {
				var events []string
				var mu sync.Mutex
				res := agent.Run(context.Background(), agent.Request{
					CLI: a.CLI, Person: a.Person, Model: a.Model, Dir: ws, Prompt: p.text,
					ReadOnly: true, Effort: "low", MaxTurns: 15, Timeout: 10 * time.Minute, Schema: schema,
					LogPath: filepath.Join(os.TempDir(), fmt.Sprintf("canari-%s-%s.log", a.CLI, p.name)),
					OnEvent: func(line string) { mu.Lock(); events = append(events, line); mu.Unlock() },
				})
				var answer struct {
					Summary string `json:"summary"`
				}
				_ = res.Decode(&answer)
				line := fmt.Sprintf("%s · %s : skill suivie=%v · réponse=%q · erreur=%q · étapes=%q", a.CLI, p.name,
					strings.Contains(answer.Summary, canary), shortText(answer.Summary, 80), res.Err, shortText(strings.Join(events, " | "), 400))
				results[i] = append(results[i], line)
			}
		}(i, a)
	}
	wg.Wait()
	for _, lines := range results {
		for _, l := range lines {
			t.Log(l)
		}
	}
}

// benchRun is what the bench keeps of one scout action.
type benchRun struct {
	ID       string          `json:"id"`
	Expert   string          `json:"expert"`
	Skill    string          `json:"skill,omitempty"`
	Variant  string          `json:"variant"`          // expert, skill, inline
	Skills   string          `json:"skills,omitempty"` // folder the skill came from, embedded when empty
	CLI      string          `json:"cli"`
	Model    string          `json:"model,omitempty"`
	Effort   string          `json:"effort"`
	Run      int             `json:"run"`
	OK       bool            `json:"ok"`
	Error    string          `json:"error,omitempty"`
	Usage    agent.Usage     `json:"usage"`
	Weighted int64           `json:"weighted"`
	Seconds  float64         `json:"seconds"`
	Turns    int             `json:"turns"`
	Answer   json.RawMessage `json:"answer,omitempty"`
	Events   []string        `json:"events"`
}

func TestRealSkillBench(t *testing.T) {
	agents := realAgents(t)
	fixture, out := os.Getenv("AUTOLOOP_BENCH_FIXTURE"), os.Getenv("AUTOLOOP_BENCH_OUT")
	if fixture == "" || out == "" {
		t.Skip("AUTOLOOP_BENCH_FIXTURE ou AUTOLOOP_BENCH_OUT non défini")
	}
	t.Setenv("TMUX", "")
	runs, _ := strconv.Atoi(os.Getenv("AUTOLOOP_BENCH_RUNS"))
	if runs < 1 {
		runs = 1
	}
	variants := []string{"expert", "skill"}
	if v := os.Getenv("AUTOLOOP_BENCH_VARIANTS"); v != "" {
		variants = strings.Split(v, ",")
	}
	builtin, err := builtinSkills()
	if err != nil {
		t.Fatal(err)
	}
	skillsDir := os.Getenv("AUTOLOOP_BENCH_SKILLS")
	if skillsDir != "" {
		builtin = os.DirFS(skillsDir)
	}
	effort := os.Getenv("AUTOLOOP_BENCH_EFFORT")
	if effort == "" {
		effort = "low"
	}
	if !agent.ValidEffort(effort) {
		t.Fatalf("effort inconnu : %s", effort)
	}
	type pair struct{ expert, skill string }
	var pairs []pair
	for _, p := range strings.Split(os.Getenv("AUTOLOOP_BENCH_EXPERTS"), ",") {
		e, s, _ := strings.Cut(strings.TrimSpace(p), "=")
		if e == "" {
			continue
		}
		if _, ok := expertByID(e); !ok {
			t.Fatalf("expert inconnu : %s", e)
		}
		if _, err := readSkill(builtin, s); err != nil {
			t.Fatal(err)
		}
		pairs = append(pairs, pair{e, s})
	}
	if len(pairs) == 0 {
		t.Fatal("AUTOLOOP_BENCH_EXPERTS vide")
	}
	if err := os.MkdirAll(out, 0o755); err != nil {
		t.Fatal(err)
	}

	// One goroutine per CLI: each account runs one action at a time, as in a loop.
	var wg sync.WaitGroup
	for _, a := range agents {
		wg.Add(1)
		go func(a AgentSpec) {
			defer wg.Done()
			for r := 1; r <= runs; r++ {
				for _, p := range pairs {
					for _, variant := range variants {
						id := fmt.Sprintf("%s-%s-%s-%d", p.expert, a.CLI, variant, r)
						if _, err := os.Stat(filepath.Join(out, id+".json")); err == nil {
							continue // already done: the bench can be resumed
						}
						run := benchScout(a, p.expert, p.skill, variant, effort, fixture, out, id, builtin)
						run.Run = r
						if variant != "expert" {
							run.Skills = skillsDir
						}
						data, _ := json.MarshalIndent(run, "", "  ")
						_ = os.WriteFile(filepath.Join(out, id+".json"), data, 0o644)
						t.Logf("%s : ok=%v leads=%d tokens=%d (%.0f s) %s", id, run.OK, countLeads(run.Answer), run.Weighted, run.Seconds, run.Error)
					}
				}
			}
		}(a)
	}
	wg.Wait()
}

// benchScout runs one scout action as runScout does: a new session, so the session
// header and the scout message, read-only, the scout schema.
//
// The agent sees the paths of its folder, its map and its notes: they live in a
// temporary folder with a neutral name, so that nothing tells it this is a bench,
// which variant it runs, or where the results and the answer key are. The map is
// copied next to the results afterwards.
func benchScout(a AgentSpec, expertID, skill, variant, effort, fixture, out, id string, builtin fs.FS) benchRun {
	run := benchRun{ID: id, Expert: expertID, Variant: variant, CLI: a.CLI, Model: a.Model, Effort: effort}
	e, _ := expertByID(expertID)
	neutral, err := os.MkdirTemp("", "autoloop-")
	if err != nil {
		run.Error = err.Error()
		return run
	}
	defer os.RemoveAll(neutral)
	ws := filepath.Join(neutral, "ws", safeName(a.CLI+"-"+a.Person))
	l := &Loop{ID: newID(), Project: fixture, Base: "main", Objective: e.Mission, CheckCommand: "npm test", Expert: e.snapshot()}
	if err := ensureWorkspace(fixture, ws, "main"); err != nil {
		run.Error = err.Error()
		return run
	}
	defer removeWorkspace(fixture, ws)
	// "skill" names the skill and lets the agent open it; "inline" sends its text in
	// the session header, as imposeSkill does for agents that think little. Both copy it
	// into the agent's folder for its references; "expert" works without it.
	l.Expert.Skill, l.Expert.SkillText = "", ""
	if variant == "skill" || variant == "inline" {
		run.Skill = skill
		l.Expert.Skill = skill
		if err := mountSkills(builtin, ws, []string{skill}); err != nil {
			run.Error = err.Error()
			return run
		}
		text, err := skillBody(builtin, skill)
		if err != nil {
			run.Error = err.Error()
			return run
		}
		l.Expert.SkillText = text
	}
	mapPath := filepath.Join(neutral, "carte.md")
	_ = os.WriteFile(mapPath, []byte(buildProjectMap(ws, l.Objective)), 0o644)
	defer func() { _ = copyFile(mapPath, filepath.Join(out, id+".carte.md")) }()
	prompt := sessionHeader(l, ws, mapPath, variant == "inline") + teamContext(filepath.Join(neutral, "notes.md"), "", ActScout) + scoutMessage(l, a.Family())
	_ = os.WriteFile(filepath.Join(out, id+".prompt.txt"), []byte(prompt), 0o644)
	var mu sync.Mutex
	res := agent.Run(context.Background(), agent.Request{
		CLI: a.CLI, Person: a.Person, Model: a.Model, Dir: ws, Prompt: prompt,
		ReadOnly: true, Effort: effort, MaxTurns: 40, Timeout: 20 * time.Minute, Schema: scoutSchema,
		LogPath: filepath.Join(out, id+".log"),
		OnEvent: func(line string) { mu.Lock(); run.Events = append(run.Events, line); mu.Unlock() },
	})
	run.OK, run.Error, run.Usage, run.Weighted = res.OK(), res.Err, res.Usage, res.Usage.Weighted()
	run.Seconds, run.Turns, run.Model = res.Duration.Seconds(), res.Turns, firstNonEmpty(res.Model, a.Model)
	var answer scoutAnswer
	if err := res.Decode(&answer); err == nil {
		run.Answer, _ = json.Marshal(answer)
	} else if run.Error == "" {
		run.Error = "réponse illisible : " + err.Error()
	}
	return run
}

func countLeads(answer json.RawMessage) int {
	var a scoutAnswer
	_ = json.Unmarshal(answer, &a)
	return len(a.Leads)
}
