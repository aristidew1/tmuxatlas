package autoloop

import (
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

func TestBuiltinSkillsAreValid(t *testing.T) {
	fsys, err := builtinSkills()
	if err != nil {
		t.Fatal(err)
	}
	entries, err := fs.ReadDir(fsys, ".")
	if err != nil {
		t.Fatal(err)
	}
	if len(entries) == 0 {
		t.Fatal("aucune skill embarquée")
	}
	for _, e := range entries {
		t.Run(e.Name(), func(t *testing.T) {
			if !e.IsDir() {
				t.Fatalf("%s n’est pas un dossier de skill", e.Name())
			}
			if _, err := readSkill(fsys, e.Name()); err != nil {
				t.Fatal(err)
			}
			// Every reference SKILL.md points to must exist, and every reference
			// must be pointed to: an agent only opens what SKILL.md names.
			body, _ := fs.ReadFile(fsys, e.Name()+"/SKILL.md")
			refs, _ := fs.Glob(fsys, e.Name()+"/references/*.md")
			for _, ref := range refs {
				rel := strings.TrimPrefix(ref, e.Name()+"/")
				if !strings.Contains(string(body), rel) {
					t.Errorf("%s n’est cité nulle part dans SKILL.md", rel)
				}
			}
			for _, word := range strings.Fields(string(body)) {
				word = strings.Trim(word, "`.,;:()«» ")
				if strings.HasPrefix(word, "references/") {
					if _, err := fs.Stat(fsys, e.Name()+"/"+word); err != nil {
						t.Errorf("SKILL.md cite %s, qui n’existe pas", word)
					}
				}
			}
		})
	}
}

func TestReadSkillRejectsBadSkills(t *testing.T) {
	fsys := fstest.MapFS{
		"atlas-ok/SKILL.md":          {Data: []byte("---\nname: atlas-ok\ndescription: Fait une chose.\n---\nCorps\n")},
		"atlas-autre/SKILL.md":       {Data: []byte("---\nname: atlas-ok\ndescription: x\n---\n")},
		"atlas-vide/SKILL.md":        {Data: []byte("---\nname: atlas-vide\n---\n")},
		"atlas-ouvert/SKILL.md":      {Data: []byte("---\nname: atlas-ouvert\ndescription: x\n")},
		"sans-prefixe/SKILL.md":      {Data: []byte("---\nname: sans-prefixe\ndescription: x\n---\n")},
		"atlas-sans-entete/x.txt":    {Data: []byte("x")},
		"atlas-deux-points/SKILL.md": {Data: []byte("---\nname: atlas-deux-points\ndescription: Juge le premier usage : inscription, écran vide.\n---\n")},
		"atlas-guillemets/SKILL.md":  {Data: []byte("---\nname: atlas-guillemets\ndescription: \"Juge le premier usage : inscription, écran vide.\"\n---\n")},
	}
	if s, err := readSkill(fsys, "atlas-ok"); err != nil || s.Description != "Fait une chose." {
		t.Fatalf("atlas-ok : %+v %v", s, err)
	}
	if s, err := readSkill(fsys, "atlas-guillemets"); err != nil || s.Description != "Juge le premier usage : inscription, écran vide." {
		t.Fatalf("atlas-guillemets : %+v %v", s, err)
	}
	for _, name := range []string{"atlas-autre", "atlas-vide", "atlas-ouvert", "sans-prefixe", "atlas-sans-entete", "atlas-absente", "Atlas-Maj", "atlas-deux-points"} {
		if _, err := readSkill(fsys, name); err == nil {
			t.Errorf("%s devrait être refusée", name)
		}
	}
}

func TestMountSkillsStaysOutOfGit(t *testing.T) {
	repo := newRepo(t, map[string]string{"a.txt": "a\n"})
	ws := filepath.Join(t.TempDir(), "ws")
	if err := ensureWorkspace(repo, ws, "main"); err != nil {
		t.Fatal(err)
	}
	fsys := fstest.MapFS{
		"atlas-test/SKILL.md":          {Data: []byte("---\nname: atlas-test\ndescription: Une skill de test.\n---\nCorps\n")},
		"atlas-test/references/ref.md": {Data: []byte("Référence\n")},
	}
	for i := 0; i < 2; i++ { // mounting twice adds the exclude patterns once
		if err := mountSkills(fsys, ws, []string{"atlas-test"}); err != nil {
			t.Fatal(err)
		}
	}
	for _, dir := range skillDirs {
		if got := readFile(t, filepath.Join(ws, dir, "atlas-test", "references", "ref.md")); got != "Référence\n" {
			t.Fatalf("%s : %q", dir, got)
		}
	}
	if out := mustGit(t, ws, "status", "--porcelain"); out != "" {
		t.Fatalf("les skills apparaissent dans git : %q", out)
	}
	exclude := readFile(t, filepath.Join(repo, ".git", "info", "exclude"))
	if strings.Count(exclude, "/.claude/skills/atlas-*/") != 1 || strings.Count(exclude, "/.agents/skills/atlas-*/") != 1 {
		t.Fatalf("motifs d’exclusion : %q", exclude)
	}

	// What Atlas does around an action keeps the skills and commits none of them.
	if err := cleanTo(ws, "main"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(ws, ".claude", "skills", "atlas-test", "SKILL.md")); err != nil {
		t.Fatalf("git clean a effacé la skill : %v", err)
	}
	if err := checkoutTask(ws, "autoloop/t1", "main"); err != nil {
		t.Fatal(err)
	}
	writeFile(t, filepath.Join(ws, "b.txt"), "b\n")
	if ok, err := commitAll(ws, "tâche"); err != nil || !ok {
		t.Fatalf("commit : %v %v", ok, err)
	}
	if files := mustGit(t, ws, "show", "--name-only", "--format=", "HEAD"); files != "b.txt" {
		t.Fatalf("le commit contient : %q", files)
	}

	// A skill the project tracks under the same name is left alone.
	writeFile(t, filepath.Join(repo, ".agents", "skills", "atlas-test", "SKILL.md"), "à moi\n")
	mustGit(t, repo, "add", "-f", ".agents")
	mustGit(t, repo, "commit", "-q", "-m", "skill du projet")
	if err := cleanTo(ws, "main"); err != nil {
		t.Fatal(err)
	}
	if err := mountSkills(fsys, ws, []string{"atlas-test"}); err == nil {
		t.Fatal("une skill suivie par le projet ne doit pas être écrasée")
	}
}

func TestExpertHeaderNamesTheSkill(t *testing.T) {
	l := &Loop{Objective: "Vendre", Expert: &LoopExpert{Name: "Prêt à vendre ?", Domain: "Mise en ligne", Mission: "Faire le bilan."}}
	if strings.Contains(expertHeader(l, true), "skill") {
		t.Fatal("un expert sans skill ne doit pas en parler")
	}
	l.Expert.Skill = "atlas-pret-a-vendre"
	if h := expertHeader(l, false); !strings.Contains(h, "« atlas-pret-a-vendre »") || !strings.Contains(h, ".claude/skills/atlas-pret-a-vendre/SKILL.md") {
		t.Fatalf("en-tête : %q", h)
	}
	// Without its frozen text (a loop made before), the skill is only named.
	if h := expertHeader(l, true); strings.Contains(h, "<savoir>") || !strings.Contains(h, "« atlas-pret-a-vendre »") {
		t.Fatalf("en-tête : %q", h)
	}
}

func TestImposeSkill(t *testing.T) {
	for _, tc := range []struct {
		spec AgentSpec
		want bool
	}{
		{AgentSpec{CLI: "claude"}, true},
		{AgentSpec{CLI: "claude", Effort: "low"}, true},
		{AgentSpec{CLI: "codex", Effort: "medium"}, true},
		{AgentSpec{CLI: "claude", Effort: "high"}, false},
		{AgentSpec{CLI: "codex", Effort: "xhigh"}, false},
		{AgentSpec{CLI: "claude", Effort: "max"}, false},
		{AgentSpec{CLI: "claude", Model: "claude-fable-5-2"}, false},
		{AgentSpec{CLI: "claude", Model: "claude-opus-5-5", Effort: "low"}, true},
	} {
		if got := imposeSkill(tc.spec); got != tc.want {
			t.Errorf("imposeSkill(%+v) = %v, want %v", tc.spec, got, tc.want)
		}
	}
}

func TestCatalogueSkills(t *testing.T) {
	want := map[string]string{"sec-audit": "atlas-audit-securite", "ux-premier-usage": "atlas-premier-usage", "lancement-pret": "atlas-pret-a-vendre"}
	for id, skill := range want {
		e, ok := expertByID(id)
		if !ok || e.Skill != skill {
			t.Fatalf("%s : skill %q, want %q", id, e.Skill, skill)
		}
		le := e.snapshot()
		if le.Skill != skill || !strings.HasPrefix(le.SkillText, "# ") {
			t.Fatalf("%s : instantané %q, texte %q", id, le.Skill, shortText(le.SkillText, 40))
		}
	}
	if _, err := parseExperts([]byte(strings.Replace(string(expertsJSON), `"skill": "atlas-audit-securite"`, `"skill": "atlas-absente"`, 1))); err == nil {
		t.Fatal("un expert dont la skill n’existe pas doit être refusé")
	}
}

func TestSkillBodyAndInlineHeader(t *testing.T) {
	fsys := fstest.MapFS{"atlas-x/SKILL.md": {Data: []byte("---\nname: atlas-x\ndescription: d\n---\n\n# Méthode\n\nFais ceci.\n")}}
	body, err := skillBody(fsys, "atlas-x")
	if err != nil || body != "# Méthode\n\nFais ceci." {
		t.Fatalf("corps : %q %v", body, err)
	}
	l := &Loop{Objective: "o", Expert: &LoopExpert{Name: "X", Domain: "D", Skill: "atlas-x", SkillText: body}}
	h := expertHeader(l, true)
	if !strings.Contains(h, "<savoir>\n# Méthode\n\nFais ceci.\n</savoir>") || strings.Contains(h, "Ouvre-la") {
		t.Fatalf("en-tête : %q", h)
	}
	if h := expertHeader(l, false); strings.Contains(h, "Fais ceci") || !strings.Contains(h, "Ouvre-la si elle peut t'aider") {
		t.Fatalf("en-tête sans la skill imposée : %q", h)
	}
}

func TestLoopFreezesAndMountsTheExpertSkill(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	fake := &fakeAgents{}
	m, _ := newTestManager(t, fake.run)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Expert: "sec-audit", Start: true, Parallel: 2, Agents: []AgentInput{
		{CLI: "claude", Person: "A", Effort: "high"},
		{CLI: "codex", Person: "B"},
	}}, c)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Stop(v.ID, c)
	if v.Expert == nil || v.Expert.Skill != "atlas-audit-securite" || v.Expert.SkillText != "" {
		t.Fatalf("la vue de la boucle nomme la skill sans son texte : %+v", v.Expert)
	}
	frozen := filepath.Join(m.loopDir(v.ID), "skills", "atlas-audit-securite", "SKILL.md")
	if _, err := os.Stat(frozen); err != nil {
		t.Fatalf("skill non gelée avec la boucle : %v", err)
	}
	if st, err := os.Stat(m.loopDir(v.ID)); err != nil || st.Mode().Perm() != 0o700 {
		t.Fatalf("dossier de la boucle : %v %v", st.Mode(), err)
	}
	scout := func(cli string) (agent.Request, bool) {
		for _, req := range fake.snapshot() {
			if req.CLI == cli && strings.Contains(req.Prompt, "[Recherche de pistes") {
				return req, true
			}
		}
		return agent.Request{}, false
	}
	waitFor(t, "a search by each agent", func() bool {
		_, claude := scout(agent.Claude)
		_, codex := scout(agent.Codex)
		return claude && codex
	})
	// Codex searches at the low default: the skill is in its header. Claude is set to
	// high effort: the header only names the skill.
	codex, _ := scout(agent.Codex)
	if !strings.Contains(codex.Prompt, "<savoir>") {
		t.Errorf("la skill n’est pas dans l’en-tête de Codex :\n%s", shortText(codex.Prompt, 400))
	}
	claude, _ := scout(agent.Claude)
	if strings.Contains(claude.Prompt, "<savoir>") || !strings.Contains(claude.Prompt, "Ouvre-la si elle peut t'aider") {
		t.Errorf("Claude en effort élevé ne doit recevoir que le nom de la skill :\n%s", shortText(claude.Prompt, 400))
	}
	for _, req := range []agent.Request{codex, claude} {
		for _, dir := range skillDirs {
			if _, err := os.Stat(filepath.Join(req.Dir, dir, "atlas-audit-securite", "SKILL.md")); err != nil {
				t.Errorf("%s : skill absente du dossier de l’agent : %v", req.CLI, err)
			}
		}
		if out := mustGit(t, req.Dir, "status", "--porcelain"); out != "" {
			t.Errorf("%s : la skill apparaît dans git : %q", req.CLI, out)
		}
	}
	waitFor(t, "both searches in the ledger", func() bool {
		data, _ := os.ReadFile(filepath.Join(m.loopDir(v.ID), "ledger.jsonl"))
		return strings.Contains(string(data), `"skill":"header"`) && strings.Contains(string(data), `"skill":"folder"`)
	})
}

// A loop keeps the skill it was created with: a later catalogue does not change it.
// Without its copy (folder lost), it falls back to the catalogue.
func TestLoopSkillsPrefersTheFrozenCopy(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	m, _ := newTestManager(t, (&fakeAgents{}).run)
	v, err := m.Create(CreateRequest{Project: repo, Expert: "sec-audit", Agents: []AgentInput{{CLI: "claude", Person: "A"}}}, Caller{Admin: true})
	if err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	l := cloneLoop(m.loops[v.ID])
	m.mu.Unlock()
	const ref = "atlas-audit-securite/references/piles.md"
	writeFile(t, filepath.Join(m.loopDir(v.ID), "skills", ref), "version gelée avec la boucle\n")
	if data, err := fs.ReadFile(m.loopSkills(l), ref); err != nil || string(data) != "version gelée avec la boucle\n" {
		t.Fatalf("la boucle ne lit pas sa copie : %q %v", data, err)
	}
	if err := os.RemoveAll(filepath.Join(m.loopDir(v.ID), "skills")); err != nil {
		t.Fatal(err)
	}
	builtin, _ := builtinSkills()
	want, _ := fs.ReadFile(builtin, ref)
	if data, err := fs.ReadFile(m.loopSkills(l), ref); err != nil || string(data) != string(want) || len(want) == 0 {
		t.Fatalf("sans copie, la boucle doit lire le catalogue : %d octets, %v", len(data), err)
	}
}

// A project that tracks a skill of the same name keeps it: the agent works without the
// copy, still has the skill's text in its header, and the activity says why.
func TestSkillNotMountedIsReportedAndTheAgentStillWorks(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n", ".agents/skills/atlas-audit-securite/SKILL.md": "la skill du projet\n"})
	fake := &fakeAgents{}
	m, _ := newTestManager(t, fake.run)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Expert: "sec-audit", Start: true, Agents: []AgentInput{{CLI: "codex", Person: "B"}}}, c)
	if err != nil {
		t.Fatal(err)
	}
	defer m.Stop(v.ID, c)
	var scout agent.Request
	waitFor(t, "a search", func() bool {
		for _, req := range fake.snapshot() {
			if strings.Contains(req.Prompt, "[Recherche de pistes") {
				scout = req
				return true
			}
		}
		return false
	})
	if !strings.Contains(scout.Prompt, "<savoir>") {
		t.Errorf("la skill doit rester dans l’en-tête")
	}
	if got := readFile(t, filepath.Join(scout.Dir, ".agents", "skills", "atlas-audit-securite", "SKILL.md")); got != "la skill du projet\n" {
		t.Errorf("la skill du projet a été écrasée : %q", got)
	}
	waitFor(t, "the activity note", func() bool {
		data, _ := os.ReadFile(m.journalPath(v.ID))
		return strings.Contains(string(data), "non copiée")
	})
}
