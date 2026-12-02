package toolevents

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"
)

// startAs runs sleep under the name agy, directly, behind one launcher, or nested 3+ levels deep.
func startAs(t *testing.T, depth int) {
	t.Helper()
	sleep, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep is unavailable")
	}
	agy := filepath.Join(t.TempDir(), "agy")
	if err := os.Symlink(sleep, agy); err != nil {
		t.Fatal(err)
	}
	var command *exec.Cmd
	switch depth {
	case 0:
		command = exec.Command(agy, "30")
	case 1:
		// "; true" keeps sh as the parent, as python3 is for agy's launcher.
		command = exec.Command("sh", "-c", `"$AGY_BIN" 30; true`)
	default:
		command = exec.Command("sh", "-c", `sh -c 'sh -c "\"$AGY_BIN\" 30; true"; true'; true`)
	}
	command.Env = append(os.Environ(), "AGY_BIN="+agy)
	if err := command.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = command.Process.Kill()
		_ = command.Wait()
	})
}

func TestPaneAgent(t *testing.T) {
	cases := []struct {
		name  string
		depth int
	}{
		{"agy started directly", 0},
		{"agy behind a launcher", 1},
		{"agy nested 3 levels behind sh wrappers", 3},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			startAs(t, tc.depth)
			deadline := time.Now().Add(5 * time.Second)
			for PaneAgent("sh", os.Getpid()) != ToolAgy {
				if time.Now().After(deadline) {
					t.Fatal("agy was not found in the process tree")
				}
				time.Sleep(20 * time.Millisecond)
			}
		})
	}
	for command, want := range map[string]Tool{"claude": ToolClaude, "agy": ToolAgy, "zsh": "", "vim": ""} {
		if got := PaneAgent(command, 0); got != want {
			t.Errorf("PaneAgent(%q) = %q, want %q", command, got, want)
		}
	}
	// An idle shell with no running agent child returns empty.
	idle := exec.Command("sleep", "5")
	if err := idle.Start(); err == nil {
		t.Cleanup(func() {
			_ = idle.Process.Kill()
			_ = idle.Wait()
		})
		if got := PaneAgent("sh", idle.Process.Pid); got != "" {
			t.Errorf("PaneAgent(sh, idle pid) = %q, want empty", got)
		}
	}
}
