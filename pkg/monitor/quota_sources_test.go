package monitor

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Shapes taken from real answers, values changed.
const claudeUsageSample = `{
 "five_hour": {"utilization": 47.0, "resets_at": "2026-11-28T15:19:59.756030+00:00", "limit_dollars": null, "locked_reason": null},
 "seven_day": {"utilization": 52.0, "resets_at": "2026-12-02T04:59:59.756049+00:00"},
 "seven_day_oauth_apps": null,
 "seven_day_opus": {"utilization": 100.0, "resets_at": "2026-12-01T10:00:00+00:00"},
 "seven_day_sonnet": null,
 "tangelo": {"utilization": 100.0, "resets_at": "2026-12-01T10:00:00+00:00"},
 "seven_day_ember": {"utilization": 12.0, "resets_at": "2026-12-01T10:00:00+00:00"},
 "extra_usage": {"is_enabled": false, "monthly_limit": 2000, "used_credits": 2108.0, "utilization": 100.0, "currency": "EUR", "decimal_places": 2, "disabled_reason": "org_level_disabled_until", "spend_limit_reached": true},
 "limits": [
  {"kind": "session", "group": "session", "percent": 47, "resets_at": "2026-11-28T15:19:59Z", "scope": null, "is_active": false},
  {"kind": "weekly_scoped", "percent": 30, "resets_at": "2026-12-01T10:00:00Z", "scope": {"model": {"display_name": "Fable"}}, "is_active": true}
 ]
}`

func TestParseClaudeUsage(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	res, err := parseClaudeUsage([]byte(claudeUsageSample), now)
	if err != nil {
		t.Fatal(err)
	}
	got := map[string]QuotaWindow{}
	var labels []string
	for _, w := range res.windows {
		got[w.Label] = w
		labels = append(labels, w.Label)
	}
	want := []string{"5 h", "7 j", "Opus (7 j)", "Ember (7 j)", "Fable (7 j)"}
	if strings.Join(labels, ",") != strings.Join(want, ",") {
		t.Fatalf("labels = %v, want %v", labels, want)
	}
	if w := got["5 h"]; w.UsedPercent != 47 || w.WindowMin != 300 || w.ResetsAt != time.Date(2026, 11, 28, 15, 19, 59, 0, time.UTC).Unix() || w.Scope != "" {
		t.Fatalf("5 h = %+v", w)
	}
	if got["Opus (7 j)"].Scope != "opus" || got["Fable (7 j)"].Scope != "fable" || got["Ember (7 j)"].Scope != "ember" {
		t.Fatalf("scopes = %+v", res.windows)
	}
	if _, ok := got["tangelo"]; ok {
		t.Fatal("unknown code names must be ignored")
	}
	if res.extra == nil || res.extra.Used != 21.08 || res.extra.Limit != 20 || !res.extra.LimitReached || res.extra.Currency != "EUR" {
		t.Fatalf("extra = %+v", res.extra)
	}

	// A window without reset (not started) is still read.
	res, err = parseClaudeUsage([]byte(`{"five_hour":{"utilization":0,"resets_at":null},"seven_day":{"utilization":100,"resets_at":"2026-11-29T15:00:00Z"}}`), now)
	if err != nil || len(res.windows) != 2 || res.windows[0].ResetsAt != 0 || res.windows[1].UsedPercent != 100 {
		t.Fatalf("res = %+v, err = %v", res, err)
	}

	// A new shape with no known window is an error that names the keys.
	if _, err := parseClaudeUsage([]byte(`{"buckets":[],"plan":"max"}`), now); err == nil || !strings.Contains(err.Error(), "buckets") {
		t.Fatalf("err = %v", err)
	}
	if _, err := parseClaudeUsage([]byte(`<html>`), now); err == nil {
		t.Fatal("HTML must be an error")
	}

	shape := jsonShape([]byte(`{"buckets":[{"a":1}],"plan":"max","five_hour":null,"session":{"used":3,"cap":10}}`))
	for _, want := range []string{"buckets: liste", "plan: texte", "five_hour: null", "session: {cap, used}"} {
		if !strings.Contains(shape, want) {
			t.Fatalf("shape lacks %q:\n%s", want, shape)
		}
	}
	if strings.Contains(shape, "max") || strings.Contains(shape, "10") {
		t.Fatalf("shape must not carry values:\n%s", shape)
	}
}

func writeClaudeProfile(t *testing.T, root, id, person string, expires time.Time) string {
	t.Helper()
	dir := filepath.Join(root, id)
	if err := os.MkdirAll(filepath.Join(dir, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	prof, _ := json.Marshal(map[string]string{"id": id, "provider": "claude", "name": "Claude " + person, "person": person})
	if err := os.WriteFile(filepath.Join(dir, "profile.json"), prof, 0o600); err != nil {
		t.Fatal(err)
	}
	creds, _ := json.Marshal(map[string]any{"claudeAiOauth": map[string]any{
		"accessToken": "token-" + id, "refreshToken": "refresh-" + id, "expiresAt": expires.UnixMilli(),
	}})
	if err := os.WriteFile(filepath.Join(dir, "config", ".credentials.json"), creds, 0o600); err != nil {
		t.Fatal(err)
	}
	return dir
}

func TestProbeClaudeQuotasThroughTheUsageEndpoint(t *testing.T) {
	now := time.Now()
	var calls []string
	status := map[string]int{}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		auth := r.Header.Get("Authorization")
		calls = append(calls, auth)
		if r.Method != http.MethodGet || r.Header.Get("anthropic-beta") != "oauth-2025-04-20" || !strings.HasPrefix(auth, "Bearer token-") {
			http.Error(w, "bad request", http.StatusBadRequest)
			return
		}
		if code := status[strings.TrimPrefix(auth, "Bearer token-")]; code != 0 {
			http.Error(w, "no", code)
			return
		}
		_, _ = w.Write([]byte(claudeUsageSample))
	}))
	defer srv.Close()
	oldURL := claudeUsageURL
	claudeUsageURL = srv.URL
	t.Cleanup(func() { claudeUsageURL = oldURL })
	claudeBackoffMu.Lock()
	claudeBackoffs = map[string]claudeBackoff{}
	claudeBackoffMu.Unlock()

	root := t.TempDir()
	writeClaudeProfile(t, root, "aaaa", "Aris", now.Add(time.Hour))
	writeClaudeProfile(t, root, "bbbb", "Expired", now.Add(30*time.Second))
	writeClaudeProfile(t, root, "cccc", "Refused", now.Add(time.Hour))
	status["cccc"] = http.StatusUnauthorized

	res, errs, skipped := probeAllClaudeQuotas(context.Background(), root, now, nil, nil)
	if len(res) != 1 || len(res["aaaa"].windows) == 0 {
		t.Fatalf("res = %+v", res)
	}
	if !strings.Contains(errs["cccc"], "jeton refusé") || len(errs) != 1 {
		t.Fatalf("errs = %v", errs)
	}
	if skipped != 1 {
		t.Fatalf("an expiring token must be left to the CLI, skipped = %d", skipped)
	}
	for _, c := range calls {
		if c == "Bearer token-bbbb" {
			t.Fatal("an expiring token must never be sent")
		}
	}

	// A refused token is not retried until it changes, a fresh one waits.
	calls = nil
	_, _, _ = probeAllClaudeQuotas(context.Background(), root, now.Add(time.Minute), res, nil)
	if len(calls) != 0 {
		t.Fatalf("calls = %v, want none", calls)
	}
	// A new login lifts the back-off at once.
	time.Sleep(10 * time.Millisecond)
	status["cccc"] = 0
	writeClaudeProfile(t, root, "cccc", "Refused", now.Add(2*time.Hour))
	res, errs, _ = probeAllClaudeQuotas(context.Background(), root, now.Add(2*time.Minute), res, nil)
	if _, ok := res["cccc"]; !ok || len(errs) != 0 {
		t.Fatalf("after a new login: res = %v, errs = %v", res, errs)
	}

	// Rate limited by the endpoint: a short back-off, an error to show.
	status["aaaa"] = http.StatusTooManyRequests
	_, errs, _ = probeAllClaudeQuotas(context.Background(), root, now.Add(3*time.Minute), nil, map[string]agyProbeTarget{"aaaa": {force: true}})
	if !strings.Contains(errs["aaaa"], "429") {
		t.Fatalf("errs = %v", errs)
	}
}

func TestClaudeLoggedIn(t *testing.T) {
	root := t.TempDir()
	dir := writeClaudeProfile(t, root, "aaaa", "Aris", time.Now().Add(time.Hour))
	if !claudeLoggedIn(filepath.Join(dir, "config")) {
		t.Fatal("tokens present: logged in")
	}
	// What Claude leaves after a logout.
	if err := os.WriteFile(filepath.Join(dir, "config", ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"","refreshToken":"","expiresAt":0,"loginEnded":true}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if claudeLoggedIn(filepath.Join(dir, "config")) {
		t.Fatal("an ended login is not a connection")
	}
}

func TestParseCodexModelSpecificLimit(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	raw := []byte(`{"id":2,"result":{"ordinaryUsageAllowed":true,
	 "rateLimits":{"limitId":"codex","limitName":null,"primary":{"usedPercent":6,"windowDurationMins":300,"resetsAt":1795880937},"secondary":{"usedPercent":67,"windowDurationMins":10080,"resetsAt":1796031885},"credits":{"hasCredits":false,"unlimited":false,"balance":"0"},"spendControlReached":false,"planType":"plus","rateLimitReachedType":null},
	 "rateLimitsByLimitId":{
	  "codex":{"limitId":"codex","primary":{"usedPercent":6,"windowDurationMins":300,"resetsAt":1795880937}},
	  "codex_spark":{"limitId":"codex_spark","limitName":"GPT-6 Spark","normalModelSlug":"gpt-6-spark","primary":{"usedPercent":100,"windowDurationMins":300,"resetsAt":1795880000},"rateLimitReachedType":"rate_limit_reached"}
	 },
	 "rateLimitResetCredits":{"availableCount":3},
	 "somethingNew":{"x":1}}}`)
	res, errMsg := parseCodexAppServerQuota(raw, nil, now)
	if errMsg != "" {
		t.Fatal(errMsg)
	}
	if len(res.windows) != 3 {
		t.Fatalf("windows = %+v", res.windows)
	}
	if res.windows[0].Label != "5 h" || res.windows[0].Scope != "" || res.windows[1].Label != "7 j" {
		t.Fatalf("main limit = %+v", res.windows[:2])
	}
	spark := res.windows[2]
	if spark.Label != "GPT-6 Spark (5 h)" || spark.Scope != "gpt-6-spark" || spark.UsedPercent != 100 {
		t.Fatalf("spark = %+v", spark)
	}
	if res.plan != "Plus" {
		t.Fatalf("plan = %q", res.plan)
	}

	// A spend cap blocks even below 100 %.
	raw = []byte(`{"id":2,"result":{"rateLimits":{"limitId":"codex","primary":{"usedPercent":40,"windowDurationMins":300,"resetsAt":1795880937},"spendControlReached":true}}}`)
	res, _ = parseCodexAppServerQuota(raw, nil, now)
	if res.windows[0].UsedPercent != 100 {
		t.Fatalf("spend control: %+v", res.windows)
	}
}

func TestParseRealAgyUsageScreen(t *testing.T) {
	raw, err := os.ReadFile(filepath.Join("testdata", "agy-1.5.19-usage.ansi"))
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 28, 11, 59, 0, 0, time.UTC)
	res := parseAgyUsageScreen(string(raw), now)
	if res.plan != "Pro" {
		t.Fatalf("plan = %q", res.plan)
	}
	var labels []string
	for _, w := range res.windows {
		labels = append(labels, w.Label)
	}
	if strings.Join(labels, ",") != "Gemini 5 h,Gemini 7 j,Claude/GPT 5 h,Claude/GPT 7 j" {
		t.Fatalf("labels = %v", labels)
	}
	week := res.windows[1]
	if week.UsedPercent != 49.49 || week.ResetsAt != now.Add(6*24*time.Hour+19*time.Minute).Unix() {
		t.Fatalf("weekly Gemini = %+v (days must count)", week)
	}
	if res.windows[0].UsedPercent != 0.06 || res.windows[0].ResetsAt != now.Add(3*time.Hour+45*time.Minute).Unix() {
		t.Fatalf("5 h Gemini = %+v", res.windows[0])
	}
	if res.windows[2].UsedPercent != 0 || res.windows[2].ResetsAt != 0 {
		t.Fatalf("Claude/GPT 5 h = %+v (Quota available has no reset)", res.windows[2])
	}
	if !strings.HasPrefix(res.windows[0].Scope, "gemini|") || !strings.Contains(res.windows[0].Scope, "orchestrator (neon)") {
		t.Fatalf("scope = %q", res.windows[0].Scope)
	}
	if res.windows[2].Scope != "claude gpt|claude opus 5.5, claude sonnet 5.5, gpt-oss 120b" {
		t.Fatalf("scope = %q", res.windows[2].Scope)
	}
}

// Layouts a later AGY could plausibly show: other titles, used instead of
// remaining, value on the title line, other windows.
func TestParseAgyUsageScreenFutureLayouts(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	screen := strings.Join([]string{
		"Models & Quota",
		"GEMINI 5 MODELS",
		"Models within this group: Gemini 5 Pro, Gemini 5 Flash",
		"Daily limit used: 30%",
		"Resets in 4 hours 10 min",
		"Weekly Limit Remaining",
		"[█████░░░░░] 50,5 %",
		"Refreshes in 2 days 3h",
		"IMAGE AND VIDEO MODELS",
		"Twelve-hour limit remaining",
		"[░░░░░░░░░░] 0.00%",
		"Refreshes in 11h",
		"Within each group, models share a weekly limit and a 5-hour limit. Quota is",
		"across all users, while your weekly limit is tied directly to your individual",
		"[██████████] 100.00%",
	}, "\n")
	res := parseAgyUsageScreen(screen, now)
	byLabel := map[string]QuotaWindow{}
	for _, w := range res.windows {
		byLabel[w.Label] = w
	}
	if len(res.windows) != 3 {
		t.Fatalf("windows = %+v", res.windows)
	}
	daily := byLabel["Gemini 5 24 h"]
	if daily.UsedPercent != 30 || daily.WindowMin != 1440 || daily.ResetsAt != now.Add(4*time.Hour+10*time.Minute).Unix() {
		t.Fatalf("daily = %+v (all: %+v)", daily, res.windows)
	}
	var weekly QuotaWindow
	for _, w := range res.windows {
		if w.WindowMin == 10080 {
			weekly = w
		}
	}
	if weekly.UsedPercent != 49.5 || weekly.ResetsAt != now.Add(51*time.Hour).Unix() {
		t.Fatalf("weekly = %+v", weekly)
	}
	img := byLabel["Image/Video 12 h"]
	if img.UsedPercent != 100 || img.WindowMin != 720 {
		t.Fatalf("image = %+v (all: %+v)", img, res.windows)
	}
}

func TestWindowsForModel(t *testing.T) {
	now := time.Date(2026, 11, 28, 12, 0, 0, 0, time.UTC)
	future := now.Add(time.Hour).Unix()
	acc := func(cli, person, lastModel string, wins ...QuotaWindow) CLIAccountUsage {
		for i := range wins {
			wins[i].ResetsAt = future
		}
		return CLIAccountUsage{CLI: cli, Person: person, Connected: true, QuotaAt: now.Unix(), LastModel: lastModel, Windows: wins}
	}
	accounts := []CLIAccountUsage{
		acc("claude", "Opus", "", QuotaWindow{Label: "5 h", UsedPercent: 20}, QuotaWindow{Label: "Opus (7 j)", UsedPercent: 100, Scope: "opus"}),
		acc("codex", "Spark", "", QuotaWindow{Label: "5 h", UsedPercent: 10}, QuotaWindow{Label: "GPT-6 Spark (5 h)", UsedPercent: 100, Scope: "gpt-6-spark"}),
		acc("agy", "Argon", "Orchestrator (Neon)",
			QuotaWindow{Label: "Gemini 7 j", UsedPercent: 10, Scope: "gemini|gemini 4 neon, orchestrator (neon)"},
			QuotaWindow{Label: "Argon 7 j", UsedPercent: 100, Scope: "gemini argon|"},
			QuotaWindow{Label: "Claude/GPT 5 h", UsedPercent: 30, Scope: "claude gpt|claude opus 5.5"}),
		acc("agy", "NeonOut", "Orchestrator (Neon)",
			QuotaWindow{Label: "Gemini 7 j", UsedPercent: 100, Scope: "gemini|gemini 4 neon, orchestrator (neon)"},
			QuotaWindow{Label: "Claude/GPT 5 h", UsedPercent: 30, Scope: "claude gpt|claude opus 5.5"}),
		acc("claude", "Apps", "", QuotaWindow{Label: "5 h", UsedPercent: 10}, QuotaWindow{Label: "Apps (7 j)", UsedPercent: 100, Scope: "-"}),
	}
	cases := []struct {
		cli, person, model string
		want               bool
	}{
		{"claude", "Opus", "opus", true},
		{"claude", "Opus", "claude-opus-5-5", true},
		{"claude", "Opus", "sonnet", false},
		{"claude", "Opus", "", false}, // the default model may be Sonnet: only all-full scopes block
		{"codex", "Spark", "gpt-6-spark", true},
		{"codex", "Spark", "gpt-6.2-sol", false},
		{"codex", "Spark", "", false},
		{"agy", "Argon", "gemini-pro-orchestrator-argon", true},
		{"agy", "Argon", "gemini-4-neon-high", false},
		{"agy", "Argon", "claude-opus-5-5-high", false},
		{"agy", "Argon", "", false},  // default model Orchestrator (Neon) is in the Gemini group
		{"agy", "NeonOut", "", true}, // ...and that group is full
		{"agy", "NeonOut", "claude-sonnet-5-5", false},
		{"agy", "NeonOut", "some-future-model", true}, // unknown ids fall back to the Gemini group
		{"claude", "Apps", "", false},                 // other products never block the CLI
	}
	for _, c := range cases {
		got, _, _ := IsAccountExhausted(accounts, c.cli, c.person, c.model, now)
		if got != c.want {
			t.Errorf("%s/%s model %q: exhausted = %v, want %v", c.cli, c.person, c.model, got, c.want)
		}
	}
}

func TestClaude429BackoffAndRetryAfter(t *testing.T) {
	now := time.Date(2026, 11, 28, 13, 47, 0, 0, time.UTC)
	if got := parseRetryAfter("120", now); got != 2*time.Minute {
		t.Fatalf("Retry-After seconds = %v, want 2m", got)
	}
	if got := parseRetryAfter("10", now); got != time.Minute {
		t.Fatalf("Retry-After floor = %v, want 1m", got)
	}
	if got := parseRetryAfter("7200", now); got != claudeBackoff429Max {
		t.Fatalf("Retry-After cap = %v, want %v", got, claudeBackoff429Max)
	}
	if got := parseRetryAfter("invalid", now); got != 0 {
		t.Fatalf("Retry-After invalid = %v, want 0", got)
	}
	httpDate := now.Add(7 * time.Minute).UTC().Format(http.TimeFormat)
	if got := parseRetryAfter(httpDate, now); got != 7*time.Minute {
		t.Fatalf("Retry-After HTTP-date = %v, want 7m", got)
	}

	var calls int
	var retryAfterHeader string
	statusCode := http.StatusTooManyRequests
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if statusCode != http.StatusOK {
			if retryAfterHeader != "" {
				w.Header().Set("Retry-After", retryAfterHeader)
			}
			http.Error(w, "rate limited", statusCode)
			return
		}
		_, _ = w.Write([]byte(claudeUsageSample))
	}))
	defer srv.Close()
	oldURL := claudeUsageURL
	claudeUsageURL = srv.URL
	t.Cleanup(func() { claudeUsageURL = oldURL })
	claudeBackoffMu.Lock()
	claudeBackoffs = map[string]claudeBackoff{}
	claudeBackoffMu.Unlock()

	root := t.TempDir()
	writeClaudeProfile(t, root, "aaaa", "Aris", now.Add(2*time.Hour))

	// First 429 with Retry-After: 180 (3m)
	retryAfterHeader = "180"
	_, errs, _ := probeAllClaudeQuotas(context.Background(), root, now, nil, nil)
	if !strings.Contains(errs["aaaa"], "429") || calls != 1 {
		t.Fatalf("first 429: calls=%d errs=%v", calls, errs)
	}

	// Clicking force 1 minute later must still skip while Retry-After (3m) has not elapsed.
	_, errs, skipped := probeAllClaudeQuotas(context.Background(), root, now.Add(time.Minute), nil, map[string]agyProbeTarget{"aaaa": {force: true}})
	if calls != 1 || skipped != 1 || len(errs) != 0 {
		t.Fatalf("force inside Retry-After must skip: calls=%d skipped=%d errs=%v", calls, skipped, errs)
	}

	// After 3m01s, force is allowed; another 429 without Retry-After escalates exponential backoff to 10m.
	retryAfterHeader = ""
	_, errs, _ = probeAllClaudeQuotas(context.Background(), root, now.Add(3*time.Minute+time.Second), nil, map[string]agyProbeTarget{"aaaa": {force: true}})
	if calls != 2 || !strings.Contains(errs["aaaa"], "429") {
		t.Fatalf("second 429: calls=%d errs=%v", calls, errs)
	}

	// Normal background probe 6 minutes later is still backed off (10m backoff).
	_, errs, skipped = probeAllClaudeQuotas(context.Background(), root, now.Add(9*time.Minute), nil, nil)
	if calls != 2 || skipped != 1 || len(errs) != 0 {
		t.Fatalf("background probe inside 10m exponential backoff must skip: calls=%d skipped=%d errs=%v", calls, skipped, errs)
	}

	// After forceUntil (2m) when API recovers, force succeeds and clears the backoff.
	statusCode = http.StatusOK
	res, errs, _ := probeAllClaudeQuotas(context.Background(), root, now.Add(9*time.Minute), nil, map[string]agyProbeTarget{"aaaa": {force: true}})
	if calls != 3 || len(errs) != 0 || len(res["aaaa"].windows) == 0 {
		t.Fatalf("recovery probe failed: calls=%d res=%+v errs=%v", calls, res, errs)
	}
}
