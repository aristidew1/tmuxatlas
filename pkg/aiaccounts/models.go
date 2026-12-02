package aiaccounts

import (
	"bufio"
	"context"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// Model is one model a profile can use.
type Model struct {
	ID            string   `json:"id"`
	Label         string   `json:"label"`
	Efforts       []string `json:"efforts,omitempty"`
	DefaultEffort string   `json:"default_effort,omitempty"`
}

// ModelCatalog is the models of one profile and its default.
type ModelCatalog struct {
	Default       string    `json:"default,omitempty"`        // id, when known
	DefaultLabel  string    `json:"default_label,omitempty"`  // as the CLI shows it
	DefaultEffort string    `json:"default_effort,omitempty"` // default reasoning effort, when known
	Options       []Model   `json:"options"`
	Source        string    `json:"source"` // where the list comes from
	FetchedAt     time.Time `json:"fetched_at"`
	Error         string    `json:"error,omitempty"`
}

var claudeEfforts = []string{"low", "medium", "high", "xhigh", "max"}

// claudeAliases always name the latest model of each family.
var claudeAliases = []Model{
	{ID: "opus", Label: "Opus (le plus récent)"},
	{ID: "sonnet", Label: "Sonnet (le plus récent)"},
	{ID: "haiku", Label: "Haiku (le plus récent)"},
}

// Models reads the models available to a profile. Claude and Codex keep
// them in their config directory; Antigravity lists them with `agy models`,
// run in the profile's own mount namespace.
func (s *Store) Models(p Profile) ModelCatalog {
	dir, err := s.Dir(p)
	if err != nil {
		return ModelCatalog{Error: err.Error(), FetchedAt: time.Now()}
	}
	config := filepath.Join(dir, "config")
	var c ModelCatalog
	switch p.Provider {
	case "claude":
		c = claudeModels(config)
	case "codex":
		c = codexModels(config)
	case "agy":
		c = s.agyModels(dir, p)
	default:
		c.Error = "outil inconnu"
	}
	c.FetchedAt = time.Now()
	if c.Options == nil {
		c.Options = []Model{}
	}
	return c
}

func readJSON(path string, v any) bool {
	data, err := os.ReadFile(path)
	return err == nil && json.Unmarshal(data, v) == nil
}

func claudeModels(config string) ModelCatalog {
	options := make([]Model, 0, len(claudeAliases))
	for _, m := range claudeAliases {
		m.Efforts = append([]string(nil), claudeEfforts...)
		options = append(options, m)
	}
	c := ModelCatalog{Source: "alias de Claude Code et options du compte", Options: options}
	if config == "" {
		return c
	}
	var state struct {
		Extra []struct {
			Value string `json:"value"`
			Label string `json:"label"`
		} `json:"additionalModelOptionsCache"`
	}
	if readJSON(filepath.Join(config, ".claude.json"), &state) {
		for _, m := range state.Extra {
			if m.Value != "" {
				label := m.Label
				if label == "" {
					label = m.Value
				}
				c.Options = append(c.Options, Model{ID: m.Value, Label: label, Efforts: append([]string(nil), claudeEfforts...)})
			}
		}
	}
	var settings struct {
		Model         string `json:"model"`
		EffortLevel   string `json:"effortLevel"`
		ModelSettings map[string]struct {
			EffortLevel string `json:"effortLevel"`
		} `json:"modelSettings"`
	}
	if readJSON(filepath.Join(config, "settings.json"), &settings) {
		if settings.Model != "" {
			c.Default, c.DefaultLabel = settings.Model, settings.Model
			for _, m := range c.Options {
				if m.ID == settings.Model {
					c.DefaultLabel = m.Label
				}
			}
			if ms, ok := settings.ModelSettings[settings.Model]; ok && ms.EffortLevel != "" {
				c.DefaultEffort = strings.ToLower(strings.TrimSpace(ms.EffortLevel))
			} else {
				needle := strings.ToLower(settings.Model)
				for k, ms := range settings.ModelSettings {
					if ms.EffortLevel != "" && strings.Contains(strings.ToLower(k), needle) {
						c.DefaultEffort = strings.ToLower(strings.TrimSpace(ms.EffortLevel))
						break
					}
				}
			}
		}
		if c.DefaultEffort == "" && settings.EffortLevel != "" {
			c.DefaultEffort = strings.ToLower(strings.TrimSpace(settings.EffortLevel))
		}
	}
	return c
}

var (
	tomlModel  = regexp.MustCompile(`^\s*model\s*=\s*"([^"]+)"`)
	tomlEffort = regexp.MustCompile(`^\s*model_reasoning_effort\s*=\s*"([^"]+)"`)
)

func parseCodexEfforts(raw []json.RawMessage) []string {
	var out []string
	seen := map[string]bool{}
	for _, item := range raw {
		var eff string
		if json.Unmarshal(item, &eff) != nil {
			var obj struct {
				Effort string `json:"effort"`
			}
			_ = json.Unmarshal(item, &obj)
			eff = obj.Effort
		}
		eff = strings.ToLower(strings.TrimSpace(eff))
		if eff == "" || seen[eff] {
			continue
		}
		seen[eff] = true
		out = append(out, eff)
	}
	return out
}

func codexModels(config string) ModelCatalog {
	c := ModelCatalog{Source: "catalogue de Codex (models_cache.json)"}
	var cache struct {
		Models []struct {
			Slug                    string            `json:"slug"`
			DisplayName             string            `json:"display_name"`
			Visibility              string            `json:"visibility"`
			DefaultReasoningLevel   string            `json:"default_reasoning_level"`
			SupportedReasoningLevel []json.RawMessage `json:"supported_reasoning_levels"`
		} `json:"models"`
	}
	if readJSON(filepath.Join(config, "models_cache.json"), &cache) {
		for _, m := range cache.Models {
			if m.Slug == "" || (m.Visibility != "" && m.Visibility != "list") {
				continue
			}
			label := m.DisplayName
			if label == "" {
				label = m.Slug
			}
			c.Options = append(c.Options, Model{
				ID:            m.Slug,
				Label:         label,
				Efforts:       parseCodexEfforts(m.SupportedReasoningLevel),
				DefaultEffort: strings.ToLower(strings.TrimSpace(m.DefaultReasoningLevel)),
			})
		}
	} else {
		c.Error = "catalogue absent : lance Codex une fois avec ce compte"
	}
	if f, err := os.Open(filepath.Join(config, "config.toml")); err == nil {
		scanner := bufio.NewScanner(f)
		for scanner.Scan() {
			line := scanner.Text()
			if strings.HasPrefix(strings.TrimSpace(line), "[") {
				break // only the top-level model & effort
			}
			if m := tomlModel.FindStringSubmatch(line); m != nil {
				c.Default = m[1]
			}
			if m := tomlEffort.FindStringSubmatch(line); m != nil {
				c.DefaultEffort = strings.ToLower(strings.TrimSpace(m[1]))
			}
		}
		f.Close()
	}
	c.DefaultLabel = c.Default
	for _, m := range c.Options {
		if m.ID == c.Default {
			c.DefaultLabel = m.Label
			if c.DefaultEffort == "" && m.DefaultEffort != "" {
				c.DefaultEffort = m.DefaultEffort
			}
		}
	}
	return c
}

// agyModelLine is "gemini-4-hydrogen-high\tGemini 4 Hydrogen (High)".
var agyModelLine = regexp.MustCompile(`^([a-z0-9][a-z0-9._-]+)\t(.+)$`)

func agyModelEffort(id string) string {
	for _, eff := range []string{"xhigh", "low", "medium", "high", "max"} {
		if strings.HasSuffix(id, "-"+eff) {
			return eff
		}
	}
	return ""
}

func (s *Store) agyModels(dir string, p Profile) ModelCatalog {
	c := ModelCatalog{Source: "agy models"}
	var settings struct {
		Model string `json:"model"`
	}
	if readJSON(filepath.Join(dir, "config", "settings.json"), &settings) {
		c.DefaultLabel = settings.Model
	}
	cmdline, env, err := s.AgyRun(dir, p)
	if err != nil {
		c.Error = err.Error()
		return c
	}
	ctx, cancel := context.WithTimeout(context.Background(), 45*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, cmdline[0], append(cmdline[1:], "models")...)
	cmd.Env = env
	var stderrBuf strings.Builder
	cmd.Stderr = &stderrBuf
	out, err := cmd.Output()
	if err != nil && stderrBuf.Len() > 0 {
		err = errorText(strings.TrimSpace(stderrBuf.String()))
	}
	for _, line := range strings.Split(string(out), "\n") {
		if m := agyModelLine.FindStringSubmatch(strings.TrimRight(line, "\r")); m != nil {
			c.Options = append(c.Options, Model{
				ID:            m[1],
				Label:         strings.TrimSpace(m[2]),
				DefaultEffort: agyModelEffort(m[1]),
			})
		}
	}
	if len(c.Options) == 0 {
		c.Error = "liste des modèles indisponible"
		if err != nil {
			c.Error += " : " + err.Error()
		}
	}
	for _, m := range c.Options {
		if m.Label == c.DefaultLabel {
			c.Default = m.ID
			c.DefaultEffort = m.DefaultEffort
		}
	}
	return c
}

// ModelCache keeps catalogs for a while: listing AGY models starts the CLI.
type ModelCache struct {
	TTL  time.Duration
	Root string
	// Fetch replaces Store.Models in tests.
	Fetch func(*Store, Profile) ModelCatalog

	mu      sync.Mutex
	entries map[string]ModelCatalog
}

// Get returns the catalog of a person's profile for a CLI.
func (c *ModelCache) Get(provider, person string) (ModelCatalog, bool) {
	root := c.Root
	if root == "" {
		root = DefaultRoot()
	}
	s := ReadStore(root)
	var (
		p  Profile
		ok bool
	)
	if strings.TrimSpace(person) == "" {
		profiles, _ := s.Profiles()
		for _, cand := range profiles {
			if cand.Provider == provider {
				p, ok = cand, true
				break
			}
		}
		if !ok && provider == "claude" {
			cat := claudeModels("")
			cat.FetchedAt = time.Now()
			return cat, true
		}
	} else {
		p, ok = s.ForPerson(provider, person, nil)
	}
	if !ok {
		return ModelCatalog{}, false
	}
	c.mu.Lock()
	e, found := c.entries[p.ID]
	c.mu.Unlock()
	if found && time.Since(e.FetchedAt) < c.TTL && e.Error == "" {
		return e, true
	}
	fetch := c.Fetch
	if fetch == nil {
		fetch = func(s *Store, p Profile) ModelCatalog { return s.Models(p) }
	}
	e = fetch(s, p)
	c.mu.Lock()
	if c.entries == nil {
		c.entries = map[string]ModelCatalog{}
	}
	c.entries[p.ID] = e
	c.mu.Unlock()
	return e, true
}

// InvalidateProvider forgets the catalogs of one CLI (after an update).
func (c *ModelCache) InvalidateProvider(provider string) {
	root := c.Root
	if root == "" {
		root = DefaultRoot()
	}
	profiles, _ := ReadStore(root).Profiles()
	c.mu.Lock()
	defer c.mu.Unlock()
	for _, p := range profiles {
		if p.Provider == provider {
			delete(c.entries, p.ID)
		}
	}
}

type errorText string

func (e errorText) Error() string { return string(e) }
