package aiaccounts

import (
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"
)

func TestClaudeModelsIncludesEffortsAndSettingsDefaults(t *testing.T) {
	cfg := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg, ".claude.json"), []byte(`{
		"additionalModelOptionsCache": [
			{"value": "claude-fable-5-2[1m]", "label": "Fable"}
		]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "settings.json"), []byte(`{
		"model": "opus",
		"effortLevel": "medium",
		"modelSettings": {
			"claude-opus-5-5": {"effortLevel": "high"}
		}
	}`), 0o600); err != nil {
		t.Fatal(err)
	}

	cat := claudeModels(cfg)
	if cat.Default != "opus" || cat.DefaultLabel != "Opus (le plus récent)" || cat.DefaultEffort != "high" {
		t.Fatalf("unexpected defaults: %+v", cat)
	}
	if len(cat.Options) != 4 || cat.Options[3].ID != "claude-fable-5-2[1m]" {
		t.Fatalf("unexpected options: %+v", cat.Options)
	}
	for _, opt := range cat.Options {
		if !slices.Equal(opt.Efforts, []string{"low", "medium", "high", "xhigh", "max"}) {
			t.Fatalf("option %s efforts = %v", opt.ID, opt.Efforts)
		}
	}
}

func TestCodexModelsParsesEffortsAndTomlDefaults(t *testing.T) {
	cfg := t.TempDir()
	if err := os.WriteFile(filepath.Join(cfg, "models_cache.json"), []byte(`{
		"models": [
			{
				"slug": "gpt-6-luna",
				"display_name": "GPT-6-Luna",
				"visibility": "list",
				"default_reasoning_level": "medium",
				"supported_reasoning_levels": [{"effort": "low"}, {"effort": "medium"}, {"effort": "high"}, {"effort": "xhigh"}]
			},
			{
				"slug": "gpt-5.6-terra",
				"display_name": "GPT-5.6-Terra",
				"visibility": "list",
				"default_reasoning_level": "high",
				"supported_reasoning_levels": ["low", "medium", "high", "xhigh", "max", "ultra"]
			},
			{
				"slug": "hidden-model",
				"visibility": "hide"
			}
		]
	}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(cfg, "config.toml"), []byte(`
model = "gpt-6-luna"
model_reasoning_effort = "xhigh"

[tui]
model = "should-ignore"
`), 0o600); err != nil {
		t.Fatal(err)
	}

	cat := codexModels(cfg)
	if cat.Error != "" {
		t.Fatalf("unexpected error: %s", cat.Error)
	}
	if cat.Default != "gpt-6-luna" || cat.DefaultLabel != "GPT-6-Luna" || cat.DefaultEffort != "xhigh" {
		t.Fatalf("unexpected codex defaults: %+v", cat)
	}
	if len(cat.Options) != 2 {
		t.Fatalf("len(options) = %d, want 2", len(cat.Options))
	}
	if !slices.Equal(cat.Options[0].Efforts, []string{"low", "medium", "high", "xhigh"}) {
		t.Fatalf("luna efforts = %v", cat.Options[0].Efforts)
	}
	if !slices.Equal(cat.Options[1].Efforts, []string{"low", "medium", "high", "xhigh", "max", "ultra"}) {
		t.Fatalf("terra efforts = %v", cat.Options[1].Efforts)
	}
}

func TestAgyModelEffortAndEmptyPersonFallback(t *testing.T) {
	cases := map[string]string{
		"gemini-4-neon-high":           "high",
		"gemini-4-neon-xhigh":          "xhigh",
		"gemini-3.8-flash-low":         "low",
		"gpt-oss-120b-medium":          "medium",
		"gemini-pro-orchestrator-neon": "",
	}
	for id, want := range cases {
		if got := agyModelEffort(id); got != want {
			t.Errorf("agyModelEffort(%q) = %q, want %q", id, got, want)
		}
	}

	root := t.TempDir()
	cache := &ModelCache{TTL: time.Hour, Root: root}
	cat, ok := cache.Get("claude", "")
	if !ok || len(cat.Options) == 0 {
		t.Fatalf("expected fallback claude catalog for empty person, got ok=%v cat=%+v", ok, cat)
	}

	if _, err := ReadStore(root).Add("agy", "Aris Agy", "", "Aris"); err != nil {
		t.Fatal(err)
	}
	cache2 := &ModelCache{
		TTL:  time.Hour,
		Root: root,
		Fetch: func(_ *Store, p Profile) ModelCatalog {
			return ModelCatalog{
				Default:       "gemini-4-neon-xhigh",
				DefaultEffort: "xhigh",
				Options:       []Model{{ID: "gemini-4-neon-xhigh", Label: "Gemini 4 Neon (XHigh)", DefaultEffort: "xhigh"}},
				Source:        "test:" + p.Person,
			}
		},
	}
	cat2, ok2 := cache2.Get("agy", "")
	if !ok2 || cat2.Default != "gemini-4-neon-xhigh" || cat2.DefaultEffort != "xhigh" {
		t.Fatalf("expected fallback profile lookup for empty person, got ok=%v cat=%+v", ok2, cat2)
	}
}
