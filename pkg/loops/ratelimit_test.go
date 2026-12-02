package loops

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestDetectRateLimitVariants(t *testing.T) {
	berlin, err := time.LoadLocation("Europe/Berlin")
	if err != nil {
		t.Fatal(err)
	}
	now := time.Date(2026, 11, 27, 10, 0, 0, 0, berlin)

	cases := []struct {
		name      string
		output    string
		exitCode  int
		changed   int
		done      bool
		wantOK    bool
		wantReset time.Time
	}{
		{
			name:      "claude monthly spend and 5h with ANSI",
			output:    "\x1b[31mYou've hit your monthly spend limit · raise it at https://example.com · your 5-hour limit resets 8:10pm (Europe/Berlin)\x1b[0m",
			exitCode:  1,
			wantOK:    true,
			wantReset: time.Date(2026, 11, 27, 20, 10, 0, 0, berlin),
		},
		{
			name:      "claude weekly limit with date",
			output:    "You've hit your weekly limit · resets Dec 2 at 3pm (Europe/Berlin)",
			exitCode:  1,
			wantOK:    true,
			wantReset: now.Add(maxRateLimitCooldown),
		},
		{
			name:      "claude out of extra usage on exit 0 after long output",
			output:    strings.Repeat("Inspecting project files and running analysis.\n", 40) + "You're out of extra usage · resets 4:30pm (Europe/Berlin)\n",
			exitCode:  0,
			changed:   1,
			wantOK:    true,
			wantReset: time.Date(2026, 11, 27, 16, 30, 0, 0, berlin),
		},
		{
			name:      "claude credit balance too low",
			output:    "Credit balance is too low",
			exitCode:  1,
			wantOK:    true,
			wantReset: now.Add(defaultFallbackCooldown),
		},
		{
			name:      "codex usage_limit_reached JSON on exit 0",
			output:    strings.Repeat("working...\n", 45) + `{"type":"error","error":{"code":"usage_limit_reached","message":"You've hit your usage limit. Try again in 1h 30m."}}` + "\n",
			exitCode:  0,
			wantOK:    true,
			wantReset: now.Add(90 * time.Minute),
		},
		{
			name:      "codex out of credits",
			output:    "Your workspace is out of credits. Add credits to continue using Codex.",
			exitCode:  1,
			wantOK:    true,
			wantReset: now.Add(defaultFallbackCooldown),
		},
		{
			name:      "agy MODEL_CAPACITY_EXHAUSTED with glog prefix and days",
			output:    "E1127 10:00:01.123456 42 client.go:88] MODEL_CAPACITY_EXHAUSTED: Your quota will reset in 1d 2h",
			exitCode:  1,
			wantOK:    true,
			wantReset: now.Add(maxRateLimitCooldown),
		},
		{
			name:      "agy QUOTA_EXHAUSTED with ISO timestamp",
			output:    "Error: QUOTA_EXHAUSTED: reset at 2026-11-27T14:45:00+01:00",
			exitCode:  1,
			wantOK:    true,
			wantReset: time.Date(2026, 11, 27, 14, 45, 0, 0, berlin),
		},
		{
			name:     "code diff quoting limit strings is NOT rate limit on exit 0",
			output:   strings.Repeat("diff --git a/ratelimit.go b/ratelimit.go\n+ strongRateLimitBanner = regexp.MustCompile(`You've hit your limit|RESOURCE_EXHAUSTED`)\n", 5) + "ATLAS_FIX {\"change\":\"ajout\",\"checks\":\"ok\",\"limitations\":\"\"}\n",
			exitCode: 0,
			changed:  1,
			wantOK:   false,
		},
		{
			name:     "numbered grep lines are ignored on exit 0",
			output:   "42: You've hit your 5-hour limit\n43: RESOURCE_EXHAUSTED\nTerminé.\n",
			exitCode: 0,
			wantOK:   false,
		},
		{
			name:     "work finished after earlier banner on exit 0",
			output:   "You've hit your 5-hour limit\nContinuing automatically...\nATLAS_FIX {\"change\":\"done\",\"checks\":\"ok\",\"limitations\":\"\"}\n",
			exitCode: 0,
			changed:  1,
			wantOK:   false,
		},
		{
			name:     "done signal suppresses rate limit",
			output:   "Usage limit reached\nLOOP_DONE\n",
			exitCode: 0,
			done:     true,
			wantOK:   false,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			ok, resetAt, reason := detectRateLimit(tc.output, tc.exitCode, tc.changed, tc.done, now)
			if ok != tc.wantOK {
				t.Fatalf("detectRateLimit() ok = %v, want %v (reason=%q)", ok, tc.wantOK, reason)
			}
			if tc.wantOK && !resetAt.Equal(tc.wantReset) {
				t.Fatalf("resetAt = %v, want %v", resetAt, tc.wantReset)
			}
		})
	}
}

func TestProposalLiveRateLimitKillsHangingAgent(t *testing.T) {
	prevGrace := liveRateLimitGrace
	liveRateLimitGrace = 120 * time.Millisecond
	defer func() { liveRateLimitGrace = prevGrace }()

	for _, tc := range []struct {
		cli     string
		banner  string
		waitMsg string
	}{
		{
			cli:     CLIClaude,
			banner:  "You've hit your 5-hour limit · resets in 2h",
			waitMsg: "Continuing automatically · Esc to cancel",
		},
		{
			cli:     CLICodex,
			banner:  "Usage limit reached: usage_limit_reached. Try again in 1h.",
			waitMsg: "Waiting for reset...",
		},
		{
			cli:     CLIAgy,
			banner:  "Error: RESOURCE_EXHAUSTED: Quota exceeded. Resets in 45m.",
			waitMsg: "Retrying in 30s...",
		},
	} {
		t.Run(tc.cli, func(t *testing.T) {
			env := newProposalEnv(t)
			binDir := t.TempDir()
			hangingScript := "#!/bin/sh\necho \"" + tc.banner + "\"\necho \"" + tc.waitMsg + "\"\nsleep 30\n"
			for _, cli := range []string{CLIClaude, CLICodex, CLIAgy} {
				content := fakeAgent
				if cli == tc.cli {
					content = hangingScript
				}
				if err := os.WriteFile(filepath.Join(binDir, cli), []byte(content), 0o700); err != nil {
					t.Fatal(err)
				}
			}
			t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

			fallbackCLI := CLICodex
			if tc.cli == CLICodex {
				fallbackCLI = CLIClaude
			}
			leads := `ATLAS_LEADS [{"kind":"bug","title":"Bug prioritaire","problem":"P","proof":"F","change":"C","importance":5,"importance_why":"critique"}]`
			if err := os.WriteFile(filepath.Join(env.ctl, "leads"), []byte(leads+"\n"), 0o600); err != nil {
				t.Fatal(err)
			}

			started := time.Now()
			loop, err := env.mgr.Create(CreateRequest{
				Name:        "live-rl-" + tc.cli,
				ProjectDir:  env.project,
				MissionSpec: MissionSpec{Mode: ModeProposals},
				Proposal:    &ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 5, MaxWaiting: 3, CrossReview: false},
				Workers: []WorkerInput{
					{CLI: tc.cli, Enabled: true},
					{CLI: fallbackCLI, Enabled: true},
				},
				StartNow: true,
			})
			if err != nil {
				t.Fatal(err)
			}

			got := env.waitFor(loop.ID, "proposition terminée par "+fallbackCLI, func(l *Loop) bool {
				return len(l.Proposals) > 0 && l.Proposals[0].Stage == StageDecide
			})
			if elapsed := time.Since(started); elapsed > 5*time.Second {
				t.Fatalf("hanging %s took too long to kill: %v", tc.cli, elapsed)
			}
			w := findWorkerByID(got, tc.cli)
			if w == nil || w.Status != WorkerRateLimited || w.ResetAt == nil {
				t.Fatalf("expected %s worker rate_limited, got %+v", tc.cli, w)
			}
			if got.Proposals[0].Failures != 0 {
				t.Fatalf("rate-limited interruption must not count as proposal failure, got %+v", got.Proposals[0])
			}
			if got.Proposals[0].FixedBy != fallbackCLI {
				t.Fatalf("expected %s to fix after %s hit quota, got FixedBy=%q", fallbackCLI, tc.cli, got.Proposals[0].FixedBy)
			}
		})
	}
}

func TestClassicLoopLiveRateLimitKillsHangingAgent(t *testing.T) {
	prevGrace := liveRateLimitGrace
	liveRateLimitGrace = 120 * time.Millisecond
	defer func() { liveRateLimitGrace = prevGrace }()

	dataDir := t.TempDir()
	projectDir := t.TempDir()
	accountsDir := t.TempDir()
	writeFakeProfile(t, accountsDir, "11111111111111111111111111111111", "claude", "ArisClaude", "Aris")
	writeFakeProfile(t, accountsDir, "22222222222222222222222222222222", "codex", "ArisCodex", "Aris")

	binDir := t.TempDir()
	claudeScript := "#!/bin/sh\necho \"You've hit your 5-hour limit · resets in 1h\"\nsleep 30\n"
	codexScript := "#!/bin/sh\necho \"codex took over\"\necho \"LOOP_DONE\"\n"
	if err := os.WriteFile(filepath.Join(binDir, "claude"), []byte(claudeScript), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(binDir, "codex"), []byte(codexScript), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	mgr, err := NewManager(dataDir, nil, Options{AccountsDir: accountsDir})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()

	stopDone := true
	started := time.Now()
	loop, err := mgr.Create(CreateRequest{
		Name:         "classic-live-rl",
		ProjectDir:   projectDir,
		Prompt:       "Fix bug",
		StopWhenDone: &stopDone,
		Workers: []WorkerInput{
			{CLI: "claude", Person: "Aris", Enabled: true},
			{CLI: "codex", Person: "Aris", Enabled: true},
		},
		StartNow: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	got := waitLoopUntil(t, mgr, loop.ID, 6*time.Second, func(l *Loop) bool {
		return l.Status == StatusCompleted
	})
	if elapsed := time.Since(started); elapsed > 5*time.Second {
		t.Fatalf("hanging claude took too long to kill: %v", elapsed)
	}
	if got.Workers[0].Status != WorkerRateLimited || got.Workers[1].RunCount != 1 {
		t.Fatalf("expected claude rate_limited and codex completed, got %+v", got.Workers)
	}
}

func TestLiveRateLimitDoesNotKillActiveCodeWork(t *testing.T) {
	prevGrace := liveRateLimitGrace
	liveRateLimitGrace = 120 * time.Millisecond
	defer func() { liveRateLimitGrace = prevGrace }()

	dataDir := t.TempDir()
	projectDir := t.TempDir()
	accountsDir := t.TempDir()
	writeFakeProfile(t, accountsDir, "11111111111111111111111111111111", "claude", "ArisClaude", "Aris")

	binDir := t.TempDir()
	// Emits a line mentioning RESOURCE_EXHAUSTED, then immediately continues normal work
	// so the watcher disarms before firing.
	claudeScript := `#!/bin/sh
echo "Inspecting error string RESOURCE_EXHAUSTED in handler"
echo "line 1 normal output analysing router.go and tests"
echo "line 2 normal output updating parser logic and helpers"
echo "line 3 normal output running go test across packages"
echo "line 4 normal output all checks passed cleanly"
sleep 0.25
echo "LOOP_DONE"
`
	if err := os.WriteFile(filepath.Join(binDir, "claude"), []byte(claudeScript), 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	mgr, err := NewManager(dataDir, nil, Options{AccountsDir: accountsDir})
	if err != nil {
		t.Fatal(err)
	}
	defer mgr.Shutdown()

	stopDone := true
	loop, err := mgr.Create(CreateRequest{
		Name:         "no-false-kill",
		ProjectDir:   projectDir,
		Prompt:       "Inspect error handling",
		StopWhenDone: &stopDone,
		Workers:      []WorkerInput{{CLI: "claude", Person: "Aris", Enabled: true}},
		StartNow:     true,
	})
	if err != nil {
		t.Fatal(err)
	}

	got := waitLoopUntil(t, mgr, loop.ID, 5*time.Second, func(l *Loop) bool {
		return l.Status == StatusCompleted
	})
	if got.Workers[0].Status == WorkerRateLimited || got.Workers[0].RunCount != 1 {
		t.Fatalf("normal code work must not be killed as rate_limited: %+v", got.Workers[0])
	}
}

func TestProposalPreflightQuotaSkipsExhaustedWorker(t *testing.T) {
	env := newProposalEnv(t)
	env.mgr.Shutdown()

	accountsDir := t.TempDir()
	writeFakeProfile(t, accountsDir, "11111111111111111111111111111111", "claude", "ArisClaude", "Aris")
	writeFakeProfile(t, accountsDir, "22222222222222222222222222222222", "codex", "ArisCodex", "Aris")
	// Mark credentials files present so accounts are treated as connected.
	_ = os.WriteFile(filepath.Join(accountsDir, "11111111111111111111111111111111", ".credentials.json"), []byte(`{"claudeAiOauth":{"accessToken":"tok"}}`), 0o600)
	_ = os.WriteFile(filepath.Join(accountsDir, "22222222222222222222222222222222", "auth.json"), []byte(`{"tokens":{"access_token":"tok"}}`), 0o600)

	mgr, err := NewManager(t.TempDir(), nil, Options{
		AccountsDir: accountsDir,
		QuotaCheck: func(cli, person, model string, now time.Time) (bool, time.Time, string) {
			if cli == CLIClaude && person == "Aris" {
				return true, now.Add(2 * time.Hour), "Quota 5 h épuisé (100%)"
			}
			return false, time.Time{}, ""
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	env.mgr = mgr
	defer mgr.Shutdown()

	leads := `ATLAS_LEADS [{"kind":"bug","title":"Bug test","problem":"P","proof":"F","change":"C","importance":3,"importance_why":"moyen"}]`
	if err := os.WriteFile(filepath.Join(env.ctl, "leads"), []byte(leads+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}

	loop, err := mgr.Create(CreateRequest{
		Name:        "preflight-quota",
		ProjectDir:  env.project,
		MissionSpec: MissionSpec{Mode: ModeProposals},
		Proposal:    &ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 3, MaxWaiting: 3, CrossReview: false},
		Workers: []WorkerInput{
			{CLI: CLIClaude, Person: "Aris", Enabled: true},
			{CLI: CLICodex, Person: "Aris", Enabled: true},
		},
		StartNow: true,
	})
	if err != nil {
		t.Fatal(err)
	}

	got := env.waitFor(loop.ID, "proposition terminée par codex:Aris", func(l *Loop) bool {
		return len(l.Proposals) > 0 && l.Proposals[0].Stage == StageDecide
	})
	wClaude := findWorkerByID(got, "claude:Aris")
	if wClaude == nil || wClaude.Status != WorkerRateLimited || wClaude.RunCount != 0 {
		t.Fatalf("expected claude:Aris skipped before launch, got %+v", wClaude)
	}
	calls, _ := os.ReadFile(filepath.Join(env.ctl, "calls"))
	if strings.Contains(string(calls), "claude|") {
		t.Fatalf("claude binary should never have been invoked, calls:\n%s", string(calls))
	}
	if got.Proposals[0].FoundBy != "codex:Aris" || got.Proposals[0].FixedBy != "codex:Aris" {
		t.Fatalf("expected codex:Aris to handle work, got found=%q fixed=%q", got.Proposals[0].FoundBy, got.Proposals[0].FixedBy)
	}
}

func waitLoopUntil(t *testing.T, mgr *Manager, id string, timeout time.Duration, cond func(*Loop) bool) *Loop {
	t.Helper()
	deadline := time.Now().Add(timeout)
	var last *Loop
	for time.Now().Before(deadline) {
		got, err := mgr.Get(id, "", true)
		if err != nil {
			t.Fatal(err)
		}
		last = got
		if cond(got) {
			return got
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("timeout waiting for loop %s: status=%s phase=%s err=%q", id, last.Status, last.Phase, last.LastError)
	return nil
}

func TestManagerAutoResumesRunningLoopOnRestart(t *testing.T) {
	env := newProposalEnv(t)
	env.ctlFile("sleep-1", "10\n")
	leads := `ATLAS_LEADS [{"kind":"bug","title":"Bug reprise","problem":"P","proof":"F","change":"C","importance":4,"importance_why":"important"}]`
	env.ctlFile("leads", leads+"\n")

	loop := env.create(ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 4, MaxWaiting: 3, CrossReview: false}, CLICodex)
	env.waitFor(loop.ID, "correctif p1 en cours", func(l *Loop) bool {
		return len(l.Running) == 1 && l.Running[0].ProposalID == "p1"
	})

	env.mgr.Shutdown()
	_ = os.Remove(filepath.Join(env.ctl, "sleep-1"))

	reloaded, err := NewManager(env.dataDir, nil, Options{
		AccountsDir: filepath.Join(t.TempDir(), "absent"),
		AutoResume:  true,
	})
	if err != nil {
		t.Fatal(err)
	}
	defer reloaded.Shutdown()

	got := waitLoopUntil(t, reloaded, loop.ID, 10*time.Second, func(l *Loop) bool {
		return len(l.Proposals) > 0 && l.Proposals[0].Stage == StageDecide
	})
	if got.Proposals[0].Title != "Bug reprise" {
		t.Fatalf("expected proposal preserved across restart, got %+v", got.Proposals)
	}
}

// A CLI update rewords its limit message: no rule matches, but the quota
// sources say the account ran out. The worker waits for its reset instead
// of going to error, and the message is kept for the CLI watch.
func TestProposalUnknownLimitMessageIsConfirmedByTheQuota(t *testing.T) {
	env := newProposalEnv(t)
	env.mgr.Shutdown()

	binDir := t.TempDir()
	for _, cli := range []string{CLIClaude, CLICodex, CLIAgy} {
		content := fakeAgent
		if cli == CLIClaude {
			content = "#!/bin/sh\necho \"Plan exhausted, back at 6pm\"\nexit 1\n"
		}
		if err := os.WriteFile(filepath.Join(binDir, cli), []byte(content), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", binDir+string(os.PathListSeparator)+os.Getenv("PATH"))

	var mu sync.Mutex
	var rechecked []string
	var unknown []string
	reset := time.Now().Add(3 * time.Hour).Truncate(time.Second)
	mgr, err := NewManager(t.TempDir(), nil, Options{
		AccountsDir: filepath.Join(t.TempDir(), "absent"),
		QuotaRecheck: func(_ context.Context, cli, person, model string) (bool, time.Time, string) {
			mu.Lock()
			rechecked = append(rechecked, cli)
			mu.Unlock()
			if cli == CLIClaude {
				return true, reset, "Quota 7 j épuisé (100%)"
			}
			return false, time.Time{}, ""
		},
		UnknownLimit: func(cli, output string) {
			mu.Lock()
			unknown = append(unknown, cli+"|"+output)
			mu.Unlock()
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	env.mgr = mgr
	defer mgr.Shutdown()

	leads := `ATLAS_LEADS [{"kind":"bug","title":"Bug test","problem":"P","proof":"F","change":"C","importance":3,"importance_why":"moyen"}]`
	env.ctlFile("leads", leads+"\n")
	loop, err := mgr.Create(CreateRequest{
		Name:        "unknown-limit",
		ProjectDir:  env.project,
		MissionSpec: MissionSpec{Mode: ModeProposals},
		Proposal:    &ProposalConfig{Missions: []string{"hunt"}, AutoAcceptLeads: 3, MaxWaiting: 3, CrossReview: false},
		Workers:     []WorkerInput{{CLI: CLIClaude, Enabled: true}, {CLI: CLICodex, Enabled: true}},
		StartNow:    true,
	})
	if err != nil {
		t.Fatal(err)
	}
	got := env.waitFor(loop.ID, "proposition terminée par codex", func(l *Loop) bool {
		return len(l.Proposals) > 0 && l.Proposals[0].Stage == StageDecide
	})
	w := findWorkerByID(got, CLIClaude)
	if w == nil || w.Status != WorkerRateLimited || w.ResetAt == nil || !w.ResetAt.Equal(reset) {
		t.Fatalf("claude must wait for its reset, got %+v", w)
	}
	if !strings.Contains(w.LastError, "Quota 7 j épuisé") || !strings.Contains(w.LastError, "non reconnu") {
		t.Fatalf("last error = %q", w.LastError)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(unknown) == 0 || !strings.HasPrefix(unknown[0], "claude|") || !strings.Contains(unknown[0], "Plan exhausted, back at 6pm") {
		t.Fatalf("unknown limit messages = %q", unknown)
	}
	for _, cli := range rechecked {
		if cli != CLIClaude {
			t.Fatalf("only failed agents are rechecked, got %v", rechecked)
		}
	}
}
