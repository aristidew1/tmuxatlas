package monitor

import (
	"encoding/json"
	"os"
	"path/filepath"
	"regexp"
	"time"
)

type agyQuotaResult struct {
	fetchedAt int64
	source    string // how it was read; kept across restarts
	plan      string
	windows   []QuotaWindow
}

var (
	ansiCSIRe  = regexp.MustCompile(`\x1b\[[0-9;?]*[A-Za-z]`)
	ansiCSIPos = regexp.MustCompile(`\x1b\[[0-9;?]*[Hf]`)
	ansiOSCRe  = regexp.MustCompile(`\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	ansiEscRe  = regexp.MustCompile(`\x1b.`)
)

func findNonShimBinary(name string) string {
	home, _ := os.UserHomeDir()
	shimDir := ""
	if home != "" {
		shimDir = filepath.Join(home, ".local", "share", "ai-accounts", "shims")
	}
	for _, dir := range filepath.SplitList(os.Getenv("PATH")) {
		if dir == "" || (shimDir != "" && filepath.Clean(dir) == filepath.Clean(shimDir)) {
			continue
		}
		cand := filepath.Join(dir, name)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return cand
		}
	}
	if home != "" {
		cand := filepath.Join(home, ".local", "bin", name)
		if info, err := os.Stat(cand); err == nil && !info.IsDir() && info.Mode()&0o111 != 0 {
			return cand
		}
	}
	return ""
}

func trustedWorkspaceForAgy(configDir string) string {
	raw, err := os.ReadFile(filepath.Join(configDir, "settings.json"))
	if err == nil {
		var s struct {
			TrustedWorkspaces []string `json:"trustedWorkspaces"`
		}
		if json.Unmarshal(raw, &s) == nil {
			for _, ws := range s.TrustedWorkspaces {
				if info, err := os.Stat(ws); err == nil && info.IsDir() {
					return ws
				}
			}
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		return home
	}
	return "/"
}

const (
	agyIdleMaxAge    = 10 * time.Minute
	quotaMinFreshAge = 90 * time.Second
)

type agyProbeTarget struct {
	id           string
	profileDir   string
	live         bool
	lastActivity int64
	quotaAt      int64
	windows      []QuotaWindow
	force        bool
	skip         bool // a targeted recheck reads another account
}

// shouldProbeQuota determines whether a CLI account needs a /usage quota refresh.
func shouldProbeQuota(quotaAt int64, windows []QuotaWindow, idleMaxAge time.Duration, live bool, lastActivity int64, now time.Time) bool {
	if quotaAt <= 0 || len(windows) == 0 {
		return true
	}
	nowUnix := now.Unix()
	expiredAfterFetch := false
	expiredStillUsed := false
	for _, w := range windows {
		if w.ResetsAt > quotaAt && w.ResetsAt <= nowUnix && (w.UsedPercent > 0 || live || lastActivity >= w.ResetsAt) {
			expiredAfterFetch = true
			break
		}
		if w.ResetsAt > 0 && w.ResetsAt <= nowUnix && w.UsedPercent > 0 {
			expiredStillUsed = true
		}
	}
	if !expiredAfterFetch && nowUnix-quotaAt < int64(quotaMinFreshAge/time.Second) {
		return false
	}
	if expiredAfterFetch || expiredStillUsed {
		return true
	}
	if nowUnix-quotaAt >= int64(idleMaxAge/time.Second) {
		return true
	}
	if live {
		return true
	}
	if lastActivity > 0 && lastActivity >= quotaAt-60 {
		return true
	}
	return false
}

func shouldProbeAgy(prev agyQuotaResult, hasPrev bool, live bool, lastActivity int64, now time.Time) bool {
	if !hasPrev {
		return true
	}
	return shouldProbeQuota(prev.fetchedAt, prev.windows, agyIdleMaxAge, live, lastActivity, now)
}
