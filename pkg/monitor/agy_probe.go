package monitor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"math"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync/atomic"
	"time"
	"unicode"

	"github.com/creack/pty/v2"

	"github.com/LosFurina/tmuxatlas/pkg/aiaccounts"
)

// AGY shows its quotas only on its /usage screen. The probe starts the real
// CLI on the account (isolated by the Go launcher, which also lets AGY renew
// its own token), types /usage and reads the screen. The reader does not rely
// on exact titles: any upper-case heading starts a group, any line naming a
// limit starts a window, the next percentage is its value. A screen it cannot
// read is handed to the unreadable-quota handler (the CLI watch), and the
// account shows why its quota is not fresh.

var unreadableQuota atomic.Pointer[func(cli, content string)]

// SetUnreadableQuotaHandler receives quota screens no reader understood, so
// a CLI update shows up on the Agents page with a ready test case.
func SetUnreadableQuotaHandler(fn func(cli, content string)) {
	if fn == nil {
		unreadableQuota.Store(nil)
		return
	}
	unreadableQuota.Store(&fn)
}

func reportUnreadableQuota(cli, content string) {
	if fn := unreadableQuota.Load(); fn != nil && strings.TrimSpace(content) != "" {
		(*fn)(cli, content)
	}
}

var (
	agyPctRe      = regexp.MustCompile(`(\d+(?:[.,]\d+)?)\s*%`)
	agyDurRe      = regexp.MustCompile(`(?i)(\d+)\s*(days?|d|jours?|j|hours?|hrs?|h|minutes?|mins?|m|seconds?|secs?|s)\b`)
	agyPlanRe     = regexp.MustCompile(`\((Google (?:AI|One) [^)]+)\)`)
	agyPlanMetaRe = regexp.MustCompile(`(?i)^(?:plan|tier)\s*:\s*([A-Za-z0-9 .+_-]+)$`)
	agyCursorFwd  = regexp.MustCompile(`\x1b\[([0-9]*)C`)
	agyDurAfterIn = regexp.MustCompile(`(?i)\b(?:in|dans)\b(.*)$`)
	agyHoursRe    = regexp.MustCompile(`(?i)\b(\d+|one|two|three|four|five|six|eight|twelve)[- ]?(?:hour|hr|h)\b`)
	agyDaysRe     = regexp.MustCompile(`(?i)\b(\d+)[- ]?days?\b`)
	agyRefreshRe  = regexp.MustCompile(`(?i)\b(?:refresh(?:es)?|resets?|renews?)\b.*\b(?:in|dans)\b`)
	agyLimitWord  = regexp.MustCompile(`(?i)\b(?:limit|quota|allowance)\b`)
	agyHeadingBad = regexp.MustCompile(`[%\[\]│|>~└┌]`)
)

var agyNumberWords = map[string]int{"one": 1, "two": 2, "three": 3, "four": 4, "five": 5, "six": 6, "eight": 8, "twelve": 12}

func cleanTerminalText(raw string) []string {
	// "GEMINI\x1b[1CMODELS": a cursor move stands for spaces.
	s := agyCursorFwd.ReplaceAllStringFunc(raw, func(m string) string {
		n, _ := strconv.Atoi(agyCursorFwd.FindStringSubmatch(m)[1])
		if n < 1 {
			n = 1
		}
		if n > 200 {
			n = 200
		}
		return strings.Repeat(" ", n)
	})
	s = ansiCSIPos.ReplaceAllString(s, "\n")
	s = ansiOSCRe.ReplaceAllString(s, "")
	s = ansiCSIRe.ReplaceAllString(s, "")
	s = ansiEscRe.ReplaceAllString(s, "")
	s = strings.ReplaceAll(s, "\r", "\n")
	lines := strings.Split(s, "\n")
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		trimmed := strings.TrimSpace(strings.TrimLeft(strings.TrimSpace(line), "│|"))
		if trimmed != "" {
			out = append(out, trimmed)
		}
	}
	return out
}

// agyHeading: an upper-case title such as "GEMINI MODELS" or "GEMINI 4 ARGON".
func agyHeading(line string) bool {
	if len(line) < 3 || len(line) > 60 || agyHeadingBad.MatchString(line) {
		return false
	}
	letters := 0
	for _, r := range line {
		switch {
		case unicode.IsLower(r):
			return false
		case unicode.IsUpper(r):
			letters++
		case unicode.IsDigit(r), r == ' ', r == '&', r == '-', r == '/', r == '.', r == '(', r == ')':
		default:
			return false
		}
	}
	return letters >= 3
}

// agyGroupLabel keeps the labels the UI already knows: "Gemini",
// "Claude/GPT", "Argon" (for "GEMINI 4 ARGON"); other groups keep their
// full name ("GEMINI 5 ULTRA" is "Gemini 5 Ultra").
func agyGroupLabel(heading string) string {
	words := strings.Fields(strings.ToUpper(heading))
	for len(words) > 1 && (words[len(words)-1] == "MODELS" || words[len(words)-1] == "MODEL" || words[len(words)-1] == "QUOTA") {
		words = words[:len(words)-1]
	}
	joined := strings.Join(words, " ")
	if strings.Contains(joined, "GEMINI") && strings.Contains(joined, "ARGON") {
		return "Argon"
	}
	var parts []string
	for _, w := range words {
		if w == "AND" || w == "&" {
			parts = append(parts, "/")
			continue
		}
		if len(w) > 3 {
			w = w[:1] + strings.ToLower(w[1:])
		}
		parts = append(parts, w)
	}
	return strings.ReplaceAll(strings.Join(parts, " "), " / ", "/")
}

// agyWindowOf reads the window a limit line names: label and minutes.
func agyWindowOf(line string) (string, int, bool) {
	low := strings.ToLower(line)
	switch {
	case strings.Contains(low, "week"):
		return "7 j", 10080, true
	case strings.Contains(low, "month"):
		return "30 j", 43200, true
	case strings.Contains(low, "daily") || strings.Contains(low, "day limit") || strings.Contains(low, "24 hour") || strings.Contains(low, "24-hour"):
		return "24 h", 1440, true
	}
	if m := agyHoursRe.FindStringSubmatch(line); m != nil {
		n, err := strconv.Atoi(m[1])
		if err != nil {
			n = agyNumberWords[strings.ToLower(m[1])]
		}
		if n > 0 {
			return fmt.Sprintf("%d h", n), n * 60, true
		}
	}
	if m := agyDaysRe.FindStringSubmatch(line); m != nil {
		if n, _ := strconv.Atoi(m[1]); n > 0 {
			return fmt.Sprintf("%d j", n), n * 1440, true
		}
	}
	return "", 0, false
}

func parseAgyDuration(line string) time.Duration {
	// "5h window resets in 1 day 3 hours": only what follows "in" counts.
	if m := agyDurAfterIn.FindStringSubmatch(line); m != nil {
		line = m[1]
	}
	var total time.Duration
	for _, m := range agyDurRe.FindAllStringSubmatch(line, -1) {
		val, err := strconv.Atoi(m[1])
		if err != nil || val < 0 {
			continue
		}
		switch strings.ToLower(m[2])[:1] {
		case "d", "j":
			total += time.Duration(val) * 24 * time.Hour
		case "h":
			total += time.Duration(val) * time.Hour
		case "m":
			total += time.Duration(val) * time.Minute
		case "s":
			total += time.Duration(val) * time.Second
		}
	}
	return total
}

func parseAgyUsageScreen(raw string, now time.Time) agyQuotaResult {
	lines := cleanTerminalText(raw)
	res := agyQuotaResult{fetchedAt: now.Unix()}

	type key struct{ group, win string }
	type groupInfo struct {
		order   int
		heading string
		models  string
	}
	parsed := map[key]QuotaWindow{}
	groups := map[string]*groupInfo{}
	var group, pendingLabel string
	var pendingMin int
	pendingRemaining := true
	var last key

	for _, line := range lines {
		if res.plan == "" {
			if m := agyPlanRe.FindStringSubmatch(line); m != nil {
				res.plan = strings.TrimPrefix(strings.TrimPrefix(m[1], "Google AI "), "Google One AI ")
			} else if m := agyPlanMetaRe.FindStringSubmatch(line); m != nil {
				res.plan = strings.TrimSpace(strings.TrimPrefix(m[1], "Google AI "))
			}
		}
		if agyHeading(line) {
			group = agyGroupLabel(line)
			if groups[group] == nil {
				groups[group] = &groupInfo{order: len(groups), heading: line}
			}
			pendingLabel, last = "", key{}
			continue
		}
		if group == "" {
			continue
		}
		low := strings.ToLower(line)
		if strings.HasPrefix(low, "models within this group") {
			if _, list, ok := strings.Cut(line, ":"); ok {
				groups[group].models = strings.ToLower(strings.TrimSpace(list))
			}
			continue
		}
		// Short lines only: the explanation paragraph also says "weekly limit".
		if len(line) <= 60 && agyLimitWord.MatchString(line) {
			if label, mins, ok := agyWindowOf(line); ok {
				pendingLabel, pendingMin = label, mins
				pendingRemaining = !strings.Contains(low, "used")
				if !agyPctRe.MatchString(line) {
					continue
				}
			}
		}
		if pendingLabel != "" {
			if m := agyPctRe.FindStringSubmatch(line); m != nil {
				if v, err := strconv.ParseFloat(strings.ReplaceAll(m[1], ",", "."), 64); err == nil {
					used := v
					if pendingRemaining {
						used = 100 - v
					}
					used = math.Max(0, math.Min(100, used))
					k := key{group, pendingLabel}
					w := QuotaWindow{
						Label:       group + " " + pendingLabel,
						UsedPercent: math.Round(used*100) / 100,
						WindowMin:   pendingMin,
						Scope:       agyScope(groups[group].heading, groups[group].models),
					}
					if prev, ok := parsed[k]; ok && prev.ResetsAt > 0 {
						w.ResetsAt = prev.ResetsAt // redraws repeat the bar before the reset line
					}
					parsed[k] = w
					last, pendingLabel = k, ""
					continue
				}
			}
		}
		if last.group != "" && agyRefreshRe.MatchString(line) {
			if d := parseAgyDuration(line); d > 0 {
				w := parsed[last]
				w.ResetsAt = now.Add(d).Unix()
				parsed[last] = w
			}
		}
	}

	keys := make([]key, 0, len(parsed))
	for k := range parsed {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		gi, gj := groups[keys[i].group].order, groups[keys[j].group].order
		if gi != gj {
			return gi < gj
		}
		return parsed[keys[i]].WindowMin < parsed[keys[j]].WindowMin
	})
	for _, k := range keys {
		w := parsed[k]
		// The model list may have come after the bars.
		w.Scope = agyScope(groups[k.group].heading, groups[k.group].models)
		res.windows = append(res.windows, w)
	}
	return res
}

// agyScope is "<group title>|<models of the group>" (see windowsForModel).
// The full title is kept: "gemini 4 argon" names Argon models better than
// the short label does.
func agyScope(heading, models string) string {
	return strings.Join(scopeWords(heading), " ") + "|" + models
}

type agyProfileRef struct {
	id      string
	dir     string
	profile aiaccounts.Profile
	store   *aiaccounts.Store
}

func probeAllAgyQuotas(ctx context.Context, root string, now time.Time, prev map[string]agyQuotaResult, hints map[string]agyProbeTarget) (map[string]agyQuotaResult, map[string]string, int) {
	if root == "" {
		return nil, nil, 0
	}
	store := aiaccounts.ReadStore(root)
	entries, err := os.ReadDir(root)
	if err != nil {
		return nil, map[string]string{"": "lecture des comptes : " + err.Error()}, 0
	}
	var targets []agyProfileRef
	skipped := 0
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		dir := filepath.Join(root, entry.Name())
		var p aiaccounts.Profile
		raw, err := os.ReadFile(filepath.Join(dir, "profile.json"))
		if err != nil || json.Unmarshal(raw, &p) != nil || p.Provider != "agy" || !hasAuthFile(dir, "agy") {
			continue
		}
		if p.ID == "" {
			p.ID = entry.Name()
		}
		hint := hints[p.ID]
		if hint.skip {
			continue
		}
		prevRes, hasPrev := prev[p.ID]
		if !hint.force && !shouldProbeAgy(prevRes, hasPrev, hint.live, hint.lastActivity, now) {
			skipped++
			continue
		}
		targets = append(targets, agyProfileRef{id: p.ID, dir: dir, profile: p, store: store})
	}
	if len(targets) == 0 {
		return nil, nil, skipped
	}
	// One at a time keeps RAM and CPU spikes low on 2-minute ticks.
	results := make(map[string]agyQuotaResult, len(targets))
	errs := make(map[string]string)
	for _, t := range targets {
		if ctx.Err() != nil {
			break
		}
		probeCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		res, screen, err := probeSingleAgyQuota(probeCtx, t, now)
		cancel()
		if err == nil {
			results[t.id] = res
			continue
		}
		if screen != "" {
			reportUnreadableQuota("agy", screen)
		}
		errs[t.id] = err.Error()
	}
	return results, errs, skipped
}

var errAgyNotRead = errors.New("écran /usage non compris")

// probeSingleAgyQuota returns the screen it read when it could not parse it.
func probeSingleAgyQuota(ctx context.Context, t agyProfileRef, now time.Time) (agyQuotaResult, string, error) {
	cmdline, env, err := t.store.AgyRun(t.dir, t.profile)
	if err != nil {
		return agyQuotaResult{}, "", err
	}
	cmd := exec.CommandContext(ctx, cmdline[0], append(cmdline[1:], "--log-file", "/dev/null")...)
	cmd.Dir = trustedWorkspaceForAgy(filepath.Join(t.dir, "config"))
	cmd.Env = append(env, "TERM=xterm-256color")

	ptmx, err := pty.StartWithSize(cmd, &pty.Winsize{Rows: 65, Cols: 120})
	if err != nil {
		return agyQuotaResult{}, "", fmt.Errorf("démarrage : %w", err)
	}
	exited := make(chan struct{})
	go func() {
		_ = cmd.Wait()
		close(exited)
	}()
	chunkCh := make(chan []byte, 64)
	go func() {
		defer close(chunkCh)
		buf := make([]byte, 16384)
		for {
			n, err := ptmx.Read(buf)
			if n > 0 {
				chunkCh <- append([]byte(nil), buf[:n]...)
			}
			if err != nil {
				return
			}
		}
	}()
	defer func() {
		go func() {
			for range chunkCh {
			}
		}()
		// Leave like a user, so AGY saves a renewed token; kill as a last resort.
		_, _ = ptmx.Write([]byte("\x1b"))
		time.Sleep(100 * time.Millisecond)
		_, _ = ptmx.Write([]byte("/quit\r"))
		if !waitExit(exited, 4*time.Second) {
			terminateProcessGroup(cmd)
			if !waitExit(exited, 2*time.Second) {
				killProcessGroup(cmd)
				<-exited
			}
		}
		_ = ptmx.Close()
	}()

	// read collects output until done says so, the output stays quiet for
	// quiet once quietOK accepts what arrived, or timeout.
	read := func(acc *bytes.Buffer, timeout, quiet time.Duration, done, quietOK func(string) bool) bool {
		deadline := time.NewTimer(timeout)
		defer deadline.Stop()
		idle := time.NewTimer(quiet)
		defer idle.Stop()
		got := false
		for {
			select {
			case <-ctx.Done():
				return false
			case <-deadline.C:
				return false
			case <-idle.C:
				if got && (quietOK == nil || quietOK(acc.String())) {
					return true
				}
				idle.Reset(quiet)
			case chunk, ok := <-chunkCh:
				if !ok {
					return false
				}
				if bytes.Contains(chunk, []byte("\x1b[6n")) {
					_, _ = ptmx.Write([]byte("\x1b[1;1R"))
				}
				acc.Write(chunk)
				got = true
				if done(acc.String()) {
					return true
				}
				idle.Reset(quiet)
			}
		}
	}

	var header bytes.Buffer
	ready := read(&header, 15*time.Second, 2500*time.Millisecond, func(s string) bool {
		return strings.Contains(s, "for shortcuts")
	}, nil)
	headText := strings.Join(cleanTerminalText(header.String()), "\n")
	if strings.Contains(headText, "trust the contents") || strings.Contains(headText, "Do you trust") {
		return agyQuotaResult{}, "", errors.New("dossier de travail non approuvé dans AGY")
	}
	if !ready {
		select {
		case <-exited:
			return agyQuotaResult{}, headText, fmt.Errorf("AGY s'est arrêté au démarrage : %s", lastLines(headText, 3))
		default:
		}
		return agyQuotaResult{}, headText, fmt.Errorf("AGY ne répond pas : %s", lastLines(headText, 3))
	}

	// Type like a person: the command, a pause for the completion menu,
	// then Enter. Keys sent at once can be eaten by the menu.
	time.Sleep(500 * time.Millisecond)
	var usage bytes.Buffer
	opened := func(s string) bool {
		return agyPctRe.MatchString(s) || strings.Contains(s, "Quota") || strings.Contains(s, "quota")
	}
	for attempt := 0; attempt < 2; attempt++ {
		if attempt == 0 {
			if _, err := ptmx.Write([]byte("/usage")); err != nil {
				return agyQuotaResult{}, "", fmt.Errorf("envoi de /usage : %w", err)
			}
			time.Sleep(400 * time.Millisecond)
		}
		if _, err := ptmx.Write([]byte("\r")); err != nil {
			return agyQuotaResult{}, "", fmt.Errorf("envoi de /usage : %w", err)
		}
		// The explanation closes the screen; a quiet screen with bars also
		// counts. A spinner alone ("Loading quota summary") is waited out.
		read(&usage, 15*time.Second, 2500*time.Millisecond, func(s string) bool {
			return strings.Contains(s, "Within each group")
		}, func(s string) bool { return agyPctRe.MatchString(s) })
		if opened(strings.Join(cleanTerminalText(usage.String()), "\n")) {
			break
		}
	}
	// Final redraws of the bars.
	read(&usage, 400*time.Millisecond, 300*time.Millisecond, func(string) bool { return false }, nil)

	res := parseAgyUsageScreen(header.String()+"\n"+usage.String(), now)
	res.source = "agy_usage_cli"
	if len(res.windows) == 0 {
		return res, strings.Join(cleanTerminalText(usage.String()), "\n"), errAgyNotRead
	}
	return res, "", nil
}

func lastLines(text string, n int) string {
	lines := strings.Split(strings.TrimSpace(text), "\n")
	if len(lines) > n {
		lines = lines[len(lines)-n:]
	}
	out := strings.Join(lines, " | ")
	if len(out) > 200 {
		out = out[len(out)-200:]
	}
	return out
}

func waitExit(exited <-chan struct{}, d time.Duration) bool {
	select {
	case <-exited:
		return true
	case <-time.After(d):
		return false
	}
}
