package autoloop

import (
	"context"
	"fmt"
	"regexp"
	"sort"
	"strings"
	"time"
)

/* ---------- Contrôle proposé ---------- */

// A loop without a check verifies nothing: every task comes out "unverified" and the
// only proof is what the agent says it ran. So when the user gave no check, Atlas
// looks for one: in the project's files at creation, then by asking the agents, who
// read the project anyway. Such a command is only a candidate. Atlas runs it on the
// base and adopts it if it passes; a candidate that fails is set aside and never
// becomes a lead, as a guessed command proves nothing about the project.

// States of a proposed check.
const (
	ProposalPending  = "pending"  // waits for its try on the base
	ProposalAdopted  = "adopted"  // passed on the base: it is the loop's check
	ProposalFailed   = "failed"   // failed on the base: set aside
	ProposalDeclined = "declined" // the user removed the check: ask nothing more
)

// maxCheckProposals bounds the candidates tried on a loop.
const maxCheckProposals = 3

// CheckProposal is a check command nobody has seen pass yet.
type CheckProposal struct {
	Command string `json:"command,omitempty"`
	// By names who proposed it, for the page and the journal.
	By string `json:"by,omitempty"`
	// Detected: found by Atlas in the project's files, not proposed by an agent.
	Detected bool   `json:"detected,omitempty"`
	Status   string `json:"status"`
	// Output is the end of the command's output when it failed on the base.
	Output string    `json:"output,omitempty"`
	Head   string    `json:"head,omitempty"` // the base commit it was tried on
	At     time.Time `json:"at"`
}

// wantsCheckProposal reports whether agents should be asked for a check command.
func (l *Loop) wantsCheckProposal() bool {
	if l.CheckCommand != "" || len(l.CheckRefused) >= maxCheckProposals {
		return false
	}
	return l.CheckProposal == nil || l.CheckProposal.Status == ProposalFailed
}

// checkPending reports a candidate that waits for its try: coding waits for it, so
// that the first tasks are checked too.
func (l *Loop) checkPending() bool {
	return l.CheckCommand == "" && l.CheckProposal != nil && l.CheckProposal.Status == ProposalPending
}

// checkAsk is added to the scouts' and the planner's instructions.
func checkAsk(l *Loop) string {
	if !l.wantsCheckProposal() {
		return "check_command : laisse une chaîne vide.\n"
	}
	var sb strings.Builder
	sb.WriteString("check_command : ce projet n’a pas de contrôle. Donne la commande qui lance ses tests existants depuis la racine du dépôt, installation des dépendances comprise, sur une copie neuve du projet (par exemple « cd web && npm ci && npm test »). Une seule ligne, des chemins relatifs seulement, rien qui dépende de ta machine. Atlas l’essaiera sur " + l.Base + " et ne l’adoptera que si elle réussit. Laisse une chaîne vide si le projet n’a pas de tests.")
	if len(l.CheckRefused) > 0 {
		sb.WriteString(" Déjà essayées, en échec sur " + l.Base + " : « " + strings.Join(l.CheckRefused, " » ; « ") + " ».")
	}
	sb.WriteString("\n")
	// Without the reason, agents propose the same command again with another ending:
	// the tries are few, and each one was lost on the same cause.
	if p := l.CheckProposal; p != nil && p.Status == ProposalFailed && strings.TrimSpace(p.Output) != "" {
		sb.WriteString("Fin de la sortie de « " + p.Command + " », la dernière essayée. Ne propose une commande que si elle évite cette cause d’échec ; tu ne peux pas modifier le projet pour la faire passer :\n```\n" + tailText(p.Output, 1500) + "\n```\n")
	}
	return sb.String()
}

var (
	// An absolute or home path: the command must work in any copy of the project.
	absolutePath = regexp.MustCompile(`(^|[\s='":;(|&])(/|~|\$HOME|\$\{HOME\})`)
	parentPath   = regexp.MustCompile(`(^|[\s='":;(|&/])\.\.(/|[\s'";)|&]|$)`)
	devNull      = strings.NewReplacer("/dev/null", "", "/dev/stderr", "", "/dev/stdout", "")
)

// proposalProblem says why a proposed command cannot be tried, or "" when it can.
func proposalProblem(command string) string {
	switch {
	case command == "":
		return "vide"
	case len(command) > 300 || strings.ContainsAny(command, "\n\r\x00"):
		return "trop longue ou sur plusieurs lignes"
	case absolutePath.MatchString(devNull.Replace(command)) || parentPath.MatchString(command):
		return "elle sort du dossier du projet"
	}
	// A command that cannot fail would mark every task as verified.
	switch first := strings.Fields(command)[0]; first {
	case "true", ":", "exit", "echo", "printf":
		if !strings.ContainsAny(command, "&;|") {
			return "elle ne vérifie rien"
		}
	}
	return ""
}

// proposeCheckLocked records a candidate given by an agent, or found by Atlas.
func (m *Manager) proposeCheckLocked(l *Loop, by string, detected bool, command string) {
	command = strings.TrimSpace(command)
	if !l.wantsCheckProposal() || command == "" {
		return
	}
	for _, refused := range l.CheckRefused {
		if refused == command {
			return
		}
	}
	if problem := proposalProblem(command); problem != "" {
		m.decide(l.ID, "contrôle", fmt.Sprintf("Contrôle proposé par %s non essayé (%s) : « %s ».", by, problem, shortText(command, 200)), 0)
		l.CheckRefused = append(l.CheckRefused, command)
		return
	}
	l.CheckProposal = &CheckProposal{Command: command, By: by, Detected: detected, Status: ProposalPending, At: m.opts.Now()}
	m.decide(l.ID, "contrôle", fmt.Sprintf("Contrôle proposé par %s : « %s ». Atlas l’essaie sur %s avant de l’adopter.", by, command, l.Base), 0)
}

// maybeProposalLocked starts the try of a pending candidate.
func (m *Manager) maybeProposalLocked(ctx context.Context, id string, run *loopRun, l *Loop) {
	if !l.checkPending() || run.checking {
		return
	}
	run.checking = true
	m.changed()
	run.wg.Add(1)
	go func() {
		defer run.wg.Done()
		m.tryProposal(ctx, id, run)
	}()
}

// tryProposal runs a candidate on the base. Passed: it becomes the loop's check.
// Failed: it is set aside with its output, and the loop goes on without a check.
func (m *Manager) tryProposal(ctx context.Context, loopID string, run *loopRun) {
	defer func() {
		m.mu.Lock()
		run.checking = false
		m.wakeLocked(loopID)
		m.mu.Unlock()
	}()
	m.mu.Lock()
	l, ok := m.loops[loopID]
	if !ok || !l.checkPending() {
		m.mu.Unlock()
		return
	}
	project, base, command := l.Project, l.Base, l.CheckProposal.Command
	m.mu.Unlock()

	fail := func(reason string) *Check { return &Check{Command: command, Output: reason, At: m.opts.Now()} }
	var c *Check
	head, err := revParse(project, "refs/heads/"+base)
	ws := m.wsPath(loopID, "atlas")
	if err == nil {
		err = ensureWorkspace(project, ws, head)
	}
	if err == nil {
		err = cleanTo(ws, head)
	}
	if err != nil {
		c = fail("Atlas n’a pas pu préparer une copie du projet : " + err.Error())
	} else {
		c = runCheck(ctx, ws, command, m.opts.CheckTimeout)
		_ = cleanTo(ws, head) // the command may have written files
	}
	if ctx.Err() != nil {
		return // the loop stops: the candidate is tried at the next start
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	l, ok = m.loops[loopID]
	// The user may have set a check, or changed the base, meanwhile.
	if !ok || !l.checkPending() || l.CheckProposal.Command != command || l.Base != base {
		return
	}
	now := m.opts.Now()
	p := l.CheckProposal
	p.Head, p.At = head, now
	if c.Passed {
		p.Status, p.Output = ProposalAdopted, ""
		l.CheckCommand = command
		// The base was just checked with this command: the sensor need not run it again.
		l.CheckedHead = head
		run.checkedAt = now
		text := fmt.Sprintf("Contrôle adopté : « %s », proposé par %s, réussi sur %s (%s). Atlas le lancera après chaque changement.", command, p.By, base, shortHash(head))
		m.decide(l.ID, "contrôle", text, 0)
		m.alertLocked(l, "check-adopted", "Contrôle adopté", fmt.Sprintf("« %s » : %s", l.Name, text))
	} else {
		p.Status, p.Output = ProposalFailed, tailText(c.Output, 2500)
		l.CheckRefused = append(l.CheckRefused, command)
		text := fmt.Sprintf("Contrôle « %s », proposé par %s, écarté : il échoue sur %s (%s). La boucle continue sans contrôle, ses tâches sortiront « non vérifiées ».", command, p.By, base, shortHash(head))
		m.decide(l.ID, "contrôle", text, 0)
		m.alertLocked(l, "check-refused", "Aucun contrôle sur cette boucle", fmt.Sprintf("« %s » : %s Donne une commande dans ses réglages.", l.Name, text))
	}
	l.Updated = now
	_ = m.saveLocked()
}

/* ---------- Détection dans les fichiers du projet ---------- */

// Folders that hold no tests of their own.
var noTestDirs = map[string]bool{
	"node_modules": true, "vendor": true, "dist": true, "build": true, "out": true, "target": true,
	"docs": true, "doc": true, "public": true, "static": true, "assets": true, "coverage": true, "tmp": true,
}

var plainDirName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]*$`)

// detectCheck reads the project's files at a commit, without running anything, and
// returns the command that runs its tests: the root's when the root has tests,
// otherwise those of its direct subfolders (three at most). "" when none is found.
func detectCheck(project, commit string) string {
	if cmd := dirTestCommand(project, commit, ""); cmd != "" {
		return cmd
	}
	out, err := git(project, "ls-tree", "-d", "--name-only", commit)
	if err != nil {
		return ""
	}
	dirs := strings.Split(strings.TrimSpace(out), "\n")
	sort.Strings(dirs)
	var parts []string
	for _, dir := range dirs {
		if len(parts) == 3 {
			break
		}
		if !plainDirName.MatchString(dir) || noTestDirs[strings.ToLower(dir)] {
			continue
		}
		if cmd := dirTestCommand(project, commit, dir); cmd != "" {
			parts = append(parts, "cd "+dir+" && "+cmd)
		}
	}
	if len(parts) <= 1 {
		return strings.Join(parts, "")
	}
	return "(" + strings.Join(parts, ") && (") + ")"
}

// dirTestCommand returns the test command of one folder of the project.
func dirTestCommand(project, commit, dir string) string {
	path := func(name string) string {
		if dir == "" {
			return commit + ":" + name
		}
		return commit + ":" + dir + "/" + name
	}
	has := func(name string) bool {
		_, err := git(project, "cat-file", "-e", path(name))
		return err == nil
	}
	if has("go.mod") {
		return "go test ./..."
	}
	raw, err := git(project, "show", path("package.json"))
	if err != nil {
		return ""
	}
	script, _ := testScriptsOf(raw)["scripts.test"].(string)
	// npm init writes a test script that only fails.
	if strings.TrimSpace(script) == "" || strings.Contains(script, "no test specified") {
		return ""
	}
	switch {
	case has("pnpm-lock.yaml"):
		return "pnpm install --frozen-lockfile && pnpm test"
	case has("yarn.lock"):
		return "yarn install --frozen-lockfile && yarn test"
	case has("package-lock.json"), has("npm-shrinkwrap.json"):
		return "npm ci && npm test"
	}
	return "npm install && npm test"
}
