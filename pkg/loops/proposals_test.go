package loops

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"
)

// fakeAgent answers like claude, codex or agy, driven by files in $FAKE_CTL:
//   - leads: printed once by the next discovery (then discoveries find nothing)
//   - sleep-N: the fix of proposal N sleeps that many seconds first
//   - nochange-N: the fix of proposal N changes nothing
//   - shared: fixes write their number into shared.txt (conflicts)
//   - review-N: verdict of the reviews of proposal N (one verdict per line, consumed)
//   - ratelimit-CLI: that CLI reports a usage limit
const fakeAgent = `#!/bin/sh
ctl="$FAKE_CTL"
cli=$(basename "$0")
all="$*"
printf '%s|%s|%s\n' "$cli" "$(pwd)" "$(printf '%s' "$all" | head -c 120 | tr '\n' ' ')" >> "$ctl/calls"
if [ -f "$ctl/ratelimit-$cli" ]; then
  echo "You've hit your usage limit. Your limit resets in 2h"
  exit 1
fi
case "$all" in
  *"recherche de pistes"*)
    echo "stray" > stray.txt
    if [ -f "$ctl/leads" ]; then
      cat "$ctl/leads"
      mv "$ctl/leads" "$ctl/leads.used"
    else
      echo "Rien de sérieux."
      echo 'ATLAS_LEADS []'
    fi
    ;;
  *"correctif de la proposition #"*)
    n=$(printf '%s' "$all" | sed -n 's/.*correctif de la proposition #\([0-9]*\).*/\1/p' | head -n 1)
    printf '%s\n' "$all" > "$ctl/fixprompt-$n"
    if [ -f "$ctl/sleep-$n" ]; then
      echo "travail en cours sur $n" > "partial_$n.txt"
      sleep "$(cat "$ctl/sleep-$n")"
    fi
    if [ -f "$ctl/nochange-$n" ]; then
      echo 'ATLAS_FIX {"change":"Le problème n’existe pas.","checks":"aucun","limitations":""}'
      exit 0
    fi
    if [ -f "$ctl/shared" ]; then
      if grep -q '^<<<<<<<' shared.txt 2>/dev/null; then
        printf 'base\nfusion %s\n' "$n" > shared.txt
      else
        printf 'base\nproposition %s\n' "$n" > shared.txt
      fi
    else
      echo "correctif $n" > "fix_$n.txt"
    fi
    echo "Correctif écrit."
    echo 'ATLAS_FIX {"change":"fichier corrigé","checks":"tests ok","limitations":"aucune"}'
    ;;
  *"fusion des propositions acceptées dans"*)
    printf 'base\nfusion intégrée\n' > shared.txt
    echo 'ATLAS_FIX {"change":"conflit résolu","checks":"ok","limitations":""}'
    ;;
  *"relecture de la proposition #"*)
    n=$(printf '%s' "$all" | sed -n 's/.*relecture de la proposition #\([0-9]*\).*/\1/p' | head -n 1)
    echo "modif du relecteur" > reviewer_was_here.txt
    verdict=ok
    if [ -f "$ctl/review-$n" ]; then
      verdict=$(head -n 1 "$ctl/review-$n")
      tail -n +2 "$ctl/review-$n" > "$ctl/review-$n.tmp"
      mv "$ctl/review-$n.tmp" "$ctl/review-$n"
      [ -s "$ctl/review-$n" ] || rm -f "$ctl/review-$n"
    fi
    echo "ATLAS_REVIEW {\"verdict\":\"$verdict\",\"note\":\"note de $cli\"}"
    ;;
  *)
    echo "prompt inconnu"
    exit 2
    ;;
esac
`

type proposalEnv struct {
	t       *testing.T
	project string
	ctl     string
	mgr     *Manager
	dataDir string
}

func runGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.Command("git", append([]string{"-C", dir, "-c", "user.name=Test", "-c", "user.email=test@example.com"}, args...)...)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return strings.TrimSpace(string(out))
}

func newProposalEnv(t *testing.T) *proposalEnv {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git indisponible")
	}
	project := t.TempDir()
	runGit(t, project, "init", "-q", "-b", "main")
	if err := os.WriteFile(filepath.Join(project, "README.md"), []byte("projet\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(project, "shared.txt"), []byte("base\noriginal\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, project, "add", "-A")
	runGit(t, project, "commit", "-q", "-m", "init")

	binDir := t.TempDir()
	for _, cli := range []string{CLIClaude, CLICodex, CLIAgy} {
		if err := os.WriteFile(filepath.Join(binDir, cli), []byte(fakeAgent), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	ctl := t.TempDir()
	if err := os.WriteFile(filepath.Join(ctl, "verify.sh"), []byte("#!/bin/sh\n[ ! -f \""+ctl+"/verify-fail\" ] || { echo 'FAIL: test cassé'; exit 1; }\necho 'tests ok'\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("FAKE_CTL", ctl)
	t.Setenv("TMUX", "")
	dataDir := t.TempDir()
	mgr, err := NewManager(dataDir, nil, Options{AccountsDir: filepath.Join(t.TempDir(), "absent")})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(mgr.Shutdown)
	return &proposalEnv{t: t, project: project, ctl: ctl, mgr: mgr, dataDir: dataDir}
}

func (e *proposalEnv) ctlFile(name, content string) {
	e.t.Helper()
	if err := os.WriteFile(filepath.Join(e.ctl, name), []byte(content), 0o600); err != nil {
		e.t.Fatal(err)
	}
}

func (e *proposalEnv) create(cfg ProposalConfig, workers ...string) *Loop {
	e.t.Helper()
	if len(workers) == 0 {
		workers = []string{CLIClaude, CLICodex}
	}
	var inputs []WorkerInput
	for _, cli := range workers {
		inputs = append(inputs, WorkerInput{CLI: cli, Enabled: true})
	}
	loop, err := e.mgr.Create(CreateRequest{
		MissionSpec: MissionSpec{VerifyCommand: "sh " + filepath.Join(e.ctl, "verify.sh")},
		Name:        "propositions",
		ProjectDir:  e.project,
		Workers:     inputs,
		Proposal:    &cfg,
		StartNow:    true,
	})
	if err != nil {
		e.t.Fatalf("Create: %v", err)
	}
	return loop
}

func (e *proposalEnv) get(id string) *Loop {
	e.t.Helper()
	loop, err := e.mgr.Get(id, "", true)
	if err != nil {
		e.t.Fatal(err)
	}
	return loop
}

func (e *proposalEnv) waitFor(id, what string, cond func(*Loop) bool) *Loop {
	e.t.Helper()
	deadline := time.Now().Add(20 * time.Second)
	var last *Loop
	for time.Now().Before(deadline) {
		last = e.get(id)
		if cond(last) {
			return last
		}
		time.Sleep(20 * time.Millisecond)
	}
	e.t.Fatalf("délai dépassé en attendant : %s\nstatut=%s phase=%s erreur=%q\npropositions=%+v", what, last.Status, last.Phase, last.LastError, summarize(last.Proposals))
	return nil
}

func summarize(props []Proposal) []string {
	var out []string
	for _, p := range props {
		out = append(out, p.ID+":"+p.Stage+"/"+p.Status+" imp="+strconv.Itoa(p.Importance)+" err="+p.LastError)
	}
	return out
}

// runningOn is the action in flight on a proposal, if any.
func runningOn(loop *Loop, id string) *RunningAction {
	for i := range loop.Running {
		if loop.Running[i].ProposalID == id {
			return &loop.Running[i]
		}
	}
	return nil
}

func stageOf(loop *Loop, id string) string {
	if p := findProposal(loop, id); p != nil {
		return p.Stage
	}
	return ""
}

func proposalByNumber(loop *Loop, n int) *Proposal {
	for i := range loop.Proposals {
		if loop.Proposals[i].Number == n {
			return &loop.Proposals[i]
		}
	}
	return nil
}

func byTitle(loop *Loop, title string) *Proposal {
	for i := range loop.Proposals {
		if loop.Proposals[i].Title == title {
			return &loop.Proposals[i]
		}
	}
	return nil
}

func (e *proposalEnv) act(loopID string, p *Proposal, action, note string) (*Loop, error) {
	return e.mgr.ProposalAction(ProposalActionRequest{LoopID: loopID, ProposalID: p.ID, Action: action, Note: note}, "", true)
}

const threeLeads = `Voici mes pistes.
ATLAS_LEADS [{"kind":"ux","title":"Faute dans les réglages","problem":"faute","proof":"a.go:1","change":"corriger","importance":2,"importance_why":"cosmétique"},{"kind":"security","title":"Jeton dans les logs","problem":"fuite","proof":"b.go:2","change":"masquer","importance":5,"importance_why":"fuite de jeton"},{"kind":"bug","title":"Minuteur qui continue","problem":"timer","proof":"c.go:3","change":"stop","importance":4,"importance_why":"visible"}]
`

func TestProposalParsing(t *testing.T) {
	echoed := "Termine ta réponse par une ligne qui commence par ATLAS_LEADS, suivie sur la même ligne du tableau JSON de tes pistes.\n"
	if _, ok := parseLeads(echoed); ok {
		t.Fatal("la consigne répétée par le CLI ne doit pas compter comme une réponse")
	}
	leads, ok := parseLeads(echoed + "réponse\nATLAS_LEADS\n```json\n[{\"title\":\"A\",\"importance\":\"4/5\"},{\"title\":\"  \"}]\n```\n")
	if !ok || len(leads) != 1 || parseImportance(leads[0].Importance) != 4 {
		t.Fatalf("pistes = %+v, ok=%v", leads, ok)
	}
	if leads, ok := parseLeads("ATLAS_LEADS []"); !ok || len(leads) != 0 {
		t.Fatal("une liste vide est une réponse valable")
	}
	if parseImportance(9.0) != 5 || parseImportance(0.0) != 1 || parseImportance(nil) != 3 {
		t.Fatal("importance mal bornée")
	}
	if r := parseFixReport(`ATLAS_FIX {"change":"x","checks":"y","limitations":"z"}`); r == nil || r.Change != "x" {
		t.Fatalf("rapport = %+v", r)
	}
	for in, want := range map[string]string{"OK": "ok", "réserve": "reserve", "request_changes": "reject"} {
		r, ok := parseReview(`ATLAS_REVIEW {"verdict":"` + in + `","note":"n"}`)
		if !ok || r.Verdict != want {
			t.Fatalf("verdict %q = %+v", in, r)
		}
	}
	if _, ok := parseReview(`ATLAS_REVIEW {"verdict":"peut-être"}`); ok {
		t.Fatal("un verdict inconnu doit être refusé")
	}
	if normalizeKind("Security") != "sécurité" || normalizeKind("inconnu") != "bug" {
		t.Fatal("types de piste mal normalisés")
	}
	if got := boundText(strings.Repeat("é", 10), 5); got != "é…" && got != "éé…" {
		t.Fatalf("troncature UTF-8 invalide : %q", got)
	}
}

func TestProposalPriorityAndRules(t *testing.T) {
	props := []Proposal{
		{ID: "a", Number: 1, Importance: 3, Stage: StageFixing, Status: ProposalPending},
		{ID: "b", Number: 2, Importance: 5, Stage: StageFixing, Status: ProposalPending},
		{ID: "c", Number: 3, Importance: 5, Stage: StageReview, Status: ProposalPending},
		{ID: "d", Number: 4, Importance: 5, Stage: StageFixing, Status: ProposalPending, Paused: true},
		{ID: "e", Number: 5, Importance: 4, Stage: StageFound, Status: ProposalPending},
		{ID: "f", Number: 6, Importance: 5, Stage: StageDecide, Status: ProposalPending},
	}
	var order []string
	for _, i := range actionCandidates(props) {
		order = append(order, props[i].ID)
	}
	if strings.Join(order, ",") != "c,b,a" {
		t.Fatalf("ordre = %v, attendu : la plus importante d’abord, la relecture avant le correctif, sans les pauses", order)
	}
	cfg := &ProposalConfig{CrossReview: true, AutoAcceptLeads: 4}
	cases := []struct{ imp, workers, want int }{{5, 3, 2}, {5, 2, 1}, {4, 3, 1}, {3, 1, 1}, {2, 3, 0}, {1, 3, 0}}
	for _, c := range cases {
		if got := reviewsFor(cfg, c.imp, c.workers); got != c.want {
			t.Fatalf("relectures(imp=%d, agents=%d) = %d, attendu %d", c.imp, c.workers, got, c.want)
		}
	}
	if reviewsFor(&ProposalConfig{}, 5, 3) != 0 {
		t.Fatal("sans revue croisée, aucune relecture")
	}
	if !autoApproves(cfg, 4) || autoApproves(cfg, 3) || autoApproves(&ProposalConfig{}, 5) {
		t.Fatal("seuil d’acceptation automatique mal appliqué")
	}
	loop := &Loop{MissionSpec: MissionSpec{VerifyCommand: "complet"}, Proposal: &ProposalConfig{QuickVerifyCommand: "rapide"}}
	if verifyCommandFor(loop, 3) != "rapide" || verifyCommandFor(loop, 4) != "complet" {
		t.Fatal("profondeur de vérification mal choisie")
	}
	loop.Proposal.QuickVerifyCommand = ""
	if verifyCommandFor(loop, 1) != "complet" {
		t.Fatal("sans commande rapide, la complète s’applique")
	}
}

func TestProposalConfigValidation(t *testing.T) {
	bad := []ProposalConfig{
		{},
		{Missions: []string{"inconnue"}},
		{Missions: []string{"hunt"}, AutoAcceptLeads: 6},
		{Missions: []string{"hunt"}, MaxWaiting: 50},
		{FreeText: strings.Repeat("x", maxProposalText+1)},
	}
	for i, cfg := range bad {
		if err := validateProposalConfig(&cfg); !errors.Is(err, ErrInvalid) {
			t.Fatalf("cas %d accepté à tort", i)
		}
	}
	cfg := ProposalConfig{Missions: []string{"hunt", "hunt", "improve"}, FreeText: "  libre  "}
	if err := validateProposalConfig(&cfg); err != nil {
		t.Fatal(err)
	}
	if len(cfg.Missions) != 2 || cfg.MaxWaiting != defaultMaxWaiting || cfg.FreeText != "libre" {
		t.Fatalf("réglages normalisés = %+v", cfg)
	}
	if got := missionRotation(&cfg); strings.Join(got, ",") != "hunt,improve,free" {
		t.Fatalf("rotation = %v", got)
	}
	if name := integrationBranchName("/x/Vie Lift", "abcdef"); name != "atlas/vie-lift-abcd/acceptees" {
		t.Fatalf("branche = %s", name)
	}
	p := &Proposal{Number: 12, Title: "Le minuteur ne s’arrête pas !"}
	if got := proposalBranchName("atlas/vie-lift-abcd/acceptees", p); got != "atlas/vie-lift-abcd/p12-le-minuteur-ne-s-arrete-pas" {
		t.Fatalf("branche de proposition = %s", got)
	}
}

func TestProposalCreateRequiresGit(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), nil, Options{AccountsDir: filepath.Join(t.TempDir(), "absent")})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()
	_, err = mgr.Create(CreateRequest{ProjectDir: t.TempDir(), Workers: []WorkerInput{{CLI: CLIClaude, Enabled: true}}, Proposal: &ProposalConfig{Missions: []string{"hunt"}}})
	if !errors.Is(err, ErrInvalid) {
		t.Fatalf("un dossier sans git doit être refusé : %v", err)
	}
}

// The whole relay: leads ranked and auto-approved, fixes on their own branch,
// checks by Atlas, cross-review by another agent, then accept, reject and
// retouch, until nothing is left to find.
func TestProposalLoopEndToEnd(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", threeLeads)
	headBefore := runGit(t, e.project, "rev-parse", "HEAD")
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 4, CrossReview: true, MaxWaiting: 3})
	if loop.Mode != ModeProposals || loop.Proposal.IntegrationBranch == "" || loop.RotationMode != "each" {
		t.Fatalf("boucle mal créée : %+v", loop)
	}
	integ := loop.Proposal.IntegrationBranch

	cur := e.waitFor(loop.ID, "deux propositions à décider", func(l *Loop) bool { return countStage(l.Proposals, StageDecide, true) == 2 })
	low := byTitle(cur, "Faute dans les réglages")
	high := byTitle(cur, "Jeton dans les logs")
	mid := byTitle(cur, "Minuteur qui continue")
	if low == nil || high == nil || mid == nil {
		t.Fatalf("pistes = %v", summarize(cur.Proposals))
	}
	if low.Stage != StageFound || low.AutoApproved {
		t.Fatalf("la piste 2/5 doit attendre ton accord : %+v", low)
	}
	if !high.AutoApproved || !mid.AutoApproved || high.Kind != "sécurité" {
		t.Fatalf("les pistes 4/5 et 5/5 partent seules en correction : %+v / %+v", high, mid)
	}
	// The most important proposal is fixed first.
	var fixes []string
	for _, it := range cur.Iterations {
		if it.Action == ActionFix {
			fixes = append(fixes, it.ProposalID)
		}
	}
	if len(fixes) < 2 || fixes[0] != high.ID {
		t.Fatalf("ordre des correctifs = %v, attendu %s en premier", fixes, high.ID)
	}
	for _, p := range []*Proposal{high, mid} {
		if p.Checks == nil || !p.Checks.Passed || len(p.Files) != 1 || p.Fix == nil {
			t.Fatalf("correctif incomplet : %+v", p)
		}
		if len(p.Reviews) != 1 || p.Reviews[0].By == p.FixedBy || p.Reviews[0].SameAgent {
			t.Fatalf("la relecture doit venir d’un autre agent : %+v", p)
		}
		if !branchExists(e.project, p.Branch) || !strings.HasPrefix(p.Branch, strings.TrimSuffix(integ, "acceptees")) {
			t.Fatalf("branche absente : %s", p.Branch)
		}
		if _, err := os.Stat(filepath.Join(p.Worktree, "reviewer_was_here.txt")); !os.IsNotExist(err) {
			t.Fatal("les modifications du relecteur doivent être effacées")
		}
	}
	// The user's checkout never moves.
	if runGit(t, e.project, "rev-parse", "HEAD") != headBefore || runGit(t, e.project, "status", "--porcelain") != "" || runGit(t, e.project, "rev-parse", "--abbrev-ref", "HEAD") != "main" {
		t.Fatal("le dossier du projet ne doit pas changer")
	}
	diff, err := e.mgr.ProposalDiff(loop.ID, high.ID, "", true)
	if err != nil || !strings.Contains(diff.Diff, "fix_"+strconv.Itoa(high.Number)+".txt") {
		t.Fatalf("diff = %+v, %v", diff, err)
	}

	// Accept merges into the integration branch only.
	if _, err := e.act(loop.ID, high, "accept", ""); err != nil {
		t.Fatalf("accepter : %v", err)
	}
	if got := runGit(t, e.project, "show", integ+":fix_"+strconv.Itoa(high.Number)+".txt"); got != "correctif "+strconv.Itoa(high.Number) {
		t.Fatalf("contenu fusionné = %q", got)
	}
	cur = e.get(loop.ID)
	accepted := byTitle(cur, high.Title)
	if accepted.Status != ProposalAccepted || accepted.MergeCommit == "" || branchExists(e.project, high.Branch) {
		t.Fatalf("acceptation incomplète : %+v", accepted)
	}
	if _, err := os.Stat(high.Worktree); !os.IsNotExist(err) {
		t.Fatal("le dossier de la proposition acceptée doit disparaître")
	}
	if runGit(t, e.project, "rev-parse", "HEAD") != headBefore {
		t.Fatal("accepter ne touche pas la branche de l’utilisateur")
	}
	diff, err = e.mgr.ProposalDiff(loop.ID, high.ID, "", true)
	if err != nil || !strings.Contains(diff.Diff, "fix_") {
		t.Fatalf("le diff reste lisible après fusion : %+v, %v", diff, err)
	}
	if _, err := e.act(loop.ID, high, "accept", ""); !errors.Is(err, ErrConflict) {
		t.Fatal("une proposition ne s’accepte qu’une fois")
	}

	// Reject deletes the branch and teaches the loop.
	if _, err := e.act(loop.ID, mid, "reject", "Pas maintenant, trop risqué"); err != nil {
		t.Fatal(err)
	}
	cur = e.get(loop.ID)
	if branchExists(e.project, mid.Branch) || byTitle(cur, mid.Title).Status != ProposalRejected {
		t.Fatal("refuser supprime la branche")
	}
	prompt := buildDiscoveryPrompt(*cur, "hunt")
	if !strings.Contains(prompt, "Minuteur qui continue — raison : Pas maintenant, trop risqué") || !strings.Contains(cur.Memory, "Refusée") {
		t.Fatalf("le refus doit guider les prochaines recherches :\n%s", prompt)
	}

	// A 2/5 lead waits for approval, has no review, and can be retouched.
	if _, err := e.act(loop.ID, low, "approve", ""); err != nil {
		t.Fatal(err)
	}
	cur = e.waitFor(loop.ID, "la piste 2/5 à décider", func(l *Loop) bool { return byTitle(l, low.Title).Stage == StageDecide })
	if p := byTitle(cur, low.Title); len(p.Reviews) != 0 || p.ReviewsNeeded != 0 {
		t.Fatalf("une piste 2/5 n’a pas de relecture : %+v", p)
	}
	if _, err := e.mgr.SetInstruction(loop.ID, "Ne touche jamais au dossier server/", "", true); err != nil {
		t.Fatal(err)
	}
	if _, err := e.act(loop.ID, low, "retouch", "Ajoute un commentaire"); err != nil {
		t.Fatal(err)
	}
	cur = e.waitFor(loop.ID, "la retouche", func(l *Loop) bool {
		p := byTitle(l, low.Title)
		return p.Stage == StageDecide && p.RetouchNote == ""
	})
	data, _ := os.ReadFile(filepath.Join(e.ctl, "fixprompt-"+strconv.Itoa(low.Number)))
	if !strings.Contains(string(data), "Ajoute un commentaire") || !strings.Contains(string(data), "Ne touche jamais au dossier server/") {
		t.Fatalf("la remarque de retouche et les consignes durables doivent arriver à l’agent :\n%s", data)
	}
	if _, err := e.act(loop.ID, byTitle(cur, low.Title), "accept", ""); err != nil {
		t.Fatal(err)
	}

	// Nothing left: the loop ends by itself.
	cur = e.waitFor(loop.ID, "la fin de la boucle", func(l *Loop) bool { return l.Status == StatusCompleted })
	if cur.Outcome != "waiting_work" {
		t.Fatalf("issue = %q", cur.Outcome)
	}
	if _, err := os.Stat(filepath.Join(e.mgr.scoutPath(loop.ID), "stray.txt")); !os.IsNotExist(err) {
		t.Fatal("le dossier d’exploration doit être remis à zéro après chaque recherche")
	}

	// Persistence across a restart.
	reloaded, err := NewManager(e.dataDir, nil, Options{AccountsDir: filepath.Join(t.TempDir(), "absent")})
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Shutdown()
	got, err := reloaded.Get(loop.ID, "", true)
	if err != nil || len(got.Proposals) != 3 || got.Proposal.IntegrationBranch != integ || got.Proposal.NextNumber != 3 {
		t.Fatalf("rechargement = %+v, %v", got, err)
	}

	// Deleting the loop removes its folders and pending branches, never the accepted work.
	if err := reloaded.Delete(loop.ID, "", true); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(reloaded.loopWorktreesDir(loop.ID)); !os.IsNotExist(err) {
		t.Fatal("les dossiers de la boucle doivent disparaître")
	}
	if !branchExists(e.project, integ) {
		t.Fatal("la branche des propositions acceptées est conservée")
	}
}

const oneLead = `ATLAS_LEADS [{"kind":"bug","title":"Bug unique","problem":"p","proof":"x","change":"c","importance":4,"importance_why":"w"}]`

func TestProposalPauseAndResumeRunningAction(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", oneLead)
	e.ctlFile("sleep-1", "30")
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false})
	e.waitFor(loop.ID, "le correctif en cours", func(l *Loop) bool { r := runningOn(l, "p1"); return r != nil && r.Phase == PhaseFixing })
	time.Sleep(200 * time.Millisecond)
	start := time.Now()
	p := &Proposal{ID: "p1"}
	if _, err := e.act(loop.ID, p, "pause", ""); err != nil {
		t.Fatal(err)
	}
	cur := e.waitFor(loop.ID, "l’arrêt de l’action", func(l *Loop) bool { return runningOn(l, "p1") == nil })
	if time.Since(start) > 10*time.Second {
		t.Fatal("la pause doit couper l’agent tout de suite")
	}
	got := findProposal(cur, "p1")
	if !got.Paused || got.PausedReason != "user" || got.Stage != StageFixing || !got.Interrupted {
		t.Fatalf("proposition après pause : %+v", got)
	}
	if _, err := os.Stat(filepath.Join(got.Worktree, "partial_1.txt")); err != nil {
		t.Fatal("le travail partiel est conservé pendant la pause")
	}
	if _, err := e.act(loop.ID, p, "pause", ""); err != nil {
		t.Fatal("remettre en pause une proposition en pause reste possible")
	}
	os.Remove(filepath.Join(e.ctl, "sleep-1"))
	if _, err := e.act(loop.ID, p, "resume", ""); err != nil {
		t.Fatal(err)
	}
	cur = e.waitFor(loop.ID, "la reprise", func(l *Loop) bool { return stageOf(l, "p1") == StageDecide })
	got = findProposal(cur, "p1")
	if got.Interrupted || got.Paused {
		t.Fatalf("après reprise : %+v", got)
	}
	data, _ := os.ReadFile(filepath.Join(e.ctl, "fixprompt-1"))
	if !strings.Contains(string(data), "modifications partielles") {
		t.Fatal("l’agent qui reprend doit savoir qu’un travail partiel existe")
	}
	if _, err := e.act(loop.ID, p, "resume", ""); !errors.Is(err, ErrConflict) {
		t.Fatal("reprendre une proposition qui n’est pas en pause doit échouer")
	}
}

func TestProposalMaxWaitingHoldsTheRelay(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", threeLeads)
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false, MaxWaiting: 1})
	cur := e.waitFor(loop.ID, "l’attente de décision", func(l *Loop) bool { return l.Phase == PhaseWaitingDecision })
	if countStage(cur.Proposals, StageDecide, true) != 1 {
		t.Fatalf("une seule proposition doit attendre : %v", summarize(cur.Proposals))
	}
	first := byTitle(cur, "Jeton dans les logs")
	if first.Stage != StageDecide {
		t.Fatalf("la 5/5 doit arriver en premier : %v", summarize(cur.Proposals))
	}
	passes := len(cur.Iterations)
	time.Sleep(400 * time.Millisecond)
	if again := e.get(loop.ID); len(again.Iterations) != passes || again.Status != StatusRunning {
		t.Fatal("le relais doit attendre tes décisions sans travailler")
	}
	if _, err := e.act(loop.ID, first, "accept", ""); err != nil {
		t.Fatal(err)
	}
	cur = e.waitFor(loop.ID, "la suite du relais", func(l *Loop) bool {
		return byTitle(l, "Minuteur qui continue").Stage == StageDecide
	})
	if byTitle(cur, "Faute dans les réglages").Stage == StageDecide {
		t.Fatal("la 2/5 passe après la 4/5")
	}
}

func TestProposalSettingsLive(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", threeLeads)
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 0, CrossReview: false, MaxWaiting: 5})
	cur := e.waitFor(loop.ID, "trois pistes en attente", func(l *Loop) bool { return countStage(l.Proposals, StageFound, true) == 3 })
	low := byTitle(cur, "Faute dans les réglages")
	if _, err := e.mgr.ProposalAction(ProposalActionRequest{LoopID: loop.ID, ProposalID: low.ID, Action: "importance", Importance: 0}, "", true); !errors.Is(err, ErrInvalid) {
		t.Fatal("importance hors bornes refusée")
	}
	if _, err := e.mgr.ProposalAction(ProposalActionRequest{LoopID: loop.ID, ProposalID: low.ID, Action: "importance", Importance: 5}, "", true); err != nil {
		t.Fatal(err)
	}
	threshold := 5
	if _, err := e.mgr.UpdateProposalSettings(ProposalSettingsRequest{ID: loop.ID, AutoAcceptLeads: &threshold}, "", true); err != nil {
		t.Fatal(err)
	}
	cur = e.get(loop.ID)
	if p := byTitle(cur, low.Title); p.Stage == StageFound || !p.ImportanceByUser || !p.AutoApproved {
		t.Fatalf("la piste remontée à 5/5 part seule : %+v", p)
	}
	if p := byTitle(cur, "Minuteur qui continue"); p.Stage != StageFound {
		t.Fatal("la 4/5 attend toujours sous un seuil de 5")
	}
	if _, err := e.act(loop.ID, byTitle(cur, "Minuteur qui continue"), "ignore", "doublon"); err != nil {
		t.Fatal(err)
	}
	if p := byTitle(e.get(loop.ID), "Minuteur qui continue"); p.Status != ProposalIgnored || p.RejectReason != "doublon" {
		t.Fatalf("piste ignorée : %+v", p)
	}
	bad := 0
	if _, err := e.mgr.UpdateProposalSettings(ProposalSettingsRequest{ID: loop.ID, MaxWaiting: &bad}, "", true); !errors.Is(err, ErrInvalid) {
		t.Fatal("au moins une proposition en attente")
	}
}

func TestProposalVerificationFailureAndReviewRejection(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", oneLead)
	e.ctlFile("verify-fail", "1")
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: true})
	cur := e.waitFor(loop.ID, "la décision après deux échecs", func(l *Loop) bool { return stageOf(l, "p1") == StageDecide })
	p := findProposal(cur, "p1")
	if p.FixAttempts != maxFixAttempts || p.Checks == nil || p.Checks.Passed || len(p.Reviews) != 0 {
		t.Fatalf("après deux échecs, tu décides sans relecture : %+v", p)
	}
	data, _ := os.ReadFile(filepath.Join(e.ctl, "fixprompt-1"))
	if !strings.Contains(string(data), "FAIL: test cassé") {
		t.Fatal("le second agent doit voir l’échec observé par Atlas")
	}

	// Retouch with passing tests, then two review rejections.
	os.Remove(filepath.Join(e.ctl, "verify-fail"))
	e.ctlFile("review-1", "reject\nreject\n")
	if _, err := e.act(loop.ID, p, "retouch", ""); err != nil {
		t.Fatal(err)
	}
	cur = e.waitFor(loop.ID, "la décision après deux rejets", func(l *Loop) bool {
		q := findProposal(l, "p1")
		return q != nil && q.Stage == StageDecide && q.ReviewRejections == maxReviewRejections
	})
	p = findProposal(cur, "p1")
	if len(p.Reviews) != 1 || p.Reviews[0].Verdict != "reject" {
		t.Fatalf("le dernier rejet reste visible : %+v", p.Reviews)
	}
	data, _ = os.ReadFile(filepath.Join(e.ctl, "fixprompt-1"))
	if !strings.Contains(string(data), "Relecture de") {
		t.Fatal("le correcteur doit recevoir la note du relecteur")
	}
}

func TestProposalConflictOnAcceptGoesBackToFix(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("shared", "1")
	e.ctlFile("leads", `ATLAS_LEADS [{"title":"Premier","importance":5},{"title":"Second","importance":4}]`)
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false})
	cur := e.waitFor(loop.ID, "deux propositions", func(l *Loop) bool { return countStage(l.Proposals, StageDecide, true) == 2 })
	first, second := byTitle(cur, "Premier"), byTitle(cur, "Second")
	if _, err := e.act(loop.ID, first, "accept", ""); err != nil {
		t.Fatal(err)
	}
	if _, err := e.act(loop.ID, second, "accept", ""); !errors.Is(err, ErrConflict) {
		t.Fatalf("la seconde fusion doit être en conflit : %v", err)
	}
	cur = e.get(loop.ID)
	if p := byTitle(cur, "Second"); p.Stage != StageFixing && p.Stage != StageDecide {
		t.Fatalf("la proposition repart en correction : %+v", p)
	}
	cur = e.waitFor(loop.ID, "la résolution du conflit", func(l *Loop) bool {
		p := byTitle(l, "Second")
		return p.Stage == StageDecide && !p.NeedsSync
	})
	if _, err := e.act(loop.ID, byTitle(cur, "Second"), "accept", ""); err != nil {
		t.Fatalf("après résolution : %v", err)
	}
	integ := cur.Proposal.IntegrationBranch
	if got := runGit(t, e.project, "show", integ+":shared.txt"); !strings.Contains(got, "fusion 2") {
		t.Fatalf("shared.txt = %q", got)
	}
}

func TestProposalRejectWhileRunningAndNoChange(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", `ATLAS_LEADS [{"title":"Long","importance":5},{"title":"Inexistant","importance":4}]`)
	e.ctlFile("sleep-1", "30")
	e.ctlFile("nochange-2", "1")
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false})
	e.waitFor(loop.ID, "le correctif long", func(l *Loop) bool { return runningOn(l, "p1") != nil })
	time.Sleep(200 * time.Millisecond)
	if _, err := e.act(loop.ID, &Proposal{ID: "p1"}, "reject", "abandon"); err != nil {
		t.Fatal(err)
	}
	cur := e.waitFor(loop.ID, "l’abandon et la proposition vide", func(l *Loop) bool {
		p2 := findProposal(l, "p2")
		return p2 != nil && p2.Status == ProposalDropped && runningOn(l, "p1") == nil
	})
	p1 := findProposal(cur, "p1")
	if p1.Status != ProposalRejected {
		t.Fatalf("p1 = %+v", p1)
	}
	e.waitFor(loop.ID, "la suppression de la branche abandonnée", func(l *Loop) bool { return !branchExists(e.project, p1.Branch) })
	p2 := findProposal(cur, "p2")
	if !strings.Contains(p2.LastError, "rien modifié") {
		t.Fatalf("une proposition sans changement est abandonnée : %+v", p2)
	}
	e.waitFor(loop.ID, "la suppression de la branche vide", func(l *Loop) bool { return !branchExists(e.project, p2.Branch) })
}

func TestProposalRateLimitedAgentIsSkipped(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", oneLead)
	e.ctlFile("ratelimit-claude", "1")
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: true})
	cur := e.waitFor(loop.ID, "le correctif par codex", func(l *Loop) bool { return stageOf(l, "p1") == StageDecide })
	p := findProposal(cur, "p1")
	if p.FixedBy != CLICodex || len(p.Reviews) != 1 || !p.Reviews[0].SameAgent {
		t.Fatalf("seul codex travaille ; il relit son propre correctif : %+v", p)
	}
	w := findWorkerByID(cur, CLIClaude)
	if w.Status != WorkerRateLimited || w.ResetAt == nil {
		t.Fatalf("claude doit être en attente de quota : %+v", w)
	}
}

func TestProposalActionsAreScopedToProposalsLoops(t *testing.T) {
	e := newProposalEnv(t)
	classic, err := e.mgr.Create(CreateRequest{ProjectDir: e.project, CLI: CLIClaude, Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := e.mgr.ProposalAction(ProposalActionRequest{LoopID: classic.ID, ProposalID: "p1", Action: "accept"}, "", true); !errors.Is(err, ErrInvalid) {
		t.Fatalf("une boucle classique n’a pas de propositions : %v", err)
	}
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}})
	if _, err := e.mgr.ProposalAction(ProposalActionRequest{LoopID: loop.ID, ProposalID: "p9", Action: "accept"}, "", true); !errors.Is(err, ErrNotFound) {
		t.Fatalf("proposition inconnue : %v", err)
	}
	loop.OwnerID = "alice"
	e.mgr.mu.Lock()
	e.mgr.loops[loop.ID].OwnerID = "alice"
	e.mgr.mu.Unlock()
	if _, err := e.mgr.ProposalAction(ProposalActionRequest{LoopID: loop.ID, ProposalID: "p1", Action: "pause"}, "bob", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("un autre compte ne décide pas : %v", err)
	}
	if _, err := e.mgr.ProposalDiff(loop.ID, "p1", "bob", false); !errors.Is(err, ErrForbidden) {
		t.Fatalf("un autre compte ne lit pas le diff : %v", err)
	}
}

func TestMergeRefusesCheckedOutIntegrationBranch(t *testing.T) {
	e := newProposalEnv(t)
	runGit(t, e.project, "branch", "atlas/x/acceptees")
	runGit(t, e.project, "checkout", "-q", "-b", "atlas/x/p1-a")
	os.WriteFile(filepath.Join(e.project, "a.txt"), []byte("a"), 0o644)
	runGit(t, e.project, "add", "-A")
	runGit(t, e.project, "commit", "-q", "-m", "a")
	runGit(t, e.project, "checkout", "-q", "atlas/x/acceptees")
	if _, err := mergeIntoIntegration(e.project, "atlas/x/acceptees", "atlas/x/p1-a", "m"); !errors.Is(err, ErrConflict) {
		t.Fatalf("une branche ouverte ne doit pas bouger sous l’utilisateur : %v", err)
	}
	runGit(t, e.project, "checkout", "-q", "main")
	commit, err := mergeIntoIntegration(e.project, "atlas/x/acceptees", "atlas/x/p1-a", "m")
	if err != nil || runGit(t, e.project, "rev-parse", "atlas/x/acceptees") != commit {
		t.Fatalf("fusion : %v", err)
	}
	if parents := runGit(t, e.project, "rev-list", "--parents", "-n", "1", commit); len(strings.Fields(parents)) != 3 {
		t.Fatal("chaque acceptation laisse un commit de fusion")
	}
}

func TestDiscoveryKeepsTheMostImportantLeads(t *testing.T) {
	m := &Manager{}
	loop := &Loop{Proposal: &ProposalConfig{AutoAcceptLeads: 5}, Proposals: []Proposal{{Title: "Déjà connue", Stage: StageDone, Status: ProposalRejected}}}
	res := actionResult{leads: []leadReport{
		{Title: "Détail", Importance: 1.0},
		{Title: "Déjà  connue !", Importance: 5.0},
		{Title: "Moyenne", Importance: 3.0},
		{Title: "Critique", Importance: 5.0},
		{Title: "Basse", Importance: 2.0},
	}}
	m.applyDiscoveryLocked(loop, res, "claude", "hunt", false, time.Now())
	var got []string
	for _, p := range loop.Proposals[1:] {
		got = append(got, p.Title+"/"+p.Stage)
	}
	if strings.Join(got, ",") != "Critique/fixing,Moyenne/found,Basse/found" {
		t.Fatalf("pistes gardées = %v", got)
	}
	if loop.Proposal.NextNumber != 3 || loop.Proposal.EmptyDiscoveries != 0 || loop.Proposal.DiscoveryRuns != 1 {
		t.Fatalf("compteurs = %+v", loop.Proposal)
	}
	m.applyDiscoveryLocked(loop, actionResult{leads: nil}, "claude", "hunt", false, time.Now())
	if loop.Proposal.EmptyDiscoveries != 1 {
		t.Fatal("une recherche vide est comptée")
	}
}

func TestNewLoopSerializesEmptyIterationsAsList(t *testing.T) {
	mgr, err := NewManager(t.TempDir(), nil, Options{AccountsDir: filepath.Join(t.TempDir(), "absent")})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()
	loop, err := mgr.Create(CreateRequest{ProjectDir: t.TempDir(), CLI: CLIClaude, Prompt: "x"})
	if err != nil {
		t.Fatal(err)
	}
	data, _ := json.Marshal(loop)
	if !strings.Contains(string(data), `"iterations":[]`) {
		t.Fatalf("une boucle neuve doit avoir une liste de passes vide, pas null : %s", data)
	}
}

func TestProposalLoopPauseEditRestartAndResume(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", oneLead)
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false, MaxWaiting: 1})
	e.waitFor(loop.ID, "l’attente de décision", func(l *Loop) bool { return l.Phase == PhaseWaitingDecision })

	// The whole relay pauses at once while it waits, and keeps the proposal.
	if _, err := e.mgr.Pause(loop.ID, "", true); err != nil {
		t.Fatal(err)
	}
	cur := e.waitFor(loop.ID, "la pause de la boucle", func(l *Loop) bool { return l.Status == StatusPaused })
	if stageOf(cur, "p1") != StageDecide {
		t.Fatal("la pause garde les propositions")
	}
	// Decisions still work on a paused loop.
	if _, err := e.mgr.ProposalAction(ProposalActionRequest{LoopID: loop.ID, ProposalID: "p1", Action: "importance", Importance: 2}, "", true); err != nil {
		t.Fatal(err)
	}

	// Editing keeps the branch and the numbering, and changes the settings.
	edited, err := e.mgr.Update(UpdateRequest{
		ID:           loop.ID,
		Workers:      []WorkerInput{{CLI: CLICodex, Enabled: true}, {CLI: CLIAgy, Enabled: true}},
		Proposal:     &ProposalConfig{Missions: []string{"security"}, FreeText: "libre", AutoAcceptLeads: 0, MaxWaiting: 4, CrossReview: true},
		RotationMode: "quota",
		DelaySeconds: -1,
	}, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if edited.Mode != ModeProposals || edited.Proposal.IntegrationBranch != loop.Proposal.IntegrationBranch || edited.Proposal.NextNumber != 1 ||
		edited.Proposal.MaxWaiting != 4 || edited.RotationMode != "quota" || len(edited.Workers) != 2 || !strings.Contains(edited.Prompt, "Sécurité") {
		t.Fatalf("modification = %+v", edited)
	}
	if _, err := e.mgr.Update(UpdateRequest{ID: loop.ID, Proposal: &ProposalConfig{}}, "", true); !errors.Is(err, ErrInvalid) {
		t.Fatal("une boucle sans mission est refusée")
	}

	// A restart of the server keeps everything; the loop resumes on Start.
	e.mgr.Shutdown()
	reloaded, err := NewManager(e.dataDir, nil, Options{AccountsDir: filepath.Join(t.TempDir(), "absent")})
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Shutdown()
	got, err := reloaded.Get(loop.ID, "", true)
	if err != nil || got.Status != StatusPaused || got.ActiveProposalID != "" || findProposal(got, "p1").Importance != 2 {
		t.Fatalf("après redémarrage : %+v, %v", got, err)
	}
	if _, err := reloaded.Start(loop.ID, "", true); err != nil {
		t.Fatal(err)
	}
	e.mgr = reloaded
	e.waitFor(loop.ID, "la reprise après redémarrage", func(l *Loop) bool { return l.Status == StatusRunning && l.Phase == PhaseWaitingDecision })
}

func TestProposalLoopStoppedDuringAnActionResumesIt(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", oneLead)
	e.ctlFile("sleep-1", "30")
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false})
	e.waitFor(loop.ID, "le correctif", func(l *Loop) bool { return runningOn(l, "p1") != nil })
	time.Sleep(200 * time.Millisecond)
	if _, err := e.mgr.Stop(loop.ID, "", true); err != nil {
		t.Fatal(err)
	}
	cur := e.waitFor(loop.ID, "l’arrêt", func(l *Loop) bool { return l.Status == StatusStopped })
	p := findProposal(cur, "p1")
	if p.Stage != StageFixing || !p.Interrupted || p.Paused {
		t.Fatalf("arrêter la boucle laisse la proposition en correction : %+v", p)
	}
	os.Remove(filepath.Join(e.ctl, "sleep-1"))
	if _, err := e.mgr.Start(loop.ID, "", true); err != nil {
		t.Fatal(err)
	}
	e.waitFor(loop.ID, "la reprise du correctif", func(l *Loop) bool { return stageOf(l, "p1") == StageDecide })
}

func TestProposalHandlers(t *testing.T) {
	e := newProposalEnv(t)
	h := NewHandler(e.mgr)
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}})
	call := func(handler http.HandlerFunc, method, url, body string) *httptest.ResponseRecorder {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest(method, url, bytes.NewBufferString(body)))
		return rec
	}
	cases := []struct {
		name string
		rec  *httptest.ResponseRecorder
		code int
	}{
		{"action sans proposition", call(h.ProposalAction, http.MethodPost, "/api/loops/proposal", `{"loop_id":"`+loop.ID+`","action":"accept"}`), http.StatusBadRequest},
		{"action JSON invalide", call(h.ProposalAction, http.MethodPost, "/api/loops/proposal", `{`), http.StatusBadRequest},
		{"action inconnue", call(h.ProposalAction, http.MethodPost, "/api/loops/proposal", `{"loop_id":"`+loop.ID+`","proposal_id":"p9","action":"x"}`), http.StatusNotFound},
		{"boucle inconnue", call(h.ProposalAction, http.MethodPost, "/api/loops/proposal", `{"loop_id":"nope","proposal_id":"p1","action":"pause"}`), http.StatusNotFound},
		{"réglages invalides", call(h.ProposalSettings, http.MethodPost, "/api/loops/proposal-settings", `{"id":"`+loop.ID+`","max_waiting":99}`), http.StatusBadRequest},
		{"réglages valides", call(h.ProposalSettings, http.MethodPost, "/api/loops/proposal-settings", `{"id":"`+loop.ID+`","auto_accept_leads":2,"cross_review":false}`), http.StatusOK},
		{"diff sans paramètres", call(h.ProposalDiff, http.MethodGet, "/api/loops/proposal-diff", ""), http.StatusBadRequest},
		{"diff inconnu", call(h.ProposalDiff, http.MethodGet, "/api/loops/proposal-diff?id="+loop.ID+"&proposal=p9", ""), http.StatusNotFound},
	}
	for _, c := range cases {
		if c.rec.Code != c.code {
			t.Errorf("%s : code %d, attendu %d (%s)", c.name, c.rec.Code, c.code, c.rec.Body.String())
		}
	}
	got := e.get(loop.ID)
	if got.Proposal.AutoAcceptLeads != 2 || got.Proposal.CrossReview {
		t.Fatalf("réglages = %+v", got.Proposal)
	}
	meta := call(h.Meta, http.MethodGet, "/api/loops/meta", "")
	if !strings.Contains(meta.Body.String(), `"missions":[{"id":"improve"`) || strings.Contains(meta.Body.String(), "Instruction") {
		t.Fatalf("les missions sont publiées sans leurs consignes internes : %s", meta.Body.String())
	}
}

func TestProposalAgentsWorkInParallel(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", threeLeads)
	for n := 1; n <= 3; n++ {
		e.ctlFile("sleep-"+strconv.Itoa(n), "2")
	}
	start := time.Now()
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false, MaxWaiting: 5}, CLIClaude, CLICodex, CLIAgy)
	maxSeen := 0
	workers := map[string]bool{}
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		l := e.get(loop.ID)
		if len(l.Running) > maxSeen {
			maxSeen = len(l.Running)
			workers = map[string]bool{}
			for _, r := range l.Running {
				workers[r.WorkerID] = true
			}
		}
		if countStage(l.Proposals, StageDecide, true) == 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if maxSeen != 3 || len(workers) != 3 {
		t.Fatalf("trois agents différents doivent travailler en même temps : %d actions, %v", maxSeen, workers)
	}
	cur := e.get(loop.ID)
	if countStage(cur.Proposals, StageDecide, true) != 3 {
		t.Fatalf("propositions = %v", summarize(cur.Proposals))
	}
	if elapsed := time.Since(start); elapsed > 5*time.Second {
		t.Fatalf("trois correctifs de 2 s en parallèle ont pris %s", elapsed)
	}
	for _, p := range cur.Proposals {
		if !branchExists(e.project, p.Branch) || p.Checks == nil || !p.Checks.Passed {
			t.Fatalf("chaque correctif a sa branche et ses tests : %+v", p)
		}
	}
	// Accepting them one after the other merges all three.
	for _, p := range cur.Proposals {
		if _, err := e.act(loop.ID, &Proposal{ID: p.ID}, "accept", ""); err != nil {
			t.Fatalf("accepter %s : %v", p.ID, err)
		}
	}
	integ := cur.Proposal.IntegrationBranch
	for _, p := range cur.Proposals {
		runGit(t, e.project, "cat-file", "-e", integ+":fix_"+strconv.Itoa(p.Number)+".txt")
	}
}

func TestProposalParallelLimit(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", threeLeads)
	for n := 1; n <= 3; n++ {
		e.ctlFile("sleep-"+strconv.Itoa(n), "1")
	}
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false, MaxWaiting: 5, MaxParallel: 1}, CLIClaude, CLICodex, CLIAgy)
	deadline := time.Now().Add(20 * time.Second)
	for time.Now().Before(deadline) {
		l := e.get(loop.ID)
		if len(l.Running) > 1 {
			t.Fatalf("un seul agent à la fois : %+v", l.Running)
		}
		if countStage(l.Proposals, StageDecide, true) == 3 {
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	two := 2
	if _, err := e.mgr.UpdateProposalSettings(ProposalSettingsRequest{ID: loop.ID, MaxParallel: &two}, "", true); err != nil {
		t.Fatal(err)
	}
	if e.get(loop.ID).Proposal.MaxParallel != 2 {
		t.Fatal("le parallélisme se règle en direct")
	}
	bad := -1
	if _, err := e.mgr.UpdateProposalSettings(ProposalSettingsRequest{ID: loop.ID, MaxParallel: &bad}, "", true); !errors.Is(err, ErrInvalid) {
		t.Fatal("valeur négative refusée")
	}
}

func TestProposalDisconnectedAccountIsSkippedThenComesBack(t *testing.T) {
	e := newProposalEnv(t)
	accounts := t.TempDir()
	writeFakeProfile(t, accounts, "11111111111111111111111111111111", "claude", "Aris Claude", "Aris")
	writeFakeProfile(t, accounts, "22222222222222222222222222222222", "codex", "Aris Codex", "Aris")
	loggedOut := filepath.Join(accounts, "11111111111111111111111111111111", "config", "logged-out")
	if err := os.WriteFile(loggedOut, nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mgr, err := NewManager(t.TempDir(), nil, Options{AccountsDir: accounts})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()
	e.mgr = mgr
	meta := mgr.MetaWith(true)
	if c := meta.Accounts[CLIClaude][0].Connected; c == nil || *c {
		t.Fatalf("le compte déconnecté est signalé : %+v", meta.Accounts[CLIClaude])
	}
	for _, sub := range meta.Subscriptions {
		if sub.ID == "claude:Aris" {
			t.Fatal("un compte déconnecté n'est pas proposé comme abonnement")
		}
	}
	e.ctlFile("leads", oneLead)
	loop, err := mgr.Create(CreateRequest{
		ProjectDir: e.project,
		Workers:    []WorkerInput{{CLI: CLIClaude, Person: "Aris", Enabled: true}, {CLI: CLICodex, Person: "Aris", Enabled: true}},
		Proposal:   &ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false},
		StartNow:   true,
	})
	if err != nil {
		t.Fatal(err)
	}
	cur := e.waitFor(loop.ID, "le correctif par Codex", func(l *Loop) bool { return stageOf(l, "p1") == StageDecide })
	if w := findWorkerByID(cur, "claude:Aris"); w.Status != WorkerDisconnected || !strings.Contains(w.LastError, "Compte claude · Aris déconnecté") {
		t.Fatalf("Claude est écarté avec un message clair : %+v", w)
	}
	for _, it := range cur.Iterations {
		if it.WorkerID == "claude:Aris" {
			t.Fatal("aucune passe sur un compte déconnecté")
		}
	}
	// Every account logged out: the relay waits for a login instead of failing.
	if err := os.WriteFile(filepath.Join(accounts, "22222222222222222222222222222222", "config", "logged-out"), nil, 0o600); err != nil {
		t.Fatal(err)
	}
	mgr.statusCache().Invalidate("22222222222222222222222222222222")
	if _, err := e.act(loop.ID, findProposal(cur, "p1"), "accept", ""); err != nil {
		t.Fatal(err)
	}
	e.waitFor(loop.ID, "l’attente d’une connexion", func(l *Loop) bool { return l.Phase == PhaseWaitingLogin && l.Status == StatusRunning })
	// Reconnected: the relay resumes by itself.
	os.Remove(loggedOut)
	mgr.statusCache().Invalidate("11111111111111111111111111111111")
	mgr.mu.Lock()
	signalWake(mgr.active[loop.ID])
	mgr.mu.Unlock()
	e.waitFor(loop.ID, "la reprise après reconnexion", func(l *Loop) bool {
		w := findWorkerByID(l, "claude:Aris")
		return w.Status != WorkerDisconnected && l.Phase != PhaseWaitingLogin
	})
}

func TestDeliverMergesAcceptedWorkIntoTheProjectBranch(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", oneLead)
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false})
	e.waitFor(loop.ID, "la proposition à décider", func(l *Loop) bool { return stageOf(l, "p1") == StageDecide })
	if _, err := e.act(loop.ID, &Proposal{ID: "p1"}, "accept", ""); err != nil {
		t.Fatal(err)
	}
	// A local change touching a file modified by the merge blocks it, untouched.
	if err := os.WriteFile(filepath.Join(e.project, "fix_1.txt"), []byte("en cours\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	head := runGit(t, e.project, "rev-parse", "HEAD")
	if _, err := e.mgr.Deliver(loop.ID, "", true); !errors.Is(err, ErrConflict) || !strings.Contains(err.Error(), "fix_1.txt") {
		t.Fatalf("un fichier local touché par la fusion bloque la fusion : %v", err)
	}
	if runGit(t, e.project, "rev-parse", "HEAD") != head {
		t.Fatal("rien n'est fusionné tant que le dossier a des modifications sur un fichier touché")
	}
	if err := os.Remove(filepath.Join(e.project, "fix_1.txt")); err != nil {
		t.Fatal(err)
	}
	got, err := e.mgr.Deliver(loop.ID, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if !findProposal(got, "p1").Delivered || got.Delivery == nil || got.Delivery.Target != "main" || got.Delivery.Merged == "" {
		t.Fatalf("livraison = %+v", got.Delivery)
	}
	if _, err := os.Stat(filepath.Join(e.project, "fix_1.txt")); err != nil {
		t.Fatal("le dossier du projet reçoit le correctif")
	}
	if parents := runGit(t, e.project, "rev-list", "--parents", "-n", "1", "HEAD"); len(strings.Fields(parents)) != 3 {
		t.Fatal("la fusion laisse un commit de fusion dans main")
	}
	// Nothing new: delivering again changes nothing.
	again, err := e.mgr.Deliver(loop.ID, "", true)
	if err != nil || runGit(t, e.project, "rev-parse", "HEAD") != again.Delivery.Merged {
		t.Fatalf("seconde livraison : %v", err)
	}
}

func TestDeliverIntoABranchNotCheckedOut(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("leads", oneLead)
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false})
	e.waitFor(loop.ID, "la proposition à décider", func(l *Loop) bool { return stageOf(l, "p1") == StageDecide })
	if _, err := e.act(loop.ID, &Proposal{ID: "p1"}, "accept", ""); err != nil {
		t.Fatal(err)
	}
	runGit(t, e.project, "checkout", "-q", "-b", "travail")
	if err := os.WriteFile(filepath.Join(e.project, "notes.txt"), []byte("brouillon\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	if _, err := e.mgr.Deliver(loop.ID, "", true); err != nil {
		t.Fatalf("main n'est ouverte nulle part : la fusion ne touche aucun dossier : %v", err)
	}
	runGit(t, e.project, "cat-file", "-e", "main:fix_1.txt")
	if _, err := os.Stat(filepath.Join(e.project, "fix_1.txt")); !os.IsNotExist(err) {
		t.Fatal("le dossier de l'utilisateur, sur une autre branche, n'est pas touché")
	}
	if data, _ := os.ReadFile(filepath.Join(e.project, "notes.txt")); string(data) != "brouillon\n" {
		t.Fatal("son travail en cours reste intact")
	}
}

func TestDeliverResolvesAConflictWithAnAgentThenMerges(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("shared", "1")
	e.ctlFile("leads", oneLead)
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false})
	e.waitFor(loop.ID, "la proposition à décider", func(l *Loop) bool { return stageOf(l, "p1") == StageDecide })
	if _, err := e.act(loop.ID, &Proposal{ID: "p1"}, "accept", ""); err != nil {
		t.Fatal(err)
	}
	// The project moved on the same lines meanwhile.
	if err := os.WriteFile(filepath.Join(e.project, "shared.txt"), []byte("base\nmodifié par l'utilisateur\n"), 0o644); err != nil {
		t.Fatal(err)
	}
	runGit(t, e.project, "commit", "-qam", "travail utilisateur")
	userHead := runGit(t, e.project, "rev-parse", "HEAD")
	got, err := e.mgr.Deliver(loop.ID, "", true)
	if err != nil {
		t.Fatal(err)
	}
	if got.Delivery.State != DeliveryResolving || strings.Join(got.Delivery.Conflicts, ",") != "shared.txt" {
		t.Fatalf("le conflit part en résolution : %+v", got.Delivery)
	}
	if runGit(t, e.project, "rev-parse", "HEAD") != userHead || runGit(t, e.project, "status", "--porcelain") != "" {
		t.Fatal("le dossier de l'utilisateur n'est jamais mis en conflit")
	}
	if _, err := e.mgr.Deliver(loop.ID, "", true); !errors.Is(err, ErrConflict) {
		t.Fatal("une seule résolution à la fois")
	}
	cur := e.waitFor(loop.ID, "la fusion après résolution", func(l *Loop) bool {
		return l.Delivery != nil && l.Delivery.State == "" && l.Delivery.Merged != ""
	})
	if !findProposal(cur, "p1").Delivered {
		t.Fatal("la proposition est livrée")
	}
	if data, _ := os.ReadFile(filepath.Join(e.project, "shared.txt")); string(data) != "base\nfusion intégrée\n" {
		t.Fatalf("main contient la résolution : %q", data)
	}
	if !isAncestor(e.project, userHead, "main") {
		t.Fatal("le travail de l'utilisateur est gardé")
	}
	if branchExists(e.project, integrationSyncBranch(cur.Proposal.IntegrationBranch)) {
		t.Fatal("la branche de résolution est supprimée")
	}
}

func TestDeliverResolutionThatFailsTheChecks(t *testing.T) {
	e := newProposalEnv(t)
	e.ctlFile("shared", "1")
	e.ctlFile("leads", oneLead)
	loop := e.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 1, CrossReview: false})
	e.waitFor(loop.ID, "la proposition à décider", func(l *Loop) bool { return stageOf(l, "p1") == StageDecide })
	if _, err := e.act(loop.ID, &Proposal{ID: "p1"}, "accept", ""); err != nil {
		t.Fatal(err)
	}
	os.WriteFile(filepath.Join(e.project, "shared.txt"), []byte("base\nautre\n"), 0o644)
	runGit(t, e.project, "commit", "-qam", "autre")
	userHead := runGit(t, e.project, "rev-parse", "HEAD")
	e.ctlFile("verify-fail", "1")
	if _, err := e.mgr.Deliver(loop.ID, "", true); err != nil {
		t.Fatal(err)
	}
	cur := e.waitFor(loop.ID, "l'échec de la résolution", func(l *Loop) bool { return l.Delivery != nil && l.Delivery.State == DeliveryFailed })
	if cur.Delivery.Checks == nil || cur.Delivery.Checks.Passed || runGit(t, e.project, "rev-parse", "main") != userHead {
		t.Fatalf("une résolution qui casse les tests n'est jamais fusionnée : %+v", cur.Delivery)
	}
}
