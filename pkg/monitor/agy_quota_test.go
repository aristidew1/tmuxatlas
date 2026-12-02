package monitor

import (
	"testing"
	"time"
)

func TestParseAgyUsageScreen(t *testing.T) {
	now := time.Date(2026, 11, 16, 14, 25, 0, 0, time.UTC)
	sample := "\x1b[2J\x1b[1;1H" +
		"Antigravity CLI 1.5.9\n" +
		"alice@example.com (Google AI Pro)\n" +
		"└ Models & Quota\n" +
		"GEMINI MODELS\n" +
		"Models within this group: Gemini 4 Hydrogen, Gemini 3.8 Flash\n" +
		"Weekly Limit Remaining\n" +
		"[████████████████████████████████████████████░░░░░░] 88.97%\n" +
		"Refreshes in 165h 15m\n" +
		"Five Hour Limit Remaining\n" +
		"[███████████████████████████████░░░░░░░░░░░░░░░░░░░] 61.40%\n" +
		"Refreshes in 2h 15m\n" +
		"CLAUDE AND GPT MODELS\n" +
		"Models within this group: Claude Opus 5.5, Claude Sonnet 5.5, GPT-OSS 120B\n" +
		"Weekly Limit Remaining\n" +
		"[█████████████████████████░░░░░░░░░░░░░░░░░░░░░░░░░] 49.96%\n" +
		"Refreshes in 165h 8m\n" +
		"Five Hour Limit Remaining\n" +
		"[░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░] 0.00%\n" +
		"Refreshes in 2h 8m\n" +
		"GEMINI 4 ARGON\n" +
		"Gemini 4 Argon Weekly Limit\n" +
		"[██████████████████████████████████████████████████] 100.00%\n" +
		"Quota available\n"

	res := parseAgyUsageScreen(sample, now)
	if res.plan != "Pro" {
		t.Fatalf("plan = %q, want Pro", res.plan)
	}
	if len(res.windows) != 5 {
		t.Fatalf("windows len = %d, want 5: %+v", len(res.windows), res.windows)
	}

	// Order: Gemini 5 h, Gemini 7 j, Claude/GPT 5 h, Claude/GPT 7 j, Argon 7 j
	if res.windows[0].Label != "Gemini 5 h" || res.windows[0].UsedPercent != 38.6 {
		t.Fatalf("win[0] = %+v, want Gemini 5 h at 38.6%%", res.windows[0])
	}
	wantReset := now.Add(2*time.Hour + 15*time.Minute).Unix()
	if res.windows[0].ResetsAt != wantReset {
		t.Fatalf("win[0].ResetsAt = %d, want %d", res.windows[0].ResetsAt, wantReset)
	}
	if res.windows[1].Label != "Gemini 7 j" || res.windows[1].UsedPercent != 11.03 {
		t.Fatalf("win[1] = %+v, want Gemini 7 j at 11.03%%", res.windows[1])
	}
	if res.windows[2].Label != "Claude/GPT 5 h" || res.windows[2].UsedPercent != 100 {
		t.Fatalf("win[2] = %+v, want Claude/GPT 5 h at 100%%", res.windows[2])
	}
	if res.windows[3].Label != "Claude/GPT 7 j" || res.windows[3].UsedPercent != 50.04 {
		t.Fatalf("win[3] = %+v, want Claude/GPT 7 j at 50.04%%", res.windows[3])
	}
	if res.windows[4].Label != "Argon 7 j" || res.windows[4].UsedPercent != 0 {
		t.Fatalf("win[4] = %+v, want Argon 7 j at 0%%", res.windows[4])
	}
}

func TestParseAgyUsageScreen1517(t *testing.T) {
	now := time.Date(2026, 11, 25, 20, 26, 0, 0, time.UTC)
	sample := "\x1b[2J\x1b[1;1H" +
		"Antigravity CLI 1.5.17\n" +
		"alice@example.com\n" +
		"└ Models & Quota\n" +
		"Account: alice@example.com\n" +
		"GEMINI\x1b[1CMODELS\n" +
		"Models within this group: Gemini 4 Neon, Gemini 4 Carbon, Gemini 4 Argon, Gemini 4 Hydrogen\n" +
		"Weekly Limit Remaining\n" +
		"[██████████████████████████████████████████░░░░░░░░] 84.46%\n" +
		"Refreshes in 6d 21h 48m\n" +
		"Five Hour Limit Remaining\n" +
		"[███████████████████░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░] 38.97%\n" +
		"Refreshes in 2h 48m\n" +
		"CLAUDE AND GPT MODELS\n" +
		"Models within this group: Claude Opus 5.5, Claude Sonnet 5.5, GPT-OSS 120B\n" +
		"Weekly Limit Remaining\n" +
		"[██████████████████████████████████████████████████] 100.00%\n" +
		"Quota available\n" +
		"Five Hour Limit Remaining\n" +
		"[██████████████████████████████████████████████████] 100.00%\n" +
		"Quota available\n" +
		"│Within each group, models share a weekly limit and a 5-hour limit.\n" +
		"Orchestrator · Gemini 4 Neon · high\n" +
		"(Google AI Pro)\n"

	res := parseAgyUsageScreen(sample, now)
	if res.plan != "Pro" {
		t.Fatalf("plan = %q, want Pro", res.plan)
	}
	if len(res.windows) != 4 {
		t.Fatalf("windows len = %d, want 4: %+v", len(res.windows), res.windows)
	}
	if res.windows[0].Label != "Gemini 5 h" || res.windows[0].UsedPercent != 61.03 {
		t.Fatalf("win[0] = %+v, want Gemini 5 h at 61.03%%", res.windows[0])
	}
	want5hReset := now.Add(2*time.Hour + 48*time.Minute).Unix()
	if res.windows[0].ResetsAt != want5hReset {
		t.Fatalf("win[0].ResetsAt = %d, want %d", res.windows[0].ResetsAt, want5hReset)
	}
	if res.windows[1].Label != "Gemini 7 j" || res.windows[1].UsedPercent != 15.54 {
		t.Fatalf("win[1] = %+v, want Gemini 7 j at 15.54%%", res.windows[1])
	}
	want7dReset := now.Add(6*24*time.Hour + 21*time.Hour + 48*time.Minute).Unix()
	if res.windows[1].ResetsAt != want7dReset {
		t.Fatalf("win[1].ResetsAt = %d, want %d", res.windows[1].ResetsAt, want7dReset)
	}
	if res.windows[2].Label != "Claude/GPT 5 h" || res.windows[2].UsedPercent != 0 {
		t.Fatalf("win[2] = %+v, want Claude/GPT 5 h at 0%%", res.windows[2])
	}
	if res.windows[3].Label != "Claude/GPT 7 j" || res.windows[3].UsedPercent != 0 {
		t.Fatalf("win[3] = %+v, want Claude/GPT 7 j at 0%%", res.windows[3])
	}
}

func TestParseAgyUsageScreenFutureGroups(t *testing.T) {
	now := time.Date(2026, 11, 25, 20, 0, 0, 0, time.UTC)
	sample := "" +
		"Antigravity CLI 2.1.0\n" +
		"└ Models & Quota\n" +
		"Plan: Ultra\n" +
		"GEMINI 5 ULTRA\n" +
		"Models within this group: Gemini 5 Ultra, Gemini 5 Pro\n" +
		"Daily Limit Remaining\n" +
		"[█████████████████████████░░░░░░░░░░░░░░░░░░░░░░░░░] 50.00%\n" +
		"Resets in 1d 2h 30m\n" +
		"Weekly Limit Used\n" +
		"[██████████░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░░] 22.50%\n" +
		"Resets in 4d 5h\n"

	res := parseAgyUsageScreen(sample, now)
	if res.plan != "Ultra" {
		t.Fatalf("plan = %q, want Ultra", res.plan)
	}
	if len(res.windows) != 2 {
		t.Fatalf("windows len = %d, want 2: %+v", len(res.windows), res.windows)
	}
	if res.windows[0].Label != "Gemini 5 Ultra 24 h" || res.windows[0].UsedPercent != 50 || res.windows[0].WindowMin != 1440 {
		t.Fatalf("win[0] = %+v", res.windows[0])
	}
	if res.windows[0].ResetsAt != now.Add(26*time.Hour+30*time.Minute).Unix() {
		t.Fatalf("win[0].ResetsAt = %d, want %d", res.windows[0].ResetsAt, now.Add(26*time.Hour+30*time.Minute).Unix())
	}
	if res.windows[1].Label != "Gemini 5 Ultra 7 j" || res.windows[1].UsedPercent != 22.5 || res.windows[1].WindowMin != 10080 {
		t.Fatalf("win[1] = %+v", res.windows[1])
	}
	if res.windows[1].ResetsAt != now.Add(4*24*time.Hour+5*time.Hour).Unix() {
		t.Fatalf("win[1].ResetsAt = %d, want %d", res.windows[1].ResetsAt, now.Add(4*24*time.Hour+5*time.Hour).Unix())
	}
}

func TestParseAgyRefreshDuration(t *testing.T) {
	cases := []struct {
		line string
		want time.Duration
	}{
		{"Refreshes in 6d 21h 48m", 6*24*time.Hour + 21*time.Hour + 48*time.Minute},
		{"Refreshes in 165h 15m", 165*time.Hour + 15*time.Minute},
		{"Refreshes in 2h 48m", 2*time.Hour + 48*time.Minute},
		{"Resets in 45m", 45 * time.Minute},
		{"Resets in 30s", 30 * time.Second},
		{"5h window resets in 1 day 3 hours 15 mins", 27*time.Hour + 15*time.Minute},
	}
	for _, tc := range cases {
		got := parseAgyDuration(tc.line)
		if got != tc.want {
			t.Errorf("parseAgyDuration(%q) = %v, want %v", tc.line, got, tc.want)
		}
	}
}

func TestShouldProbeAgy(t *testing.T) {
	now := time.Date(2026, 11, 16, 14, 45, 0, 0, time.UTC)
	prev := agyQuotaResult{
		fetchedAt: now.Add(-2 * time.Minute).Unix(),
		windows: []QuotaWindow{
			{Label: "Gemini 5 h", UsedPercent: 25, ResetsAt: now.Add(2 * time.Hour).Unix()},
		},
	}

	if !shouldProbeAgy(agyQuotaResult{}, false, false, 0, now) {
		t.Fatal("expected probe when no previous result")
	}
	if shouldProbeAgy(prev, true, false, now.Add(-1*time.Hour).Unix(), now) {
		t.Fatal("expected idle skip within 10m when no activity, no live session, and no reset")
	}
	if !shouldProbeAgy(prev, true, true, 0, now) {
		t.Fatal("expected probe when live tmux session is active")
	}
	if !shouldProbeAgy(prev, true, false, now.Add(-1*time.Minute).Unix(), now) {
		t.Fatal("expected probe when recent activity occurred since last probe")
	}

	resetPrev := prev
	resetPrev.windows = []QuotaWindow{
		{Label: "Gemini 5 h", UsedPercent: 40, ResetsAt: now.Add(-10 * time.Second).Unix()},
	}
	if !shouldProbeAgy(resetPrev, true, false, 0, now) {
		t.Fatal("expected probe when a non-zero quota window just reset")
	}

	stalePrev := prev
	stalePrev.fetchedAt = now.Add(-10 * time.Minute).Unix()
	if !shouldProbeAgy(stalePrev, true, false, 0, now) {
		t.Fatal("expected probe once idle age reaches 10m")
	}
}
