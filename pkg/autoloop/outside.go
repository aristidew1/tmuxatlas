package autoloop

import (
	"fmt"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

/* ---------- Ce qui sort du dépôt ---------- */

// A lead may point outside the project: another repository of the machine, a host's
// configuration, a service. A coder has no sandbox: sent on such a lead, it goes and
// edits the other folder, on no branch and under no review. So Atlas sorts the files
// of every lead itself: what is outside is shown to the user as theirs, a lead with
// nothing in the project is never given to an agent, and one that only cites
// something outside never starts alone.
//
// Only what is known to be elsewhere counts. A folder that does not exist yet is a
// folder the task may create: flagging it would block every lead that adds one.

// outsideLabel is how scouts are told to mark such an entry.
var outsideLabel = regexp.MustCompile(`(?i)^\s*\(?hors\s+(du\s+|de\s+ce\s+)?d[ée]p[ôo]t\)?\s*[:：–—-]?\s*`)

// fileLineHint is a trailing « :12 » or « :12-30 » after a path.
var fileLineHint = regexp.MustCompile(`:\d+(-\d+)?$`)

// repoRoots returns the names at the root of the project at a ref.
func repoRoots(project, ref string) (map[string]bool, error) {
	out, err := git(project, "ls-tree", "--name-only", ref)
	if err != nil {
		return nil, err
	}
	roots := map[string]bool{}
	for _, name := range strings.Split(out, "\n") {
		if name = strings.TrimSpace(name); name != "" {
			roots[name] = true
		}
	}
	return roots, nil
}

// isOutside reports whether an entry of a task's files is known to be outside the
// project. loopID recognises the agents' own folders, which are copies of it.
func isOutside(project, loopID string, roots map[string]bool, entry string) bool {
	f := strings.Trim(strings.TrimSpace(entry), "`\"'«» ")
	if f == "" {
		return false
	}
	if outsideLabel.MatchString(f) {
		return true
	}
	f = fileLineHint.ReplaceAllString(f, "")
	if strings.HasPrefix(f, "~") {
		return true
	}
	if filepath.IsAbs(f) {
		f = filepath.Clean(f)
		switch {
		case f == project:
			return false
		case strings.HasPrefix(f, project+"/"):
			f = strings.TrimPrefix(f, project+"/")
		default:
			// An agent's folder: …/loops/<loop>/ws/<agent>/<path in the project>.
			_, after, found := strings.Cut(f, "/loops/"+loopID+"/ws/")
			_, rel, inAgent := strings.Cut(after, "/")
			if !found || loopID == "" || !inAgent {
				return true
			}
			f = rel
		}
	}
	f = strings.TrimPrefix(filepath.ToSlash(filepath.Clean(f)), "./")
	first, rest, _ := strings.Cut(f, "/")
	if first == ".." {
		return true
	}
	// The project named by its own folder: « app/src/x » for src/x in app.
	if !roots[first] && first == filepath.Base(project) && rest != "" {
		f = rest
		first, _, _ = strings.Cut(f, "/")
	}
	if first == "." || roots[first] {
		return false
	}
	// A sentence, not a path (« the host's backup configuration »), unless it starts
	// with a path of the project (« README.md (the Publish section) »).
	if words := strings.Fields(f); len(words) > 1 {
		start, _, _ := strings.Cut(strings.TrimRight(words[0], ",;:"), "/")
		return !roots[start]
	}
	// Something that exists beside or above the project on this machine: the path is
	// read from a folder that contains the project. Its two first names are enough, as
	// the file itself may be one to create there; one name alone would match the
	// folder that holds the project.
	parts := strings.SplitN(f, "/", 3)
	if len(parts) < 2 {
		return false
	}
	for dir := filepath.Dir(project); dir != "/" && dir != "."; dir = filepath.Dir(dir) {
		if _, err := os.Stat(filepath.Join(dir, parts[0], parts[1])); err == nil {
			return true
		}
	}
	return false
}

// OutsideOnly reports a task none of whose files is in the project: no agent can do
// it from its folder.
func (t *Task) OutsideOnly() bool {
	return len(t.Files) > 0 && len(t.Outside) >= len(t.Files)
}

// checkFiles sorts the files of the leads and approved tasks not sorted yet. It reads
// the project's root once, and only when there is something to sort.
func checkFiles(l *Loop) {
	if l.Project == "" {
		return
	}
	var todo []*Task
	for _, t := range l.Tasks {
		if !t.FilesChecked && len(t.Files) > 0 && (t.State == TaskLead || t.State == TaskApproved) {
			todo = append(todo, t)
		}
	}
	if len(todo) == 0 {
		return
	}
	roots, err := repoRoots(l.Project, "refs/heads/"+l.Base)
	if err != nil {
		return // tried again at the next decision
	}
	for _, t := range todo {
		t.Outside = nil
		for _, f := range t.Files {
			if isOutside(l.Project, l.ID, roots, f) {
				t.Outside = append(t.Outside, f)
			}
		}
		t.FilesChecked = true
	}
}

// outsideError is the answer to a go-ahead on a lead with nothing in the project.
func outsideError(t *Task) error {
	return fmt.Errorf("%w : rien de cette piste n’est dans ce dépôt (%s). Elle se règle ailleurs, ou par toi : Atlas ne lance aucun agent dessus", ErrConflict, strings.Join(limitStrings(t.Outside, 4), ", "))
}

// blockOutsideLocked closes the last door: an accepted task with nothing in the
// project (a plan step, a task accepted before Atlas sorted files, a retry) fails
// with its reason before any agent is called.
func (m *Manager) blockOutsideLocked(l *Loop) bool {
	changed := false
	for _, t := range l.Tasks {
		if t.State != TaskApproved || !t.OutsideOnly() {
			continue
		}
		t.State = TaskFailed
		t.AutoApproved = false
		t.Summary = "Aucun agent lancé : rien de cette tâche n’est dans ce dépôt (" + strings.Join(limitStrings(t.Outside, 4), ", ") + "). Elle se règle ailleurs, ou par toi."
		t.Updated = m.opts.Now()
		m.decide(l.ID, "hors dépôt", fmt.Sprintf("« %s » n’est donnée à aucun agent : rien de cette tâche n’est dans ce dépôt (%s).", t.Title, strings.Join(limitStrings(t.Outside, 4), ", ")), t.Number)
		changed = true
	}
	return changed
}

// outsideAsk is the coder's instruction: it holds for every task, as a lead may cite
// another folder without Atlas knowing it.
func outsideAsk(t *Task) string {
	var sb strings.Builder
	sb.WriteString("N’écris que dans ton dossier de travail : aucun fichier ailleurs sur la machine, aucun autre dépôt, aucun serveur ni service en ligne, même si le problème en cite un.")
	if len(t.Outside) > 0 {
		sb.WriteString(" Hors de ce dépôt, donc pas pour toi : " + strings.Join(limitStrings(t.Outside, 6), " ; ") + ".")
	}
	sb.WriteString(" Ne tranche pas à la place de l’utilisateur (texte juridique, prix, choix de produit, réglage d’un hébergeur). Code la part de ce dépôt qui n’en dépend pas, et dis dans summary ce qui reste à l’utilisateur ; s’il n’y a rien à coder ici, ne modifie rien et réponds status « blocked » en disant ce qui lui revient.\n")
	return sb.String()
}
