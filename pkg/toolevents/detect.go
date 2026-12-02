package toolevents

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	maxDetectDepth = 6
	maxDetectPIDs  = 64
)

// agentPattern defines how to identify an agent from process cmdline args or executable.
type agentPattern struct {
	tool  Tool
	match func(pid int, args []string) bool
}

// agentPatterns lists known agent signatures to look for in the process tree.
var agentPatterns = []agentPattern{
	{
		tool: ToolClaude,
		match: func(pid int, args []string) bool {
			if matchBinaryName(args, "claude") {
				return true
			}
			exe, err := os.Readlink(fmt.Sprintf("/proc/%d/exe", pid))
			return err == nil && strings.Contains(exe, "/claude/versions/")
		},
	},
	{
		tool: ToolCopilot,
		match: func(_ int, args []string) bool {
			// Copilot CLI runs as node — check if any arg contains "copilot"
			if matchBinaryName(args, "copilot") {
				return true
			}
			return matchNodeScript(args, "copilot")
		},
	},
	{
		tool: ToolCodex,
		match: func(_ int, args []string) bool {
			if matchBinaryName(args, "codex") ||
				matchBinaryName(args, "codex-x86_64-unknown-linux-musl") ||
				matchBinaryName(args, "codex-aarch64-unknown-linux-musl") {
				return true
			}
			return matchNodeScript(args, "codex")
		},
	},
	{
		tool: ToolOpenCode,
		match: func(_ int, args []string) bool {
			return matchBinaryName(args, "opencode")
		},
	},
	{
		// Often started by a launcher, such as sh -> python3 -> agy_accounts.py -> agy.
		tool: ToolAgy,
		match: func(_ int, args []string) bool {
			return matchBinaryName(args, "agy")
		},
	},
}

// PaneAgent names the agent running in a pane, from its foreground command or
// its process tree: a launcher or switch wrapper can hide the agent behind a
// shell or Python process. It returns "" when no agent is running.
func PaneAgent(currentCommand string, pid int) Tool {
	switch tool := Tool(currentCommand); tool {
	case ToolClaude, ToolCodex, ToolCopilot, ToolOpenCode, ToolAgy:
		return tool
	}
	if pid <= 0 {
		return ""
	}
	tool, _ := DetectAgentInProcessTree(pid)
	return tool
}

// matchBinaryName checks if the first arg (the binary) has the given base name.
func matchBinaryName(args []string, name string) bool {
	if len(args) == 0 {
		return false
	}
	base := filepath.Base(args[0])
	return base == name
}

// matchNodeScript checks if this is a node process running a script whose
// path contains the given name. Handles patterns like:
//
//	node /usr/lib/node_modules/@openai/codex/bin/codex.js
//	node /home/user/.npm/bin/copilot
func matchNodeScript(args []string, name string) bool {
	if len(args) < 2 {
		return false
	}
	base := filepath.Base(args[0])
	if base != "node" && base != "nodejs" {
		return false
	}
	// Check remaining args for the tool name in the path or filename
	for _, arg := range args[1:] {
		if strings.HasPrefix(arg, "-") {
			continue
		}
		if strings.Contains(strings.ToLower(arg), name) {
			return true
		}
	}
	return false
}

// DetectAgentInProcessTree walks the process tree rooted at pid (bounded BFS)
// and returns the first recognized active agent tool found. Stopped or zombie
// processes (e.g. Ctrl+Z suspended jobs) are skipped.
func DetectAgentInProcessTree(pid int) (Tool, bool) {
	if pid <= 0 {
		return "", false
	}
	type node struct {
		pid   int
		depth int
	}
	seen := map[int]bool{pid: true}
	queue := make([]node, 0, 16)
	for _, cpid := range getChildPIDs(pid) {
		if !seen[cpid] {
			seen[cpid] = true
			queue = append(queue, node{pid: cpid, depth: 1})
		}
	}
	visited := 0
	for len(queue) > 0 && visited < maxDetectPIDs {
		cur := queue[0]
		queue = queue[1:]
		visited++
		if isStoppedOrZombie(cur.pid) {
			continue
		}
		if args := readCmdline(cur.pid); len(args) > 0 {
			for _, pat := range agentPatterns {
				if pat.match(cur.pid, args) {
					return pat.tool, true
				}
			}
		}
		if cur.depth >= maxDetectDepth {
			continue
		}
		for _, cpid := range getChildPIDs(cur.pid) {
			if !seen[cpid] {
				seen[cpid] = true
				queue = append(queue, node{pid: cpid, depth: cur.depth + 1})
			}
		}
	}
	return "", false
}

func isStoppedOrZombie(pid int) bool {
	raw, err := os.ReadFile(fmt.Sprintf("/proc/%d/stat", pid))
	if err != nil {
		return false
	}
	end := bytes.LastIndexByte(raw, ')')
	if end < 0 {
		return false
	}
	fields := strings.Fields(string(raw[end+1:]))
	if len(fields) == 0 {
		return false
	}
	switch fields[0] {
	case "T", "t", "Z":
		return true
	default:
		return false
	}
}

// getChildPIDs returns the PIDs of all direct children of the given PID across all its threads.
// Uses /proc on Linux.
func getChildPIDs(pid int) []int {
	taskRoot := fmt.Sprintf("/proc/%d/task", pid)
	threads, err := os.ReadDir(taskRoot)
	if err != nil {
		return getChildPIDsFallback(pid)
	}
	seen := make(map[int]bool)
	var children []int
	readAny := false
	for _, entry := range threads {
		data, err := os.ReadFile(filepath.Join(taskRoot, entry.Name(), "children"))
		if err != nil {
			continue
		}
		readAny = true
		for _, cpid := range parsePIDList(string(data)) {
			if !seen[cpid] {
				seen[cpid] = true
				children = append(children, cpid)
			}
		}
	}
	if !readAny {
		return getChildPIDsFallback(pid)
	}
	return children
}

// getChildPIDsFallback scans /proc/*/status for processes with matching PPid.
// Works on Linux when /proc/<pid>/task/<pid>/children is unavailable.
func getChildPIDsFallback(ppid int) []int {
	entries, err := os.ReadDir("/proc")
	if err != nil {
		return nil
	}
	ppidStr := strconv.Itoa(ppid)
	var children []int
	for _, entry := range entries {
		if !entry.IsDir() {
			continue
		}
		pid, err := strconv.Atoi(entry.Name())
		if err != nil {
			continue
		}
		statusPath := fmt.Sprintf("/proc/%d/status", pid)
		data, err := os.ReadFile(statusPath)
		if err != nil {
			continue
		}
		for _, line := range strings.Split(string(data), "\n") {
			if strings.HasPrefix(line, "PPid:\t") {
				if strings.TrimPrefix(line, "PPid:\t") == ppidStr {
					children = append(children, pid)
				}
				break
			}
		}
	}
	return children
}

// readCmdline reads /proc/<pid>/cmdline and splits by null bytes.
func readCmdline(pid int) []string {
	data, err := os.ReadFile(fmt.Sprintf("/proc/%d/cmdline", pid))
	if err != nil || len(data) == 0 {
		return nil
	}
	// cmdline is null-delimited, trim trailing null
	s := strings.TrimRight(string(data), "\x00")
	if s == "" {
		return nil
	}
	return strings.Split(s, "\x00")
}

// parsePIDList parses a space-separated list of PIDs
func parsePIDList(s string) []int {
	var pids []int
	for _, field := range strings.Fields(s) {
		pid, err := strconv.Atoi(field)
		if err == nil {
			pids = append(pids, pid)
		}
	}
	return pids
}
