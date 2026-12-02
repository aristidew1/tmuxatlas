package autoloop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"time"
)

// The hub runs with KillMode=process: a restart must never kill the tmux server, so it
// does not kill the agents' CLIs either. An agent left behind would keep spending
// tokens and editing its folder while the new hub restarts the same task. Atlas
// records every agent process it starts and, on start, stops those an earlier hub
// left running.

type pidEntry struct {
	CLI   string `json:"cli"`
	Start string `json:"start"` // process start time (clock ticks), against PID reuse
	Hub   int    `json:"hub"`
}

func (m *Manager) pidsPath() string { return filepath.Join(m.dir, "agents.pids.json") }

func (m *Manager) readPIDs() map[string]pidEntry {
	out := map[string]pidEntry{}
	if data, err := os.ReadFile(m.pidsPath()); err == nil {
		_ = json.Unmarshal(data, &out)
	}
	return out
}

func (m *Manager) writePIDs(p map[string]pidEntry) {
	data, err := json.Marshal(p)
	if err != nil {
		return
	}
	tmp := m.pidsPath() + ".tmp"
	if os.WriteFile(tmp, data, 0o600) == nil {
		_ = os.Rename(tmp, m.pidsPath())
	}
}

func (m *Manager) registerPID(pid int, cli string) {
	start := procStart(pid)
	if start == "" {
		return
	}
	m.pidMu.Lock()
	defer m.pidMu.Unlock()
	p := m.readPIDs()
	p[strconv.Itoa(pid)] = pidEntry{CLI: cli, Start: start, Hub: os.Getpid()}
	m.writePIDs(p)
}

func (m *Manager) unregisterPID(pid int) {
	m.pidMu.Lock()
	defer m.pidMu.Unlock()
	p := m.readPIDs()
	delete(p, strconv.Itoa(pid))
	m.writePIDs(p)
}

// cleanupOrphans stops the agents an earlier hub left running. A process is stopped
// only if it is still the one recorded (same start time) and its command line names
// the recorded CLI: a recycled PID is never touched.
func (m *Manager) cleanupOrphans() int {
	m.pidMu.Lock()
	defer m.pidMu.Unlock()
	pids := m.readPIDs()
	killed := 0
	for key, e := range pids {
		pid, err := strconv.Atoi(key)
		if err != nil || pid <= 1 {
			delete(pids, key)
			continue
		}
		if e.Hub == os.Getpid() {
			continue
		}
		if procStart(pid) != e.Start || !cmdlineNames(pid, e.CLI) {
			delete(pids, key)
			continue
		}
		// Agents run in their own process group (pgid = pid): stop the whole group.
		_ = syscall.Kill(-pid, syscall.SIGTERM)
		_ = syscall.Kill(pid, syscall.SIGTERM)
		deadline := time.Now().Add(3 * time.Second)
		for time.Now().Before(deadline) && procStart(pid) == e.Start {
			time.Sleep(100 * time.Millisecond)
		}
		if procStart(pid) == e.Start {
			_ = syscall.Kill(-pid, syscall.SIGKILL)
			_ = syscall.Kill(pid, syscall.SIGKILL)
		}
		delete(pids, key)
		killed++
	}
	m.writePIDs(pids)
	return killed
}

// procStart returns the start time of a live process (field 22 of /proc/<pid>/stat),
// or "" when it does not exist or is a zombie.
func procStart(pid int) string {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/stat")
	if err != nil {
		return ""
	}
	s := string(data)
	i := strings.LastIndexByte(s, ')')
	if i < 0 {
		return ""
	}
	fields := strings.Fields(s[i+1:])
	// fields[0] is the state (field 3); the start time is field 22.
	if len(fields) < 20 || fields[0] == "Z" {
		return ""
	}
	return fields[19]
}

func cmdlineNames(pid int, cli string) bool {
	data, err := os.ReadFile("/proc/" + strconv.Itoa(pid) + "/cmdline")
	if err != nil || cli == "" {
		return false
	}
	for _, arg := range strings.Split(string(data), "\x00") {
		if strings.Contains(strings.ToLower(arg), strings.ToLower(cli)) {
			return true
		}
	}
	return false
}
