package autoloop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
)

// The creation dialog lists the projects TmuxAtlas discovers, plus the folders each
// account added, minus those it removed from its list. Removing a path only hides it:
// nothing is deleted on disk.

// ProjectEntry is a folder offered for a loop.
type ProjectEntry struct {
	Name   string `json:"name"`
	Path   string `json:"path"`
	IsGit  bool   `json:"is_git"`
	Branch string `json:"branch,omitempty"`
}

type ProjectProfile struct {
	DeliveryMode     string `json:"delivery_mode,omitempty"`
	DeliveryKind     string `json:"delivery_kind,omitempty"`
	DeliveryStrategy string `json:"delivery_strategy,omitempty"`
	Base             string `json:"base,omitempty"`
	CheckCommand     string `json:"check_command,omitempty"`
	DailyBudget      int64  `json:"daily_budget,omitempty"`
}

type projectList struct {
	Profiles map[string]ProjectProfile `json:"profiles,omitempty"`
	Added    []string                  `json:"added,omitempty"`
	Hidden   []string                  `json:"hidden,omitempty"`
}

// ProjectsView is the caller's own list.
type ProjectsView struct {
	Profiles map[string]ProjectProfile `json:"profiles,omitempty"`
	Added    []ProjectEntry            `json:"added"`
	Hidden   []string                  `json:"hidden"`
}

// ErrMissingFolder and ErrNotRepository ask the user to confirm a creation.
var (
	ErrMissingFolder = errors.New("ce dossier n’existe pas")
	ErrNotRepository = errors.New("ce dossier n’est pas un dépôt git avec un commit")
)

func (m *Manager) projectsPath() string { return filepath.Join(m.dir, "projects.json") }

func (m *Manager) loadProjectListsLocked() map[string]*projectList {
	out := map[string]*projectList{}
	data, err := os.ReadFile(m.projectsPath())
	if err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

func (m *Manager) saveProjectListsLocked(lists map[string]*projectList) error {
	m.changed()
	data, err := json.MarshalIndent(lists, "", " ")
	if err != nil {
		return err
	}
	tmp := m.projectsPath() + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, m.projectsPath())
}

func ownerKey(c Caller) string {
	if c.ID == "" {
		return "local"
	}
	return c.ID
}

func projectEntry(dir string) ProjectEntry {
	e := ProjectEntry{Name: filepath.Base(dir), Path: dir}
	if top, err := git(dir, "rev-parse", "--show-toplevel"); err == nil && filepath.Clean(top) == dir {
		if _, err := revParse(dir, "HEAD"); err == nil {
			e.IsGit = true
			e.Branch = currentBranch(dir)
		}
	}
	return e
}

// Projects returns the caller's added and hidden paths.
func (m *Manager) Projects(c Caller) ProjectsView {
	m.mu.Lock()
	lists := m.loadProjectListsLocked()
	m.mu.Unlock()
	v := ProjectsView{Added: []ProjectEntry{}, Hidden: []string{}}
	if l := lists[ownerKey(c)]; l != nil {
		for _, p := range l.Added {
			if st, err := os.Stat(p); err == nil && st.IsDir() {
				v.Added = append(v.Added, projectEntry(p))
			}
		}
		v.Hidden = append(v.Hidden, l.Hidden...)
		v.Profiles = l.Profiles
	}
	return v
}

// ProjectRequest adds or removes a path of the caller's list.
type ProjectRequest struct {
	Profile *ProjectProfile `json:"profile,omitempty"`
	Action  string          `json:"action"` // add, remove
	Path    string          `json:"path"`
	// Create makes what is missing: the folder, a git repository, a first commit.
	Create bool `json:"create,omitempty"`
}

// ProjectAction adds a folder (creating it when asked) or removes it from the list.
func (m *Manager) ProjectAction(req ProjectRequest, c Caller) (ProjectsView, *ProjectEntry, error) {
	dir := strings.TrimSpace(req.Path)
	if dir == "" || !filepath.IsAbs(dir) || strings.ContainsAny(dir, "\n\r\x00") {
		return ProjectsView{}, nil, fmt.Errorf("%w : chemin absolu requis (ex. /root/Project/MonProjet)", ErrInvalid)
	}
	dir = filepath.Clean(dir)
	if dir == "/" {
		return ProjectsView{}, nil, fmt.Errorf("%w : la racine ne peut pas être un projet", ErrInvalid)
	}
	var entry *ProjectEntry
	switch req.Action {
	case "add":
		e, err := prepareProjectFolder(dir, req.Create)
		if err != nil {
			return ProjectsView{}, nil, err
		}
		entry = &e
		dir = e.Path
	case "save_profile":
		if req.Profile == nil {
			return ProjectsView{}, nil, fmt.Errorf("%w : profil absent", ErrInvalid)
		}
		project, err := validateProject(dir)
		if err != nil {
			return ProjectsView{}, nil, err
		}
		dir = project
		profile := req.Profile
		profile.CheckCommand, err = validateObjectiveCheck(profile.CheckCommand)
		if err != nil {
			return ProjectsView{}, nil, err
		}
		if err := validateDeliveryPolicy(firstNonEmpty(profile.DeliveryMode, "manual"), profile.DeliveryKind, firstNonEmpty(profile.DeliveryStrategy, StrategyStandard)); err != nil {
			return ProjectsView{}, nil, err
		}
		if !branchExists(project, profile.Base) || profile.DailyBudget < 0 {
			return ProjectsView{}, nil, fmt.Errorf("%w : branche ou budget de profil invalide", ErrInvalid)
		}
	case "remove":
		m.mu.Lock()
		for _, l := range m.loops {
			if l.Project == dir && canAccess(l, c) {
				m.mu.Unlock()
				return ProjectsView{}, nil, fmt.Errorf("%w : la boucle « %s » utilise ce projet ; supprime-la d’abord", ErrConflict, l.Name)
			}
		}
		m.mu.Unlock()
	default:
		return ProjectsView{}, nil, fmt.Errorf("%w : action inconnue", ErrInvalid)
	}
	m.mu.Lock()
	lists := m.loadProjectListsLocked()
	key := ownerKey(c)
	l := lists[key]
	if l == nil {
		l = &projectList{}
		lists[key] = l
	}
	if req.Action == "save_profile" {
		if l.Profiles == nil {
			l.Profiles = map[string]ProjectProfile{}
		}
		l.Profiles[dir] = *req.Profile
	} else {
		l.Added = without(l.Added, dir)
		l.Hidden = without(l.Hidden, dir)
	}
	if req.Action == "add" {
		l.Added = append(l.Added, dir)
		sort.Strings(l.Added)
	} else if req.Action == "remove" {
		l.Hidden = append(l.Hidden, dir)
	}
	err := m.saveProjectListsLocked(lists)
	m.mu.Unlock()
	if err != nil {
		return ProjectsView{}, nil, err
	}
	return m.Projects(c), entry, nil
}

// prepareProjectFolder checks a folder and, when create is set, makes what a loop
// needs: the folder, a git repository and a first commit. It never deletes anything.
func prepareProjectFolder(dir string, create bool) (ProjectEntry, error) {
	st, err := os.Stat(dir)
	switch {
	case errors.Is(err, os.ErrNotExist):
		if !create {
			return ProjectEntry{}, ErrMissingFolder
		}
		if err := os.MkdirAll(dir, 0o755); err != nil {
			return ProjectEntry{}, fmt.Errorf("création impossible : %w", err)
		}
	case err != nil:
		return ProjectEntry{}, err
	case !st.IsDir():
		return ProjectEntry{}, fmt.Errorf("%w : c’est un fichier, pas un dossier", ErrInvalid)
	}
	if real, err := filepath.EvalSymlinks(dir); err == nil {
		dir = real
	}
	if e := projectEntry(dir); e.IsGit {
		return e, nil
	}
	// A folder inside another repository is that repository's project.
	if top, err := git(dir, "rev-parse", "--show-toplevel"); err == nil && filepath.Clean(top) != dir {
		if _, err := revParse(top, "HEAD"); err == nil {
			return projectEntry(filepath.Clean(top)), nil
		}
	}
	if !create {
		return ProjectEntry{}, ErrNotRepository
	}
	if _, err := git(dir, "rev-parse", "--git-dir"); err != nil {
		if _, err := git(dir, "init", "-q", "-b", "main"); err != nil {
			return ProjectEntry{}, err
		}
	}
	if _, err := revParse(dir, "HEAD"); err != nil {
		if _, err := git(dir, commitArgs(dir, "commit", "-q", "--allow-empty", "-m", "Premier commit")...); err != nil {
			return ProjectEntry{}, err
		}
	}
	return projectEntry(dir), nil
}

func without(list []string, s string) []string {
	out := list[:0]
	for _, v := range list {
		if v != s {
			out = append(out, v)
		}
	}
	return out
}
