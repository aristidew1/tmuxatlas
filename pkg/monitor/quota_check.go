package monitor

import (
	"fmt"
	"regexp"
	"strings"
	"time"
)

// CLIAccounts returns a deep copy of the latest collected CLI account usage
// and quota snapshots without blocking on probes.
func (m *Monitor) CLIAccounts() []CLIAccountUsage {
	if m == nil {
		return nil
	}
	m.mu.RLock()
	defer m.mu.RUnlock()
	if len(m.cliAccounts) == 0 {
		return nil
	}
	nowUnix := time.Now().Unix()
	out := make([]CLIAccountUsage, len(m.cliAccounts))
	for i, acc := range m.cliAccounts {
		if len(acc.Windows) > 0 {
			wins := make([]QuotaWindow, len(acc.Windows))
			for j, w := range acc.Windows {
				w.Expired = w.ResetsAt > 0 && w.ResetsAt <= nowUnix
				wins[j] = w
			}
			acc.Windows = wins
		}
		if acc.Extra != nil {
			cp := *acc.Extra
			acc.Extra = &cp
		}
		out[i] = acc
	}
	return out
}

// IsAccountExhausted reports whether the given (cli, person, model) account
// currently has an active 100%-used quota window without remaining extra usage.
func IsAccountExhausted(accounts []CLIAccountUsage, cli, person, model string, now time.Time) (bool, time.Time, string) {
	acc, ok := findAccountUsage(accounts, cli, person)
	if !ok || !acc.Connected {
		return false, time.Time{}, ""
	}
	if acc.QuotaAt == 0 || now.Sub(time.Unix(acc.QuotaAt, 0)) > 2*time.Hour {
		return false, time.Time{}, ""
	}
	if acc.Extra != nil && acc.Extra.Enabled && (!acc.Extra.LimitReached || acc.Extra.Unlimited) {
		return false, time.Time{}, ""
	}

	nowUnix := now.Unix()
	var active []QuotaWindow
	for _, w := range acc.Windows {
		if w.ResetsAt > nowUnix {
			active = append(active, w)
		}
	}
	if len(active) == 0 {
		return false, time.Time{}, ""
	}

	if strings.TrimSpace(model) == "" && strings.EqualFold(cli, "agy") {
		// AGY runs its own default model when none is chosen.
		model = acc.LastModel
	}
	return latestExhaustedWindow(windowsForModel(cli, active, model))
}
func findAccountUsage(accounts []CLIAccountUsage, cli, person string) (CLIAccountUsage, bool) {
	if person == "" {
		var match CLIAccountUsage
		count := 0
		for _, acc := range accounts {
			if strings.EqualFold(acc.CLI, cli) && acc.Connected {
				match = acc
				count++
			}
		}
		return match, count == 1
	}
	for _, acc := range accounts {
		if strings.EqualFold(acc.CLI, cli) && strings.EqualFold(acc.Person, person) {
			return acc, true
		}
	}
	return CLIAccountUsage{}, false
}

func latestExhaustedWindow(windows []QuotaWindow) (bool, time.Time, string) {
	exhausted := false
	var resetAt time.Time
	label := ""
	for _, w := range windows {
		if w.UsedPercent < 100 {
			continue
		}
		t := time.Unix(w.ResetsAt, 0)
		if !exhausted || t.After(resetAt) {
			exhausted = true
			resetAt = t
			label = w.Label
		}
	}
	if !exhausted {
		return false, time.Time{}, ""
	}
	return true, resetAt, fmt.Sprintf("Quota %s épuisé (100%%)", label)
}

// windowsForModel keeps the windows that limit a model: every account-wide
// window (no scope), plus the scoped group that best names the model. Scope
// is "<label words>" or "<label words>|<model list>" (AGY groups). With no
// model, AGY scoped windows count only when every one of them is full: then
// no model is left to run.
func windowsForModel(cli string, windows []QuotaWindow, model string) []QuotaWindow {
	var out, scoped []QuotaWindow
	for _, w := range windows {
		if w.Scope == "" && strings.EqualFold(cli, "agy") {
			// Every AGY window belongs to a model group, named by its label.
			w.Scope = strings.Join(scopeWords(w.Label), " ") + "|"
		}
		switch w.Scope {
		case "":
			out = append(out, w)
		case "-":
		default:
			scoped = append(scoped, w)
		}
	}
	if len(scoped) == 0 {
		return out
	}
	m := strings.ToLower(strings.TrimSpace(model))
	if m == "" {
		if !strings.EqualFold(cli, "agy") {
			// The CLI's default model is unknown here: a per-model limit
			// cannot be said to block it.
			return out
		}
		for _, w := range scoped {
			if w.UsedPercent < 100 {
				return out
			}
		}
		return append(out, scoped...)
	}
	best := bestScope(scoped, m, !strings.EqualFold(cli, "agy"))
	if best == "" && strings.EqualFold(cli, "agy") {
		// An unknown AGY model id: Gemini is the CLI's own family.
		for _, w := range scoped {
			if strings.HasPrefix(w.Scope, "gemini|") {
				best = w.Scope
				break
			}
		}
	}
	for _, w := range scoped {
		if w.Scope == best && best != "" {
			out = append(out, w)
		}
	}
	return out
}

var scopeSplit = regexp.MustCompile(`[^a-z0-9]+`)

var scopeStopWords = map[string]bool{"and": true, "models": true, "model": true, "group": true, "the": true}

// modelFamilies groups names that mean one vendor family.
var modelFamilies = map[string]string{"opus": "claude", "sonnet": "claude", "haiku": "claude", "oss": "gpt"}

func scopeWords(s string) []string {
	var out []string
	for _, w := range scopeSplit.Split(strings.ToLower(s), -1) {
		if len(w) < 2 || scopeStopWords[w] || strings.Trim(w, "0123456789") == "" {
			continue
		}
		out = append(out, w)
	}
	return out
}

// bestScope scores each scope by the words of its label found in the model
// (minus those missing), then falls back to the model list of the group.
// strict (a model slug such as "gpt-6-spark") needs every word; AGY group
// titles list families ("claude and gpt"), so one word is enough there.
func bestScope(scoped []QuotaWindow, model string, strict bool) string {
	modelWords := map[string]bool{}
	for _, w := range scopeWords(model) {
		modelWords[w] = true
		if fam, ok := modelFamilies[w]; ok {
			modelWords[fam] = true
		}
	}
	best, bestScore := "", 0
	seen := map[string]bool{}
	for _, w := range scoped {
		if seen[w.Scope] {
			continue
		}
		seen[w.Scope] = true
		label, _, _ := strings.Cut(w.Scope, "|")
		matched, missing := 0, 0
		for _, word := range scopeWords(label) {
			if modelWords[word] {
				matched++
			} else {
				missing++
			}
		}
		if strict && missing > 0 {
			continue
		}
		if score := matched*2 - missing; matched > 0 && score > bestScore {
			best, bestScore = w.Scope, score
		}
	}
	if best != "" {
		return best
	}
	// "Orchestrator (Neon)" is in the Gemini group's model list.
	for _, w := range scoped {
		if _, list, ok := strings.Cut(w.Scope, "|"); ok && list != "" {
			for _, item := range strings.Split(list, ",") {
				item = strings.TrimSpace(item)
				if len(item) >= 4 && (strings.Contains(model, item) || strings.Contains(item, model)) {
					return w.Scope
				}
			}
		}
	}
	return ""
}
