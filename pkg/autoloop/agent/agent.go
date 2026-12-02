// Package agent runs one headless action of an AI CLI (Claude Code, Codex, Antigravity)
// and returns the same shape for all three: the answer, the structured output, the
// session to resume, the tokens used and the quota signals.
//
// The command lines and parsers follow real captures kept in testdata/.
package agent

import (
	"encoding/json"
	"fmt"
	"strings"
	"time"
)

// CLI names, as found on PATH (TmuxAtlas account shims select the account from AI_PERSON).
const (
	Claude = "claude"
	Codex  = "codex"
	Agy    = "agy"
)

// Families group models that share training and blind spots. Cross review always asks
// another family than the author's.
const (
	FamilyAnthropic = "anthropic"
	FamilyOpenAI    = "openai"
	FamilyGoogle    = "google"
)

// ValidCLI reports whether name is a supported CLI.
func ValidCLI(name string) bool { return name == Claude || name == Codex || name == Agy }

// Family returns the model family of a CLI and model. Antigravity can run Claude and
// GPT models, so its family follows the model name.
func Family(cli, model string) string {
	m := strings.ToLower(model)
	switch cli {
	case Claude:
		return FamilyAnthropic
	case Codex:
		return FamilyOpenAI
	case Agy:
		switch {
		case strings.HasPrefix(m, "claude"):
			return FamilyAnthropic
		case strings.HasPrefix(m, "gpt"):
			return FamilyOpenAI
		}
		return FamilyGoogle
	}
	return cli
}

// Request describes one headless action.
type Request struct {
	CLI    string
	Person string // AI_PERSON for the TmuxAtlas account shims; empty uses the CLI's own login
	Model  string // empty keeps the account default
	// Effort is low, medium or high. Claude and Codex take it as a flag; Antigravity
	// encodes it in the model name, so it is ignored there.
	Effort string
	Dir    string
	Prompt string
	// Resume continues a previous session. Claude keys sessions by folder: resume only
	// from the folder that created the session.
	Resume string
	// ReadOnly forbids edits: Claude loses its edit tools, Codex runs in a read-only
	// sandbox, Antigravity runs in plan mode. The caller still discards any change.
	ReadOnly bool
	// MaxTurns bounds agent turns (Claude only; 0 = no bound).
	MaxTurns int
	// Schema is a JSON Schema the final answer must follow.
	Schema json.RawMessage
	// Timeout kills the action; 0 means 45 minutes.
	Timeout time.Duration
	// LogPath receives the raw output when set.
	LogPath string
	// OnEvent receives short human-readable progress lines ("Lecture de main.go").
	OnEvent func(line string)
	// OnQuota receives quota readings as soon as the CLI reports them.
	OnQuota func(Quota)
	// OnStart receives the CLI's process ID (its process group), so that an agent a
	// crashed hub left behind can be stopped later.
	OnStart func(pid int)
	// Binary overrides the executable (tests). Env overrides the base environment.
	Binary string
	Env    []string
}

// Usage counts tokens of one action. Input excludes cached tokens.
type Usage struct {
	Input      int64 `json:"input"`
	CacheWrite int64 `json:"cache_write"`
	CacheRead  int64 `json:"cache_read"`
	Output     int64 `json:"output"`
	Reasoning  int64 `json:"reasoning,omitempty"`
}

// Add returns the sum of two usages.
func (u Usage) Add(o Usage) Usage {
	return Usage{
		Input:      u.Input + o.Input,
		CacheWrite: u.CacheWrite + o.CacheWrite,
		CacheRead:  u.CacheRead + o.CacheRead,
		Output:     u.Output + o.Output,
		Reasoning:  u.Reasoning + o.Reasoning,
	}
}

// Sub returns what was used since an earlier reading of the same running total. It
// reports false when u is not a later reading of it (a counter went down).
func (u Usage) Sub(earlier Usage) (Usage, bool) {
	d := Usage{
		Input:      u.Input - earlier.Input,
		CacheWrite: u.CacheWrite - earlier.CacheWrite,
		CacheRead:  u.CacheRead - earlier.CacheRead,
		Output:     u.Output - earlier.Output,
		Reasoning:  u.Reasoning - earlier.Reasoning,
	}
	if d.Input < 0 || d.CacheWrite < 0 || d.CacheRead < 0 || d.Output < 0 || d.Reasoning < 0 {
		return Usage{}, false
	}
	return d, true
}

// Weighted approximates the cost in "full price" tokens: cache reads cost about a tenth
// of fresh input on every provider we use. Budgets and comparisons use this number.
func (u Usage) Weighted() int64 {
	return u.Input + u.CacheWrite + u.Output + u.CacheRead/10
}

// Quota is a usage-limit reading reported by the CLI itself.
type Quota struct {
	// Window is five_hour, seven_day or another provider label.
	Window string `json:"window"`
	// Used is between 0 and 1; negative when unknown.
	Used     float64   `json:"used"`
	ResetsAt time.Time `json:"resets_at,omitempty"`
	Blocked  bool      `json:"blocked,omitempty"`
}

// Result is the outcome of one action.
type Result struct {
	Text       string          `json:"text"`
	Structured json.RawMessage `json:"structured,omitempty"`
	SessionID  string          `json:"session_id,omitempty"`
	Model      string          `json:"model,omitempty"`
	Usage      Usage           `json:"usage"`
	// Context is the size of the conversation after the action: the prompt tokens of
	// its last model call. Claude and Antigravity report usage per call; 0 when the
	// CLI does not (Codex). Usage says nothing of that size: it sums every model
	// call, so twenty calls on 50 000 tokens count a million.
	Context int64 `json:"context,omitempty"`
	// RunningTotal: Usage counts the whole conversation so far, not this action
	// alone. Codex reports the totals of its thread, so the usage of a resumed
	// action includes every action before it: the caller subtracts what it already
	// counted (Usage.Sub).
	RunningTotal bool `json:"running_total,omitempty"`
	Turns        int  `json:"turns,omitempty"`
	ExitCode     int  `json:"exit_code"`
	// Err is empty on success. A failure always sets it, even when the CLI exits 0.
	Err         string        `json:"error,omitempty"`
	RateLimited bool          `json:"rate_limited,omitempty"`
	ResetAt     time.Time     `json:"reset_at,omitempty"`
	Quotas      []Quota       `json:"quotas,omitempty"`
	Duration    time.Duration `json:"duration"`
	Interrupted bool          `json:"interrupted,omitempty"`
}

// OK reports a successful action.
func (r Result) OK() bool { return r.Err == "" && !r.RateLimited && !r.Interrupted }

// Decode unmarshals the structured answer, falling back to a JSON object found in the
// text (Codex returns its schema answer as the final message).
func (r Result) Decode(v any) error {
	if len(r.Structured) > 0 && string(r.Structured) != "null" {
		return json.Unmarshal(r.Structured, v)
	}
	raw := extractJSON(r.Text)
	if raw == "" {
		return fmt.Errorf("réponse sans JSON")
	}
	return json.Unmarshal([]byte(raw), v)
}

// extractJSON returns the outermost JSON object or array of text, ignoring code fences.
func extractJSON(text string) string {
	t := strings.TrimSpace(text)
	t = strings.TrimPrefix(t, "```json")
	t = strings.TrimPrefix(t, "```")
	t = strings.TrimSuffix(t, "```")
	t = strings.TrimSpace(t)
	if json.Valid([]byte(t)) {
		return t
	}
	start := strings.IndexAny(t, "{[")
	if start < 0 {
		return ""
	}
	open, close := t[start], byte('}')
	if open == '[' {
		close = ']'
	}
	end := strings.LastIndexByte(t, close)
	if end <= start {
		return ""
	}
	candidate := t[start : end+1]
	if json.Valid([]byte(candidate)) {
		return candidate
	}
	return ""
}
