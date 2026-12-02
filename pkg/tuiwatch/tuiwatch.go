// Package tuiwatch notices when the Claude Code, Codex and Antigravity CLIs
// change: it records their versions, reports updates, and keeps the screens
// TmuxAtlas could not read, per CLI and version, so its screen readers
// (agent status, dictation) can be updated. Nothing leaves the machine.
package tuiwatch

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/aiaccounts"
	"github.com/LosFurina/tmuxatlas/pkg/paths"
)

// CLIs watched, in display order.
var CLIs = []string{"claude", "codex", "agy"}

const (
	checkEvery       = 30 * time.Minute
	maxPerVersion    = 25
	maxSamples       = 200
	sampleLines      = 40
	maxLineBytes     = 400
	versionTimeout   = 20 * time.Second
	maxVersionsKept  = 20
	stateFile        = "state.json"
	samplesDirectory = "samples"
)

// VersionChange is one version seen for a CLI.
type VersionChange struct {
	Version   string    `json:"version"`
	FirstSeen time.Time `json:"first_seen"`
}

// Sample is a screen TmuxAtlas could not read.
type Sample struct {
	ID        string    `json:"id"`
	CLI       string    `json:"cli"`
	Version   string    `json:"version"`
	Kind      string    `json:"kind"` // agent | dictation | quota | limit
	Preview   string    `json:"preview"`
	FirstSeen time.Time `json:"first_seen"`
	LastSeen  time.Time `json:"last_seen"`
	Count     int       `json:"count"`
}

type state struct {
	Versions map[string][]VersionChange `json:"versions"`
	Samples  []Sample                   `json:"samples"`
}

// Watch is the recorder; one per server.
type Watch struct {
	dir string
	// version reads a CLI's version; tests replace it.
	version func(ctx context.Context, cli string) (string, error)

	mu        sync.Mutex
	state     state
	listeners []func(cli, previous, current string)
	// saved is called after each save, under the lock: it must return at once.
	saved func()
}

// OnSave registers a function called each time the watch's state changes, so that
// open pages read it again. It runs under the watch's lock: it must return at once.
func (w *Watch) OnSave(fn func()) {
	w.mu.Lock()
	w.saved = fn
	w.mu.Unlock()
}

// New loads the recorder state from dir.
func New(dir string) *Watch {
	w := &Watch{dir: dir, version: cliVersion, state: state{Versions: map[string][]VersionChange{}}}
	if data, err := os.ReadFile(filepath.Join(dir, stateFile)); err == nil {
		_ = json.Unmarshal(data, &w.state)
		if w.state.Versions == nil {
			w.state.Versions = map[string][]VersionChange{}
		}
	}
	return w
}

var (
	sharedOnce sync.Once
	shared     *Watch
)

// Shared is the server's recorder, in <data>/tui-watch.
func Shared() *Watch {
	sharedOnce.Do(func() {
		dir := ""
		if data, err := paths.DataDir(); err == nil {
			dir = filepath.Join(data, "tui-watch")
		}
		shared = New(dir)
	})
	return shared
}

// OnChange registers a function called when a CLI's version changes.
func (w *Watch) OnChange(fn func(cli, previous, current string)) {
	w.mu.Lock()
	w.listeners = append(w.listeners, fn)
	w.mu.Unlock()
}

var versionPattern = regexp.MustCompile(`\d+\.\d+(?:\.\d+)?(?:[-+][0-9A-Za-z.-]+)?`)

// cliVersion runs the real CLI (never the account shims) with --version.
func cliVersion(ctx context.Context, cli string) (string, error) {
	provider, ok := aiaccounts.Providers[cli]
	if !ok {
		return "", fmt.Errorf("CLI inconnu")
	}
	exe, err := provider.Executable()
	if err != nil {
		return "", err
	}
	ctx, cancel := context.WithTimeout(ctx, versionTimeout)
	defer cancel()
	out, err := exec.CommandContext(ctx, exe, "--version").Output()
	if err != nil {
		return "", err
	}
	v := versionPattern.FindString(string(out))
	if v == "" {
		return "", fmt.Errorf("version illisible")
	}
	return v, nil
}

// Check reads every CLI version once and reports changes.
func (w *Watch) Check(ctx context.Context) {
	for _, cli := range CLIs {
		v, err := w.version(ctx, cli)
		if err != nil || v == "" {
			continue
		}
		w.mu.Lock()
		history := w.state.Versions[cli]
		previous := ""
		if len(history) > 0 {
			previous = history[len(history)-1].Version
		}
		if previous == v {
			w.mu.Unlock()
			continue
		}
		history = append(history, VersionChange{Version: v, FirstSeen: time.Now()})
		if len(history) > maxVersionsKept {
			history = history[len(history)-maxVersionsKept:]
		}
		w.state.Versions[cli] = history
		w.saveLocked()
		listeners := append([]func(string, string, string){}, w.listeners...)
		w.mu.Unlock()
		for _, fn := range listeners {
			fn(cli, previous, v)
		}
	}
}

// Run checks the versions now, then every 30 minutes.
func (w *Watch) Run(ctx context.Context) {
	w.Check(ctx)
	ticker := time.NewTicker(checkEvery)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			w.Check(ctx)
		}
	}
}

// Version is the last version seen for a CLI.
func (w *Watch) Version(cli string) string {
	w.mu.Lock()
	defer w.mu.Unlock()
	h := w.state.Versions[cli]
	if len(h) == 0 {
		return ""
	}
	return h[len(h)-1].Version
}

var (
	ansi       = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]|\x1b\][^\x07]*\x07`)
	digits     = regexp.MustCompile(`\d+`)
	spaces     = regexp.MustCompile(`\s+`)
	ruleLike   = regexp.MustCompile(`^[─━═-]{10,}$`)
	blankLines = regexp.MustCompile(`\n{3,}`)
)

// Tail is the bottom of a screen, without colors, as tests quote it.
func Tail(content string) string {
	content = ansi.ReplaceAllString(content, "")
	lines := strings.Split(strings.TrimRight(content, "\n "), "\n")
	if len(lines) > sampleLines {
		lines = lines[len(lines)-sampleLines:]
	}
	for i, l := range lines {
		l = strings.TrimRight(l, " \t\r")
		if len(l) > maxLineBytes {
			l = strings.ToValidUTF8(l[:maxLineBytes], "") + "…"
		}
		lines[i] = l
	}
	return strings.TrimLeft(blankLines.ReplaceAllString(strings.Join(lines, "\n"), "\n\n"), "\n")
}

// fingerprint ignores numbers and spacing, so a clock or a counter does not
// make the same screen look new.
func fingerprint(cli, kind, tail string) string {
	var b strings.Builder
	for _, l := range strings.Split(tail, "\n") {
		l = strings.TrimSpace(l)
		if l == "" {
			continue
		}
		if ruleLike.MatchString(l) {
			l = "---"
		}
		b.WriteString(spaces.ReplaceAllString(digits.ReplaceAllString(l, "0"), " "))
		b.WriteByte('\n')
	}
	sum := sha256.Sum256([]byte(cli + "\x00" + kind + "\x00" + b.String()))
	return hex.EncodeToString(sum[:8])
}

// Record keeps a screen that could not be read. Repeats only count.
func (w *Watch) Record(cli, kind, content string) {
	tail := Tail(content)
	if strings.TrimSpace(tail) == "" {
		return
	}
	version := w.Version(cli)
	id := fingerprint(cli, kind, tail)
	now := time.Now()
	w.mu.Lock()
	defer w.mu.Unlock()
	for i := range w.state.Samples {
		if w.state.Samples[i].ID == id {
			w.state.Samples[i].Count++
			w.state.Samples[i].LastSeen = now
			w.saveLocked()
			return
		}
	}
	same := 0
	for _, s := range w.state.Samples {
		if s.CLI == cli && s.Version == version {
			same++
		}
	}
	if same >= maxPerVersion || w.dir == "" {
		return
	}
	if err := os.MkdirAll(filepath.Join(w.dir, samplesDirectory), 0o700); err != nil {
		return
	}
	if err := os.WriteFile(filepath.Join(w.dir, samplesDirectory, id+".txt"), []byte(tail+"\n"), 0o600); err != nil {
		return
	}
	preview := ""
	for _, l := range strings.Split(tail, "\n") {
		if t := strings.TrimSpace(l); t != "" && !ruleLike.MatchString(t) {
			preview = t
		}
	}
	if len(preview) > 120 {
		preview = strings.ToValidUTF8(preview[:120], "") + "…"
	}
	w.state.Samples = append(w.state.Samples, Sample{ID: id, CLI: cli, Version: version, Kind: kind, Preview: preview, FirstSeen: now, LastSeen: now, Count: 1})
	if len(w.state.Samples) > maxSamples {
		old := w.state.Samples[0]
		_ = os.Remove(filepath.Join(w.dir, samplesDirectory, old.ID+".txt"))
		w.state.Samples = w.state.Samples[1:]
	}
	w.saveLocked()
}

func (w *Watch) saveLocked() {
	if w.saved != nil {
		w.saved()
	}
	if w.dir == "" {
		return
	}
	if err := os.MkdirAll(w.dir, 0o700); err != nil {
		return
	}
	data, err := json.MarshalIndent(w.state, "", "  ")
	if err != nil {
		return
	}
	tmp, err := os.CreateTemp(w.dir, "state-*.tmp")
	if err != nil {
		return
	}
	name := tmp.Name()
	_, werr := tmp.Write(append(data, '\n'))
	cerr := tmp.Close()
	if werr != nil || cerr != nil {
		os.Remove(name)
		return
	}
	_ = os.Rename(name, filepath.Join(w.dir, stateFile))
}

// CLIState is one CLI in the report.
type CLIState struct {
	CLI      string          `json:"cli"`
	Version  string          `json:"version,omitempty"`
	Since    *time.Time      `json:"since,omitempty"`
	Previous string          `json:"previous,omitempty"`
	History  []VersionChange `json:"history"`
	Unread   int             `json:"unread"` // screens not read since this version
}

// Report is what the Agents page shows.
type Report struct {
	CLIs    []CLIState `json:"clis"`
	Samples []Sample   `json:"samples"`
}

// Snapshot returns the versions and the screens, newest first.
func (w *Watch) Snapshot() Report {
	w.mu.Lock()
	defer w.mu.Unlock()
	r := Report{Samples: append([]Sample(nil), w.state.Samples...)}
	sort.Slice(r.Samples, func(i, j int) bool { return r.Samples[i].LastSeen.After(r.Samples[j].LastSeen) })
	for _, cli := range CLIs {
		h := append([]VersionChange(nil), w.state.Versions[cli]...)
		st := CLIState{CLI: cli, History: h}
		if len(h) > 0 {
			last := h[len(h)-1]
			st.Version = last.Version
			since := last.FirstSeen
			st.Since = &since
			if len(h) > 1 {
				st.Previous = h[len(h)-2].Version
			}
		}
		for _, s := range w.state.Samples {
			if s.CLI == cli && s.Version == st.Version {
				st.Unread++
			}
		}
		r.CLIs = append(r.CLIs, st)
	}
	return r
}

// SampleText returns a screen and a ready-to-paste test case.
func (w *Watch) SampleText(id string) (Sample, string, string, error) {
	w.mu.Lock()
	var found *Sample
	for i := range w.state.Samples {
		if w.state.Samples[i].ID == id {
			s := w.state.Samples[i]
			found = &s
		}
	}
	w.mu.Unlock()
	if found == nil || w.dir == "" {
		return Sample{}, "", "", fmt.Errorf("écran introuvable")
	}
	data, err := os.ReadFile(filepath.Join(w.dir, samplesDirectory, id+".txt"))
	if err != nil {
		return Sample{}, "", "", err
	}
	text := strings.TrimRight(string(data), "\n")
	return *found, text, fixture(*found, text), nil
}

// fixture is a case for pkg/toolevents/screen_test.go (agent screens) or
// pkg/dictation/screen_test.go (dictation startup).
func fixture(s Sample, text string) string {
	var b strings.Builder
	name := fmt.Sprintf("%s %s, écran inconnu du %s", s.CLI, s.Version, s.FirstSeen.Format("02/01/2006"))
	if s.Kind == "dictation" {
		fmt.Fprintf(&b, "// pkg/dictation/screen_test.go : démarrage de la dictée (%s)\n", name)
		fmt.Fprintf(&b, "%q: startupUnknown, // TODO : état attendu\n", text)
		return b.String()
	}
	if s.Kind == "quota" && s.CLI != "agy" {
		// A quota answer whose shape changed (Claude usage endpoint).
		fmt.Fprintf(&b, "// pkg/monitor/claude_quota.go : réponse de quota non lue (%s)\n", name)
		b.WriteString("// Ajouter les nouvelles fenêtres à claudeKnownWindows, puis un cas à TestParseClaudeUsage.\n")
		for _, l := range strings.Split(text, "\n") {
			fmt.Fprintf(&b, "// %s\n", l)
		}
		return b.String()
	}
	if s.Kind == "quota" {
		// A quota screen (AGY /usage) the monitor could not read.
		fmt.Fprintf(&b, "// pkg/monitor/quota_sources_test.go : écran de quota non lu (%s)\n", name)
		b.WriteString("// Enregistrer l'écran dans pkg/monitor/testdata/, puis vérifier parseAgyUsageScreen :\n")
		fmt.Fprintf(&b, "res := parseAgyUsageScreen(%q, now)\n", text)
		b.WriteString("if len(res.windows) == 0 {\n\tt.Fatal(\"écran de quota non lu\")\n}\n")
		return b.String()
	}
	if s.Kind == "limit" {
		// An agent stopped on an exhausted account with a message no rule knows.
		fmt.Fprintf(&b, "// pkg/loops/ratelimit_test.go : cas pour TestDetectRateLimitVariants (%s)\n", name)
		fmt.Fprintf(&b, "{\n\tname:     %q,\n\toutput:   %q,\n\texitCode: 1,\n\twantOK:   true,\n\twantReset: now.Add(defaultFallbackCooldown), // TODO : heure de reprise affichée\n},\n", name, text)
		return b.String()
	}
	fmt.Fprintf(&b, "// pkg/toolevents/screen_test.go : cas pour Classify%s\n", strings.ToUpper(s.CLI[:1])+s.CLI[1:])
	fmt.Fprintf(&b, "{%q, []string{\n", name)
	for _, l := range strings.Split(text, "\n") {
		fmt.Fprintf(&b, "\t%q,\n", l)
	}
	b.WriteString("}, ScreenUnknown, false}, // TODO : état attendu\n")
	return b.String()
}

// Delete forgets one screen, or all of them with id "".
func (w *Watch) Delete(id string) {
	w.mu.Lock()
	defer w.mu.Unlock()
	kept := w.state.Samples[:0]
	for _, s := range w.state.Samples {
		if id == "" || s.ID == id {
			if w.dir != "" {
				_ = os.Remove(filepath.Join(w.dir, samplesDirectory, s.ID+".txt"))
			}
			continue
		}
		kept = append(kept, s)
	}
	w.state.Samples = kept
	w.saveLocked()
}
