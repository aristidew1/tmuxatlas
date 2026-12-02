package autoloop

import (
	"bufio"
	"embed"
	"fmt"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"strings"
)

// Skills are the know-how an expert hands to its agents, in the SKILL.md format that
// Claude Code, Codex and Antigravity all read: the context an agent cannot guess from
// the repository and the criteria its work is judged by, not a method (see
// docs/skills-charte.md). The expert keeps what Atlas checks (limits, auto start,
// scale); the catalogue names the expert's skill in experts.json.
//
// A loop freezes its expert's skill when it is created: the text in LoopExpert, the
// files in the loop's folder. Before each action Atlas copies them into the agent's
// folder, where each CLI looks for skills: .claude/skills for Claude Code,
// .agents/skills for Codex and Antigravity. The copies are hidden from git, so that no
// commit carries them and `git clean` keeps them.
//
// The real-CLI bench (skills_realcli_test.go) measures whether a skill does better
// than its expert alone.

//go:embed skills
var skillsFS embed.FS

// skillDirs are the folders of an agent's workspace where the CLIs look for skills.
var skillDirs = []string{".claude/skills", ".agents/skills"}

// skillPrefix keeps Atlas's skills apart from the project's own.
const skillPrefix = "atlas-"

var skillNameRE = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

// Skill is a skill of the catalogue.
type Skill struct {
	Name        string `json:"name"`
	Description string `json:"description"`
}

// builtinSkills returns the embedded catalogue.
func builtinSkills() (fs.FS, error) { return fs.Sub(skillsFS, "skills") }

// readSkill reads and checks the SKILL.md of name in fsys.
func readSkill(fsys fs.FS, name string) (Skill, error) {
	if !strings.HasPrefix(name, skillPrefix) || !skillNameRE.MatchString(name) || len(name) > 64 {
		return Skill{}, fmt.Errorf("nom de skill invalide : %q", name)
	}
	data, err := fs.ReadFile(fsys, path.Join(name, "SKILL.md"))
	if err != nil {
		return Skill{}, fmt.Errorf("skill %s : %w", name, err)
	}
	meta, err := skillFrontmatter(string(data))
	if err != nil {
		return Skill{}, fmt.Errorf("skill %s : %w", name, err)
	}
	if meta["name"] != name {
		return Skill{}, fmt.Errorf("skill %s : le nom de l’en-tête (%q) doit être celui du dossier", name, meta["name"])
	}
	desc := meta["description"]
	if desc == "" || len(desc) > 1024 {
		return Skill{}, fmt.Errorf("skill %s : description vide ou trop longue", name)
	}
	return Skill{Name: name, Description: desc}, nil
}

// skillFrontmatter reads the simple "key: value" lines between the two "---".
func skillFrontmatter(doc string) (map[string]string, error) {
	sc := bufio.NewScanner(strings.NewReader(doc))
	sc.Buffer(make([]byte, 0, 64*1024), 1024*1024)
	if !sc.Scan() || strings.TrimSpace(sc.Text()) != "---" {
		return nil, fmt.Errorf("en-tête YAML absent")
	}
	meta := map[string]string{}
	for sc.Scan() {
		line := sc.Text()
		if strings.TrimSpace(line) == "---" {
			return meta, nil
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSpace(value)
		quoted := len(value) >= 2 && (value[0] == '"' || value[0] == '\'') && value[len(value)-1] == value[0]
		// The CLIs read this header as YAML: an unquoted value with ": " in it (French
		// typography puts a space before and after) or " #" is not a plain string there,
		// and the skill would be dropped.
		if !quoted && (strings.Contains(value, ": ") || strings.Contains(value, " #")) {
			return nil, fmt.Errorf("la valeur de %s contient « : » ou « # » : mets-la entre guillemets", strings.TrimSpace(key))
		}
		meta[strings.TrimSpace(key)] = strings.Trim(value, `"'`)
	}
	return nil, fmt.Errorf("en-tête YAML non fermé")
}

// mountSkills copies the skills named into the agent's workspace, in every folder a
// CLI reads, and hides them from git. It replaces an earlier copy, so that the agent
// always reads the skill as the loop froze it.
func mountSkills(fsys fs.FS, ws string, names []string) error {
	if len(names) == 0 {
		return nil
	}
	for _, name := range names {
		if _, err := readSkill(fsys, name); err != nil {
			return err
		}
		for _, dir := range skillDirs {
			rel := filepath.ToSlash(filepath.Join(dir, name))
			// A skill the project itself tracks under this name is not Atlas's to
			// overwrite: the copy would show up in the task's diff.
			if out, _ := git(ws, "ls-files", "--", rel); out != "" {
				return fmt.Errorf("le projet suit déjà %s : skill non installée", rel)
			}
		}
	}
	if err := excludeSkills(ws); err != nil {
		return err
	}
	for _, name := range names {
		for _, dir := range skillDirs {
			dst := filepath.Join(ws, dir, name)
			if err := os.RemoveAll(dst); err != nil {
				return err
			}
			if err := copySkill(fsys, name, dst); err != nil {
				return err
			}
		}
	}
	return nil
}

func copySkill(fsys fs.FS, name, dst string) error {
	return fs.WalkDir(fsys, name, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(strings.TrimPrefix(p, name)))
		if d.IsDir() {
			return os.MkdirAll(target, 0o755)
		}
		if !d.Type().IsRegular() {
			return nil // no links: a skill is plain text
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, 0o644)
	})
}

// excludeSkills adds Atlas's skill folders to the repository's info/exclude. A
// workspace is a worktree of the project, so this file is the project's own: the
// patterns only name folders that start with atlas-, which the project does not have.
func excludeSkills(ws string) error {
	p, err := git(ws, "rev-parse", "--git-path", "info/exclude")
	if err != nil {
		return err
	}
	if !filepath.IsAbs(p) {
		p = filepath.Join(ws, p)
	}
	data, _ := os.ReadFile(p)
	var missing []string
	for _, dir := range skillDirs {
		pattern := "/" + dir + "/" + skillPrefix + "*/"
		if !strings.Contains("\n"+string(data)+"\n", "\n"+pattern+"\n") {
			missing = append(missing, pattern)
		}
	}
	if len(missing) == 0 {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(p, os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o644)
	if err != nil {
		return err
	}
	defer f.Close()
	block := "\n# TmuxAtlas : skills des boucles, copiées dans les dossiers des agents\n" + strings.Join(missing, "\n") + "\n"
	if len(data) > 0 && !strings.HasSuffix(string(data), "\n") {
		block = "\n" + block
	}
	_, err = f.WriteString(block)
	return err
}

// skillBody returns the SKILL.md of name without its header.
func skillBody(fsys fs.FS, name string) (string, error) {
	if _, err := readSkill(fsys, name); err != nil {
		return "", err
	}
	data, err := fs.ReadFile(fsys, path.Join(name, "SKILL.md"))
	if err != nil {
		return "", err
	}
	doc := string(data)
	// readSkill checked that the header opens and closes.
	rest := doc[strings.Index(doc, "---")+3:]
	return strings.TrimSpace(rest[strings.Index(rest, "\n---")+4:]), nil
}

// skillInline sends the skill's text in the session header. Its references stay in
// the agent's folder, read when the agent needs them. The words matter: a skill gives
// context and criteria, and the agent keeps its own judgment on how to work (see
// docs/skills-charte.md).
func skillInline(name, text string) string {
	return fmt.Sprintf("Savoir de cet expert (skill « %s ») : du contexte et des critères pour juger ton travail, pas une marche à suivre. Ce qu'il ne cite pas compte autant. Ses fichiers de référence sont dans ton dossier, sous %s/%s/ : ouvre-les quand tu en as besoin.\n<savoir>\n%s\n</savoir>\n", name, skillDirs[0], name, text)
}

// skillMention names the expert's skill without sending it, for an agent that thinks
// enough to decide whether it needs it. The folder is given: a CLI that did not list
// the skill can still open the file.
func skillMention(name string) string {
	if name == "" {
		return ""
	}
	return fmt.Sprintf("Le savoir de cet expert (contexte et critères, pas une marche à suivre) est dans la skill « %s » : %s/%s/SKILL.md dans ton dossier. Ouvre-la si elle peut t'aider.\n", name, skillDirs[0], name)
}

// imposeSkill reports whether the session header carries the skill's text for this
// agent. The bench found that a skill helps agents that think little (low effort, as
// scouts do by default) and adds nothing measurable for an agent set to high effort
// or for a Fable model, while costing a fifth more tokens: those agents only get its
// name and open it when they need it.
func imposeSkill(spec AgentSpec) bool {
	switch strings.ToLower(strings.TrimSpace(spec.Effort)) {
	case "high", "xhigh", "max", "ultra":
		return false
	}
	return !strings.Contains(strings.ToLower(spec.Model), "fable")
}

// freezeSkill copies a skill of fsys into dir/<name>, where a loop keeps the version
// it was created with.
func freezeSkill(fsys fs.FS, name, dir string) error {
	if _, err := readSkill(fsys, name); err != nil {
		return err
	}
	dst := filepath.Join(dir, name)
	if err := os.RemoveAll(dst); err != nil {
		return err
	}
	return copySkill(fsys, name, dst)
}
