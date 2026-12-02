package monitor

import (
	"testing"
	"time"
)

func TestShouldProbeClaude(t *testing.T) {
	now := time.Date(2026, 11, 16, 15, 54, 0, 0, time.UTC)
	windows := []QuotaWindow{
		{Label: "5 h", UsedPercent: 45, ResetsAt: now.Add(2 * time.Hour).Unix()},
		{Label: "7 j", UsedPercent: 40, ResetsAt: now.Add(72 * time.Hour).Unix()},
	}

	if !shouldProbeClaude(claudeQuotaResult{}, true, 0, windows, false, 0, now) {
		t.Fatal("expected probe when quotaAt is missing")
	}
	if !shouldProbeClaude(claudeQuotaResult{}, true, now.Add(-2*time.Minute).Unix(), nil, false, 0, now) {
		t.Fatal("expected probe when windows are missing")
	}
	if shouldProbeClaude(claudeQuotaResult{}, true, now.Add(-45*time.Second).Unix(), windows, true, now.Unix(), now) {
		t.Fatal("expected active-min-age skip within 5m when no window expired since fetch")
	}
	if shouldProbeClaude(claudeQuotaResult{}, true, now.Add(-2*time.Minute).Unix(), windows, true, now.Add(-1*time.Hour).Unix(), now) {
		t.Fatal("expected skip at 2m even with an open live session")
	}
	if shouldProbeClaude(claudeQuotaResult{}, true, now.Add(-5*time.Minute).Unix(), windows, true, now.Add(-1*time.Hour).Unix(), now) {
		t.Fatal("expected skip at 5m when live session has no recent activity")
	}
	if shouldProbeClaude(claudeQuotaResult{}, true, now.Add(-5*time.Minute).Unix(), windows, false, now.Add(-1*time.Hour).Unix(), now) {
		t.Fatal("expected idle skip within 15m when no recent activity and no reset")
	}
	if !shouldProbeClaude(claudeQuotaResult{}, true, now.Add(-5*time.Minute).Unix(), windows, false, now.Add(-1*time.Minute).Unix(), now) {
		t.Fatal("expected probe at 5m when tokens were consumed after last quota fetch")
	}
	if !shouldProbeClaude(claudeQuotaResult{}, true, now.Add(-15*time.Minute).Unix(), windows, false, 0, now) {
		t.Fatal("expected probe once idle age reaches 15m")
	}

	// Already known 100% saturated account with no newer activity waits until reset or 15m.
	saturatedWindows := []QuotaWindow{
		{Label: "5 h", UsedPercent: 100, ResetsAt: now.Add(2 * time.Hour).Unix()},
		{Label: "7 j", UsedPercent: 59, ResetsAt: now.Add(72 * time.Hour).Unix()},
	}
	lastFetch := now.Add(-6 * time.Minute).Unix()
	if shouldProbeClaude(claudeQuotaResult{}, true, lastFetch, saturatedWindows, true, lastFetch, now) {
		t.Fatal("expected saturated account without new activity to wait before 15m")
	}

	// Exact Aris2 screenshot case: fetched 3h ago, 5h reset 1h ago, tokens used 8m ago.
	expiredWindows := []QuotaWindow{
		{Label: "5 h", UsedPercent: 100, ResetsAt: now.Add(-1 * time.Hour).Unix()},
		{Label: "7 j", UsedPercent: 40, ResetsAt: now.Add(144 * time.Hour).Unix()},
	}
	if !shouldProbeClaude(claudeQuotaResult{}, true, now.Add(-3*time.Hour).Unix(), expiredWindows, false, now.Add(-8*time.Minute).Unix(), now) {
		t.Fatal("expected probe when 5h window expired after last fetch")
	}
	// Reset happened 10s ago after a fetch 30s ago: re-probe immediately even inside 5m.
	justExpired := []QuotaWindow{
		{Label: "5 h", UsedPercent: 100, ResetsAt: now.Add(-10 * time.Second).Unix()},
	}
	if !shouldProbeClaude(claudeQuotaResult{}, true, now.Add(-30*time.Second).Unix(), justExpired, false, 0, now) {
		t.Fatal("expected immediate probe right after a reset")
	}
}
