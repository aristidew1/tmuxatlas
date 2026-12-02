package agent

import (
	"encoding/json"
	"fmt"
	"path/filepath"
	"strings"
	"time"
)

// Parser reads the output of one CLI, line by line.
type Parser struct {
	cli     string
	res     Result
	done    bool // a final result event was seen
	lastMsg string
	events  []string
	quotas  map[string]Quota
	// codex sums usage over turns.
	codexUsage Usage
	// agy reports the usage of each model call in its step; its final result counts
	// the whole conversation, earlier actions included, so the steps are summed.
	agySteps map[int]Usage
}

// NewParser returns a parser for cli.
func NewParser(cli string) *Parser {
	return &Parser{cli: cli, quotas: map[string]Quota{}}
}

// Line consumes one output line and returns progress lines worth showing.
func (p *Parser) Line(line string) []string {
	line = strings.TrimSpace(line)
	if line == "" || (line[0] != '{' && line[0] != '[') {
		return nil
	}
	var raw map[string]json.RawMessage
	if json.Unmarshal([]byte(line), &raw) != nil {
		return nil
	}
	switch p.cli {
	case Claude:
		return p.claudeLine(raw)
	case Codex:
		return p.codexLine(raw)
	default:
		return p.agyLine(raw)
	}
}

// Quotas returns the latest reading of each window.
func (p *Parser) Quotas() []Quota {
	out := make([]Quota, 0, len(p.quotas))
	for _, w := range []string{"five_hour", "seven_day"} {
		if q, ok := p.quotas[w]; ok {
			out = append(out, q)
		}
	}
	for w, q := range p.quotas {
		if w != "five_hour" && w != "seven_day" {
			out = append(out, q)
		}
	}
	return out
}

// Finish returns the result once the process has ended.
func (p *Parser) Finish() Result {
	r := p.res
	if r.Text == "" {
		r.Text = p.lastMsg
	}
	if p.cli == Codex {
		r.Usage = p.codexUsage
		// Codex gives the totals of its thread: a resumed action includes the
		// actions before it, and nothing tells the size of the last prompt.
		r.RunningTotal = true
		if len(r.Structured) == 0 {
			if raw := extractJSON(r.Text); raw != "" {
				r.Structured = json.RawMessage(raw)
			}
		}
	}
	r.Quotas = p.Quotas()
	for _, q := range r.Quotas {
		if q.Blocked {
			r.RateLimited = true
			if q.ResetsAt.After(r.ResetAt) {
				r.ResetAt = q.ResetsAt
			}
		}
	}
	if !p.done && r.Err == "" {
		r.Err = "le CLI s’est arrêté sans rendre de résultat"
	}
	return r
}

/* ---------- Claude Code (stream-json, ou json en un seul objet) ---------- */

type claudeUsage struct {
	Input      int64 `json:"input_tokens"`
	CacheWrite int64 `json:"cache_creation_input_tokens"`
	CacheRead  int64 `json:"cache_read_input_tokens"`
	Output     int64 `json:"output_tokens"`
}

func (u claudeUsage) usage() Usage {
	return Usage{Input: u.Input, CacheWrite: u.CacheWrite, CacheRead: u.CacheRead, Output: u.Output}
}

func (p *Parser) claudeLine(raw map[string]json.RawMessage) []string {
	var typ, subtype string
	_ = json.Unmarshal(raw["type"], &typ)
	_ = json.Unmarshal(raw["subtype"], &subtype)
	switch typ {
	case "system":
		if subtype == "init" {
			_ = json.Unmarshal(raw["session_id"], &p.res.SessionID)
			_ = json.Unmarshal(raw["model"], &p.res.Model)
		}
	case "assistant":
		var msg struct {
			Content []struct {
				Type  string          `json:"type"`
				Text  string          `json:"text"`
				Name  string          `json:"name"`
				Input json.RawMessage `json:"input"`
			} `json:"content"`
			Usage *claudeUsage `json:"usage"`
		}
		_ = json.Unmarshal(raw["message"], &msg)
		// Each message carries the usage of its own model call: the last one of the
		// main conversation gives its size. A subagent's messages name their parent.
		var parent string
		_ = json.Unmarshal(raw["parent_tool_use_id"], &parent)
		if msg.Usage != nil && parent == "" {
			if size := msg.Usage.Input + msg.Usage.CacheWrite + msg.Usage.CacheRead; size > 0 {
				p.res.Context = size
			}
		}
		var out []string
		for _, c := range msg.Content {
			switch c.Type {
			case "text":
				if t := strings.TrimSpace(c.Text); t != "" {
					p.lastMsg = t
					if !looksStructured(t) {
						out = append(out, firstLine(t))
					}
				}
			case "tool_use":
				if c.Name == "StructuredOutput" {
					continue
				}
				out = append(out, describeTool(c.Name, c.Input))
			}
		}
		return out
	case "rate_limit_event":
		var ev struct {
			Info struct {
				Status   string  `json:"status"`
				Type     string  `json:"rateLimitType"`
				Used     float64 `json:"utilization"`
				ResetsAt int64   `json:"resetsAt"`
				Windows  map[string]struct {
					Used     float64 `json:"utilization"`
					ResetsAt int64   `json:"resetsAt"`
					Status   string  `json:"status"`
				} `json:"unifiedWindows"`
			} `json:"rate_limit_info"`
		}
		if json.Unmarshal(raw["rate_limit_info"], &ev.Info) != nil {
			return nil
		}
		for name, w := range ev.Info.Windows {
			p.quotas[name] = Quota{Window: name, Used: w.Used, ResetsAt: unixTime(w.ResetsAt), Blocked: w.Status == "rejected"}
		}
		if len(ev.Info.Windows) == 0 && ev.Info.Type != "" {
			p.quotas[ev.Info.Type] = Quota{Window: ev.Info.Type, Used: ev.Info.Used, ResetsAt: unixTime(ev.Info.ResetsAt), Blocked: ev.Info.Status == "rejected"}
		}
	case "result":
		p.done = true
		var res struct {
			IsError    bool            `json:"is_error"`
			Result     string          `json:"result"`
			Structured json.RawMessage `json:"structured_output"`
			SessionID  string          `json:"session_id"`
			Turns      int             `json:"num_turns"`
			Usage      claudeUsage     `json:"usage"`
			APIStatus  any             `json:"api_error_status"`
			Errors     []string        `json:"errors"`
		}
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, &res)
		p.res.Text = strings.TrimSpace(res.Result)
		p.res.Structured = res.Structured
		if res.SessionID != "" {
			p.res.SessionID = res.SessionID
		}
		p.res.Turns = res.Turns
		p.res.Usage = res.Usage.usage()
		switch {
		case subtype == "error_max_turns":
			p.res.Err = "limite de tours atteinte"
		case res.IsError || (subtype != "" && subtype != "success"):
			msg := p.res.Text
			if msg == "" && len(res.Errors) > 0 {
				msg = strings.Join(res.Errors, " ; ")
			}
			if msg == "" {
				msg = "erreur de Claude (" + subtype + ")"
			}
			p.res.Err = msg
			if fmt.Sprint(res.APIStatus) == "429" {
				p.res.RateLimited = true
			}
		}
	}
	return nil
}

/* ---------- Codex (exec --json) ---------- */

func (p *Parser) codexLine(raw map[string]json.RawMessage) []string {
	var typ string
	_ = json.Unmarshal(raw["type"], &typ)
	switch typ {
	case "thread.started":
		_ = json.Unmarshal(raw["thread_id"], &p.res.SessionID)
	case "item.started", "item.completed":
		var item struct {
			Type     string `json:"type"`
			Text     string `json:"text"`
			Command  string `json:"command"`
			ExitCode *int   `json:"exit_code"`
			Changes  []struct {
				Path string `json:"path"`
				Kind string `json:"kind"`
			} `json:"changes"`
		}
		_ = json.Unmarshal(raw["item"], &item)
		switch item.Type {
		case "agent_message":
			if typ == "item.completed" {
				if t := strings.TrimSpace(item.Text); t != "" {
					p.lastMsg = t
					if !looksStructured(t) {
						return []string{firstLine(t)}
					}
				}
			}
		case "command_execution":
			if typ == "item.started" {
				return []string{"$ " + shorten(item.Command, 120)}
			}
		case "file_change":
			if typ == "item.completed" {
				var out []string
				for _, c := range item.Changes {
					out = append(out, "Modifie "+filepath.Base(c.Path))
				}
				return out
			}
		}
	case "turn.completed":
		p.done = true
		var u struct {
			Input      int64 `json:"input_tokens"`
			Cached     int64 `json:"cached_input_tokens"`
			CacheWrite int64 `json:"cache_write_input_tokens"`
			Output     int64 `json:"output_tokens"`
			Reasoning  int64 `json:"reasoning_output_tokens"`
		}
		_ = json.Unmarshal(raw["usage"], &u)
		// Codex counts cached tokens inside input_tokens.
		p.codexUsage = p.codexUsage.Add(Usage{Input: max64(0, u.Input-u.Cached-u.CacheWrite), CacheWrite: u.CacheWrite, CacheRead: u.Cached, Output: u.Output, Reasoning: u.Reasoning})
		p.res.Turns++
	case "turn.failed", "error":
		var e struct {
			Message string `json:"message"`
			Error   struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		b, _ := json.Marshal(raw)
		_ = json.Unmarshal(b, &e)
		msg := e.Message
		if msg == "" {
			msg = e.Error.Message
		}
		if msg == "" {
			msg = "erreur de Codex"
		}
		p.res.Err = msg
		p.done = true
	}
	return nil
}

/* ---------- Antigravity (stream-json, ou json en un seul objet) ---------- */

type agyResult struct {
	ConversationID string          `json:"conversation_id"`
	Status         string          `json:"status"`
	Response       string          `json:"response"`
	Error          string          `json:"error"`
	Turns          int             `json:"num_turns"`
	Structured     json.RawMessage `json:"structured_output"`
	Usage          agyUsage        `json:"usage"`
}

// agyUsage is Antigravity's token count. input_tokens leaves out the cached part: a
// real stream reports 14 507 input tokens next to 15 939 read from the cache.
type agyUsage struct {
	Input     int64 `json:"input_tokens"`
	Output    int64 `json:"output_tokens"`
	Thinking  int64 `json:"thinking_tokens"`
	CacheRead int64 `json:"cache_read_tokens"`
}

func (u agyUsage) usage() Usage {
	return Usage{Input: u.Input, CacheRead: u.CacheRead, Output: u.Output, Reasoning: u.Thinking}
}

func (p *Parser) agyLine(raw map[string]json.RawMessage) []string {
	var event string
	_ = json.Unmarshal(raw["event"], &event)
	switch event {
	case "init":
		_ = json.Unmarshal(raw["conversation_id"], &p.res.SessionID)
		var init struct {
			Model string `json:"model"`
		}
		_ = json.Unmarshal(raw["init"], &init)
		p.res.Model = init.Model
	case "step_update":
		var st struct {
			State    string `json:"state"`
			Type     string `json:"step_type"`
			ToolName string `json:"tool_name"`
			ToolInfo struct {
				Parameters json.RawMessage `json:"parameters"`
			} `json:"tool_info"`
			Index int `json:"step_index"`
			// The usage of one model call. input_tokens leaves out the cached part.
			Usage *agyUsage `json:"usage"`
		}
		_ = json.Unmarshal(raw["step_update"], &st)
		if st.Usage != nil {
			if p.agySteps == nil {
				p.agySteps = map[int]Usage{}
			}
			p.agySteps[st.Index] = st.Usage.usage()
			if size := st.Usage.Input + st.Usage.CacheRead; size > 0 {
				p.res.Context = size
			}
		}
		if st.Type == "tool" && st.State == "ACTIVE" {
			return []string{describeTool(st.ToolName, st.ToolInfo.Parameters)}
		}
	case "result":
		var r agyResult
		_ = json.Unmarshal(raw["result"], &r)
		p.applyAgy(r)
	case "":
		// json output: the result object itself.
		if _, ok := raw["status"]; ok {
			var r agyResult
			b, _ := json.Marshal(raw)
			_ = json.Unmarshal(b, &r)
			p.applyAgy(r)
		}
	}
	return nil
}

func (p *Parser) applyAgy(r agyResult) {
	p.done = true
	if r.ConversationID != "" {
		p.res.SessionID = r.ConversationID
	}
	p.res.Text = strings.TrimSpace(r.Response)
	p.res.Structured = r.Structured
	p.res.Turns = r.Turns
	// The result counts the conversation since its first action. A stream gives each
	// model call of this action: their sum is the action. Without steps (a single
	// JSON object, which the engine never asks for) only the result is known.
	p.res.Usage = r.Usage.usage()
	if len(p.agySteps) > 0 {
		p.res.Usage = Usage{}
		for _, u := range p.agySteps {
			p.res.Usage = p.res.Usage.Add(u)
		}
	}
	if !strings.EqualFold(r.Status, "SUCCESS") {
		p.res.Err = r.Error
		if p.res.Err == "" {
			p.res.Err = "erreur d’Antigravity (" + r.Status + ")"
		}
	}
}

/* ---------- Aides ---------- */

func describeTool(name string, input json.RawMessage) string {
	var in map[string]any
	_ = json.Unmarshal(input, &in)
	str := func(keys ...string) string {
		for _, k := range keys {
			if v, ok := in[k].(string); ok && v != "" {
				return v
			}
		}
		return ""
	}
	switch strings.ToLower(name) {
	case "read", "read_file", "view_file":
		return "Lecture de " + filepath.Base(str("file_path", "Path", "path", "AbsolutePath"))
	case "edit", "multiedit", "write", "write_to_file", "replace_file_content", "edit_file":
		return "Modifie " + filepath.Base(str("file_path", "Path", "path", "TargetFile"))
	case "bash", "run_command":
		return "$ " + shorten(str("command", "CommandLine"), 120)
	case "grep", "glob", "grep_search", "find_by_name":
		return "Recherche " + shorten(str("pattern", "Query", "Pattern", "query"), 80)
	}
	return name
}

// looksStructured reports a JSON answer: it is the result, not progress to show.
func looksStructured(s string) bool {
	return strings.HasPrefix(s, "{") || strings.HasPrefix(s, "[") || strings.HasPrefix(s, "```")
}

func firstLine(s string) string {
	s = strings.TrimSpace(s)
	if i := strings.IndexByte(s, '\n'); i >= 0 {
		s = s[:i]
	}
	return shorten(s, 140)
}

func shorten(s string, n int) string {
	s = strings.Join(strings.Fields(s), " ")
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n-1]) + "…"
}

func unixTime(sec int64) time.Time {
	if sec <= 0 {
		return time.Time{}
	}
	return time.Unix(sec, 0)
}

func max64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}
