package monitor

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// Claude quotas come from the endpoint Claude Code itself reads for /usage
// (GET /api/oauth/usage), with the account's current OAuth access token.
// Atlas never refreshes or writes the token: an expired token is left to the
// real Claude sessions, and the quota keeps its last value until then. Since
// nothing is typed into a terminal, a new Claude screen cannot break it.

var (
	// claudeUsageURL is a variable so tests can point it at a local server.
	claudeUsageURL    = "https://api.anthropic.com/api/oauth/usage"
	claudeUsageClient = &http.Client{Timeout: 15 * time.Second}
)

const (
	// claudeActiveMinAge avoids hammering Anthropic's /api/oauth/usage every
	// 2 minutes when a live session (such as dictation) stays open.
	claudeActiveMinAge = 5 * time.Minute
	claudeIdleMaxAge   = 15 * time.Minute
	// claudeTokenMargin: a token about to expire is not used, so a request
	// never races the CLI's own refresh.
	claudeTokenMargin = 2 * time.Minute
	// Back-off after a failed read, per account.
	claudeBackoffError    = 5 * time.Minute
	claudeBackoffRejected = 30 * time.Minute
	claudeBackoff429Min   = 5 * time.Minute
	claudeBackoff429Max   = 30 * time.Minute
	claude429ForceMinWait = 2 * time.Minute
)

type claudeQuotaResult struct {
	fetchedAt int64
	windows   []QuotaWindow
	extra     *ExtraUsage
}

type claudeBackoff struct {
	until       time.Time
	forceUntil  time.Time
	credsMtime  int64 // a new login lifts a "token refused" back-off at once
	rateLimited bool
	strikes     int
}

var (
	claudeBackoffMu sync.Mutex
	claudeBackoffs  = map[string]claudeBackoff{}
)

// claudeCreds is the OAuth metadata of a profile; the token itself is only
// sent to Anthropic, never logged.
type claudeCreds struct {
	accessToken string
	expiresAt   time.Time
	mtime       int64
}

func readClaudeCredentials(configDir string) (claudeCreds, bool) {
	path := filepath.Join(configDir, ".credentials.json")
	info, err := os.Stat(path)
	if err != nil {
		return claudeCreds{}, false
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		return claudeCreds{}, false
	}
	var doc struct {
		OAuth struct {
			AccessToken  string `json:"accessToken"`
			RefreshToken string `json:"refreshToken"`
			ExpiresAt    int64  `json:"expiresAt"`
		} `json:"claudeAiOauth"`
	}
	if json.Unmarshal(raw, &doc) != nil || doc.OAuth.AccessToken == "" || doc.OAuth.RefreshToken == "" {
		return claudeCreds{}, false
	}
	return claudeCreds{accessToken: doc.OAuth.AccessToken, expiresAt: time.UnixMilli(doc.OAuth.ExpiresAt), mtime: info.ModTime().UnixNano()}, true
}

// claudeLoggedIn: tokens present and the session not ended.
func claudeLoggedIn(configDir string) bool {
	_, ok := readClaudeCredentials(configDir)
	return ok
}

func claudeBackedOff(id string, creds claudeCreds, force bool, now time.Time) bool {
	claudeBackoffMu.Lock()
	defer claudeBackoffMu.Unlock()
	b, ok := claudeBackoffs[id]
	if !ok {
		return false
	}
	if b.credsMtime != 0 && b.credsMtime != creds.mtime {
		delete(claudeBackoffs, id)
		return false
	}
	if !now.Before(b.until) {
		delete(claudeBackoffs, id)
		return false
	}
	if force {
		return b.rateLimited && now.Before(b.forceUntil)
	}
	return true
}

func recordClaudeFailure(id string, creds claudeCreds, rejected, rateLimited bool, retryAfter time.Duration, now time.Time) {
	claudeBackoffMu.Lock()
	defer claudeBackoffMu.Unlock()
	if rejected {
		claudeBackoffs[id] = claudeBackoff{
			until:      now.Add(claudeBackoffRejected),
			credsMtime: creds.mtime,
		}
		return
	}
	if rateLimited {
		strikes := 1
		if prev, ok := claudeBackoffs[id]; ok && prev.rateLimited {
			strikes = prev.strikes + 1
		}
		shift := min(strikes-1, 3)
		delay := min(claudeBackoff429Min<<shift, claudeBackoff429Max)
		if retryAfter > delay {
			delay = retryAfter
		}
		forceDelay := max(claude429ForceMinWait, retryAfter)
		claudeBackoffs[id] = claudeBackoff{
			until:       now.Add(delay),
			forceUntil:  now.Add(forceDelay),
			rateLimited: true,
			strikes:     strikes,
		}
		return
	}
	claudeBackoffs[id] = claudeBackoff{until: now.Add(claudeBackoffError)}
}

func clearClaudeFailure(id string) {
	claudeBackoffMu.Lock()
	delete(claudeBackoffs, id)
	claudeBackoffMu.Unlock()
}

func parseRetryAfter(header string, now time.Time) time.Duration {
	raw := strings.TrimSpace(header)
	if raw == "" {
		return 0
	}
	var d time.Duration
	if secs, err := strconv.Atoi(raw); err == nil {
		if secs <= 0 {
			return 0
		}
		d = time.Duration(secs) * time.Second
	} else if t, err := http.ParseTime(raw); err == nil {
		d = t.Sub(now)
		if d <= 0 {
			return 0
		}
	} else {
		return 0
	}
	if d < time.Minute {
		return time.Minute
	}
	if d > claudeBackoff429Max {
		return claudeBackoff429Max
	}
	return d
}

func shouldProbeClaude(prev claudeQuotaResult, hasPrev bool, quotaAt int64, windows []QuotaWindow, live bool, lastActivity int64, now time.Time) bool {
	effectiveQuotaAt := maxInt64(prev.fetchedAt, quotaAt)
	effectiveWins := windows
	if len(effectiveWins) == 0 {
		effectiveWins = prev.windows
	}
	if effectiveQuotaAt <= 0 || len(effectiveWins) == 0 {
		return true
	}
	nowUnix := now.Unix()
	expiredAfterFetch := false
	expiredStillUsed := false
	anySaturated := false
	for _, w := range effectiveWins {
		if w.ResetsAt > effectiveQuotaAt && w.ResetsAt <= nowUnix && (w.UsedPercent > 0 || live || lastActivity >= w.ResetsAt) {
			expiredAfterFetch = true
			break
		}
		if w.ResetsAt > 0 && w.ResetsAt <= nowUnix && w.UsedPercent > 0 {
			expiredStillUsed = true
		}
		if w.UsedPercent >= 100 && (w.ResetsAt == 0 || w.ResetsAt > nowUnix) {
			anySaturated = true
		}
	}
	if expiredAfterFetch {
		return true
	}
	if nowUnix-effectiveQuotaAt < int64(claudeActiveMinAge/time.Second) {
		return false
	}
	if expiredStillUsed {
		return true
	}
	if nowUnix-effectiveQuotaAt >= int64(claudeIdleMaxAge/time.Second) {
		return true
	}
	if anySaturated && lastActivity <= effectiveQuotaAt {
		return false
	}
	if lastActivity > 0 && lastActivity >= effectiveQuotaAt-60 {
		return true
	}
	return false
}

func probeAllClaudeQuotas(ctx context.Context, root string, now time.Time, prev map[string]claudeQuotaResult, hints map[string]agyProbeTarget) (map[string]claudeQuotaResult, map[string]string, int) {
	if root == "" {
		return nil, nil, 0
	}
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, map[string]string{"": "lecture des comptes : " + err.Error()}, 0
	}
	results := make(map[string]claudeQuotaResult)
	errs := make(map[string]string)
	skipped := 0
	for _, entry := range entries {
		if !entry.IsDir() || ctx.Err() != nil {
			continue
		}
		profileDir := filepath.Join(root, entry.Name())
		var prof accountProfile
		raw, err := os.ReadFile(filepath.Join(profileDir, "profile.json"))
		if err != nil || json.Unmarshal(raw, &prof) != nil || prof.Provider != "claude" {
			continue
		}
		id := prof.ID
		if id == "" {
			id = entry.Name()
		}
		creds, ok := readClaudeCredentials(filepath.Join(profileDir, "config"))
		if !ok {
			continue
		}
		hint := hints[id]
		if hint.skip {
			continue
		}
		prevRes, hasPrev := prev[id]
		if !hint.force && !shouldProbeClaude(prevRes, hasPrev, hint.quotaAt, hint.windows, hint.live, hint.lastActivity, now) {
			skipped++
			continue
		}
		if creds.expiresAt.Sub(now) < claudeTokenMargin {
			// Not an error: the next Claude session renews it, then we read.
			skipped++
			continue
		}
		if claudeBackedOff(id, creds, hint.force, now) {
			skipped++
			continue
		}
		res, rejected, rateLimited, retryAfter, errMsg := fetchClaudeUsage(ctx, creds.accessToken, now)
		if errMsg != "" {
			recordClaudeFailure(id, creds, rejected, rateLimited, retryAfter, now)
			errs[id] = errMsg
			continue
		}
		clearClaudeFailure(id)
		results[id] = res
	}
	return results, errs, skipped
}

// fetchClaudeUsage reads one account. rejected is true when the token was
// refused (logged out elsewhere, revoked); rateLimited is true on HTTP 429.
func fetchClaudeUsage(ctx context.Context, token string, now time.Time) (claudeQuotaResult, bool, bool, time.Duration, string) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, claudeUsageURL, nil)
	if err != nil {
		return claudeQuotaResult{}, false, false, 0, err.Error()
	}
	req.Header.Set("Authorization", "Bearer "+token)
	req.Header.Set("anthropic-beta", "oauth-2025-04-20")
	req.Header.Set("Accept", "application/json")
	req.Header.Set("User-Agent", "tmuxatlas")
	resp, err := claudeUsageClient.Do(req)
	if err != nil {
		return claudeQuotaResult{}, false, false, 0, "requête : " + err.Error()
	}
	defer resp.Body.Close()
	body, err := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if err != nil {
		return claudeQuotaResult{}, false, false, 0, "lecture : " + err.Error()
	}
	switch {
	case resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden:
		return claudeQuotaResult{}, true, false, 0, fmt.Sprintf("jeton refusé (HTTP %d)", resp.StatusCode)
	case resp.StatusCode == http.StatusTooManyRequests:
		return claudeQuotaResult{}, false, true, parseRetryAfter(resp.Header.Get("Retry-After"), now), "trop de requêtes (HTTP 429)"
	case resp.StatusCode != http.StatusOK:
		return claudeQuotaResult{}, false, false, 0, fmt.Sprintf("HTTP %d", resp.StatusCode)
	}
	res, err := parseClaudeUsage(body, now)
	if err != nil {
		reportUnreadableQuota("claude", jsonShape(body))
		return claudeQuotaResult{}, false, false, 0, err.Error()
	}
	return res, false, false, 0, ""
}

// jsonShape describes a JSON answer without its values: one line per key
// with its type, or its own keys for an object. Enough to update a reader.
func jsonShape(body []byte) string {
	var doc map[string]json.RawMessage
	if json.Unmarshal(body, &doc) != nil {
		head := strings.TrimSpace(string(body))
		if len(head) > 200 {
			head = head[:200]
		}
		return "réponse non JSON : " + head
	}
	keys := make([]string, 0, len(doc))
	for k := range doc {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var b strings.Builder
	b.WriteString("GET /api/oauth/usage, forme de la réponse :\n")
	for _, k := range keys {
		raw := strings.TrimSpace(string(doc[k]))
		kind := "valeur"
		switch {
		case raw == "null":
			kind = "null"
		case strings.HasPrefix(raw, "{"):
			var sub map[string]json.RawMessage
			_ = json.Unmarshal(doc[k], &sub)
			subKeys := make([]string, 0, len(sub))
			for sk := range sub {
				subKeys = append(subKeys, sk)
			}
			sort.Strings(subKeys)
			kind = "{" + strings.Join(subKeys, ", ") + "}"
		case strings.HasPrefix(raw, "["):
			kind = "liste"
		case strings.HasPrefix(raw, "\""):
			kind = "texte"
		}
		fmt.Fprintf(&b, "%s: %s\n", k, kind)
	}
	return b.String()
}

// claudeUsageWindow is one rate-limit window of the usage document.
type claudeUsageWindow struct {
	Utilization *float64 `json:"utilization"`
	ResetsAt    *string  `json:"resets_at"`
}

// claudeKnownWindows maps the usage keys to labels. Keys Claude adds later
// are read too when their name tells the window (five_hour…, seven_day…);
// other keys (promotions, code names) are ignored so they can never block an
// account by mistake.
var claudeKnownWindows = map[string]struct {
	label string
	mins  int
	order int
	scope string
}{
	"five_hour":            {"5 h", 300, 0, ""},
	"seven_day":            {"7 j", 10080, 1, ""},
	"seven_day_opus":       {"Opus (7 j)", 10080, 2, "opus"},
	"seven_day_sonnet":     {"Sonnet (7 j)", 10080, 3, "sonnet"},
	"seven_day_oauth_apps": {"Apps (7 j)", 10080, 4, "-"},
	"seven_day_cowork":     {"Cowork (7 j)", 10080, 5, "-"},
}

func claudeWindowFor(key string) (label string, mins, order int, scope string, ok bool) {
	if k, found := claudeKnownWindows[key]; found {
		return k.label, k.mins, k.order, k.scope, true
	}
	for prefix, w := range map[string]struct {
		suffix string
		mins   int
	}{"five_hour_": {"5 h", 300}, "seven_day_": {"7 j", 10080}} {
		if rest, found := strings.CutPrefix(key, prefix); found && rest != "" {
			name := strings.ToUpper(rest[:1]) + strings.ReplaceAll(rest[1:], "_", " ")
			// Unknown scope: shown, but only blocks models named after it.
			return fmt.Sprintf("%s (%s)", name, w.suffix), w.mins, 10, strings.ToLower(strings.ReplaceAll(rest, "_", " ")), true
		}
	}
	return "", 0, 0, "", false
}

func parseClaudeUsage(body []byte, now time.Time) (claudeQuotaResult, error) {
	var doc map[string]json.RawMessage
	if err := json.Unmarshal(body, &doc); err != nil {
		return claudeQuotaResult{}, fmt.Errorf("réponse illisible : %v", err)
	}
	res := claudeQuotaResult{fetchedAt: now.Unix()}
	type ordered struct {
		w     QuotaWindow
		order int
	}
	var wins []ordered
	labels := map[string]bool{}
	for key, raw := range doc {
		label, mins, order, scope, ok := claudeWindowFor(key)
		if !ok {
			continue
		}
		var w claudeUsageWindow
		if json.Unmarshal(raw, &w) != nil || w.Utilization == nil {
			continue
		}
		var resets int64
		if w.ResetsAt != nil {
			resets = parseTimestampUnix(*w.ResetsAt)
		}
		wins = append(wins, ordered{QuotaWindow{Label: label, UsedPercent: *w.Utilization, WindowMin: mins, ResetsAt: resets, Scope: scope}, order})
		labels[label] = true
	}

	// Per-model weekly limits arrive as rows of "limits".
	var limits []struct {
		Kind     string   `json:"kind"`
		Percent  *float64 `json:"percent"`
		ResetsAt string   `json:"resets_at"`
		IsActive bool     `json:"is_active"`
		Scope    *struct {
			Model *struct {
				DisplayName string `json:"display_name"`
			} `json:"model"`
		} `json:"scope"`
	}
	if raw, ok := doc["limits"]; ok {
		_ = json.Unmarshal(raw, &limits)
	}
	for _, lim := range limits {
		if lim.Kind != "weekly_scoped" || lim.Percent == nil || lim.Scope == nil || lim.Scope.Model == nil || lim.Scope.Model.DisplayName == "" {
			continue
		}
		if *lim.Percent <= 0 && !lim.IsActive {
			continue
		}
		name := lim.Scope.Model.DisplayName
		label := name + " (7 j)"
		if labels[label] {
			continue
		}
		labels[label] = true
		wins = append(wins, ordered{QuotaWindow{Label: label, UsedPercent: *lim.Percent, WindowMin: 10080, ResetsAt: parseTimestampUnix(lim.ResetsAt), Scope: strings.ToLower(name)}, 20})
	}
	sort.SliceStable(wins, func(i, j int) bool {
		if wins[i].order != wins[j].order {
			return wins[i].order < wins[j].order
		}
		return wins[i].w.Label < wins[j].w.Label
	})
	for _, w := range wins {
		res.windows = append(res.windows, w.w)
	}

	if raw, ok := doc["extra_usage"]; ok {
		var ex struct {
			IsEnabled         bool     `json:"is_enabled"`
			MonthlyLimit      *float64 `json:"monthly_limit"`
			UsedCredits       *float64 `json:"used_credits"`
			Utilization       *float64 `json:"utilization"`
			Currency          string   `json:"currency"`
			DecimalPlaces     *int     `json:"decimal_places"`
			DisabledReason    string   `json:"disabled_reason"`
			SpendLimitReached bool     `json:"spend_limit_reached"`
		}
		if json.Unmarshal(raw, &ex) == nil && (ex.IsEnabled || deref(ex.MonthlyLimit) > 0 || deref(ex.UsedCredits) > 0) {
			scale := 100.0
			if ex.DecimalPlaces != nil {
				scale = pow10(*ex.DecimalPlaces)
			}
			res.extra = &ExtraUsage{
				Enabled:        ex.IsEnabled,
				Used:           deref(ex.UsedCredits) / scale,
				Limit:          deref(ex.MonthlyLimit) / scale,
				UsedPercent:    deref(ex.Utilization),
				Currency:       ex.Currency,
				LimitReached:   ex.SpendLimitReached,
				DisabledReason: ex.DisabledReason,
			}
		}
	}
	if len(res.windows) == 0 {
		keys := make([]string, 0, len(doc))
		for k := range doc {
			keys = append(keys, k)
		}
		sort.Strings(keys)
		if len(keys) > 12 {
			keys = keys[:12]
		}
		return res, fmt.Errorf("aucune fenêtre de quota dans la réponse (clés : %s)", strings.Join(keys, ", "))
	}
	return res, nil
}

func deref(v *float64) float64 {
	if v == nil {
		return 0
	}
	return *v
}

func pow10(n int) float64 {
	if n < 0 || n > 8 {
		return 1
	}
	out := 1.0
	for i := 0; i < n; i++ {
		out *= 10
	}
	return out
}
