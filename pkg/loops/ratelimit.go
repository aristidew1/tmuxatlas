package loops

import (
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	defaultFallbackCooldown = 15 * time.Minute
	minRateLimitCooldown    = 30 * time.Second
	maxRateLimitCooldown    = 24 * time.Hour
)

var (
	ansiDCSRe = regexp.MustCompile(`\x1b[P_^][\s\S]*?\x1b\\`)
	ansiOSCRe = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	ansiCSIRe = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)
	ansiEscRe = regexp.MustCompile(`\x1b.`)

	// Strong banners that clearly indicate a CLI/provider limit even on exit 0
	// or while the CLI is still running and waiting/retrying.
	strongRateLimitBanner = regexp.MustCompile(`(?i)(?:you(?:'ve|’ve| have) hit your (?:[a-z0-9_-]+ ){0,3}limit|you(?:'re|’re| are) out of extra usage|out of extra usage|credit balance is too low|usage limit reached|usage_limit_reached|insufficient_quota|quota_exceeded|organization_spend_limit_exceeded|out of credits|add credits to continue|purchase more credits|5[- ]hour limit|rate limit reached|rate_limit_error|resource_exhausted|quota_exhausted|model_capacity_exhausted|quota (?:exceeded|exhausted|depleted)|out of quota|no quota|out of tokens|token limit (?:reached|exceeded)|capacity exhausted|exhausted your capacity|quota will reset|exceeded your current quota|continuing automatically at|\b429 too many requests\b)`)

	// General rate/usage limit signals checked when exitCode != 0.
	generalRateLimitSignal = regexp.MustCompile(`(?i)(?:you(?:'ve|’ve| have) hit your (?:[a-z0-9_-]+ ){0,3}limit|you(?:'re|’re| are) out of extra usage|out of extra usage|credit balance is too low|usage limit|usage_limit_reached|insufficient_quota|quota_exceeded|organization_spend_limit_exceeded|out of credits|add credits to continue|purchase more credits|5[- ]hour limit|five[- ]hour limit|rate[-_ ]limit|ratelimit|too many requests|resource_exhausted|quota_exhausted|model_capacity_exhausted|quota (?:exceeded|exhausted|depleted)|out of quota|no quota|out of tokens|token limit|capacity exhausted|exhausted your capacity|quota will reset|exceeded your current quota|continuing automatically at|\b(?:http|status|error)[: ]+429\b|\b429 too many requests\b)`)

	// Pipe-delimited unix epoch (e.g. "Claude AI usage limit reached|1731772800").
	pipeEpochPattern = regexp.MustCompile(`\|(\d{10})\b`)

	// ISO-8601 / RFC3339 timestamps (e.g. "2026-11-27T20:10:00Z", "2026-11-27T20:10:00+01:00").
	isoTimestampPattern = regexp.MustCompile(`\b(20\d{2}-\d{2}-\d{2}[T ]\d{2}:\d{2}(?::\d{2})?(?:\.\d+)?(?:Z|[+-]\d{2}:?\d{2}))\b`)

	// Relative duration following reset/retry/wait keywords.
	relativePhrasePattern = regexp.MustCompile(`(?i)(?:will\s+reset|resets?|try again|retry|wait|available)\s+(?:in\s+)?((?:\d+\s*(?:d(?:ays?)?|h(?:ours?|rs?)?|m(?:in(?:ute)?s?)?|s(?:ec(?:ond)?s?)?)\s*,?\s*)+)`)
	durationPartPattern   = regexp.MustCompile(`(?i)(\d+)\s*(d(?:ays?)?|h(?:ours?|rs?)?|m(?:in(?:ute)?s?)?|s(?:ec(?:ond)?s?)?)`)

	// Month + day + optional year + clock time (e.g. "resets Dec 2 at 3pm (Europe/Berlin)" or "Try again at Nov 28, 2026 3:45 PM").
	monthClockPhrasePattern = regexp.MustCompile(`(?i)(?:will\s+reset|resets?(?:\s+on|\s+at)?|continuing automatically(?: at| on)?|try again(?: at| on)?|available(?: at| on)?|until)\s+([A-Za-z]{3,9})\s+(\d{1,2})(?:st|nd|rd|th)?(?:,?\s*(\d{4}))?(?:\s*(?:,|at))?\s+(\d{1,2}(?::\d{2})?\s*(?:am|pm)?)(?:\s*\(([^)]+)\)|\s+(UTC|GMT))?`)

	// Clock time following reset/at/until keywords, with optional "(Area/Location)" or TZ.
	clockPhrasePattern = regexp.MustCompile(`(?i)(?:will\s+reset|resets?(?:\s+at)?|continuing automatically at|try again at|available at|until)\s+(\d{1,2}(?::\d{2})?\s*(?:am|pm)?)(?:\s*\(([^)]+)\)|\s+(UTC|GMT))?`)

	// Line prefixes added by CLIs or loggers before the actual error message.
	glogPrefixPattern = regexp.MustCompile(`^[IWEF]\d{4}\s+\d{2}:\d{2}:\d{2}(?:\.\d+)?\s+\d+\s+[^\]]+\]\s*`)
	cliPrefixPattern  = regexp.MustCompile(`(?i)^(?:api\s+error|error|err|warning|warn|stderr)\s*:\s*`)

	// Lines that look like source code, grep output or unified diffs rather than a live CLI banner.
	numberedCodeLine = regexp.MustCompile(`^\s*\d+[:\t]\s*\S`)
	diffOrCodeLine   = regexp.MustCompile(`^(?:diff --git |index [0-9a-f]+\.\.|@@ |--- |\+\+\+ |[+-]\s*(?:func |type |var |const |if |for |return |import |package |class |def ))`)
	structuredJSON   = regexp.MustCompile(`(?i)(?:rate_limit_error|usage_limit_reached|RESOURCE_EXHAUSTED|QUOTA_EXHAUSTED|insufficient_quota)`)
	retryWaitPattern = regexp.MustCompile(`(?i)(?:\breconnecting\b|\bretrying\b|\bretry(?:ing)? in\b|\bcontinuing (?:automatically|shortly)\b|\bwaiting (?:for|until)\b|\btry again (?:in|at)\b|\brate[-_ ]?limit|\b429\b|\bquota\b)`)
	doneMarkerLine   = regexp.MustCompile(`^(?:ATLAS_LEADS|ATLAS_FIX|ATLAS_REVIEW)\s|^(?:LOOP_DONE)\b`)
)

func stripANSI(s string) string {
	if !strings.ContainsRune(s, '\x1b') {
		return s
	}
	s = ansiDCSRe.ReplaceAllString(s, "")
	s = ansiOSCRe.ReplaceAllString(s, "")
	s = ansiCSIRe.ReplaceAllString(s, "")
	s = ansiEscRe.ReplaceAllString(s, "")
	return s
}

func isCodeOrDiffLine(line string) bool {
	trimmed := strings.TrimSpace(line)
	if trimmed == "" {
		return false
	}
	if numberedCodeLine.MatchString(line) || diffOrCodeLine.MatchString(trimmed) {
		return true
	}
	if strings.Contains(trimmed, "regexp.MustCompile") || strings.Contains(trimmed, "strongRateLimitBanner") || strings.Contains(trimmed, "generalRateLimitSignal") {
		return true
	}
	return false
}

func cleanCLILine(line string) string {
	s := strings.TrimSpace(stripANSI(line))
	for {
		prev := s
		s = strings.TrimSpace(strings.TrimLeft(s, "⎿●⚠✖✗›❯•|"))
		s = glogPrefixPattern.ReplaceAllString(s, "")
		s = cliPrefixPattern.ReplaceAllString(s, "")
		s = strings.TrimSpace(s)
		if s == prev {
			break
		}
	}
	return s
}

func isLiveRateLimitLine(line string) bool {
	raw := strings.TrimSpace(stripANSI(line))
	if raw == "" || isCodeOrDiffLine(raw) {
		return false
	}
	if len(raw) > 500 && !structuredJSON.MatchString(raw) {
		return false
	}
	cleaned := cleanCLILine(raw)
	if cleaned == "" {
		return false
	}
	return strongRateLimitBanner.MatchString(cleaned) || strongRateLimitBanner.MatchString(raw)
}

func isRetryOrWaitLine(line string) bool {
	raw := strings.TrimSpace(stripANSI(line))
	if raw == "" || isCodeOrDiffLine(raw) {
		return false
	}
	return retryWaitPattern.MatchString(raw)
}

func hasDoneMarkerAfterLastBanner(tail string) bool {
	lines := strings.Split(tail, "\n")
	lastBanner := -1
	lastMarker := -1
	for i, line := range lines {
		trimmed := strings.TrimSpace(line)
		if trimmed == "" {
			continue
		}
		if doneMarkerLine.MatchString(trimmed) {
			lastMarker = i
		} else if isLiveRateLimitLine(trimmed) || (!isCodeOrDiffLine(trimmed) && strongRateLimitBanner.MatchString(trimmed)) {
			lastBanner = i
		}
	}
	return lastMarker >= 0 && lastMarker > lastBanner
}

func hasRecentLiveRateLimitLine(tail string, maxNonEmpty int) bool {
	lines := strings.Split(tail, "\n")
	seen := 0
	for i := len(lines) - 1; i >= 0 && seen < maxNonEmpty; i-- {
		trimmed := strings.TrimSpace(lines[i])
		if trimmed == "" {
			continue
		}
		seen++
		if isLiveRateLimitLine(trimmed) {
			return true
		}
	}
	return false
}

// detectRateLimit reports whether CLI output indicates a 5-hour / usage / rate
// limit and returns the estimated reset timestamp.
func detectRateLimit(output string, exitCode int, changedFiles int, doneSignal bool, now time.Time) (bool, time.Time, string) {
	trimmed := strings.TrimSpace(stripANSI(output))
	if trimmed == "" {
		return false, time.Time{}, ""
	}
	// Look primarily at the tail so code printed earlier in a pass cannot false-trigger.
	tail := trimmed
	if len(tail) > 4096 {
		tail = tail[len(tail)-4096:]
	}

	if exitCode == 0 {
		if doneSignal || hasDoneMarkerAfterLastBanner(tail) {
			return false, time.Time{}, ""
		}
		if !hasRecentLiveRateLimitLine(tail, 8) {
			return false, time.Time{}, ""
		}
	} else if !generalRateLimitSignal.MatchString(tail) {
		return false, time.Time{}, ""
	}

	resetAt := parseResetTime(tail, now)
	reason := extractRateLimitLine(tail)
	return true, resetAt, reason
}

func extractRateLimitLine(tail string) string {
	lines := strings.Split(stripANSI(tail), "\n")
	fallback := ""
	for i := len(lines) - 1; i >= 0; i-- {
		line := strings.TrimSpace(lines[i])
		if line == "" || !generalRateLimitSignal.MatchString(line) {
			continue
		}
		if fallback == "" {
			fallback = line
		}
		if isCodeOrDiffLine(line) {
			continue
		}
		return boundRateLimitReason(line)
	}
	if fallback != "" {
		return boundRateLimitReason(fallback)
	}
	return "Limite d'utilisation / tokens atteinte"
}

func boundRateLimitReason(line string) string {
	if len(line) > 180 {
		return line[:180] + "…"
	}
	return line
}

func parseResetTime(text string, now time.Time) time.Time {
	text = stripANSI(text)
	if m := pipeEpochPattern.FindStringSubmatch(text); len(m) == 2 {
		if sec, err := strconv.ParseInt(m[1], 10, 64); err == nil {
			t := time.Unix(sec, 0)
			if t.After(now) && t.Sub(now) <= maxRateLimitCooldown {
				return clampResetAt(t, now)
			}
		}
	}

	if m := isoTimestampPattern.FindStringSubmatch(text); len(m) == 2 {
		if t, ok := parseISOTimestamp(m[1], now); ok {
			return clampResetAt(t, now)
		}
	}

	if m := relativePhrasePattern.FindStringSubmatch(text); len(m) >= 2 {
		if d := parseCompoundDuration(m[1]); d > 0 {
			return clampResetAt(now.Add(d), now)
		}
	}

	if m := monthClockPhrasePattern.FindStringSubmatch(text); len(m) >= 5 {
		tzName := strings.TrimSpace(m[5])
		if tzName == "" && len(m) >= 7 {
			tzName = strings.TrimSpace(m[6])
		}
		if t, ok := parseMonthClockTime(m[1], m[2], m[3], m[4], tzName, now); ok {
			return clampResetAt(t, now)
		}
	}

	if m := clockPhrasePattern.FindStringSubmatch(text); len(m) >= 2 {
		clockStr := strings.TrimSpace(m[1])
		tzName := strings.TrimSpace(m[2])
		if tzName == "" && len(m) >= 4 {
			tzName = strings.TrimSpace(m[3])
		}
		if t, ok := parseClockTime(clockStr, tzName, now); ok {
			return clampResetAt(t, now)
		}
	}

	return now.Add(defaultFallbackCooldown)
}

func parseISOTimestamp(raw string, now time.Time) (time.Time, bool) {
	layouts := []string{
		time.RFC3339Nano,
		time.RFC3339,
		"2006-01-02 15:04:05Z07:00",
		"2006-01-02T15:04Z07:00",
		"2006-01-02 15:04Z07:00",
		"2006-01-02T15:04:05-0700",
		"2006-01-02T15:04-0700",
	}
	for _, layout := range layouts {
		if t, err := time.Parse(layout, raw); err == nil && t.After(now.Add(-1*time.Minute)) {
			if !t.After(now) {
				return now.Add(minRateLimitCooldown), true
			}
			return t, true
		}
	}
	return time.Time{}, false
}

func parseCompoundDuration(raw string) time.Duration {
	matches := durationPartPattern.FindAllStringSubmatch(raw, -1)
	if len(matches) == 0 {
		return 0
	}
	var total time.Duration
	for _, m := range matches {
		val, err := strconv.Atoi(m[1])
		if err != nil || val < 0 {
			continue
		}
		unit := strings.ToLower(m[2])
		switch {
		case strings.HasPrefix(unit, "d"):
			total += time.Duration(val) * 24 * time.Hour
		case strings.HasPrefix(unit, "h"):
			total += time.Duration(val) * time.Hour
		case strings.HasPrefix(unit, "m"):
			total += time.Duration(val) * time.Minute
		case strings.HasPrefix(unit, "s"):
			total += time.Duration(val) * time.Second
		}
	}
	return total
}

func parseClockParts(clockStr string) (hour, minute int, ok bool) {
	norm := strings.ToLower(strings.Join(strings.Fields(clockStr), ""))
	var err error
	isPM := strings.HasSuffix(norm, "pm")
	isAM := strings.HasSuffix(norm, "am")
	core := strings.TrimSuffix(strings.TrimSuffix(norm, "pm"), "am")

	if strings.Contains(core, ":") {
		parts := strings.SplitN(core, ":", 2)
		hour, err = strconv.Atoi(parts[0])
		if err != nil {
			return 0, 0, false
		}
		minute, err = strconv.Atoi(parts[1])
		if err != nil {
			return 0, 0, false
		}
	} else {
		hour, err = strconv.Atoi(core)
		if err != nil {
			return 0, 0, false
		}
		minute = 0
	}

	if minute < 0 || minute > 59 {
		return 0, 0, false
	}
	if isAM || isPM {
		if hour < 1 || hour > 12 {
			return 0, 0, false
		}
		if isAM && hour == 12 {
			hour = 0
		} else if isPM && hour != 12 {
			hour += 12
		}
	} else if hour < 0 || hour > 23 {
		return 0, 0, false
	}
	return hour, minute, true
}

func loadResetLocation(tzName string, now time.Time) *time.Location {
	loc := now.Location()
	if loc == nil {
		loc = time.Local
	}
	if tzName != "" {
		if loaded, err := time.LoadLocation(tzName); err == nil {
			return loaded
		}
	}
	return loc
}

func parseMonthName(raw string) (time.Month, bool) {
	months := map[string]time.Month{
		"jan": time.January, "january": time.January,
		"feb": time.February, "february": time.February,
		"mar": time.March, "march": time.March,
		"apr": time.April, "april": time.April,
		"may": time.May,
		"jun": time.June, "june": time.June,
		"jul": time.July, "july": time.July,
		"aug": time.August, "august": time.August,
		"sep": time.September, "sept": time.September, "september": time.September,
		"oct": time.October, "october": time.October,
		"nov": time.November, "november": time.November,
		"dec": time.December, "december": time.December,
	}
	m, ok := months[strings.ToLower(strings.TrimSpace(raw))]
	return m, ok
}

func parseMonthClockTime(monthStr, dayStr, yearStr, clockStr, tzName string, now time.Time) (time.Time, bool) {
	month, ok := parseMonthName(monthStr)
	if !ok {
		return time.Time{}, false
	}
	day, err := strconv.Atoi(dayStr)
	if err != nil || day < 1 || day > 31 {
		return time.Time{}, false
	}
	hour, minute, ok := parseClockParts(clockStr)
	if !ok {
		return time.Time{}, false
	}
	loc := loadResetLocation(tzName, now)
	ref := now.In(loc)
	year := ref.Year()
	if yearStr != "" {
		y, err := strconv.Atoi(yearStr)
		if err != nil {
			return time.Time{}, false
		}
		year = y
	}
	candidate := time.Date(year, month, day, hour, minute, 0, 0, loc)
	if yearStr == "" && candidate.Before(ref.Add(-1*time.Minute)) {
		candidate = time.Date(year+1, month, day, hour, minute, 0, 0, loc)
	}
	if candidate.Before(ref.Add(-1 * time.Minute)) {
		return time.Time{}, false
	}
	if !candidate.After(ref) {
		return ref.Add(minRateLimitCooldown), true
	}
	return candidate, true
}

func parseClockTime(clockStr, tzName string, now time.Time) (time.Time, bool) {
	hour, minute, ok := parseClockParts(clockStr)
	if !ok {
		return time.Time{}, false
	}
	loc := loadResetLocation(tzName, now)
	ref := now.In(loc)
	candidate := time.Date(ref.Year(), ref.Month(), ref.Day(), hour, minute, 0, 0, loc)
	if !candidate.After(ref.Add(-1 * time.Minute)) {
		candidate = candidate.Add(24 * time.Hour)
	} else if !candidate.After(ref) {
		candidate = ref.Add(minRateLimitCooldown)
	}
	return candidate, true
}

func clampResetAt(t, now time.Time) time.Time {
	if t.Before(now.Add(minRateLimitCooldown)) {
		return now.Add(minRateLimitCooldown)
	}
	if t.After(now.Add(maxRateLimitCooldown)) {
		return now.Add(maxRateLimitCooldown)
	}
	return t
}
