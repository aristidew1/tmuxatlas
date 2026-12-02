package autoloop

import (
	_ "embed"
	"encoding/json"
	"fmt"
	"sort"
	"strings"
)

// Experts are ready-made settings for a loop: a mission, what the scouts look for
// first, what the reviewer demands, and the rules Atlas checks on the diff. A domain
// holds what its experts share, so that an expert only states what is its own.
//
// The catalogue is a data file: adding an expert is adding an entry to experts.json.
// Every expert must point at things an agent can verify in the repository, because
// scouts only report problems they checked in the code.

//go:embed experts.json
var expertsJSON []byte

const (
	// GroupCode gathers the experts about the code itself.
	GroupCode = "code"
	// GroupSell gathers the experts that make the product sellable.
	GroupSell = "vendre"
)

// ExpertDomain groups experts.
type ExpertDomain struct {
	ID    string `json:"id"`
	Name  string `json:"name"`
	Group string `json:"group"`
	Hint  string `json:"hint"`
}

// Expert is a catalogue entry, with the defaults of its domain already applied.
type Expert struct {
	ID      string `json:"id"`
	Domain  string `json:"domain"`
	Name    string `json:"name"`
	Short   string `json:"short"`
	Mission string `json:"mission"`
	// Scouts are what the scouts look for first.
	Scouts []string `json:"scouts"`
	// Review is what the reviewer demands on top of the usual review.
	Review []string `json:"review"`
	// Rule is a rule every agent of the loop follows.
	Rule string `json:"rule,omitempty"`
	// Scale explains the importance scale for experts that are not about bugs.
	Scale string `json:"scale,omitempty"`
	Mode  string `json:"mode"`
	// NeedsGoal marks an expert that cannot work without the user's own description.
	NeedsGoal      bool     `json:"needs_goal,omitempty"`
	Forbidden      []string `json:"forbidden"`
	MaxFiles       int      `json:"max_files,omitempty"`
	AutoStart      bool     `json:"auto_start"`
	AllowTestEdits bool     `json:"allow_test_edits,omitempty"`
	MaxWaiting     int      `json:"max_waiting,omitempty"`
	// Human says what stays in the user's hands.
	Human    string   `json:"human,omitempty"`
	Keywords []string `json:"keywords"`
	// Skill names the skill of the embedded catalogue (skills/) that holds the
	// expert's know-how: context and criteria, see docs/skills-charte.md.
	Skill string `json:"skill,omitempty"`
}

// LoopExpert is what a loop keeps of its expert: the text sent to the agents, frozen
// when the loop is created so that a later change of the catalogue does not change a
// running loop (nor its prompt cache).
type LoopExpert struct {
	ID      string   `json:"id"`
	Name    string   `json:"name"`
	Domain  string   `json:"domain"`
	Mission string   `json:"mission"`
	Scouts  []string `json:"scouts,omitempty"`
	Review  []string `json:"review,omitempty"`
	Rule    string   `json:"rule,omitempty"`
	Scale   string   `json:"scale,omitempty"`
	// Skill names the expert's skill, and SkillText is its SKILL.md without the
	// header, both frozen when the loop is created (the skill's files are copied into
	// the loop's folder). Atlas sends the text in the session header of the agents
	// that think little, and only names the skill for the others (see imposeSkill).
	Skill     string `json:"skill,omitempty"`
	SkillText string `json:"skill_text,omitempty"`
}

type rawExpertFile struct {
	Domains []struct {
		ExpertDomain
		Review    []string `json:"review"`
		Rule      string   `json:"rule"`
		Scale     string   `json:"scale"`
		Human     string   `json:"human"`
		Forbidden []string `json:"forbidden"`
		MaxFiles  int      `json:"max_files"`
		AutoStart *bool    `json:"auto_start"`
	} `json:"domains"`
	Experts []struct {
		ID             string   `json:"id"`
		Domain         string   `json:"domain"`
		Name           string   `json:"name"`
		Short          string   `json:"short"`
		Mission        string   `json:"mission"`
		Scouts         []string `json:"scouts"`
		Review         []string `json:"review"`
		Rule           string   `json:"rule"`
		Scale          string   `json:"scale"`
		Mode           string   `json:"mode"`
		NeedsGoal      bool     `json:"needs_goal"`
		Forbidden      []string `json:"forbidden"`
		MaxFiles       int      `json:"max_files"`
		AutoStart      *bool    `json:"auto_start"`
		AllowTestEdits bool     `json:"allow_test_edits"`
		MaxWaiting     int      `json:"max_waiting"`
		Human          string   `json:"human"`
		Keywords       []string `json:"keywords"`
		Skill          string   `json:"skill"`
	} `json:"experts"`
}

// ExpertCatalog is the list of domains and experts.
type ExpertCatalog struct {
	Domains []ExpertDomain `json:"domains"`
	Experts []Expert       `json:"experts"`
}

var expertCatalog, expertCatalogErr = parseExperts(expertsJSON)

// parseExperts reads a catalogue and applies each domain's defaults to its experts.
func parseExperts(data []byte) (ExpertCatalog, error) {
	var raw rawExpertFile
	dec := json.NewDecoder(strings.NewReader(string(data)))
	dec.DisallowUnknownFields()
	if err := dec.Decode(&raw); err != nil {
		return ExpertCatalog{}, fmt.Errorf("catalogue d’experts illisible : %w", err)
	}
	out := ExpertCatalog{}
	domains := map[string]int{}
	for i, d := range raw.Domains {
		if d.ID == "" || d.Name == "" || (d.Group != GroupCode && d.Group != GroupSell) {
			return ExpertCatalog{}, fmt.Errorf("domaine d’experts invalide : %q", d.ID)
		}
		if _, dup := domains[d.ID]; dup {
			return ExpertCatalog{}, fmt.Errorf("domaine d’experts en double : %s", d.ID)
		}
		domains[d.ID] = i
		out.Domains = append(out.Domains, d.ExpertDomain)
	}
	seen := map[string]bool{}
	for _, e := range raw.Experts {
		i, ok := domains[e.Domain]
		if !ok {
			return ExpertCatalog{}, fmt.Errorf("expert %s : domaine inconnu %q", e.ID, e.Domain)
		}
		d := raw.Domains[i]
		if e.ID == "" || seen[e.ID] {
			return ExpertCatalog{}, fmt.Errorf("identifiant d’expert vide ou en double : %q", e.ID)
		}
		seen[e.ID] = true
		mode := firstNonEmpty(e.Mode, ModeFix)
		if mode != ModeFix && mode != ModeBuild {
			return ExpertCatalog{}, fmt.Errorf("expert %s : type de boucle inconnu %q", e.ID, e.Mode)
		}
		if e.Name == "" || e.Short == "" || strings.TrimSpace(e.Mission) == "" {
			return ExpertCatalog{}, fmt.Errorf("expert %s : nom, résumé et mission requis", e.ID)
		}
		if mode == ModeFix && len(e.Scouts) == 0 {
			return ExpertCatalog{}, fmt.Errorf("expert %s : dis aux éclaireurs quoi chercher", e.ID)
		}
		maxFiles := e.MaxFiles
		if maxFiles == 0 {
			maxFiles = d.MaxFiles
		}
		forbidden, err := validateRules(append(append([]string{}, d.Forbidden...), e.Forbidden...), maxFiles)
		if err != nil {
			return ExpertCatalog{}, fmt.Errorf("expert %s : %w", e.ID, err)
		}
		if e.MaxWaiting < 0 || e.MaxWaiting > 20 {
			return ExpertCatalog{}, fmt.Errorf("expert %s : nombre de pistes en attente invalide", e.ID)
		}
		if e.Skill != "" {
			fsys, err := builtinSkills()
			if err == nil {
				_, err = readSkill(fsys, e.Skill)
			}
			if err != nil {
				return ExpertCatalog{}, fmt.Errorf("expert %s : %w", e.ID, err)
			}
		}
		auto := true
		if d.AutoStart != nil {
			auto = *d.AutoStart
		}
		if e.AutoStart != nil {
			auto = *e.AutoStart
		}
		out.Experts = append(out.Experts, Expert{
			ID: e.ID, Domain: e.Domain, Name: e.Name, Short: e.Short, Mission: strings.TrimSpace(e.Mission),
			Scouts: append([]string{}, e.Scouts...), Review: append(append([]string{}, d.Review...), e.Review...),
			Rule: strings.TrimSpace(d.Rule + " " + e.Rule), Scale: firstNonEmpty(e.Scale, d.Scale),
			Mode: mode, NeedsGoal: e.NeedsGoal, Forbidden: append([]string{}, forbidden...), MaxFiles: maxFiles,
			AutoStart: auto, AllowTestEdits: e.AllowTestEdits, MaxWaiting: e.MaxWaiting,
			Human: firstNonEmpty(e.Human, d.Human), Keywords: append([]string{}, e.Keywords...),
			Skill: e.Skill,
		})
	}
	return out, nil
}

// Experts returns the catalogue.
func Experts() ExpertCatalog { return expertCatalog }

func expertByID(id string) (Expert, bool) {
	for _, e := range expertCatalog.Experts {
		if e.ID == id {
			return e, true
		}
	}
	return Expert{}, false
}

func expertDomainName(id string) string {
	for _, d := range expertCatalog.Domains {
		if d.ID == id {
			return d.Name
		}
	}
	return id
}

// snapshot is what a loop keeps of the expert. The skill's text comes from the
// embedded catalogue, which the tests check: an expert always has a readable skill.
func (e Expert) snapshot() *LoopExpert {
	le := &LoopExpert{
		ID: e.ID, Name: e.Name, Domain: expertDomainName(e.Domain), Mission: e.Mission,
		Scouts: append([]string(nil), e.Scouts...), Review: append([]string(nil), e.Review...),
		Rule: e.Rule, Scale: e.Scale,
	}
	if e.Skill != "" {
		if fsys, err := builtinSkills(); err == nil {
			if text, err := skillBody(fsys, e.Skill); err == nil {
				le.Skill, le.SkillText = e.Skill, text
			}
		}
	}
	return le
}

/* ---------- Texte ajouté aux consignes ---------- */

// A loop without an expert must send exactly the same prompts as before: each of the
// functions below returns "" for it.
//
// Scouts, reviewers and planners share one warm session per agent (sessionRole), so
// the session header only carries what every role needs: the expert's role, mission
// and rule. What only scouts or only reviewers need goes into their own message.

// expertHeader is added to the session header. impose sends the skill's text, as
// imposeSkill decides for the agent; otherwise the header only names the skill.
func expertHeader(l *Loop, impose bool) string {
	e := l.Expert
	if e == nil {
		return ""
	}
	var sb strings.Builder
	fmt.Fprintf(&sb, "Tu agis en expert « %s » (%s).", e.Name, e.Domain)
	if e.Mission != "" && e.Mission != strings.TrimSpace(l.Objective) {
		sb.WriteString(" Mission de cet expert : " + e.Mission)
	}
	sb.WriteString("\n")
	if e.Rule != "" {
		sb.WriteString("Règle de cet expert : " + e.Rule + "\n")
	}
	switch {
	case e.Skill == "":
	case impose && e.SkillText != "":
		sb.WriteString(skillInline(e.Skill, e.SkillText))
	default:
		sb.WriteString(skillMention(e.Skill))
	}
	return sb.String()
}

// expertScout tells the scouts where problems often hide, as reminders: the list is
// not complete, and the scouts choose how to search (docs/skills-charte.md).
func expertScout(l *Loop) string {
	e := l.Expert
	if e == nil || len(e.Scouts) == 0 {
		return ""
	}
	return fmt.Sprintf("\nEn expert « %s », regarde notamment (la liste n’est pas complète : ce que tu vois d’autre compte aussi) :\n- %s\n", e.Name, strings.Join(e.Scouts, "\n- "))
}

// expertScale adapts the importance scale to an expert that is not about bugs.
func expertScale(l *Loop) string {
	if l.Expert == nil || l.Expert.Scale == "" {
		return ""
	}
	return l.Expert.Scale + "\n"
}

// expertFix tells the coder what the reviewer will demand. The rule is repeated here:
// a compacted session only keeps the objective for sure, and the coder is the one
// agent that can break the rule.
func expertFix(l *Loop) string {
	e := l.Expert
	if e == nil {
		return ""
	}
	var sb strings.Builder
	if e.Rule != "" {
		fmt.Fprintf(&sb, "Règle de l’expert « %s » : %s\n", e.Name, e.Rule)
	}
	if len(e.Review) > 0 {
		fmt.Fprintf(&sb, "Le relecteur exigera en plus, pour l’expert « %s » :\n- %s\n", e.Name, strings.Join(e.Review, "\n- "))
	}
	return sb.String()
}

// expertReview tells the reviewer what to demand.
func expertReview(l *Loop) string {
	e := l.Expert
	if e == nil || len(e.Review) == 0 {
		return ""
	}
	return fmt.Sprintf("Exigences de l’expert « %s », à vérifier en plus :\n- %s\n", e.Name, strings.Join(e.Review, "\n- "))
}

/* ---------- Résultats par expert ---------- */

// ExpertStat counts what the caller's loops did with an expert, so that an expert can
// be compared with loops that have none (Expert == "").
type ExpertStat struct {
	Expert string `json:"expert"`
	Loops  int    `json:"loops"`
	// Leads are the tasks agents proposed (Atlas's own check leads are left out).
	Leads    int `json:"leads"`
	Merged   int `json:"merged"`
	Rejected int `json:"rejected"`
	// Failed counts tasks that failed or that the coder dropped.
	Failed int `json:"failed"`
	// Reviewed counts the tasks a reviewer read at least once. FirstPass are those no
	// reviewer ever refused, Verified those whose last version passed Atlas's check.
	// Unlike Merged, these do not depend on what the user chose to merge.
	Reviewed  int `json:"reviewed"`
	FirstPass int `json:"first_pass"`
	Verified  int `json:"verified"`
}

// ExpertsView is the catalogue with the caller's results.
type ExpertsView struct {
	Domains []ExpertDomain `json:"domains"`
	Experts []Expert       `json:"experts"`
	Stats   []ExpertStat   `json:"stats"`
}

// ExpertsFor returns the catalogue and what the caller's loops did with each expert.
// Deleted loops are not counted.
func (m *Manager) ExpertsFor(c Caller) ExpertsView {
	m.mu.Lock()
	defer m.mu.Unlock()
	byID := map[string]*ExpertStat{}
	for _, l := range m.loops {
		if !canAccess(l, c) {
			continue
		}
		id := ""
		if l.Expert != nil {
			id = l.Expert.ID
		}
		st := byID[id]
		if st == nil {
			st = &ExpertStat{Expert: id}
			byID[id] = st
		}
		st.Loops++
		for _, t := range l.Tasks {
			if t.FoundBy == SourceAtlas {
				continue
			}
			st.Leads++
			switch t.State {
			case TaskMerged:
				st.Merged++
			case TaskRejected:
				st.Rejected++
			case TaskFailed, TaskDropped:
				st.Failed++
			}
			if len(t.Reviews) > 0 {
				st.Reviewed++
				if t.FirstPass() {
					st.FirstPass++
				}
				if t.Verdict == VerdictVerified {
					st.Verified++
				}
			}
		}
	}
	stats := make([]ExpertStat, 0, len(byID))
	for _, st := range byID {
		stats = append(stats, *st)
	}
	sort.Slice(stats, func(i, j int) bool { return stats[i].Expert < stats[j].Expert })
	return ExpertsView{Domains: expertCatalog.Domains, Experts: expertCatalog.Experts, Stats: stats}
}
