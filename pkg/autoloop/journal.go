package autoloop

import (
	"bufio"
	"encoding/json"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

/* ---------- Journal des décisions ---------- */

// Decision explains something the engine decided on its own: the user can always
// know why a lead started, an account was set aside or an agent paused.
type Decision struct {
	At   time.Time `json:"at"`
	Kind string    `json:"kind"`
	Text string    `json:"text"`
	Task int       `json:"task,omitempty"`
}

const maxJournalRead = 300

func (m *Manager) journalPath(loopID string) string {
	return filepath.Join(m.loopDir(loopID), "decisions.jsonl")
}

// decide appends a decision to the loop's journal. It never blocks the engine.
func (m *Manager) decide(loopID, kind, text string, task int) {
	dir := m.loopDir(loopID)
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return
	}
	f, err := os.OpenFile(m.journalPath(loopID), os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o600)
	if err != nil {
		return
	}
	defer f.Close()
	b, _ := json.Marshal(Decision{At: m.opts.Now(), Kind: kind, Text: text, Task: task})
	_, _ = f.Write(append(b, '\n'))
	m.changed()
}

// Journal returns the latest decisions of a loop, newest first.
func (m *Manager) Journal(loopID string, c Caller) ([]Decision, error) {
	m.mu.Lock()
	_, err := m.getLocked(loopID, c)
	m.mu.Unlock()
	if err != nil {
		return nil, err
	}
	f, err := os.Open(m.journalPath(loopID))
	if err != nil {
		return []Decision{}, nil
	}
	defer f.Close()
	var all []Decision
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 64*1024), 1024*1024)
	for sc.Scan() {
		var d Decision
		if json.Unmarshal(sc.Bytes(), &d) == nil {
			all = append(all, d)
		}
	}
	if len(all) > maxJournalRead {
		all = all[len(all)-maxJournalRead:]
	}
	for i, j := 0, len(all)-1; i < j; i, j = i+1, j-1 {
		all[i], all[j] = all[j], all[i]
	}
	return all, nil
}

/* ---------- Alertes ---------- */

// alert notifies the user at most once per hour for the same loop and reason.
func (m *Manager) alertLocked(l *Loop, key, title, body string) {
	if m.opts.Notify == nil {
		return
	}
	k := l.ID + "|" + key
	now := m.opts.Now()
	if last, ok := m.alerted[k]; ok && now.Sub(last) < time.Hour {
		return
	}
	m.alerted[k] = now
	go m.opts.Notify(title, body)
}

/* ---------- Statistiques par modèle ---------- */

// ModelStat sums what one model did in one role: the user compares models on
// results, not on impressions.
type ModelStat struct {
	Role     string `json:"role"`
	CLI      string `json:"cli"`
	Model    string `json:"model"`
	Actions  int    `json:"actions"`
	Failed   int    `json:"failed"`
	Weighted int64  `json:"weighted"`
	Resumed  int    `json:"resumed"`
	// Coders only: tasks that ended merged, refused by the user, or failed.
	Merged   int `json:"merged,omitempty"`
	Rejected int `json:"rejected,omitempty"`
	Verified int `json:"verified,omitempty"`
}

func modelKey(role, cli, model string) string { return role + "|" + cli + "|" + model }

func modelLabel(model string) string {
	if strings.TrimSpace(model) == "" {
		return "défaut du compte"
	}
	return model
}

func (l *Loop) modelStat(role, cli, model string) *ModelStat {
	if l.Models == nil {
		l.Models = map[string]*ModelStat{}
	}
	model = modelLabel(model)
	k := modelKey(role, cli, model)
	s := l.Models[k]
	if s == nil {
		s = &ModelStat{Role: role, CLI: cli, Model: model}
		l.Models[k] = s
	}
	return s
}

// modelStats returns the loop's stats, the most used first.
func (l *Loop) modelStats() []ModelStat {
	out := make([]ModelStat, 0, len(l.Models))
	for _, s := range l.Models {
		out = append(out, *s)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Weighted != out[j].Weighted {
			return out[i].Weighted > out[j].Weighted
		}
		return out[i].Role+out[i].Model < out[j].Role+out[j].Model
	})
	return out
}

/* ---------- Notes de l'équipe et mémoire du relecteur ---------- */

const (
	maxTeamNotes      = 8 * 1024
	maxReviewerMemory = 4 * 1024
)

func (m *Manager) notesPath(loopID string) string {
	return filepath.Join(m.loopDir(loopID), "notes.md")
}
func (m *Manager) memoryPath(loopID string) string {
	return filepath.Join(m.loopDir(loopID), "memoire-relecteur.md")
}

// appendBounded adds a line to a Markdown file and keeps only its end.
func appendBounded(path, line string, max int) {
	line = strings.TrimSpace(strings.ReplaceAll(line, "\n", " "))
	if line == "" {
		return
	}
	data, _ := os.ReadFile(path)
	text := string(data) + "- " + line + "\n"
	if len(text) > max {
		text = text[len(text)-max:]
		if i := strings.Index(text, "\n- "); i >= 0 {
			text = text[i+1:]
		}
	}
	_ = os.MkdirAll(filepath.Dir(path), 0o700)
	_ = os.WriteFile(path, []byte(text), 0o600)
}

func readText(path string) string {
	data, _ := os.ReadFile(path)
	return strings.TrimSpace(string(data))
}

// TeamNotes returns the loop's notes and the reviewers' memory.
func (m *Manager) TeamNotes(loopID string, c Caller) (notes, memory string, err error) {
	m.mu.Lock()
	_, err = m.getLocked(loopID, c)
	m.mu.Unlock()
	if err != nil {
		return "", "", err
	}
	return readText(m.notesPath(loopID)), readText(m.memoryPath(loopID)), nil
}
