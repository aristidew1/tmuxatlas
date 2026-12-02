package peer

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"runtime"
	"strconv"
	"strings"
)

func findSwitchSource(panePID int, profiles []switchProfile) (switchSource, error) {
	if runtime.GOOS != "linux" {
		return switchSource{}, switchUnavailable("La reprise des conversations est disponible sur les hôtes Linux.")
	}
	pane := filepath.Join("/proc", strconv.Itoa(panePID))
	terminal := processTerminal(pane)
	if len(terminal) != 6 || terminal[4] == "0" || terminal[5] == "-1" {
		return switchSource{}, switchUnavailable("Aucun CLI au premier plan dans ce panneau.")
	}
	entries, _ := os.ReadDir("/proc")
	var source switchSource
	for _, entry := range entries {
		if !entry.IsDir() || !numericName(entry.Name()) {
			continue
		}
		process := filepath.Join("/proc", entry.Name())
		fields := processTerminal(process)
		if len(fields) != 6 || fields[2] != terminal[5] || fields[3] != terminal[3] || fields[4] != terminal[4] {
			continue
		}
		candidate := processConversation(process, profiles)
		if candidate.id == "" {
			continue
		}
		if source.id != "" && source.history != candidate.history {
			return switchSource{}, switchUnavailable("Plusieurs conversations sont ouvertes dans ce panneau.")
		}
		source = candidate
	}
	if source.id == "" {
		return switchSource{}, switchUnavailable("Ouvrez une conversation Claude Code, Codex ou Antigravity avec un historique enregistré dans ce panneau.")
	}
	return source, nil
}

func numericName(name string) bool {
	return name != "" && strings.Trim(name, "0123456789") == ""
}

func processTerminal(proc string) []string {
	// stat's process name can contain spaces and parentheses. After the last
	// parenthesis come state, parent PID, process group, session, tty and tty pgid.
	raw, err := os.ReadFile(filepath.Join(proc, "stat"))
	if end := bytes.LastIndexByte(raw, ')'); err == nil && end >= 0 {
		fields := strings.Fields(string(raw[end+1:]))
		if len(fields) >= 6 {
			return fields[:6]
		}
	}
	return nil
}

func processConversation(proc string, profiles []switchProfile) switchSource {
	raw, err := os.ReadFile(filepath.Join(proc, "cmdline"))
	if err != nil || len(raw) == 0 {
		return switchSource{}
	}
	name := filepath.Base(strings.SplitN(string(raw), "\x00", 2)[0])
	var provider, variable, defaultConfig string
	switch name {
	case "claude":
		provider, variable, defaultConfig = "claude", "CLAUDE_CONFIG_DIR", ".claude"
	case "codex", "codex-x86_64-unknown-linux-musl", "codex-aarch64-unknown-linux-musl":
		provider, variable, defaultConfig = "codex", "CODEX_HOME", ".codex"
	case "agy":
		provider = "agy"
	default:
		// A native Claude symlink can set argv[0] to the version number.
		exe, _ := os.Readlink(filepath.Join(proc, "exe"))
		if !strings.Contains(exe, "/claude/versions/") {
			return switchSource{}
		}
		provider, variable, defaultConfig = "claude", "CLAUDE_CONFIG_DIR", ".claude"
	}
	env, err := os.ReadFile(filepath.Join(proc, "environ"))
	cwd, cwdErr := os.Readlink(filepath.Join(proc, "cwd"))
	if err != nil || cwdErr != nil || !filepath.IsAbs(cwd) {
		return switchSource{}
	}
	if provider == "agy" {
		return agySwitchSource(proc, processEnvValue(env, "HOME"), cwd, profiles)
	}
	config := processEnvValue(env, variable)
	if config == "" {
		home := processEnvValue(env, "HOME")
		if !filepath.IsAbs(home) {
			return switchSource{}
		}
		config = filepath.Join(home, defaultConfig)
	} else if !filepath.IsAbs(config) {
		config = filepath.Join(cwd, config)
	}
	config, err = filepath.EvalSymlinks(config)
	if err != nil {
		return switchSource{}
	}
	source := switchSource{provider: provider, config: config, cwd: cwd}
	if provider == "claude" {
		return claudeSwitchSource(source, filepath.Base(proc))
	}
	return codexSwitchSource(source, proc)
}

func processEnvValue(env []byte, key string) string {
	for _, entry := range bytes.Split(env, []byte{0}) {
		if value, ok := bytes.CutPrefix(entry, []byte(key+"=")); ok {
			return string(value)
		}
	}
	return ""
}

func claudeSwitchSource(source switchSource, pid string) switchSource {
	var marker struct {
		ID  string `json:"sessionId"`
		Cwd string `json:"cwd"`
	}
	if !readConversationJSON(filepath.Join(source.config, "sessions", pid+".json"), &marker) ||
		!conversationIDPattern.MatchString(marker.ID) || !filepath.IsAbs(marker.Cwd) {
		return switchSource{}
	}
	// Claude writes the session JSONL one level below projects. Match the PID's
	// ID and refuse an ambiguous match instead of picking the latest file.
	projects := filepath.Join(source.config, "projects")
	entries, _ := os.ReadDir(projects)
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		path := filepath.Join(projects, entry.Name(), marker.ID+".jsonl")
		if info, err := os.Lstat(path); err == nil && info.Mode().IsRegular() {
			if source.history != "" {
				return switchSource{}
			}
			source.history = path
		}
	}
	if source.history == "" {
		return switchSource{}
	}
	source.id, source.cwd = marker.ID, marker.Cwd
	return source
}

func codexSwitchSource(source switchSource, proc string) switchSource {
	dir := filepath.Join(proc, "fd")
	fds, _ := os.ReadDir(dir)
	for _, fd := range fds {
		path, err := os.Readlink(filepath.Join(dir, fd.Name()))
		base := filepath.Base(path)
		if err != nil || !strings.HasPrefix(base, "rollout-") || !strings.HasSuffix(base, ".jsonl") || path == source.history {
			continue
		}
		relative, err := filepath.Rel(filepath.Join(source.config, "sessions"), path)
		if err != nil || !filepath.IsLocal(relative) {
			continue
		}
		var record struct {
			Type string `json:"type"`
			Meta struct {
				ID     string          `json:"id"`
				Source json.RawMessage `json:"source"`
			} `json:"payload"`
		}
		// Subagent rollouts can be open in the same process.
		if !readConversationJSON(path, &record) || record.Type != "session_meta" ||
			!conversationIDPattern.MatchString(record.Meta.ID) || !bytes.Equal(record.Meta.Source, []byte(`"cli"`)) {
			continue
		}
		if source.history != "" {
			return switchSource{}
		}
		source.history, source.id = path, record.Meta.ID
	}
	return source
}

func writeSwitchTranscript(provider string, history io.Reader, output io.Writer) error {
	return writeSwitchHandoff(context.Background(), switchSource{provider: provider}, history, output)
}

func writeSwitchHandoff(ctx context.Context, source switchSource, history io.Reader, output io.Writer) error {
	scanner := bufio.NewScanner(history)
	scanner.Buffer(make([]byte, 64<<10), 32<<20)
	var events []handoffEvent
	meta := handoffMeta{
		Provider:       source.provider,
		ConversationID: source.id,
		Cwd:            source.cwd,
	}
	seenFiles := map[string]bool{}
	for scanner.Scan() {
		events = append(events, extractHandoffEvents(source.provider, scanner.Bytes(), seenFiles, &meta)...)
	}
	if err := scanner.Err(); err != nil {
		return err
	}
	rendered, err := renderSwitchHandoff(ctx, source, events, meta)
	if err != nil {
		return err
	}
	_, err = io.WriteString(output, rendered)
	return err
}

func extractHandoffEvents(provider string, line []byte, seenFiles map[string]bool, meta *handoffMeta) []handoffEvent {
	if provider == "agy" {
		return agyHandoffEvents(line, seenFiles, &meta.TouchedFiles, &meta.Model)
	}
	if provider == "claude" {
		return claudeHandoffEvents(line, seenFiles, meta)
	}
	return codexHandoffEvents(line, seenFiles, meta)
}

func claudeHandoffEvents(line []byte, seenFiles map[string]bool, meta *handoffMeta) []handoffEvent {
	var record struct {
		Type        string          `json:"type"`
		Summary     string          `json:"summary"`
		Cwd         string          `json:"cwd"`
		IsMeta      bool            `json:"isMeta"`
		IsSidechain bool            `json:"isSidechain"`
		Message     json.RawMessage `json:"message"`
	}
	if json.Unmarshal(line, &record) != nil {
		return nil
	}
	if meta.Cwd == "" && record.Cwd != "" {
		meta.Cwd = record.Cwd
	}
	if record.Type == "summary" && strings.TrimSpace(record.Summary) != "" {
		return []handoffEvent{{Kind: handoffSummary, Text: strings.TrimSpace(record.Summary)}}
	}
	if record.IsMeta || record.IsSidechain || (record.Type != "user" && record.Type != "assistant") {
		return nil
	}
	var body struct {
		Role    string          `json:"role"`
		Model   string          `json:"model"`
		Content json.RawMessage `json:"content"`
	}
	if json.Unmarshal(record.Message, &body) != nil || (body.Role != "user" && body.Role != "assistant") {
		return nil
	}
	if body.Model != "" {
		meta.Model = body.Model
	}
	var single string
	if json.Unmarshal(body.Content, &single) == nil {
		if strings.TrimSpace(single) == "" {
			return nil
		}
		return []handoffEvent{{Kind: handoffEventKind(body.Role), Text: single}}
	}
	var blocks []struct {
		Type      string          `json:"type"`
		Text      string          `json:"text"`
		Thinking  string          `json:"thinking"`
		ID        string          `json:"id"`
		Name      string          `json:"name"`
		Input     json.RawMessage `json:"input"`
		ToolUseID string          `json:"tool_use_id"`
		IsError   bool            `json:"is_error"`
		Content   json.RawMessage `json:"content"`
	}
	if json.Unmarshal(body.Content, &blocks) != nil {
		return nil
	}
	var result []handoffEvent
	for _, block := range blocks {
		switch block.Type {
		case "text", "input_text", "output_text":
			if strings.TrimSpace(block.Text) != "" {
				result = append(result, handoffEvent{Kind: handoffEventKind(body.Role), Text: block.Text})
			}
		case "thinking":
			if strings.TrimSpace(block.Thinking) != "" {
				result = append(result, handoffEvent{Kind: handoffThinking, Text: block.Thinking})
			}
		case "tool_use":
			addTouchedFilesFromJSON(block.Input, seenFiles, &meta.TouchedFiles)
			result = append(result, handoffEvent{
				Kind:     handoffToolCall,
				ToolName: block.Name,
				ToolID:   block.ID,
				Text:     compactJSON(block.Input),
			})
		case "tool_result":
			text := extractTextPayload(block.Content)
			if strings.TrimSpace(text) != "" || block.IsError {
				result = append(result, handoffEvent{
					Kind:    handoffToolResult,
					ToolID:  block.ToolUseID,
					IsError: block.IsError,
					Text:    text,
				})
			}
		}
	}
	return result
}

func codexHandoffEvents(line []byte, seenFiles map[string]bool, meta *handoffMeta) []handoffEvent {
	var record struct {
		Type    string          `json:"type"`
		Payload json.RawMessage `json:"payload"`
	}
	if json.Unmarshal(line, &record) != nil {
		return nil
	}
	switch record.Type {
	case "session_meta", "turn_context":
		var info struct {
			Cwd   string `json:"cwd"`
			Model string `json:"model"`
		}
		if json.Unmarshal(record.Payload, &info) == nil {
			if meta.Cwd == "" && info.Cwd != "" {
				meta.Cwd = info.Cwd
			}
			if info.Model != "" {
				meta.Model = info.Model
			}
		}
		return nil
	case "response_item":
	default:
		return nil
	}

	var payload struct {
		Type      string          `json:"type"`
		Role      string          `json:"role"`
		Content   json.RawMessage `json:"content"`
		Name      string          `json:"name"`
		CallID    string          `json:"call_id"`
		Input     string          `json:"input"`
		Arguments string          `json:"arguments"`
		Output    json.RawMessage `json:"output"`
		Summary   []struct {
			Type string `json:"type"`
			Text string `json:"text"`
		} `json:"summary"`
		Action struct {
			Command          []string `json:"command"`
			WorkingDirectory string   `json:"working_directory"`
		} `json:"action"`
	}
	if json.Unmarshal(record.Payload, &payload) != nil {
		return nil
	}
	switch payload.Type {
	case "message":
		if payload.Role != "user" && payload.Role != "assistant" {
			return nil
		}
		return codexMessageEvents(payload.Role, payload.Content)
	case "reasoning":
		var parts []string
		for _, item := range payload.Summary {
			if t := strings.TrimSpace(item.Text); t != "" {
				parts = append(parts, t)
			}
		}
		if len(parts) == 0 {
			return nil
		}
		return []handoffEvent{{Kind: handoffThinking, Text: strings.Join(parts, "\n")}}
	case "custom_tool_call":
		addTouchedFilesFromString(payload.Input, seenFiles, &meta.TouchedFiles)
		return []handoffEvent{{Kind: handoffToolCall, ToolName: payload.Name, ToolID: payload.CallID, Text: payload.Input}}
	case "function_call":
		addTouchedFilesFromString(payload.Arguments, seenFiles, &meta.TouchedFiles)
		return []handoffEvent{{Kind: handoffToolCall, ToolName: payload.Name, ToolID: payload.CallID, Text: payload.Arguments}}
	case "local_shell_call":
		cmdText := strings.Join(payload.Action.Command, " ")
		if payload.Action.WorkingDirectory != "" && cmdText != "" {
			cmdText = payload.Action.WorkingDirectory + "$ " + cmdText
		}
		if cmdText == "" {
			return nil
		}
		return []handoffEvent{{Kind: handoffToolCall, ToolName: "shell", ToolID: payload.CallID, Text: cmdText}}
	case "custom_tool_call_output", "function_call_output":
		text := extractTextPayload(payload.Output)
		if strings.TrimSpace(text) == "" {
			return nil
		}
		return []handoffEvent{{
			Kind:    handoffToolResult,
			ToolID:  payload.CallID,
			IsError: hasNonZeroExitCode(text),
			Text:    text,
		}}
	default:
		return nil
	}
}

func codexMessageEvents(role string, content json.RawMessage) []handoffEvent {
	var single string
	if json.Unmarshal(content, &single) == nil {
		if shouldSkipCodexMessage(role, single) {
			return nil
		}
		return []handoffEvent{{Kind: handoffEventKind(role), Text: single}}
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(content, &blocks) != nil {
		return nil
	}
	var result []handoffEvent
	for _, block := range blocks {
		if (block.Type == "text" || block.Type == "input_text" || block.Type == "output_text") &&
			!shouldSkipCodexMessage(role, block.Text) {
			result = append(result, handoffEvent{Kind: handoffEventKind(role), Text: block.Text})
		}
	}
	return result
}

func shouldSkipCodexMessage(role, text string) bool {
	trimmed := strings.TrimSpace(text)
	if trimmed == "" {
		return true
	}
	return role == "user" && strings.HasPrefix(trimmed, "<environment_context>") && strings.HasSuffix(trimmed, "</environment_context>")
}

func extractTextPayload(raw json.RawMessage) string {
	var single string
	if json.Unmarshal(raw, &single) == nil {
		return single
	}
	var blocks []struct {
		Type string `json:"type"`
		Text string `json:"text"`
	}
	if json.Unmarshal(raw, &blocks) == nil {
		var parts []string
		for _, block := range blocks {
			if strings.TrimSpace(block.Text) != "" {
				parts = append(parts, block.Text)
			}
		}
		return strings.Join(parts, "\n")
	}
	return compactJSON(raw)
}
