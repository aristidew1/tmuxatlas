package monitor

import (
	"testing"
	"time"
)

func TestIsAccountExhausted(t *testing.T) {
	now := time.Date(2026, 11, 27, 16, 0, 0, 0, time.UTC)
	future := now.Add(2 * time.Hour).Unix()
	later := now.Add(5 * time.Hour).Unix()
	past := now.Add(-10 * time.Minute).Unix()

	accounts := []CLIAccountUsage{
		{
			CLI: "claude", Person: "Aris", Connected: true, QuotaAt: now.Add(-5 * time.Minute).Unix(),
			Windows: []QuotaWindow{
				{Label: "5 h", UsedPercent: 100, ResetsAt: future},
				{Label: "7 j", UsedPercent: 40, ResetsAt: later},
			},
		},
		{
			CLI: "claude", Person: "ArisExtra", Connected: true, QuotaAt: now.Add(-5 * time.Minute).Unix(),
			Windows: []QuotaWindow{{Label: "5 h", UsedPercent: 100, ResetsAt: future}},
			Extra:   &ExtraUsage{Enabled: true, LimitReached: false},
		},
		{
			CLI: "claude", Person: "ArisExtraDone", Connected: true, QuotaAt: now.Add(-5 * time.Minute).Unix(),
			Windows: []QuotaWindow{{Label: "5 h", UsedPercent: 100, ResetsAt: future}},
			Extra:   &ExtraUsage{Enabled: true, LimitReached: true},
		},
		{
			CLI: "codex", Person: "Aris", Connected: true, QuotaAt: now.Add(-5 * time.Minute).Unix(),
			Windows: []QuotaWindow{{Label: "7 j", UsedPercent: 100, ResetsAt: later}},
		},
		{
			CLI: "codex", Person: "Expired", Connected: true, QuotaAt: now.Add(-5 * time.Minute).Unix(),
			Windows: []QuotaWindow{{Label: "5 h", UsedPercent: 100, ResetsAt: past}},
		},
		{
			CLI: "agy", Person: "Aris", Connected: true, QuotaAt: now.Add(-5 * time.Minute).Unix(),
			Windows: []QuotaWindow{
				{Label: "Gemini 5 h", UsedPercent: 20, ResetsAt: future},
				{Label: "Claude/GPT 5 h", UsedPercent: 100, ResetsAt: future},
			},
		},
		{
			CLI: "agy", Person: "AllGone", Connected: true, QuotaAt: now.Add(-5 * time.Minute).Unix(),
			Windows: []QuotaWindow{
				{Label: "Gemini 5 h", UsedPercent: 100, ResetsAt: future},
				{Label: "Claude/GPT 5 h", UsedPercent: 100, ResetsAt: later},
			},
		},
		{
			CLI: "claude", Person: "Stale", Connected: true, QuotaAt: now.Add(-3 * time.Hour).Unix(),
			Windows: []QuotaWindow{{Label: "5 h", UsedPercent: 100, ResetsAt: future}},
		},
	}

	if ok, resetAt, _ := IsAccountExhausted(accounts, "claude", "aris", "", now); !ok || resetAt.Unix() != future {
		t.Fatalf("claude 100%% should be exhausted until %d, got ok=%v reset=%d", future, ok, resetAt.Unix())
	}
	if ok, _, _ := IsAccountExhausted(accounts, "claude", "ArisExtra", "", now); ok {
		t.Fatal("claude with available extra usage must not be considered exhausted")
	}
	if ok, _, _ := IsAccountExhausted(accounts, "claude", "ArisExtraDone", "", now); !ok {
		t.Fatal("claude with extra limit reached must be considered exhausted")
	}
	if ok, resetAt, _ := IsAccountExhausted(accounts, "codex", "Aris", "", now); !ok || resetAt.Unix() != later {
		t.Fatalf("codex 100%% should be exhausted until %d, got ok=%v", later, ok)
	}
	if ok, _, _ := IsAccountExhausted(accounts, "codex", "Expired", "", now); ok {
		t.Fatal("expired 100%% window must not block")
	}
	if ok, _, _ := IsAccountExhausted(accounts, "agy", "Aris", "gemini-4-neon-high", now); ok {
		t.Fatal("agy gemini model should still be available when only Claude/GPT is at 100%")
	}
	if ok, _, _ := IsAccountExhausted(accounts, "agy", "Aris", "claude-sonnet-5-5", now); !ok {
		t.Fatal("agy claude model must be exhausted when Claude/GPT window is at 100%")
	}
	if ok, _, _ := IsAccountExhausted(accounts, "agy", "Aris", "", now); ok {
		t.Fatal("agy default model should not be blocked while Gemini quota remains")
	}
	if ok, resetAt, _ := IsAccountExhausted(accounts, "agy", "AllGone", "", now); !ok || resetAt.Unix() != later {
		t.Fatalf("agy AllGone should be exhausted until %d, got ok=%v reset=%d", later, ok, resetAt.Unix())
	}
	if ok, _, _ := IsAccountExhausted(accounts, "claude", "Stale", "", now); ok {
		t.Fatal("stale quota snapshot (>2h) must not block")
	}
}
