package agent

import (
	"fmt"
	"os"
	"strings"
)

// maxPromptBytes keeps prompts well under the kernel's limit for one argument.
const maxPromptBytes = 96 * 1024

// claudeEditTools are removed from read-only Claude actions.
var claudeEditTools = []string{"Edit", "MultiEdit", "Write", "NotebookEdit"}

// Args builds the command line. schemaPath is the JSON Schema file Codex needs
// (Claude and Antigravity take the schema inline).
func Args(req Request, schemaPath string) ([]string, error) {
	if !ValidCLI(req.CLI) {
		return nil, fmt.Errorf("CLI inconnu : %q", req.CLI)
	}
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, fmt.Errorf("prompt vide")
	}
	if len(req.Prompt) > maxPromptBytes {
		return nil, fmt.Errorf("prompt trop long (%d octets)", len(req.Prompt))
	}
	effort := normalizeEffort(req.Effort)
	switch req.CLI {
	case Claude:
		args := []string{"-p", req.Prompt, "--output-format", "stream-json", "--verbose"}
		if req.Resume != "" {
			args = append(args, "--resume", req.Resume)
		}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		if effort != "" {
			if effort == "ultra" {
				effort = "max"
			}
			args = append(args, "--effort", effort)
		}
		if req.MaxTurns > 0 {
			args = append(args, "--max-turns", fmt.Sprint(req.MaxTurns))
		}
		if len(req.Schema) > 0 {
			args = append(args, "--json-schema", string(req.Schema))
		}
		// No MCP server of the account (planner, notes, browser…): a loop agent works
		// on the repository only, without asking, on code that may hold instructions;
		// their tools also cost about 4,000 tokens per new session.
		args = append(args, "--permission-mode", "bypassPermissions", "--strict-mcp-config")
		if req.ReadOnly {
			args = append(args, "--disallowedTools", strings.Join(claudeEditTools, " "))
		}
		return args, nil
	case Codex:
		args := []string{"exec"}
		if req.Resume != "" {
			args = append(args, "resume")
		}
		args = append(args, "--json", "--skip-git-repo-check")
		if req.Model != "" {
			args = append(args, "-m", req.Model)
		}
		if effort != "" {
			args = append(args, "-c", "model_reasoning_effort="+effort)
		}
		if schemaPath != "" {
			args = append(args, "--output-schema", schemaPath)
		}
		if req.ReadOnly {
			args = append(args, "-c", `sandbox_mode="read-only"`, "-c", `approval_policy="never"`)
		} else {
			args = append(args, "--dangerously-bypass-approvals-and-sandbox")
		}
		if req.Resume != "" {
			args = append(args, req.Resume)
		}
		return append(args, req.Prompt), nil
	default: // Agy
		args := []string{"-p", req.Prompt, "--output-format", "stream-json"}
		if req.Resume != "" {
			args = append(args, "--conversation", req.Resume)
		}
		if req.Model != "" {
			args = append(args, "--model", req.Model)
		}
		if len(req.Schema) > 0 {
			args = append(args, "--json-schema", string(req.Schema))
		}
		if req.ReadOnly {
			// Plan mode reads files and refuses edits (checked on agy 1.5.18).
			args = append(args, "--mode", "plan")
		}
		return append(args, "--dangerously-skip-permissions"), nil
	}
}

// ValidEffort reports whether e is a supported reasoning effort level.
func ValidEffort(e string) bool { return normalizeEffort(e) != "" }

func normalizeEffort(e string) string {
	switch strings.ToLower(strings.TrimSpace(e)) {
	case "low", "medium", "high", "xhigh", "max", "ultra":
		return strings.ToLower(strings.TrimSpace(e))
	}
	return ""
}

// Environment returns the environment of a headless action: no tmux variables (the CLI
// must not attach to the server's session), and AI_PERSON for the account shims.
func Environment(req Request) []string {
	base := req.Env
	if base == nil {
		base = os.Environ()
	}
	env := make([]string, 0, len(base)+2)
	for _, entry := range base {
		if strings.HasPrefix(entry, "TMUX=") || strings.HasPrefix(entry, "TMUX_PANE=") || strings.HasPrefix(entry, "AI_PERSON=") {
			continue
		}
		env = append(env, entry)
	}
	if req.Person != "" {
		env = append(env, "AI_PERSON="+req.Person)
	}
	// Claude refuses to skip permissions as root outside a declared sandbox.
	if req.CLI == Claude && os.Geteuid() == 0 {
		env = append(env, "IS_SANDBOX=1")
	}
	return env
}
