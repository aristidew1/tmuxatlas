package autoloop

import (
	"encoding/json"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"
)

// Open pages only read the loops again when the manager says they changed: each
// decision, and each change made outside a request, must announce itself.
func TestEveryChangeOfALoopIsAnnounced(t *testing.T) {
	dir := t.TempDir()
	now := time.Now()
	state := stateFile{Loops: []*Loop{{
		ID: "L1", Name: "Alpha", Project: t.TempDir(), Base: "main", Objective: "Fiabiliser", State: LoopStopped,
		Agents: []AgentSpec{{ID: "a1", CLI: "claude", Person: "Aris"}, {ID: "a2", CLI: "codex", Person: "Aris"}},
		Tasks: []*Task{
			{ID: "T1", Number: 1, Kind: "bug", Title: "Une piste", State: TaskLead, SeenBy: []string{"anthropic", "openai"}, Created: now, Updated: now},
			{ID: "T2", Number: 2, Kind: "bug", Title: "Une autre", State: TaskLead, SeenBy: []string{"anthropic", "openai"}, Created: now, Updated: now},
		},
		Parallel: 1, MaxWaiting: 10, Created: now, Updated: now,
	}}}
	data, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "state.json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
	var announced atomic.Int64
	m, err := NewManager(dir, Options{Changed: func() { announced.Add(1) }, Tick: time.Hour})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(m.Shutdown)
	admin := Caller{Admin: true}

	steps := []struct {
		name string
		do   func() error
	}{
		{"a go-ahead", func() error {
			_, err := m.TaskAction(TaskRequest{LoopID: "L1", TaskID: "T1", Action: "approve"}, admin)
			return err
		}},
		{"a refusal", func() error {
			_, err := m.TaskAction(TaskRequest{LoopID: "L1", TaskID: "T2", Action: "reject", Note: "hors sujet"}, admin)
			return err
		}},
		{"an agent paused", func() error {
			_, err := m.AgentAction(AgentRequest{LoopID: "L1", AgentID: "a2", Action: "pause"}, admin)
			return err
		}},
		{"a decision in the journal", func() error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.decide("L1", "pause", "essai", 0)
			return nil
		}},
		{"a quota limit", func() error {
			m.mu.Lock()
			defer m.mu.Unlock()
			m.limitAccountLocked(AgentSpec{ID: "a1", CLI: "claude", Person: "Aris"}, now.Add(time.Hour), "limite")
			return nil
		}},
		{"the loop stopped", func() error {
			_, err := m.Stop("L1", admin)
			return err
		}},
	}
	for _, step := range steps {
		before := announced.Load()
		if err := step.do(); err != nil {
			t.Fatalf("%s: %v", step.name, err)
		}
		if announced.Load() == before {
			t.Fatalf("%s was not announced", step.name)
		}
	}
}
