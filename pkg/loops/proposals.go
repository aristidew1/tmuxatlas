package loops

import (
	"encoding/json"
	"fmt"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"
)

// ModeProposals turns a loop into a relay of agents that each find or fix one
// problem at a time. Every fix lives on its own branch and waits for the user:
// accepting merges it into the loop's integration branch, nothing is pushed.
const ModeProposals = "proposals"

// Proposal stages, in pipeline order.
const (
	StageFound  = "found"  // a lead waiting for approval (or auto-approval)
	StageFixing = "fixing" // an agent writes and tests the fix
	StageReview = "review" // another agent reviews the fix
	StageDecide = "decide" // waiting for the user's decision
	StageDone   = "done"
)

// Proposal statuses.
const (
	ProposalPending  = "pending"
	ProposalAccepted = "accepted"
	ProposalRejected = "rejected" // refused by the user
	ProposalIgnored  = "ignored"  // lead dismissed before any fix
	ProposalDropped  = "dropped"  // the agent found nothing to change
)

// Loop phases specific to proposals loops.
const (
	PhaseDiscovering     = "discovering"
	PhaseFixing          = "fixing"
	PhaseReviewing       = "reviewing"
	PhaseVerifying       = "verifying"
	PhaseWaitingDecision = "waiting_decision"
	PhaseWaitingAccount  = "waiting_account"
	PhaseWaitingLogin    = "waiting_login"
	PhaseWorking         = "working"
	PhaseIntegrating     = "integrating"
)

const (
	defaultMaxWaiting     = 3
	maxMaxWaiting         = 20
	maxLeadsPerDiscovery  = 3
	maxOpenLeads          = 12
	maxFixAttempts        = 2 // failed verifications before the user decides
	maxReviewRejections   = 2 // review rejections before the user decides
	maxActionFailures     = 3 // consecutive errors before the proposal pauses
	maxProposalsKept      = 400
	proposalActionTimeout = 60 * time.Minute
	proposalVerifyTimeout = 15 * time.Minute
	maxProposalText       = 4000
	maxReviewDiffBytes    = 60 * 1024
	maxProposalDiffBytes  = 256 * 1024
)

// ProposalMission is a predefined objective for proposals loops.
type ProposalMission struct {
	ID          string `json:"id"`
	Label       string `json:"label"`
	Description string `json:"description"`
	Instruction string `json:"-"`
}

// FreeMissionID marks leads that come from the user's free text.
const FreeMissionID = "free"

// DefaultProposalMissions lists the predefined objectives, in display order.
func DefaultProposalMissions() []ProposalMission {
	return []ProposalMission{
		{
			ID: "improve", Label: "Améliorer le projet",
			Description: "Une amélioration concrète par proposition : code, lisibilité, finitions.",
			Instruction: "Cherche des améliorations concrètes et utiles : code fragile ou dupliqué, finitions manquantes, comportements à rendre plus clairs. Pas de refonte large.",
		},
		{
			ID: "fix-known", Label: "Corriger les bugs connus",
			Description: "Part des tests qui échouent, des TODO, des issues et des logs d’erreur.",
			Instruction: "Pars des bugs déjà signalés : tests qui échouent, TODO et FIXME, issues décrites dans le dépôt, erreurs visibles dans les logs du projet.",
		},
		{
			ID: "hunt", Label: "Trouver et corriger des bugs",
			Description: "Cherche les bugs que personne n’a vus et prouve-les.",
			Instruction: "Cherche des bugs réels que personne n’a encore vus : cas limites, erreurs non gérées, courses, calculs faux. Chaque piste doit être prouvée (fichier et ligne, scénario reproductible ou test).",
		},
		{
			ID: "security", Label: "Sécurité",
			Description: "Entrées, droits, secrets, dépendances vulnérables.",
			Instruction: "Audite la sécurité : validation des entrées, contrôle des droits, secrets exposés, injections, dépendances vulnérables. Ne cite jamais la valeur d’un secret.",
		},
		{
			ID: "tests", Label: "Tests manquants",
			Description: "Couvre les chemins critiques sans tests factices.",
			Instruction: "Repère les chemins critiques sans tests utiles et propose des tests réels, qui échoueraient si le code cassait.",
		},
		{
			ID: "ux", Label: "Interface & UX",
			Description: "États vides, erreurs, chargements, téléphone.",
			Instruction: "Examine l’interface : états vides, messages d’erreur, chargements, accessibilité, affichage sur téléphone.",
		},
		{
			ID: "perf", Label: "Performance",
			Description: "Un gain mesuré, avant et après.",
			Instruction: "Cherche des lenteurs mesurables : requêtes répétées, calculs inutiles, rendus coûteux. Chaque piste doit indiquer comment mesurer le gain.",
		},
	}
}

func missionByID(id string) (ProposalMission, bool) {
	for _, m := range DefaultProposalMissions() {
		if m.ID == id {
			return m, true
		}
	}
	return ProposalMission{}, false
}

// ProposalConfig holds the settings of a proposals loop.
type ProposalConfig struct {
	Missions []string `json:"missions,omitempty"`
	FreeText string   `json:"free_text,omitempty"`
	// AutoAcceptLeads sends leads straight to correction when their importance
	// reaches this value: 0 asks the user for every lead, 1 accepts them all.
	AutoAcceptLeads int `json:"auto_accept_leads"`
	// MaxWaiting pauses the relay once this many proposals wait for a decision.
	MaxWaiting int `json:"max_waiting"`
	// MaxParallel limits how many agents work at once (0: every agent).
	MaxParallel int  `json:"max_parallel,omitempty"`
	CrossReview bool `json:"cross_review"`
	// QuickVerifyCommand replaces VerifyCommand for importance 1 to 3 when set.
	QuickVerifyCommand string `json:"quick_verify_command,omitempty"`

	IntegrationBranch string `json:"integration_branch,omitempty"`
	BaseRef           string `json:"base_ref,omitempty"`
	NextNumber        int    `json:"next_number,omitempty"`
	DiscoveryRuns     int    `json:"discovery_runs,omitempty"`
	EmptyDiscoveries  int    `json:"empty_discoveries,omitempty"`
}

// ProposalReview is one cross-review verdict.
type ProposalReview struct {
	By        string    `json:"by"`
	Verdict   string    `json:"verdict"` // ok | reserve | reject
	Note      string    `json:"note"`
	SameAgent bool      `json:"same_agent,omitempty"`
	At        time.Time `json:"at"`
}

// ProposalFile is one changed file of a proposal.
type ProposalFile struct {
	Path string `json:"path"`
	Add  int    `json:"add"`
	Del  int    `json:"del"`
}

// FixReport is what the fixing agent declares about its work.
type FixReport struct {
	Change      string `json:"change"`
	Checks      string `json:"checks"`
	Limitations string `json:"limitations"`
}

// Proposal is one problem found by an agent, from lead to decision.
type Proposal struct {
	ID               string           `json:"id"`
	Number           int              `json:"number"`
	Kind             string           `json:"kind"`
	Mission          string           `json:"mission,omitempty"`
	Title            string           `json:"title"`
	Problem          string           `json:"problem"`
	Proof            string           `json:"proof,omitempty"`
	Change           string           `json:"change,omitempty"`
	Importance       int              `json:"importance"`
	ImportanceWhy    string           `json:"importance_why,omitempty"`
	ImportanceByUser bool             `json:"importance_by_user,omitempty"`
	Stage            string           `json:"stage"`
	Status           string           `json:"status"`
	Paused           bool             `json:"paused,omitempty"`
	PausedReason     string           `json:"paused_reason,omitempty"` // user | failures
	AutoApproved     bool             `json:"auto_approved,omitempty"`
	FoundBy          string           `json:"found_by,omitempty"`
	FixedBy          string           `json:"fixed_by,omitempty"`
	Reviews          []ProposalReview `json:"reviews,omitempty"`
	ReviewsNeeded    int              `json:"reviews_needed,omitempty"`
	ReviewRejections int              `json:"review_rejections,omitempty"`
	Branch           string           `json:"branch,omitempty"`
	Worktree         string           `json:"worktree,omitempty"`
	BaseCommit       string           `json:"base_commit,omitempty"`
	HeadCommit       string           `json:"head_commit,omitempty"`
	Files            []ProposalFile   `json:"files,omitempty"`
	Fix              *FixReport       `json:"fix,omitempty"`
	Checks           *Verification    `json:"checks,omitempty"`
	FixAttempts      int              `json:"fix_attempts,omitempty"`
	Failures         int              `json:"failures,omitempty"`
	LastError        string           `json:"last_error,omitempty"`
	RetouchNote      string           `json:"retouch_note,omitempty"`
	RejectReason     string           `json:"reject_reason,omitempty"`
	NeedsSync        bool             `json:"needs_sync,omitempty"`
	Interrupted      bool             `json:"interrupted,omitempty"`
	MergeCommit      string           `json:"merge_commit,omitempty"`
	// Delivered: the accepted change is in the project branch.
	Delivered bool       `json:"delivered,omitempty"`
	CreatedAt time.Time  `json:"created_at"`
	UpdatedAt time.Time  `json:"updated_at"`
	DecidedAt *time.Time `json:"decided_at,omitempty"`
}

var proposalKinds = map[string]bool{
	"bug": true, "amélioration": true, "sécurité": true, "ux": true, "tests": true, "performance": true,
}

func normalizeKind(raw string) string {
	k := strings.ToLower(strings.TrimSpace(raw))
	switch k {
	case "amelioration", "improvement", "enhancement", "refactor", "refactoring":
		return "amélioration"
	case "securite", "security", "sécu":
		return "sécurité"
	case "test":
		return "tests"
	case "perf", "performances":
		return "performance"
	case "ui", "interface":
		return "ux"
	}
	if proposalKinds[k] {
		return k
	}
	return "bug"
}

func clampImportance(v int) int {
	if v < 1 {
		return 1
	}
	if v > 5 {
		return 5
	}
	return v
}

func boundText(s string, max int) string {
	s = strings.TrimSpace(strings.ToValidUTF8(s, ""))
	if len(s) <= max {
		return s
	}
	cut := s[:max]
	for len(cut) > 0 && !utf8.ValidString(cut) {
		cut = cut[:len(cut)-1]
	}
	return cut + "…"
}

// normalizeTitle is used to detect leads that were already proposed.
func normalizeTitle(s string) string {
	var b strings.Builder
	space := false
	for _, r := range strings.ToLower(s) {
		if unicode.IsLetter(r) || unicode.IsDigit(r) {
			b.WriteRune(r)
			space = false
		} else if !space {
			b.WriteRune(' ')
			space = true
		}
	}
	return strings.TrimSpace(b.String())
}

// validateProposalConfig checks the user's settings and fills defaults.
func validateProposalConfig(cfg *ProposalConfig) error {
	if cfg == nil {
		return fmt.Errorf("%w: réglages des propositions requis", ErrInvalid)
	}
	seen := map[string]bool{}
	missions := make([]string, 0, len(cfg.Missions))
	for _, id := range cfg.Missions {
		id = strings.TrimSpace(id)
		if seen[id] {
			continue
		}
		if _, ok := missionByID(id); !ok {
			return fmt.Errorf("%w: mission inconnue (%s)", ErrInvalid, id)
		}
		seen[id] = true
		missions = append(missions, id)
	}
	cfg.Missions = missions
	cfg.FreeText = strings.TrimSpace(cfg.FreeText)
	if len(cfg.FreeText) > maxProposalText {
		return fmt.Errorf("%w: choix libre trop long", ErrInvalid)
	}
	if len(cfg.Missions) == 0 && cfg.FreeText == "" {
		return fmt.Errorf("%w: choisis au moins une mission ou écris un choix libre", ErrInvalid)
	}
	if cfg.AutoAcceptLeads < 0 || cfg.AutoAcceptLeads > 5 {
		return fmt.Errorf("%w: seuil d’acceptation automatique invalide", ErrInvalid)
	}
	if cfg.MaxWaiting == 0 {
		cfg.MaxWaiting = defaultMaxWaiting
	}
	if cfg.MaxWaiting < 1 || cfg.MaxWaiting > maxMaxWaiting {
		return fmt.Errorf("%w: nombre de propositions en attente invalide (1 à %d)", ErrInvalid, maxMaxWaiting)
	}
	if cfg.MaxParallel < 0 || cfg.MaxParallel > maxMaxWaiting {
		return fmt.Errorf("%w: nombre d’agents en parallèle invalide", ErrInvalid)
	}
	cfg.QuickVerifyCommand = strings.TrimSpace(cfg.QuickVerifyCommand)
	if len(cfg.QuickVerifyCommand) > 2000 {
		return fmt.Errorf("%w: commande de vérification rapide trop longue", ErrInvalid)
	}
	return nil
}

// proposalPrompt summarizes the missions as the loop's readable objective.
func proposalPrompt(cfg *ProposalConfig) string {
	labels := make([]string, 0, len(cfg.Missions))
	for _, id := range cfg.Missions {
		if m, ok := missionByID(id); ok {
			labels = append(labels, m.Label)
		}
	}
	var parts []string
	if len(labels) > 0 {
		parts = append(parts, "Missions : "+strings.Join(labels, ", ")+".")
	}
	if cfg.FreeText != "" {
		parts = append(parts, "Choix libre : "+cfg.FreeText)
	}
	return strings.Join(parts, "\n")
}

// missionRotation lists the missions a discovery pass cycles through.
func missionRotation(cfg *ProposalConfig) []string {
	out := append([]string(nil), cfg.Missions...)
	if cfg.FreeText != "" {
		out = append(out, FreeMissionID)
	}
	return out
}

func missionLabel(cfg *ProposalConfig, id string) string {
	if id == FreeMissionID {
		return "Choix libre"
	}
	if m, ok := missionByID(id); ok {
		return m.Label
	}
	return id
}

// autoApproves reports whether the settings send this lead straight to correction.
func autoApproves(cfg *ProposalConfig, importance int) bool {
	return cfg != nil && cfg.AutoAcceptLeads > 0 && importance >= cfg.AutoAcceptLeads
}

// reviewsFor is the number of cross-reviews a fix needs, by importance.
func reviewsFor(cfg *ProposalConfig, importance, enabledWorkers int) int {
	if cfg == nil || !cfg.CrossReview {
		return 0
	}
	need := 0
	switch {
	case importance >= 5:
		need = 2
	case importance >= 3:
		need = 1
	}
	if need == 0 {
		return 0
	}
	// Reviewers must differ from the fixer; with one agent it reviews its own work once.
	limit := enabledWorkers - 1
	if limit < 1 {
		limit = 1
	}
	if need > limit {
		need = limit
	}
	return need
}

// verifyCommandFor picks the verification depth by importance.
func verifyCommandFor(loop *Loop, importance int) string {
	if importance <= 3 && loop.Proposal != nil && loop.Proposal.QuickVerifyCommand != "" {
		return loop.Proposal.QuickVerifyCommand
	}
	return loop.VerifyCommand
}

// proposalOrder sorts by importance, then by stage (finish work in flight
// first), then by age.
func proposalLess(a, b *Proposal) bool {
	if a.Importance != b.Importance {
		return a.Importance > b.Importance
	}
	rank := map[string]int{StageReview: 0, StageFixing: 1, StageFound: 2, StageDecide: 3, StageDone: 4}
	if rank[a.Stage] != rank[b.Stage] {
		return rank[a.Stage] < rank[b.Stage]
	}
	return a.Number < b.Number
}

// actionCandidates returns the indexes of proposals an agent can work on now,
// most important first.
func actionCandidates(props []Proposal) []int {
	var idx []int
	for i := range props {
		p := &props[i]
		if p.Status != ProposalPending || p.Paused {
			continue
		}
		if p.Stage == StageFixing || p.Stage == StageReview {
			idx = append(idx, i)
		}
	}
	sort.SliceStable(idx, func(a, b int) bool { return proposalLess(&props[idx[a]], &props[idx[b]]) })
	return idx
}

func countStage(props []Proposal, stage string, includePaused bool) int {
	n := 0
	for i := range props {
		if props[i].Status == ProposalPending && props[i].Stage == stage && (includePaused || !props[i].Paused) {
			n++
		}
	}
	return n
}

func findProposal(loop *Loop, id string) *Proposal {
	for i := range loop.Proposals {
		if loop.Proposals[i].ID == id {
			return &loop.Proposals[i]
		}
	}
	return nil
}

// trimProposals drops the oldest finished proposals so loops.json stays small.
func trimProposals(props []Proposal) []Proposal {
	if len(props) <= maxProposalsKept {
		return props
	}
	excess := len(props) - maxProposalsKept
	out := make([]Proposal, 0, maxProposalsKept)
	for _, p := range props {
		if excess > 0 && p.Stage == StageDone {
			excess--
			continue
		}
		out = append(out, p)
	}
	return out
}

func cloneProposals(src []Proposal) []Proposal {
	if src == nil {
		return nil
	}
	out := make([]Proposal, len(src))
	for i, p := range src {
		p.Reviews = append([]ProposalReview(nil), p.Reviews...)
		p.Files = append([]ProposalFile(nil), p.Files...)
		if p.Fix != nil {
			fix := *p.Fix
			p.Fix = &fix
		}
		if p.Checks != nil {
			checks := *p.Checks
			p.Checks = &checks
		}
		p.DecidedAt = cloneTimePtr(p.DecidedAt)
		out[i] = p
	}
	return out
}

// ---- Agent output ----

// leadReport is one lead as the discovery agent writes it.
type leadReport struct {
	Kind          string `json:"kind"`
	Title         string `json:"title"`
	Problem       string `json:"problem"`
	Proof         string `json:"proof"`
	Change        string `json:"change"`
	Importance    any    `json:"importance"`
	ImportanceWhy string `json:"importance_why"`
}

type reviewReport struct {
	Verdict string `json:"verdict"`
	Note    string `json:"note"`
}

// extractMarkedJSON returns the JSON value that follows the last occurrence of
// marker whose value starts with open ('[' or '{'). Prompts echoed by a CLI
// mention the marker in prose, so those occurrences never match.
func extractMarkedJSON(output, marker string, open byte) (json.RawMessage, bool) {
	search := output
	for {
		i := strings.LastIndex(search, marker)
		if i < 0 {
			return nil, false
		}
		rest := strings.TrimLeft(search[i+len(marker):], " \t\r\n:")
		rest = strings.TrimPrefix(rest, "```json")
		rest = strings.TrimPrefix(rest, "```JSON")
		rest = strings.TrimPrefix(rest, "```")
		rest = strings.TrimLeft(rest, " \t\r\n")
		if len(rest) > 0 && rest[0] == open {
			dec := json.NewDecoder(strings.NewReader(rest))
			var raw json.RawMessage
			if err := dec.Decode(&raw); err == nil {
				return raw, true
			}
		}
		search = search[:i]
	}
}

func parseImportance(v any) int {
	switch t := v.(type) {
	case float64:
		return clampImportance(int(t + 0.5))
	case string:
		for _, r := range t {
			if r >= '1' && r <= '5' {
				return int(r - '0')
			}
		}
	}
	return 3
}

// parseLeads reads ATLAS_LEADS; ok is false when the marker is missing.
func parseLeads(output string) ([]leadReport, bool) {
	raw, ok := extractMarkedJSON(output, "ATLAS_LEADS", '[')
	if !ok {
		return nil, false
	}
	var leads []leadReport
	if err := json.Unmarshal(raw, &leads); err != nil {
		return nil, false
	}
	out := make([]leadReport, 0, len(leads))
	for _, l := range leads {
		l.Title = boundText(l.Title, 200)
		if l.Title == "" {
			continue
		}
		out = append(out, l)
	}
	return out, true
}

func parseFixReport(output string) *FixReport {
	raw, ok := extractMarkedJSON(output, "ATLAS_FIX", '{')
	if !ok {
		return nil
	}
	var r FixReport
	if json.Unmarshal(raw, &r) != nil {
		return nil
	}
	r.Change = boundText(r.Change, maxProposalText)
	r.Checks = boundText(r.Checks, maxProposalText)
	r.Limitations = boundText(r.Limitations, maxProposalText)
	return &r
}

func parseReview(output string) (*reviewReport, bool) {
	raw, ok := extractMarkedJSON(output, "ATLAS_REVIEW", '{')
	if !ok {
		return nil, false
	}
	var r reviewReport
	if json.Unmarshal(raw, &r) != nil {
		return nil, false
	}
	switch strings.ToLower(strings.TrimSpace(r.Verdict)) {
	case "ok", "accept", "approve", "approved", "d'accord", "d’accord":
		r.Verdict = "ok"
	case "reserve", "réserve", "reserves", "réserves", "comment":
		r.Verdict = "reserve"
	case "reject", "rejet", "refus", "refuse", "changes", "request_changes":
		r.Verdict = "reject"
	default:
		return nil, false
	}
	r.Note = boundText(r.Note, maxProposalText)
	return &r, true
}

// ---- Prompts ----

func writeDirectives(sb *strings.Builder, loop Loop) {
	if len(loop.Directives) == 0 {
		return
	}
	sb.WriteString("Consignes durables de l’utilisateur :\n")
	start := 0
	if len(loop.Directives) > 20 {
		start = len(loop.Directives) - 20
	}
	for _, d := range loop.Directives[start:] {
		fmt.Fprintf(sb, "- %s\n", d.Text)
	}
}

func buildDiscoveryPrompt(loop Loop, missionID string) string {
	cfg := loop.Proposal
	var sb strings.Builder
	fmt.Fprintf(&sb, "[Boucle Atlas — recherche de pistes sur %s]\n", loop.ProjectDir)
	fmt.Fprintf(&sb, "Tu travailles dans une copie du projet, à jour avec les propositions déjà acceptées (branche %s).\n", cfg.IntegrationBranch)
	sb.WriteString("Tu ne modifies, ne crées et ne supprimes AUCUN fichier : cette passe sert seulement à trouver des problèmes. Atlas efface tout changement à la fin.\n\n")
	if missionID == FreeMissionID {
		fmt.Fprintf(&sb, "Mission de cette passe (choix libre de l’utilisateur) : %s\n", cfg.FreeText)
	} else if m, ok := missionByID(missionID); ok {
		fmt.Fprintf(&sb, "Mission de cette passe : %s. %s\n", m.Label, m.Instruction)
		if cfg.FreeText != "" {
			fmt.Fprintf(&sb, "Objectif général de l’utilisateur, à garder en tête : %s\n", cfg.FreeText)
		}
	}
	writeDirectives(&sb, loop)
	var known, refused []string
	for _, p := range loop.Proposals {
		switch {
		case p.Status == ProposalRejected || p.Status == ProposalIgnored:
			line := fmt.Sprintf("- %s", p.Title)
			if p.RejectReason != "" {
				line += " — raison : " + p.RejectReason
			}
			refused = append(refused, line)
		default:
			known = append(known, fmt.Sprintf("- %s", p.Title))
		}
	}
	if len(known) > 60 {
		known = known[len(known)-60:]
	}
	if len(refused) > 40 {
		refused = refused[len(refused)-40:]
	}
	if len(known) > 0 {
		sb.WriteString("\nPistes déjà connues, à ne pas reproposer :\n")
		sb.WriteString(strings.Join(known, "\n"))
		sb.WriteString("\n")
	}
	if len(refused) > 0 {
		sb.WriteString("\nPistes refusées par l’utilisateur. N’en propose pas de semblables et respecte ses raisons :\n")
		sb.WriteString(strings.Join(refused, "\n"))
		sb.WriteString("\n")
	}
	fmt.Fprintf(&sb, "\nDonne au plus %d pistes, les plus importantes d’abord. Une piste = un seul problème, assez petit pour être corrigé en une passe.\n", maxLeadsPerDiscovery)
	sb.WriteString("Pour chaque piste, donne les champs : kind (bug, amélioration, sécurité, ux, tests ou performance), title (court, en français), problem (ce qui ne va pas et pour qui), proof (comment tu l’as établi : fichier et ligne, scénario ou commande), change (le correctif que tu proposes), importance (entier de 1 à 5) et importance_why (une phrase).\n")
	sb.WriteString("Barème d’importance : 5 = perte de données, faille de sécurité ou plantage bloquant ; 4 = bug visible et fréquent ; 3 = bug rare ou gêne réelle ; 2 = amélioration utile ; 1 = détail.\n")
	sb.WriteString("Ne propose que des problèmes que tu as vérifiés dans le code. S’il n’y a rien de sérieux, rends une liste vide : c’est une réponse valable.\n")
	sb.WriteString("Termine ta réponse par une ligne qui commence par ATLAS_LEADS, suivie sur la même ligne du tableau JSON de tes pistes.\n")
	return sb.String()
}

func buildFixPrompt(loop Loop, p Proposal) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "[Boucle Atlas — correctif de la proposition #%d, importance %d/5]\n", p.Number, p.Importance)
	fmt.Fprintf(&sb, "Tu travailles dans un dossier dédié à cette proposition, sur la branche %s. Corrige uniquement ce problème :\n", p.Branch)
	fmt.Fprintf(&sb, "Titre : %s\nProblème : %s\n", p.Title, p.Problem)
	if p.Proof != "" {
		fmt.Fprintf(&sb, "Preuve : %s\n", p.Proof)
	}
	if p.Change != "" {
		fmt.Fprintf(&sb, "Correctif envisagé : %s\n", p.Change)
	}
	writeDirectives(&sb, loop)
	if p.NeedsSync {
		fmt.Fprintf(&sb, "\nLa branche des propositions acceptées (%s) a avancé et Atlas vient de la fusionner dans ce dossier. Si des fichiers contiennent des marqueurs de conflit (<<<<<<<, =======, >>>>>>>), résous-les en gardant les deux intentions.\n", loop.Proposal.IntegrationBranch)
	}
	if p.Interrupted {
		sb.WriteString("\nUne passe précédente a été interrompue : des modifications partielles sont peut-être déjà présentes. Reprends-les au lieu de recommencer.\n")
	}
	if p.RetouchNote != "" {
		fmt.Fprintf(&sb, "\nÀ corriger en priorité, demandé pour cette retouche : %s\n", p.RetouchNote)
	}
	if p.Checks != nil && !p.Checks.Passed {
		output := p.Checks.Output
		if len(output) > 6000 {
			output = output[len(output)-6000:]
		}
		fmt.Fprintf(&sb, "\nFAIT OBSERVÉ PAR ATLAS (prioritaire) : la vérification « %s » a échoué après la passe précédente. Fin de la sortie :\n%s\n", p.Checks.Command, output)
	}
	sb.WriteString("\nRègles :\n")
	sb.WriteString("- Un seul problème : ne touche à rien d’autre, pas de refonte ni de mise à jour de dépendances non demandée.\n")
	sb.WriteString("- Si possible, ajoute un test qui échoue avant ton correctif et passe après.\n")
	sb.WriteString("- Lance les tests pertinents. Ne pousse rien et ne fais pas de commit : Atlas s’en charge.\n")
	sb.WriteString("- Si le problème n’existe pas ou ne peut pas être corrigé proprement, ne modifie rien et explique pourquoi.\n")
	sb.WriteString("Termine ta réponse par une ligne qui commence par ATLAS_FIX, suivie sur la même ligne d’un objet JSON avec les champs change (ce que tu as modifié), checks (ce que tu as lancé et le résultat) et limitations.\n")
	return sb.String()
}

func buildReviewPrompt(loop Loop, p Proposal, diff string) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "[Boucle Atlas — relecture de la proposition #%d, importance %d/5]\n", p.Number, p.Importance)
	sb.WriteString("Un autre agent a écrit ce correctif. Relis-le comme un relecteur exigeant. Tu ne modifies AUCUN fichier : Atlas efface tout changement après ta relecture.\n\n")
	fmt.Fprintf(&sb, "Titre : %s\nProblème : %s\n", p.Title, p.Problem)
	if p.Proof != "" {
		fmt.Fprintf(&sb, "Preuve : %s\n", p.Proof)
	}
	if p.Fix != nil {
		fmt.Fprintf(&sb, "Ce que l’agent déclare avoir fait : %s\nVérifications qu’il déclare : %s\nLimites : %s\n", p.Fix.Change, p.Fix.Checks, p.Fix.Limitations)
	}
	if p.Checks != nil {
		state := "réussie"
		if !p.Checks.Passed {
			state = "échouée"
		}
		fmt.Fprintf(&sb, "Vérification lancée par Atlas : « %s », %s.\n", p.Checks.Command, state)
	}
	for _, r := range p.Reviews {
		fmt.Fprintf(&sb, "Relecture précédente (%s) : %s — %s\n", r.By, r.Verdict, r.Note)
	}
	sb.WriteString("\nModifications (diff par rapport à la branche des propositions acceptées) :\n")
	sb.WriteString(diff)
	sb.WriteString("\n\nVérifie que le correctif règle vraiment le problème, ne casse rien d’autre, reste limité au problème et que les tests ajoutés prouvent quelque chose. Tu peux lancer les tests.\n")
	sb.WriteString("Verdict : ok si tu valides, reserve si c’est acceptable avec une remarque, reject si le correctif doit être repris.\n")
	sb.WriteString("Termine ta réponse par une ligne qui commence par ATLAS_REVIEW, suivie sur la même ligne d’un objet JSON avec les champs verdict et note (en français, deux phrases au plus).\n")
	return sb.String()
}
