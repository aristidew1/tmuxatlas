package peer

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

const (
	maxHandoffBytes       = 180 * 1024
	handoffRecentWindow   = 25
	handoffRecentThinking = 10
	maxTouchedFiles       = 40
	maxGitStatusLines     = 40
	maxArtifactFiles      = 5
	maxArtifactFileBytes  = 4 * 1024
	maxArtifactTotalBytes = 16 * 1024
	maxPrimaryTextRunes   = 24000
)

type handoffEventKind string

const (
	handoffUser       handoffEventKind = "user"
	handoffAssistant  handoffEventKind = "assistant"
	handoffThinking   handoffEventKind = "thinking"
	handoffToolCall   handoffEventKind = "tool_call"
	handoffToolResult handoffEventKind = "tool_result"
	handoffSummary    handoffEventKind = "summary"
)

type handoffEvent struct {
	Kind     handoffEventKind
	ToolName string
	ToolID   string
	IsError  bool
	Text     string
}

type handoffArtifact struct {
	Name    string
	Content string
}

type handoffMeta struct {
	Provider       string
	ConversationID string
	Cwd            string
	Model          string
	GitStatus      string
	TouchedFiles   []string
	Artifacts      []handoffArtifact
}

type handoffBudget struct {
	recentToolCall   int
	recentToolResult int
	recentThinking   int
	olderToolCall    int
	olderToolResult  int
	olderThinking    int
	dropOldThinking  bool
	dropAllThinking  bool
	compactOldResult bool
	compactAllResult bool
	compactOldCall   bool
}

var exitCodePattern = regexp.MustCompile(`(?i)(?:Command exited with code|"exit_code"\s*:\s*)(-?\d+)`)

func providerDisplayName(provider string) string {
	switch provider {
	case "claude":
		return "Claude Code"
	case "codex":
		return "Codex"
	case "agy":
		return "Antigravity (AGY)"
	default:
		return provider
	}
}

func renderSwitchHandoff(ctx context.Context, source switchSource, events []handoffEvent, meta handoffMeta) (string, error) {
	if len(events) == 0 {
		return "", fs.ErrNotExist
	}
	if meta.Provider == "" {
		meta.Provider = source.provider
	}
	if meta.ConversationID == "" {
		meta.ConversationID = source.id
	}
	if meta.Cwd == "" {
		meta.Cwd = source.cwd
	}
	if meta.GitStatus == "" && meta.Cwd != "" {
		meta.GitStatus = collectGitStatus(ctx, meta.Cwd)
	}
	if len(meta.Artifacts) == 0 && source.provider == "agy" && source.config != "" && source.id != "" {
		meta.Artifacts = collectAgyArtifacts(source.config, source.id)
	}

	budgets := []handoffBudget{
		{
			recentToolCall: 2400, recentToolResult: 3000, recentThinking: 1000,
			olderToolCall: 1000, olderToolResult: 1200, olderThinking: 400,
		},
		{
			recentToolCall: 2400, recentToolResult: 3000, recentThinking: 1000,
			olderToolCall: 400, olderToolResult: 400, dropOldThinking: true,
		},
		{
			recentToolCall: 2400, recentToolResult: 3000, recentThinking: 800,
			olderToolCall: 240, olderToolResult: 400, dropOldThinking: true, compactOldResult: true,
		},
		{
			recentToolCall: 600, recentToolResult: 600,
			olderToolCall: 160, olderToolResult: 160, dropAllThinking: true, compactOldResult: true, compactOldCall: true,
		},
		{
			recentToolCall: 200, recentToolResult: 200,
			olderToolCall: 120, olderToolResult: 120, dropAllThinking: true, compactOldResult: true, compactAllResult: true, compactOldCall: true,
		},
	}

	var rendered string
	for _, budget := range budgets {
		rendered = formatHandoffMarkdown(events, meta, budget)
		if len(rendered) <= maxHandoffBytes {
			return rendered, nil
		}
	}
	return rendered, nil
}

func formatHandoffMarkdown(events []handoffEvent, meta handoffMeta, budget handoffBudget) string {
	var b strings.Builder
	b.WriteString("# Reprise de conversation (Switch TmuxAtlas)\n\n")
	b.WriteString("## Contexte de session\n")
	if meta.Provider != "" {
		fmt.Fprintf(&b, "- **CLI source** : %s\n", providerDisplayName(meta.Provider))
	}
	if meta.ConversationID != "" {
		fmt.Fprintf(&b, "- **ID conversation source** : `%s`\n", meta.ConversationID)
	}
	if meta.Cwd != "" {
		fmt.Fprintf(&b, "- **Dossier de travail (`cwd`)** : `%s`\n", meta.Cwd)
	}
	if meta.Model != "" {
		fmt.Fprintf(&b, "- **Modèle source** : `%s`\n", meta.Model)
	}
	if meta.GitStatus != "" {
		b.WriteString("\n### État Git actuel\n")
		writeFencedBlock(&b, "text", meta.GitStatus)
	}
	if len(meta.TouchedFiles) > 0 {
		b.WriteString("\n### Fichiers référencés par les outils\n")
		for _, path := range meta.TouchedFiles {
			fmt.Fprintf(&b, "- `%s`\n", path)
		}
	}

	if len(meta.Artifacts) > 0 {
		b.WriteString("\n## Artefacts de session\n")
		for _, art := range meta.Artifacts {
			fmt.Fprintf(&b, "\n### `%s`\n", art.Name)
			writeFencedBlock(&b, "markdown", art.Content)
		}
	}

	b.WriteString("\n## Historique de la conversation\n")
	total := len(events)
	recentStart := max(0, total-handoffRecentWindow)
	thinkingStart := max(0, total-handoffRecentThinking)

	for i, ev := range events {
		inRecent := i >= recentStart
		inThinkingRecent := i >= thinkingStart
		switch ev.Kind {
		case handoffSummary:
			b.WriteString("\n### [Résumé de contexte antérieur]\n")
			b.WriteString(truncateMiddle(strings.TrimSpace(ev.Text), maxPrimaryTextRunes))
			b.WriteByte('\n')
		case handoffUser:
			b.WriteString("\n### Utilisateur\n")
			b.WriteString(truncateMiddle(strings.TrimSpace(ev.Text), maxPrimaryTextRunes))
			b.WriteByte('\n')
		case handoffAssistant:
			b.WriteString("\n### Assistant\n")
			b.WriteString(truncateMiddle(strings.TrimSpace(ev.Text), maxPrimaryTextRunes))
			b.WriteByte('\n')
		case handoffThinking:
			if budget.dropAllThinking || (budget.dropOldThinking && !inThinkingRecent) {
				continue
			}
			limit := budget.olderThinking
			if inRecent {
				limit = budget.recentThinking
			}
			text := truncateMiddle(strings.TrimSpace(ev.Text), limit)
			if text == "" {
				continue
			}
			b.WriteString("\n#### Raisonnement\n")
			writeFencedBlock(&b, "text", text)
		case handoffToolCall:
			name := ev.ToolName
			if name == "" {
				name = "outil"
			}
			if !inRecent && budget.compactOldCall {
				fmt.Fprintf(&b, "\n- **Appel outil** `%s` : %s\n", name, oneLinePreview(ev.Text, budget.olderToolCall))
				continue
			}
			limit := budget.olderToolCall
			if inRecent {
				limit = budget.recentToolCall
			}
			text := truncateMiddle(strings.TrimSpace(ev.Text), limit)
			fmt.Fprintf(&b, "\n#### Appel outil : `%s`\n", name)
			if text != "" {
				writeFencedBlock(&b, "", text)
			}
		case handoffToolResult:
			status := "Résultat outil"
			if ev.IsError {
				status = "Résultat outil (erreur)"
			}
			if (budget.compactAllResult || (!inRecent && budget.compactOldResult)) && (!ev.IsError || budget.compactAllResult) {
				n := utf8.RuneCountInString(ev.Text)
				fmt.Fprintf(&b, "\n- **%s** : [Omis pour respecter la limite de taille — %d caractères : %s]\n", status, n, oneLinePreview(ev.Text, 120))
				continue
			}
			limit := budget.olderToolResult
			if inRecent {
				limit = budget.recentToolResult
			}
			text := truncateMiddle(strings.TrimSpace(ev.Text), limit)
			if text == "" {
				continue
			}
			fmt.Fprintf(&b, "\n#### %s\n", status)
			writeFencedBlock(&b, "text", text)
		}
	}
	return b.String()
}

func writeFencedBlock(b *strings.Builder, lang, content string) {
	fence := fenceFor(content)
	b.WriteString(fence)
	b.WriteString(lang)
	b.WriteByte('\n')
	b.WriteString(content)
	if !strings.HasSuffix(content, "\n") {
		b.WriteByte('\n')
	}
	b.WriteString(fence)
	b.WriteByte('\n')
}

func fenceFor(content string) string {
	maxRun := 2
	run := 0
	for i := 0; i < len(content); i++ {
		if content[i] == '`' {
			run++
			if run > maxRun {
				maxRun = run
			}
		} else {
			run = 0
		}
	}
	return strings.Repeat("`", maxRun+1)
}

func truncateMiddle(s string, maxRunes int) string {
	if maxRunes <= 0 {
		return ""
	}
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	omitted := len(runes) - maxRunes
	marker := fmt.Sprintf("\n[... %d caractères omis ...]\n", omitted)
	markerLen := utf8.RuneCountInString(marker)
	if maxRunes <= markerLen+16 {
		return string(runes[:maxRunes])
	}
	keep := maxRunes - markerLen
	head := (keep * 65) / 100
	tail := keep - head
	return string(runes[:head]) + marker + string(runes[len(runes)-tail:])
}

func oneLinePreview(s string, maxRunes int) string {
	s = strings.Join(strings.Fields(s), " ")
	runes := []rune(s)
	if len(runes) <= maxRunes {
		return s
	}
	if maxRunes <= 1 {
		return "…"
	}
	return string(runes[:maxRunes-1]) + "…"
}

func collectGitStatus(ctx context.Context, cwd string) string {
	if cwd == "" {
		return ""
	}
	gitCtx, cancel := context.WithTimeout(ctx, 1500*time.Millisecond)
	defer cancel()
	cmd := exec.CommandContext(gitCtx, "git", "-C", cwd, "status", "--short", "--branch")
	var out bytes.Buffer
	cmd.Stdout = &out
	if cmd.Run() != nil {
		return ""
	}
	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) == 0 || (len(lines) == 1 && lines[0] == "") {
		return ""
	}
	if len(lines) > maxGitStatusLines {
		extra := len(lines) - maxGitStatusLines
		lines = append(lines[:maxGitStatusLines], fmt.Sprintf("... (+%d lignes)", extra))
	}
	return strings.Join(lines, "\n")
}

func collectAgyArtifacts(config, id string) []handoffArtifact {
	brainDir := filepath.Join(config, "brain", id)
	entries, err := os.ReadDir(brainDir)
	if err != nil {
		return nil
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		name := entry.Name()
		if strings.HasPrefix(name, ".") || !strings.HasSuffix(strings.ToLower(name), ".md") {
			continue
		}
		if entry.Type()&os.ModeSymlink != 0 || entry.IsDir() {
			continue
		}
		names = append(names, name)
	}
	sort.Strings(names)
	var artifacts []handoffArtifact
	totalBytes := 0
	for _, name := range names {
		if len(artifacts) >= maxArtifactFiles || totalBytes >= maxArtifactTotalBytes {
			break
		}
		info, err := os.Lstat(filepath.Join(brainDir, name))
		if err != nil || !info.Mode().IsRegular() || info.Size() == 0 {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(brainDir, name))
		if err != nil {
			continue
		}
		remaining := maxArtifactTotalBytes - totalBytes
		limit := min(maxArtifactFileBytes, remaining)
		content := strings.TrimSpace(string(raw))
		if len(content) > limit {
			content = truncateMiddle(content, limit)
		}
		if content == "" {
			continue
		}
		totalBytes += len(content)
		artifacts = append(artifacts, handoffArtifact{Name: name, Content: content})
	}
	return artifacts
}

func addTouchedFilesFromJSON(raw json.RawMessage, seen map[string]bool, out *[]string) {
	if len(raw) == 0 || len(*out) >= maxTouchedFiles {
		return
	}
	var m map[string]any
	if json.Unmarshal(raw, &m) == nil {
		addTouchedFilesFromMap(m, seen, out)
		return
	}
	var s string
	if json.Unmarshal(raw, &s) == nil {
		addTouchedFilesFromString(s, seen, out)
	}
}

func addTouchedFilesFromString(s string, seen map[string]bool, out *[]string) {
	if s == "" || len(*out) >= maxTouchedFiles {
		return
	}
	var m map[string]any
	if json.Unmarshal([]byte(s), &m) == nil {
		addTouchedFilesFromMap(m, seen, out)
	}
}

func addTouchedFilesFromMap(m map[string]any, seen map[string]bool, out *[]string) {
	for _, key := range []string{"file_path", "path", "Path", "TargetFile", "AbsolutePath", "notebook_path", "file"} {
		if len(*out) >= maxTouchedFiles {
			return
		}
		if v, ok := m[key].(string); ok && v != "" && !seen[v] {
			seen[v] = true
			*out = append(*out, v)
		}
	}
}

func compactJSON(raw json.RawMessage) string {
	trimmed := bytes.TrimSpace(raw)
	if len(trimmed) == 0 || bytes.Equal(trimmed, []byte("null")) {
		return ""
	}
	var buf bytes.Buffer
	if json.Compact(&buf, trimmed) == nil {
		return buf.String()
	}
	return string(trimmed)
}

func hasNonZeroExitCode(text string) bool {
	matches := exitCodePattern.FindAllStringSubmatch(text, -1)
	for _, match := range matches {
		if len(match) == 2 {
			if code, err := strconv.Atoi(match[1]); err == nil && code != 0 {
				return true
			}
		}
	}
	return false
}
