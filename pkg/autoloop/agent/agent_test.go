package agent

import (
	"bufio"
	"context"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

func parseFixture(t *testing.T, cli, name string) (Result, []string) {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", name))
	if err != nil {
		t.Fatal(err)
	}
	defer f.Close()
	p := NewParser(cli)
	var events []string
	sc := bufio.NewScanner(f)
	sc.Buffer(make([]byte, 1024*1024), 1024*1024)
	// json fixtures are pretty-printed: feed them as a single line.
	if strings.HasSuffix(name, ".json") {
		data, _ := os.ReadFile(filepath.Join("testdata", name))
		events = append(events, p.Line(strings.ReplaceAll(string(data), "\n", ""))...)
		return p.Finish(), events
	}
	for sc.Scan() {
		events = append(events, p.Line(sc.Text())...)
	}
	return p.Finish(), events
}

func TestParseRealCaptures(t *testing.T) {
	cases := []struct {
		name, cli, file string
		text, session   string
		usage           Usage
		structured      string
	}{
		{"claude cold", Claude, "claude-cold.json", "OK", "c6642743-b576-431d-97ca-6c664b0eac14", Usage{Input: 2, CacheWrite: 14500, CacheRead: 9444, Output: 32}, ""},
		{"claude resume", Claude, "claude-resume.json", "OK", "c6642743-b576-431d-97ca-6c664b0eac14", Usage{Input: 2, CacheWrite: 71, CacheRead: 23944, Output: 4}, ""},
		{"claude schema", Claude, "claude-schema.json", `{"answer":"OK"}`, "", Usage{}, `{"answer":"OK"}`},
		{"codex cold", Codex, "codex-cold.jsonl", "OK", "01a21ed7-1c9c-76b1-a487-27e38f594426", Usage{Input: 6063, CacheRead: 13952, Output: 5}, ""},
		{"codex resume", Codex, "codex-resume.jsonl", "OK2", "01a21ed7-1c9c-76b1-a487-27e38f594426", Usage{Input: 6256, CacheRead: 33792, Output: 11}, ""},
		{"codex schema", Codex, "codex-schema.jsonl", `{"answer":"OK"}`, "", Usage{}, `{"answer":"OK"}`},
		{"agy cold", Agy, "agy-cold.json", "OK", "869076f9-df08-4861-98c2-929a19650cfc", Usage{Input: 10840, Output: 83, Reasoning: 81}, ""},
		// A single JSON object only has the result, which counts the conversation since
		// its first action (10 840 input tokens of the first action are in it): the
		// engine reads streams, where each model call is given.
		{"agy resume", Agy, "agy-resume.json", "OK2", "869076f9-df08-4861-98c2-929a19650cfc", Usage{Input: 13190, CacheRead: 8783, Output: 112, Reasoning: 107}, ""},
		{"agy schema", Agy, "agy-schema.json", `{"answer":"OK"}`, "6fe02198-80e7-4d54-95ab-0ff5f02bcbac", Usage{}, `{"answer":"OK"}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, _ := parseFixture(t, tc.cli, tc.file)
			if res.Err != "" {
				t.Fatalf("Err = %q", res.Err)
			}
			if res.Text != tc.text {
				t.Errorf("Text = %q, want %q", res.Text, tc.text)
			}
			if tc.session != "" && res.SessionID != tc.session {
				t.Errorf("SessionID = %q, want %q", res.SessionID, tc.session)
			}
			if tc.usage != (Usage{}) && res.Usage != tc.usage {
				t.Errorf("Usage = %+v, want %+v", res.Usage, tc.usage)
			}
			if tc.structured != "" {
				var got struct{ Answer string }
				if err := res.Decode(&got); err != nil || got.Answer != "OK" {
					t.Errorf("Decode = %+v, %v", got, err)
				}
			}
		})
	}
}

func TestParseStreamsGiveProgressAndQuota(t *testing.T) {
	res, events := parseFixture(t, Claude, "claude-stream.jsonl")
	if res.Err != "" || res.Text != "OK" || res.SessionID == "" {
		t.Fatalf("claude stream result = %+v", res)
	}
	if !slices.Contains(events, "Lecture de schema.json") {
		t.Errorf("events = %q, want a Read line", events)
	}
	if len(res.Quotas) != 2 || res.Quotas[0].Window != "five_hour" || res.Quotas[1].Window != "seven_day" {
		t.Fatalf("quotas = %+v", res.Quotas)
	}
	if res.Quotas[1].Used != 0.88 || res.Quotas[1].ResetsAt.IsZero() || res.RateLimited {
		t.Errorf("seven_day = %+v, rate limited = %v", res.Quotas[1], res.RateLimited)
	}

	res, events = parseFixture(t, Agy, "agy-stream.jsonl")
	if res.Err != "" || res.Text != "OK" || res.SessionID != "d81304dc-c593-4f7e-93e2-19cfe736137c" {
		t.Fatalf("agy stream result = %+v", res)
	}
	if !slices.Contains(events, "Lecture de schema.json") {
		t.Errorf("agy events = %q", events)
	}
}

// The size of a conversation is the prompt of its last model call, never the action's
// usage, which sums every call.
func TestParseGivesTheConversationSize(t *testing.T) {
	cases := []struct {
		name, cli, file string
		context         int64
		runningTotal    bool
	}{
		{"claude stream", Claude, "claude-stream.jsonl", 24192, false},
		{"agy stream", Agy, "agy-stream.jsonl", 10431, false},
		{"codex cold", Codex, "codex-cold.jsonl", 0, true},
		{"codex resume", Codex, "codex-resume.jsonl", 0, true},
		{"claude single object", Claude, "claude-cold.json", 0, false},
		{"agy single object", Agy, "agy-cold.json", 0, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			res, _ := parseFixture(t, tc.cli, tc.file)
			if res.Context != tc.context || res.RunningTotal != tc.runningTotal {
				t.Errorf("Context = %d, RunningTotal = %v, want %d and %v", res.Context, res.RunningTotal, tc.context, tc.runningTotal)
			}
			if total := res.Usage.Input + res.Usage.CacheWrite + res.Usage.CacheRead; tc.context > 0 && res.Context >= total {
				t.Errorf("Context %d is not below the action's input %d", res.Context, total)
			}
		})
	}

	// Three model calls of the main conversation and one of a subagent, whose own
	// smaller prompt must not be taken for the conversation.
	p := NewParser(Claude)
	for _, line := range []string{
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[],"usage":{"input_tokens":3,"cache_creation_input_tokens":1000,"cache_read_input_tokens":20000}}}`,
		`{"type":"assistant","parent_tool_use_id":null,"message":{"content":[],"usage":{"input_tokens":3,"cache_creation_input_tokens":500,"cache_read_input_tokens":41000}}}`,
		`{"type":"assistant","parent_tool_use_id":"toolu_1","message":{"content":[],"usage":{"input_tokens":3,"cache_creation_input_tokens":0,"cache_read_input_tokens":9000}}}`,
		`{"type":"result","subtype":"success","result":"OK","usage":{"input_tokens":9,"cache_creation_input_tokens":1500,"cache_read_input_tokens":70000,"output_tokens":40}}`,
	} {
		p.Line(line)
	}
	if res := p.Finish(); res.Context != 41503 || res.Usage.CacheRead != 70000 {
		t.Errorf("Context = %d (want 41503), usage = %+v", res.Context, res.Usage)
	}
}

// Codex reports the totals of its thread: the second action of the real capture
// counts the first one again. The caller gets what the action itself used.
func TestCodexUsageIsARunningTotal(t *testing.T) {
	cold, _ := parseFixture(t, Codex, "codex-cold.jsonl")
	resumed, _ := parseFixture(t, Codex, "codex-resume.jsonl")
	if !cold.RunningTotal || !resumed.RunningTotal || cold.SessionID != resumed.SessionID {
		t.Fatalf("cold = %+v, resumed = %+v", cold, resumed)
	}
	// Taken as an action, the resume would cost more than the cold start it follows.
	if resumed.Usage.Weighted() <= cold.Usage.Weighted() {
		t.Fatalf("the capture no longer shows a running total: %+v then %+v", cold.Usage, resumed.Usage)
	}
	used, later := resumed.Usage.Sub(cold.Usage)
	want := Usage{Input: 193, CacheRead: 19840, Output: 6}
	if !later || used != want {
		t.Errorf("the resumed action used %+v (later = %v), want %+v", used, later, want)
	}
	// Answering « OK2 » on a conversation of 20 000 tokens: one call, mostly cached.
	if used.Weighted() >= cold.Usage.Weighted()/2 {
		t.Errorf("a resumed action must be cheaper than the cold start: %d vs %d", used.Weighted(), cold.Usage.Weighted())
	}
	if _, later := cold.Usage.Sub(resumed.Usage); later {
		t.Error("a total that went down was taken for a later reading")
	}
}

// Antigravity's result counts the conversation since its first action, and its
// input_tokens leave out what was read from the cache. An action is the sum of its
// own model calls, which the stream gives one by one.
func TestAgyUsageIsTheSumOfTheActionsSteps(t *testing.T) {
	res, _ := parseFixture(t, Agy, "agy-stream.jsonl")
	// The capture: 14 507 input tokens next to 15 939 read from the cache. Taking the
	// input for a total that includes the cache counted this action's input as zero.
	if want := (Usage{Input: 14507, CacheRead: 15939, Output: 149}); res.Usage != want {
		t.Errorf("Usage = %+v, want %+v", res.Usage, want)
	}

	// A resumed action: two model calls, and a result that still counts the action
	// before it (30 000 cached tokens and 2 000 written).
	p := NewParser(Agy)
	for _, line := range []string{
		`{"event":"init","conversation_id":"c1","init":{"model":"m"}}`,
		`{"event":"step_update","step_update":{"step_index":7,"state":"DONE","step_type":"agent_response","usage":{"input_tokens":3000,"output_tokens":400,"thinking_tokens":100,"cache_read_tokens":20000}}}`,
		// The same step reported twice must count once.
		`{"event":"step_update","step_update":{"step_index":7,"state":"DONE","step_type":"agent_response","usage":{"input_tokens":3000,"output_tokens":400,"thinking_tokens":100,"cache_read_tokens":20000}}}`,
		`{"event":"step_update","step_update":{"step_index":9,"state":"DONE","step_type":"agent_response","usage":{"input_tokens":1500,"output_tokens":200,"thinking_tokens":0,"cache_read_tokens":23400}}}`,
		`{"event":"result","result":{"conversation_id":"c1","status":"SUCCESS","response":"OK","num_turns":2,"usage":{"input_tokens":16500,"output_tokens":2600,"thinking_tokens":100,"cache_read_tokens":73400}}}`,
	} {
		p.Line(line)
	}
	got := p.Finish()
	if want := (Usage{Input: 4500, CacheRead: 43400, Output: 600, Reasoning: 100}); got.Usage != want {
		t.Errorf("resumed action: Usage = %+v, want %+v", got.Usage, want)
	}
	if got.Context != 24900 || got.RunningTotal {
		t.Errorf("Context = %d, RunningTotal = %v", got.Context, got.RunningTotal)
	}
}

func TestParseErrors(t *testing.T) {
	res, _ := parseFixture(t, Agy, "agy-error.json")
	if !strings.Contains(res.Err, "--effort is not supported") {
		t.Errorf("agy error = %q", res.Err)
	}
	p := NewParser(Claude)
	p.Line(`{"type":"rate_limit_event","rate_limit_info":{"status":"rejected","rateLimitType":"five_hour","utilization":1,"resetsAt":1795827000,"unifiedWindows":{"five_hour":{"utilization":1,"resetsAt":1795827000,"status":"rejected"}}}}`)
	p.Line(`{"type":"result","subtype":"success","is_error":true,"result":"You've hit your limit","session_id":"s"}`)
	res = p.Finish()
	if !res.RateLimited || res.ResetAt.Unix() != 1795827000 || res.Err == "" {
		t.Errorf("claude limit = %+v", res)
	}
	p = NewParser(Codex)
	p.Line(`{"type":"thread.started","thread_id":"t"}`)
	p.Line(`{"type":"turn.failed","error":{"message":"stream disconnected"}}`)
	if res = p.Finish(); res.Err != "stream disconnected" {
		t.Errorf("codex failure = %+v", res)
	}
	if res = NewParser(Claude).Finish(); res.Err == "" {
		t.Error("an empty output must be a failure")
	}
}

func TestArgs(t *testing.T) {
	schema := []byte(`{"type":"object"}`)
	got, err := Args(Request{CLI: Claude, Prompt: "p", Resume: "s1", Model: "haiku", Effort: "LOW", MaxTurns: 8, Schema: schema, ReadOnly: true}, "")
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"-p", "p", "--output-format", "stream-json", "--verbose", "--resume", "s1", "--model", "haiku", "--effort", "low", "--max-turns", "8", "--json-schema", `{"type":"object"}`, "--permission-mode", "bypassPermissions", "--strict-mcp-config", "--disallowedTools", "Edit MultiEdit Write NotebookEdit"}
	if !slices.Equal(got, want) {
		t.Errorf("claude args = %q", got)
	}
	for _, eff := range []string{"xhigh", "max"} {
		got, err = Args(Request{CLI: Claude, Prompt: "p", Model: "opus", Effort: eff}, "")
		if err != nil || !slices.Contains(got, "--effort") || !slices.Contains(got, eff) {
			t.Errorf("claude %s args = %q, err=%v", eff, got, err)
		}
	}
	got, _ = Args(Request{CLI: Claude, Prompt: "p", Model: "opus", Effort: "ultra"}, "")
	if !slices.Contains(got, "max") || slices.Contains(got, "ultra") {
		t.Errorf("claude ultra should clamp to max: %q", got)
	}
	got, _ = Args(Request{CLI: Codex, Prompt: "p", Resume: "t1", Model: "gpt-5.6-terra", Effort: "ultra", ReadOnly: true}, "/tmp/s.json")
	want = []string{"exec", "resume", "--json", "--skip-git-repo-check", "-m", "gpt-5.6-terra", "-c", "model_reasoning_effort=ultra", "--output-schema", "/tmp/s.json", "-c", `sandbox_mode="read-only"`, "-c", `approval_policy="never"`, "t1", "p"}
	if !slices.Equal(got, want) {
		t.Errorf("codex args = %q", got)
	}
	if !ValidEffort("xhigh") || !ValidEffort("ultra") || ValidEffort("bogus") {
		t.Error("unexpected ValidEffort results")
	}
	got, _ = Args(Request{CLI: Codex, Prompt: "p"}, "")
	if !slices.Contains(got, "--dangerously-bypass-approvals-and-sandbox") || slices.Contains(got, "resume") {
		t.Errorf("codex write args = %q", got)
	}
	got, _ = Args(Request{CLI: Agy, Prompt: "p", ReadOnly: true}, "")
	if !slices.Contains(got, "plan") {
		t.Errorf("read-only agy args = %q, want --mode plan", got)
	}
	got, _ = Args(Request{CLI: Agy, Prompt: "p", Resume: "c1", Model: "gemini-3.8-flash-low", Effort: "low"}, "")
	want = []string{"-p", "p", "--output-format", "stream-json", "--conversation", "c1", "--model", "gemini-3.8-flash-low", "--dangerously-skip-permissions"}
	if !slices.Equal(got, want) {
		t.Errorf("agy args = %q (effort must never be passed to agy)", got)
	}
	if _, err := Args(Request{CLI: "gpt", Prompt: "p"}, ""); err == nil {
		t.Error("unknown CLI accepted")
	}
	if _, err := Args(Request{CLI: Claude, Prompt: strings.Repeat("x", maxPromptBytes+1)}, ""); err == nil {
		t.Error("oversized prompt accepted")
	}
}

func TestFamily(t *testing.T) {
	for _, tc := range []struct{ cli, model, want string }{
		{Claude, "", FamilyAnthropic},
		{Codex, "gpt-5.5", FamilyOpenAI},
		{Agy, "gemini-3.8-flash-low", FamilyGoogle},
		{Agy, "claude-sonnet-5-5-medium", FamilyAnthropic},
		{Agy, "gpt-oss-120b-medium", FamilyOpenAI},
	} {
		if got := Family(tc.cli, tc.model); got != tc.want {
			t.Errorf("Family(%s, %s) = %s, want %s", tc.cli, tc.model, got, tc.want)
		}
	}
}

func TestEnvironmentDropsTmuxAndSetsPerson(t *testing.T) {
	env := Environment(Request{CLI: Codex, Person: "Aris", Env: []string{"TMUX=/tmp/x", "TMUX_PANE=%1", "AI_PERSON=Old", "HOME=/root"}})
	if slices.Contains(env, "TMUX=/tmp/x") || slices.Contains(env, "AI_PERSON=Old") || !slices.Contains(env, "AI_PERSON=Aris") || !slices.Contains(env, "HOME=/root") {
		t.Errorf("env = %q", env)
	}
}

func TestDecodeFindsJSONInText(t *testing.T) {
	var v struct{ A int }
	if err := (Result{Text: "Voici :\n```json\n{\"a\": 3}\n```"}).Decode(&v); err != nil || v.A != 3 {
		t.Errorf("Decode = %+v, %v", v, err)
	}
	if err := (Result{Text: "pas de JSON"}).Decode(&v); err == nil {
		t.Error("Decode without JSON must fail")
	}
}

// fakeCLI writes a script that prints a fixture, after checking its arguments.
func fakeCLI(t *testing.T, fixture string, exit int, stderr string) string {
	t.Helper()
	dir := t.TempDir()
	data, err := os.ReadFile(filepath.Join("testdata", fixture))
	if err != nil {
		t.Fatal(err)
	}
	out := filepath.Join(dir, "out")
	if strings.HasSuffix(fixture, ".json") {
		data = []byte(strings.ReplaceAll(string(data), "\n", "") + "\n")
	}
	if err := os.WriteFile(out, data, 0o600); err != nil {
		t.Fatal(err)
	}
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"" + dir + "/args\"\nprintf '%s' \"$AI_PERSON\" > \"" + dir + "/person\"\ncat \"" + out + "\"\n"
	if stderr != "" {
		errFile := filepath.Join(dir, "stderr")
		if err := os.WriteFile(errFile, []byte(stderr+"\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		script += "cat \"" + errFile + "\" >&2\n"
	}
	script += "exit " + string(rune('0'+exit)) + "\n"
	bin := filepath.Join(dir, "cli")
	if err := os.WriteFile(bin, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	return bin
}

func TestRunWithFakeCLI(t *testing.T) {
	bin := fakeCLI(t, "claude-stream.jsonl", 0, "")
	var events []string
	var quotas []Quota
	logPath := filepath.Join(t.TempDir(), "logs", "a.log")
	res := Run(context.Background(), Request{
		CLI: Claude, Person: "Aris2", Prompt: "Lis schema.json", Dir: t.TempDir(), Binary: bin, LogPath: logPath,
		OnEvent: func(l string) { events = append(events, l) },
		OnQuota: func(q Quota) { quotas = append(quotas, q) },
	})
	if !res.OK() || res.Text != "OK" || res.Duration <= 0 {
		t.Fatalf("res = %+v", res)
	}
	if len(events) == 0 || len(quotas) == 0 {
		t.Errorf("events = %q, quotas = %+v", events, quotas)
	}
	if person, _ := os.ReadFile(filepath.Join(filepath.Dir(bin), "person")); string(person) != "Aris2" {
		t.Errorf("AI_PERSON = %q", person)
	}
	if data, _ := os.ReadFile(logPath); !strings.Contains(string(data), "rate_limit_event") {
		t.Error("log file misses the raw output")
	}
}

func TestRunDetectsRateLimitFromStderr(t *testing.T) {
	bin := fakeCLI(t, "agy-error.json", 1, "You've hit your 5-hour limit · resets in 2h")
	res := Run(context.Background(), Request{CLI: Agy, Prompt: "p", Dir: t.TempDir(), Binary: bin})
	if !res.RateLimited || res.OK() {
		t.Fatalf("res = %+v", res)
	}
	if res.ResetAt.Before(time.Now().Add(time.Hour)) {
		t.Errorf("ResetAt = %v, want about two hours ahead", res.ResetAt)
	}
}

func TestRunTimeoutAndCancel(t *testing.T) {
	dir := t.TempDir()
	bin := filepath.Join(dir, "slow")
	if err := os.WriteFile(bin, []byte("#!/bin/sh\nsleep 30\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	start := time.Now()
	res := Run(context.Background(), Request{CLI: Claude, Prompt: "p", Dir: dir, Binary: bin, Timeout: 300 * time.Millisecond})
	if !strings.Contains(res.Err, "délai dépassé") || time.Since(start) > 10*time.Second {
		t.Errorf("timeout res = %+v after %s", res, time.Since(start))
	}
	ctx, cancel := context.WithCancel(context.Background())
	go func() { time.Sleep(200 * time.Millisecond); cancel() }()
	res = Run(ctx, Request{CLI: Claude, Prompt: "p", Dir: dir, Binary: bin})
	if !res.Interrupted {
		t.Errorf("cancel res = %+v", res)
	}
}

func TestStructuredAnswersAreNotProgress(t *testing.T) {
	p := NewParser(Codex)
	if ev := p.Line(`{"type":"item.completed","item":{"id":"i","type":"agent_message","text":"{\"status\":\"done\"}"}}`); len(ev) != 0 {
		t.Errorf("a JSON answer was shown as progress: %q", ev)
	}
	if ev := p.Line(`{"type":"item.completed","item":{"id":"i","type":"agent_message","text":"Je corrige calc.py"}}`); len(ev) != 1 {
		t.Errorf("a plain message was not shown: %q", ev)
	}
}
