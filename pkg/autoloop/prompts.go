package autoloop

import (
	"encoding/json"
	"fmt"
	"strings"
)

// Prompts are short on purpose. The context of the loop (objective, map, rules) is sent
// once, when a session starts; a resumed session only receives the new instruction.

// sessionHeader opens a session. impose sends the expert's skill in it (imposeSkill).
func sessionHeader(l *Loop, ws, mapPath string, impose bool) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Tu travailles dans une boucle TmuxAtlas sur le projet « %s » (%s).\n", projectName(l.Project), l.Project)
	fmt.Fprintf(&sb, "Objectif fixé par l’utilisateur : %s\n", strings.TrimSpace(l.Objective))
	sb.WriteString(expertHeader(l, impose))
	fmt.Fprintf(&sb, "Carte du projet écrite par Atlas : %s. Lis-la d’abord : elle t’évite d’explorer. Lis les fichiers de règles qu’elle signale (CLAUDE.md, AGENTS.md) avant de modifier du code.\n", mapPath)
	fmt.Fprintf(&sb, "Ton dossier de travail est %s. Tu ne pousses rien, tu ne changes pas de branche et tu ne commites pas : Atlas s’en charge.\n", ws)
	sb.WriteString("Sois économe : lis seulement ce qui sert à la consigne, et réponds au format demandé.\n\n")
	return sb.String()
}

func projectName(dir string) string {
	dir = strings.TrimRight(dir, "/")
	if i := strings.LastIndexByte(dir, '/'); i >= 0 {
		return dir[i+1:]
	}
	return dir
}

const importanceScale = "Importance : 5 = perte de données, faille de sécurité ou plantage ; 4 = bug visible et fréquent ; 3 = bug rare ou gêne réelle ; 2 = amélioration utile ; 1 = détail."

// filesAsk tells scouts and planners how to name what is not in the project: Atlas
// gives such a lead to no agent, and shows it to the user as theirs.
const filesAsk = "files : des chemins relatifs à la racine de ce dépôt. Ce qui se règle ailleurs (un autre dépôt, un serveur, un hébergeur, un service) s’écrit « hors dépôt : » suivi de ce que c’est : aucun agent n’y touchera, l’utilisateur s’en charge.\n"

func scoutMessage(l *Loop, family string) string {
	var sb strings.Builder
	sb.WriteString("[Recherche de pistes · lecture seule]\n")
	sb.WriteString("Ne modifie, ne crée et ne supprime aucun fichier : Atlas efface tout changement après la recherche.\n")
	var known, refused []string
	for _, t := range l.Tasks {
		switch t.State {
		case TaskRejected:
			line := "- " + t.Title
			if t.RejectReason != "" {
				line += " (raison : " + t.RejectReason + ")"
			}
			refused = append(refused, line)
		case TaskDropped:
			if t.Experiment != nil {
				known = append(known, fmt.Sprintf("#%d %s · scénario déjà traité sur %s", t.Number, t.Title, shortHash(t.Experiment.Base)))
			}
		default:
			files := ""
			if len(t.Files) > 0 {
				files = " — " + strings.Join(limitStrings(t.Files, 4), ", ")
			}
			mark := ""
			if t.State == TaskLead && !t.Seen(family) {
				mark = " (à confirmer)"
			}
			known = append(known, fmt.Sprintf("#%d [%s] %s%s%s", t.Number, t.Kind, t.Title, files, mark))
		}
	}
	known = lastN(known, 50)
	refused = lastN(refused, 30)
	if len(known) > 0 {
		sb.WriteString("\nPistes déjà connues. Ne les repropose pas. Mets dans « confirm » les numéros marqués « à confirmer » que tu as vérifiés toi-même dans le code :\n")
		sb.WriteString(strings.Join(known, "\n"))
		sb.WriteString("\n")
	}
	if len(refused) > 0 {
		sb.WriteString("\nPistes refusées par l’utilisateur. N’en propose pas de semblables :\n")
		sb.WriteString(strings.Join(refused, "\n"))
		sb.WriteString("\n")
	}
	if len(l.RefusedHints) > 0 {
		sb.WriteString("\nPréférences de l’utilisateur : " + strings.Join(lastN(l.RefusedHints, 8), " ; ") + "\n")
	}
	sb.WriteString(expertScout(l))
	fmt.Fprintf(&sb, "\nTrouve au plus %d nouveaux problèmes réels qui servent l’objectif, vérifiés dans le code. Une piste = un seul problème, corrigeable en une fois. Aucune piste est une réponse valable.\n", maxLeadsPerScout)
	sb.WriteString(importanceScale + "\n")
	sb.WriteString(expertScale(l))
	sb.WriteString("Pour chaque piste : kind (bug, amélioration, sécurité, tests, performance, ux), title court en français, problem (ce qui ne va pas et pour qui), proof (fichier:ligne, scénario ou commande), change (le correctif proposé), files (fichiers à modifier), importance et importance_why (une phrase).\n")
	sb.WriteString(filesAsk)
	sb.WriteString(checkAsk(l))
	return sb.String()
}

func fixMessage(l *Loop, t *Task) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "[Tâche #%d · %s · importance %d/5]\n", t.Number, t.Kind, t.Importance)
	fmt.Fprintf(&sb, "Ton dossier est sur la branche %s, partie de %s. Corrige uniquement ce problème :\n", t.Branch, l.Base)
	fmt.Fprintf(&sb, "Titre : %s\nProblème : %s\n", t.Title, t.Problem)
	if t.Proof != "" {
		fmt.Fprintf(&sb, "Preuve : %s\n", t.Proof)
	}
	if t.Change != "" {
		fmt.Fprintf(&sb, "Correctif envisagé : %s\n", t.Change)
	}
	if len(t.Files) > 0 {
		fmt.Fprintf(&sb, "Fichiers probables : %s\n", strings.Join(limitStrings(t.Files, 8), ", "))
	}
	if t.NeedsSync {
		fmt.Fprintf(&sb, "\nAtlas vient de fusionner %s dans ta branche : des fichiers contiennent des marqueurs de conflit (<<<<<<<, =======, >>>>>>>). Résous-les en gardant les deux intentions.\n", l.Base)
	}
	if t.Interrupted {
		sb.WriteString("\nUne passe précédente a été interrompue : des modifications partielles sont déjà dans la branche. Reprends-les au lieu de recommencer.\n")
	}
	if t.Note != "" {
		fmt.Fprintf(&sb, "\nÀ prendre en compte : %s\n", t.Note)
	}
	sb.WriteString("\nFais le plus petit changement correct, dans le style du projet. Lance les vérifications rapides utiles")
	if l.CheckCommand != "" {
		fmt.Fprintf(&sb, " ; Atlas lancera ensuite « %s »", l.CheckCommand)
	}
	sb.WriteString(". Ne commite pas.\n")
	sb.WriteString(outsideAsk(t))
	sb.WriteString(expertFix(l))
	if objectiveApplies(l, t) {
		fmt.Fprintf(&sb, "Scénario de réussite observé par Atlas : %s. Il échoue sur la référence et doit réussir sur ton candidat. Préserve sa définition.\n", l.ObjectiveCheck)
	}
	sb.WriteString("Si le problème n’existe pas ou ne vaut pas un changement, ne modifie rien et réponds status « nothing » en expliquant pourquoi dans summary.\n")
	sb.WriteString("summary : ce que tu as changé, en une ou deux phrases pour l’utilisateur.\n")
	sb.WriteString("notes : ce qu’une prochaine tâche devrait savoir sur le projet (convention, piège, commande utile), en une phrase, ou une chaîne vide.\n")
	if !l.AllowTestEdits {
		sb.WriteString("Ne modifie, ne déplace ni ne supprime les tests existants ni leur configuration : Atlas remet comme avant un fichier de tests dont une ligne a changé, avec tout ce que tu y as écrit, et refuse une version qui change les scripts de test. Ajouter des tests est permis : de préférence dans un nouveau fichier de tests ; sinon en ajoutant des lignes à un fichier existant sans modifier ni supprimer aucune de ses lignes (pour un import, ajoute une ligne), et sans rien qui désactive un test (skip, only).\n")
		if len(t.RestoredTests) > 0 {
			fmt.Fprintf(&sb, "À ta version précédente, Atlas a remis comme sur %s : %s. Ce que tu y avais ajouté n’est donc plus dans la branche : remets tes tests dans un nouveau fichier.\n", l.Base, strings.Join(limitStrings(t.RestoredTests, 8), ", "))
		}
	}
	return sb.String()
}

func reviewMessage(l *Loop, t *Task, coderFamily, diffStat, diff string, truncated bool) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "[Relecture de la tâche #%d · lecture seule]\n", t.Number)
	fmt.Fprintf(&sb, "Un agent %s a écrit ce changement. Ne modifie rien.\n", familyLabel(coderFamily))
	fmt.Fprintf(&sb, "Problème : %s\nCe que l’auteur dit avoir changé : %s\n", t.Problem, t.Summary)
	switch {
	case t.LastCheck == nil:
		sb.WriteString("Contrôle d’Atlas : aucun configuré.\n")
	case t.LastCheck.Passed:
		fmt.Fprintf(&sb, "Contrôle d’Atlas « %s » : réussi.\n", t.LastCheck.Command)
	case t.BaseRed:
		fmt.Fprintf(&sb, "Contrôle d’Atlas « %s » : échoué, mais il échoue aussi sur %s sans ce changement.\n", t.LastCheck.Command, l.Base)
	default:
		fmt.Fprintf(&sb, "Contrôle d’Atlas « %s » : ÉCHOUÉ.\n", t.LastCheck.Command)
	}
	fmt.Fprintf(&sb, "\nDiff contre %s :\n%s\n", l.Base, diffStat)
	if truncated {
		fmt.Fprintf(&sb, "Le diff complet est trop long pour ce message : lis-le avec `git diff %s...HEAD`.\n", l.Base)
	} else {
		sb.WriteString("```diff\n" + diff + "\n```\n")
	}
	if t.LastCheck != nil {
		sb.WriteString("Ne relance pas ce contrôle : Atlas vient de le faire.\n")
	}
	if len(t.RestoredTests) > 0 {
		fmt.Fprintf(&sb, "Atlas a remis comme sur %s les fichiers de tests existants que l’auteur avait modifiés : %s. Ce que l’auteur dit y avoir ajouté n’est donc plus dans le diff, et il ne le sait pas encore. S’il manque un test, demande-le dans un nouveau fichier de tests.\n", l.Base, strings.Join(limitStrings(t.RestoredTests, 8), ", "))
	}
	sb.WriteString("\nVérifie que le problème est vraiment corrigé, que rien d’autre n’est cassé, et que le changement reste petit et suit les conventions du projet.\n")
	sb.WriteString(expertReview(l))
	if len(t.Metrics) > 0 {
		sb.WriteString("Mesures d’Atlas (base → tâche) :")
		for _, r := range t.Metrics {
			fmt.Fprintf(&sb, " %s %g → %g (%+.1f %%) ;", r.Name, r.Base, r.Value, r.Change)
		}
		sb.WriteString("\n")
	}
	sb.WriteString("approve = true s’il peut être fusionné tel quel. Sinon approve = false et note dit précisément quoi changer. risks : ce qui mérite l’attention de l’utilisateur, ou une chaîne vide. pattern : un piège ou une tricherie à retenir pour les prochaines relectures (par exemple un test affaibli), ou une chaîne vide.\n")
	return sb.String()
}

func familyLabel(f string) string {
	switch f {
	case "anthropic":
		return "Claude"
	case "openai":
		return "OpenAI (Codex)"
	case "google":
		return "Gemini"
	}
	return f
}

func lastN(s []string, n int) []string {
	if len(s) > n {
		return s[len(s)-n:]
	}
	return s
}

func limitStrings(s []string, n int) []string {
	if len(s) > n {
		return append(append([]string(nil), s[:n]...), fmt.Sprintf("… (%d de plus)", len(s)-n))
	}
	return s
}

/* ---------- Réponses imposées (schémas stricts, acceptés par les trois CLI) ---------- */

type scoutAnswer struct {
	CheckCommand string `json:"check_command"`
	Confirm      []int  `json:"confirm"`
	Leads        []struct {
		Kind          string   `json:"kind"`
		Title         string   `json:"title"`
		Problem       string   `json:"problem"`
		Proof         string   `json:"proof"`
		Change        string   `json:"change"`
		Files         []string `json:"files"`
		Importance    int      `json:"importance"`
		ImportanceWhy string   `json:"importance_why"`
	} `json:"leads"`
}

type fixAnswer struct {
	Status   string `json:"status"` // done, nothing, blocked
	Summary  string `json:"summary"`
	TestsRun string `json:"tests_run"`
	Risks    string `json:"risks"`
	// Notes are what a later task should know about the project (team notes).
	Notes string `json:"notes"`
}

type reviewAnswer struct {
	Approve bool   `json:"approve"`
	Note    string `json:"note"`
	Risks   string `json:"risks"`
	// Pattern is a trap worth remembering for later reviews.
	Pattern string `json:"pattern"`
}

func object(props map[string]any) map[string]any {
	required := make([]string, 0, len(props))
	for k := range props {
		required = append(required, k)
	}
	sortStrings(required)
	return map[string]any{"type": "object", "properties": props, "required": required, "additionalProperties": false}
}

var str = map[string]any{"type": "string"}

func mustJSON(v any) json.RawMessage {
	b, err := json.Marshal(v)
	if err != nil {
		panic(err)
	}
	return b
}

var (
	scoutSchema = mustJSON(object(map[string]any{
		"check_command": str,
		"confirm":       map[string]any{"type": "array", "items": map[string]any{"type": "integer"}},
		"leads": map[string]any{"type": "array", "maxItems": maxLeadsPerScout, "items": object(map[string]any{
			"kind":  map[string]any{"type": "string", "enum": []string{"bug", "amélioration", "sécurité", "tests", "performance", "ux"}},
			"title": str, "problem": str, "proof": str, "change": str,
			"files":          map[string]any{"type": "array", "items": str},
			"importance":     map[string]any{"type": "integer", "minimum": 1, "maximum": 5},
			"importance_why": str,
		})},
	}))
	fixSchema = mustJSON(object(map[string]any{
		"status":  map[string]any{"type": "string", "enum": []string{"done", "nothing", "blocked"}},
		"summary": str, "tests_run": str, "risks": str, "notes": str,
	}))
	reviewSchema = mustJSON(object(map[string]any{
		"approve": map[string]any{"type": "boolean"},
		"note":    str, "risks": str, "pattern": str,
	}))
)

// teamContext points fresh sessions to the team's notes, and gives readers (scouts
// and reviewers) the reviewers' memory, frozen for the whole session so that the
// provider's prompt cache keeps hitting.
func teamContext(notesPath, memory, role string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "Notes de l’équipe (ce que les tâches précédentes ont appris du projet) : %s. Lis-les si le fichier existe.\n", notesPath)
	if role != ActFix && role != ActPlan && strings.TrimSpace(memory) != "" {
		sb.WriteString("Pièges déjà repérés par les relecteurs de cette boucle :\n")
		sb.WriteString(memory)
		sb.WriteString("\n")
	}
	sb.WriteString("\n")
	return sb.String()
}

func agentName(a AgentSpec) string {
	name := map[string]string{"claude": "Claude", "codex": "Codex", "agy": "AGY"}[a.CLI]
	if name == "" {
		name = a.CLI
	}
	if a.Person != "" {
		name += " · " + a.Person
	}
	return name
}

func accountName(a AgentSpec) string { return agentName(a) }
