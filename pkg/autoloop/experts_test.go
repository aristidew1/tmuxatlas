package autoloop

import (
	"errors"
	"strings"
	"testing"
	"time"
)

func TestExpertCatalogIsValid(t *testing.T) {
	if expertCatalogErr != nil {
		t.Fatal(expertCatalogErr)
	}
	cat := Experts()
	if len(cat.Domains) == 0 || len(cat.Experts) == 0 {
		t.Fatalf("empty catalogue: %d domains, %d experts", len(cat.Domains), len(cat.Experts))
	}
	perDomain := map[string]int{}
	groups := map[string]int{}
	keywords := map[string]string{}
	for _, e := range cat.Experts {
		perDomain[e.Domain]++
		if len(e.Keywords) == 0 {
			t.Errorf("%s: no keyword, the free sentence can never suggest it", e.ID)
		}
		for _, k := range e.Keywords {
			// Keywords are matched on lower-case text without accents.
			if k != strings.ToLower(k) || strings.ContainsAny(k, "éèêàâîôûùçï’") || strings.TrimSpace(k) != k || len(k) < 3 {
				t.Errorf("%s: keyword %q must be lower case, without accent, at least 3 characters", e.ID, k)
			}
			if other, dup := keywords[k]; dup {
				t.Errorf("keyword %q is on both %s and %s", k, other, e.ID)
			}
			keywords[k] = e.ID
		}
		if len(e.Review) == 0 {
			t.Errorf("%s: no review requirement", e.ID)
		}
		if e.MaxFiles <= 0 {
			t.Errorf("%s: no bound on the number of files", e.ID)
		}
		if e.NeedsGoal && e.Mode != ModeBuild {
			t.Errorf("%s: only a build expert may need the user's description", e.ID)
		}
		for _, text := range append(append([]string{e.Name, e.Short, e.Mission, e.Rule, e.Scale, e.Human}, e.Scouts...), e.Review...) {
			if strings.ContainsAny(text, "\n\r") || strings.Contains(text, "'") {
				t.Errorf("%s: %q must be one line and use the typographic apostrophe", e.ID, text)
			}
		}
	}
	for _, d := range cat.Domains {
		if perDomain[d.ID] == 0 {
			t.Errorf("domain %s has no expert", d.ID)
		}
		groups[d.Group] += perDomain[d.ID]
	}
	if groups[GroupCode] == 0 || groups[GroupSell] == 0 {
		t.Errorf("experts per group = %v, want both the code and the selling side", groups)
	}
	// Experts that are not about bugs must not start work alone, and must say how to
	// rank a lead, because the default scale only speaks of crashes and data loss.
	for _, e := range cat.Experts {
		var group string
		for _, d := range cat.Domains {
			if d.ID == e.Domain {
				group = d.Group
			}
		}
		if group == GroupSell && (e.AutoStart || e.Scale == "") {
			t.Errorf("%s: a selling-side expert needs its own scale and no automatic go-ahead (auto %v, scale %q)", e.ID, e.AutoStart, e.Scale)
		}
	}
}

func TestParseExpertsRejectsBrokenCatalogues(t *testing.T) {
	domain := `{"id":"d","name":"D","group":"code","hint":"h","max_files":3}`
	expert := func(extra string) string {
		return `{"id":"e","domain":"d","name":"E","short":"s","mission":"m","scouts":["x"],"keywords":["abc"]` + extra + `}`
	}
	for name, data := range map[string]string{
		"unknown field":    `{"domains":[` + domain + `],"experts":[` + expert(`,"oops":1`) + `]}`,
		"unknown domain":   `{"domains":[],"experts":[` + expert("") + `]}`,
		"duplicate id":     `{"domains":[` + domain + `],"experts":[` + expert("") + `,` + expert("") + `]}`,
		"unknown mode":     `{"domains":[` + domain + `],"experts":[` + expert(`,"mode":"nope"`) + `]}`,
		"bad group":        `{"domains":[{"id":"d","name":"D","group":"x","hint":"h"}],"experts":[]}`,
		"no scouts":        `{"domains":[` + domain + `],"experts":[{"id":"e","domain":"d","name":"E","short":"s","mission":"m"}]}`,
		"bad forbidden":    `{"domains":[` + domain + `],"experts":[` + expert(`,"forbidden":["a\nb"]`) + `]}`,
		"too many waiting": `{"domains":[` + domain + `],"experts":[` + expert(`,"max_waiting":99`) + `]}`,
	} {
		if _, err := parseExperts([]byte(data)); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	cat, err := parseExperts([]byte(`{"domains":[{"id":"d","name":"D","group":"vendre","hint":"h","review":["r1"],"rule":"R1.","max_files":3,"auto_start":false}],"experts":[` + expert(`,"review":["r2"],"rule":"R2.","max_files":5`) + `]}`))
	if err != nil {
		t.Fatal(err)
	}
	e := cat.Experts[0]
	if e.AutoStart || e.MaxFiles != 5 || e.Rule != "R1. R2." || strings.Join(e.Review, "|") != "r1|r2" || e.Mode != ModeFix {
		t.Errorf("domain defaults not applied: %+v", e)
	}
}

func TestCreateWithExpert(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	m, _ := newTestManager(t, (&fakeAgents{}).run)
	c := Caller{Admin: true}
	agents := []AgentInput{{CLI: "claude", Person: "A"}, {CLI: "codex", Person: "B"}}

	// An expert alone is enough: it gives the objective, the name and the rules.
	v, err := m.Create(CreateRequest{Project: repo, Expert: "mkt-accueil", Agents: agents}, c)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := expertByID("mkt-accueil")
	if v.Expert == nil || v.Expert.ID != "mkt-accueil" || v.Expert.Domain != "Marketing" {
		t.Fatalf("expert = %+v", v.Expert)
	}
	if v.Objective != want.Mission || v.Name != want.Name || v.Mode != ModeFix {
		t.Errorf("objective %q, name %q, mode %q", v.Objective, v.Name, v.Mode)
	}
	if v.AutoStart || v.MaxFiles != want.MaxFiles || v.MaxWaiting != 3 {
		t.Errorf("auto %v, max files %d, max waiting %d; want false, %d, 3", v.AutoStart, v.MaxFiles, v.MaxWaiting, want.MaxFiles)
	}

	// What the request sets wins over the expert.
	auto := true
	v, err = m.Create(CreateRequest{
		Project: repo, Expert: "lancement-pret", Objective: "Je veux vendre le mois prochain.", Agents: agents,
		AutoStart: &auto, MaxWaiting: 5, Forbidden: []string{"migrations/**"},
	}, c)
	if err != nil {
		t.Fatal(err)
	}
	if !v.AutoStart || v.MaxWaiting != 5 || v.MaxFiles != 0 || len(v.Forbidden) != 1 || v.Objective != "Je veux vendre le mois prochain." {
		t.Errorf("request did not win: auto %v, waiting %d, max files %d, forbidden %v, objective %q", v.AutoStart, v.MaxWaiting, v.MaxFiles, v.Forbidden, v.Objective)
	}
	// Left unset, the review of what is missing may hold more leads than a usual loop.
	v, err = m.Create(CreateRequest{Project: repo, Expert: "lancement-pret", Agents: agents}, c)
	if err != nil {
		t.Fatal(err)
	}
	if v.MaxWaiting != 12 {
		t.Errorf("max waiting = %d, want the expert's 12", v.MaxWaiting)
	}

	// An expert may allow test edits and choose the type of loop.
	v, err = m.Create(CreateRequest{Project: repo, Expert: "test-instables", Agents: agents}, c)
	if err != nil || !v.AllowTestEdits {
		t.Errorf("test-instables: allow test edits = %v, err %v", v != nil && v.AllowTestEdits, err)
	}
	v, err = m.Create(CreateRequest{Project: repo, Expert: "code-batisseur", Objective: "Ajouter un export CSV.", Agents: agents}, c)
	if err != nil || v.Mode != ModeBuild || v.PlanStatus != PlanDrafting {
		t.Fatalf("builder: %+v, err %v", v, err)
	}

	for name, req := range map[string]CreateRequest{
		"unknown expert":         {Project: repo, Expert: "nope", Objective: "o", Agents: agents},
		"builder without a goal": {Project: repo, Expert: "code-batisseur", Agents: agents},
		"no expert, no goal":     {Project: repo, Agents: agents},
	} {
		if _, err := m.Create(req, c); !errors.Is(err, ErrInvalid) {
			t.Errorf("%s: err = %v, want ErrInvalid", name, err)
		}
	}
}

func TestExpertTextInPrompts(t *testing.T) {
	plain := &Loop{Project: "/p/app", Base: "main", Objective: "Corriger des bugs"}
	task := &Task{Number: 1, Kind: "bug", Title: "T", Problem: "P", Summary: "S", Branch: "b"}

	// Without an expert, nothing is added to any prompt.
	for name, got := range map[string]string{
		"header": expertHeader(plain, true), "scout": expertScout(plain), "scale": expertScale(plain),
		"fix": expertFix(plain), "review": expertReview(plain),
	} {
		if got != "" {
			t.Errorf("%s without an expert = %q, want nothing", name, got)
		}
	}
	base := sessionHeader(plain, "/ws", "/map", true) + scoutMessage(plain, "anthropic") + fixMessage(plain, task) + reviewMessage(plain, task, "openai", "stat", "diff", false)
	for _, word := range []string{"expert", "Expert"} {
		if strings.Contains(base, word) {
			t.Errorf("prompts of a loop without an expert mention %q", word)
		}
	}

	e, ok := expertByID("mkt-accueil")
	if !ok {
		t.Fatal("mkt-accueil is missing from the catalogue")
	}
	l := &Loop{Project: "/p/app", Base: "main", Objective: e.Mission, Expert: e.snapshot()}

	header := sessionHeader(l, "/ws", "/map", true)
	if !strings.Contains(header, "Tu agis en expert « Page d’accueil » (Marketing).") || !strings.Contains(header, "N’invente ni chiffre") {
		t.Errorf("header lacks the expert's role or rule:\n%s", header)
	}
	// The mission is the objective here: it is not repeated.
	if strings.Count(header, e.Mission) != 1 {
		t.Errorf("mission printed %d times in the header, want once:\n%s", strings.Count(header, e.Mission), header)
	}
	// The read session is shared by scouts and reviewers: what only one of them needs
	// stays out of the header.
	if strings.Contains(header, e.Scouts[0]) || strings.Contains(header, e.Review[0]) {
		t.Errorf("header carries role-specific text:\n%s", header)
	}
	l.Objective = "Refaire le haut de la page."
	if h := sessionHeader(l, "/ws", "/map", true); !strings.Contains(h, "Mission de cet expert : "+e.Mission) {
		t.Errorf("with the user's own objective, the header must give the mission:\n%s", h)
	}

	scout := scoutMessage(l, "anthropic")
	for _, want := range []string{"la liste n’est pas complète : ce que tu vois d’autre compte aussi) :\n- " + e.Scouts[0], importanceScale, e.Scale} {
		if !strings.Contains(scout, want) {
			t.Errorf("scout message lacks %q:\n%s", want, scout)
		}
	}
	if strings.Contains(scout, e.Review[0]) {
		t.Errorf("scout message carries the review requirements:\n%s", scout)
	}
	// The coder gets the rule again: it may not survive a compacted session.
	if fix := fixMessage(l, task); !strings.Contains(fix, "Le relecteur exigera en plus") || !strings.Contains(fix, e.Review[0]) || !strings.Contains(fix, "Règle de l’expert « Page d’accueil » : "+e.Rule) {
		t.Errorf("fix message lacks the rule or the review requirements:\n%s", fix)
	}
	if review := reviewMessage(l, task, "openai", "stat", "diff", false); !strings.Contains(review, "Exigences de l’expert « Page d’accueil »") || !strings.Contains(review, e.Review[1]) {
		t.Errorf("review message lacks the expert's requirements:\n%s", review)
	}
}

func TestExpertStatsPerCaller(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	m, _ := newTestManager(t, (&fakeAgents{}).run)
	alice, bob := Caller{ID: "alice", Name: "Alice"}, Caller{ID: "bob", Name: "Bob"}
	agents := []AgentInput{{CLI: "claude", Person: "A"}}

	with, err := m.Create(CreateRequest{Project: repo, Expert: "sec-acces", Agents: agents}, alice)
	if err != nil {
		t.Fatal(err)
	}
	without, err := m.Create(CreateRequest{Project: repo, Objective: "Corriger des bugs", Agents: agents}, alice)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := m.Create(CreateRequest{Project: repo, Expert: "sec-acces", Agents: agents}, bob); err != nil {
		t.Fatal(err)
	}
	m.mu.Lock()
	m.loops[with.ID].Tasks = []*Task{
		// Merged, approved at once, checked by Atlas.
		{ID: "a", State: TaskMerged, FoundBy: "anthropic", Verdict: VerdictVerified, Reviews: []Review{{Approve: true, Round: 1}}},
		{ID: "b", State: TaskRejected, FoundBy: "openai"},
		{ID: "c", State: TaskDropped, FoundBy: "openai"}, {ID: "d", State: TaskLead, FoundBy: "openai"},
		{ID: "e", State: TaskMerged, FoundBy: SourceAtlas, Reviews: []Review{{Approve: true, Round: 1}}},
		// Merged by the user although the reviewer refused it twice, with no check.
		{ID: "g", State: TaskMerged, FoundBy: "openai", Verdict: VerdictUnchecked, Version: 2, Reviews: []Review{{Round: 1}, {Round: 2}}},
	}
	m.loops[without.ID].Tasks = []*Task{{ID: "f", State: TaskFailed, FoundBy: "anthropic"}}
	m.mu.Unlock()

	view := m.ExpertsFor(alice)
	if len(view.Experts) != len(Experts().Experts) || len(view.Domains) != len(Experts().Domains) {
		t.Fatalf("catalogue not returned: %d experts, %d domains", len(view.Experts), len(view.Domains))
	}
	want := []ExpertStat{
		{Expert: "", Loops: 1, Leads: 1, Failed: 1},
		// Two merged out of two: the merge rate hides the refused task, the review does not.
		{Expert: "sec-acces", Loops: 1, Leads: 5, Merged: 2, Rejected: 1, Failed: 1, Reviewed: 2, FirstPass: 1, Verified: 1},
	}
	if len(view.Stats) != len(want) {
		t.Fatalf("stats = %+v", view.Stats)
	}
	for i := range want {
		if view.Stats[i] != want[i] {
			t.Errorf("stats[%d] = %+v, want %+v", i, view.Stats[i], want[i])
		}
	}
	// Bob only sees his own loop, which has no task yet.
	if got := m.ExpertsFor(bob).Stats; len(got) != 1 || got[0] != (ExpertStat{Expert: "sec-acces", Loops: 1}) {
		t.Errorf("bob's stats = %+v", got)
	}
}

// The expert chosen at creation must reach the agents of a running loop, and survive
// a restart of the server.
func TestExpertReachesTheAgentsAndSurvivesARestart(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	fake := &fakeAgents{}
	dir := t.TempDir()
	m, err := NewManager(dir, Options{Runner: fake.run, Tick: 20 * time.Millisecond, CheckTimeout: 20 * time.Second})
	if err != nil {
		t.Fatal(err)
	}
	stopped := false
	t.Cleanup(func() {
		if !stopped {
			m.Shutdown()
		}
	})
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{
		Project: repo, Expert: "lancement-pret",
		Agents: []AgentInput{{CLI: "claude", Person: "A"}, {CLI: "codex", Person: "B"}}, Start: true,
	}, c)
	if err != nil {
		t.Fatal(err)
	}
	want, _ := expertByID("lancement-pret")
	var scout string
	waitFor(t, "a scout to be called", func() bool {
		for _, req := range fake.snapshot() {
			if strings.Contains(req.Prompt, "[Recherche de pistes") {
				scout = req.Prompt
				return true
			}
		}
		return false
	})
	for _, part := range []string{
		"Tu agis en expert « Prêt à vendre ? » (Mise en ligne).", "Règle de cet expert : " + want.Rule,
		"la liste n’est pas complète : ce que tu vois d’autre compte aussi) :\n- " + want.Scouts[0], want.Scale,
	} {
		if !strings.Contains(scout, part) {
			t.Errorf("the scout's prompt lacks %q:\n%s", part, scout)
		}
	}
	if !strings.Contains(want.Rule, "juridique") || !strings.Contains(want.Rule, "prix") || want.Human == "" {
		t.Errorf("the review of what is missing touches legal pages and prices: its rule and its note to the user must say so (%q, %q)", want.Rule, want.Human)
	}

	m.Shutdown()
	stopped = true
	again, err := NewManager(dir, Options{Runner: fake.run, Tick: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(again.Shutdown)
	got, err := again.Get(v.ID, c)
	if err != nil || got.Expert == nil || got.Expert.ID != "lancement-pret" || got.Expert.Rule != want.Rule || len(got.Expert.Scouts) != len(want.Scouts) {
		t.Fatalf("after a restart: expert = %+v, err %v", got, err)
	}
}
