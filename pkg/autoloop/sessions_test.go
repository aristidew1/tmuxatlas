package autoloop

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

func TestContextAfter(t *testing.T) {
	b := SessionBook{}
	if got := b.ContextAfter("a", "read", "s1", 50_000, 900_000); got != 50_000 {
		t.Errorf("a reported size must win: got %d", got)
	}
	if got := b.ContextAfter("a", "read", "s1", 0, 60_000); got != 60_000 {
		t.Errorf("a new conversation holds what the action added: got %d", got)
	}
	b.Record("a", "read", "", "s1", 60_000, false, time.Now())
	if got := b.ContextAfter("a", "read", "s1", 0, 45_000); got != 105_000 {
		t.Errorf("a resumed conversation grows: got %d", got)
	}
	if got := b.ContextAfter("a", "read", "s2", 0, 45_000); got != 45_000 {
		t.Errorf("another conversation starts from nothing: got %d", got)
	}
	if got := b.ContextAfter("a", "read", "s1", 0, 0); got != 60_000 {
		t.Errorf("an action that reports nothing keeps the known size: got %d", got)
	}
}

// An action's usage sums every model call: it must not be taken for the size of the
// conversation, or no session is ever resumed.
func TestSessionIsResumedWhateverTheActionUsed(t *testing.T) {
	cases := []struct {
		name       string
		cli        string
		result     agent.Result
		wantResume bool
	}{
		// Codex gives no size: the conversation grows by what the action sent uncached
		// and wrote (49 000 tokens here), never by the 5 millions it read from cache.
		{"codex, small conversation", "codex", agent.Result{}, true},
		{"agy, small conversation", "agy", agent.Result{Context: 90_000}, true},
		{"agy, conversation too long", "agy", agent.Result{Context: sessionMaxContext + 1}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			isolateGit(t)
			repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
			var mu sync.Mutex
			var resumes []string
			runner := func(ctx context.Context, req agent.Request) agent.Result {
				mu.Lock()
				resumes = append(resumes, req.Resume)
				mu.Unlock()
				res := tc.result
				res.Structured, res.SessionID = json.RawMessage(`{"confirm":[],"leads":[]}`), "sess"
				// Twenty model calls on a small conversation.
				res.Usage = agent.Usage{Input: 40_000, CacheRead: 5_000_000, Output: 9_000}
				return res
			}
			m, _ := newTestManager(t, runner)
			c := Caller{Admin: true}
			v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: tc.cli, Person: "A"}}, Start: true}, c)
			if err != nil {
				t.Fatal(err)
			}
			waitFor(t, "two scouts", func() bool {
				mu.Lock()
				defer mu.Unlock()
				return len(resumes) >= 2
			})
			m.Stop(v.ID, c)
			mu.Lock()
			defer mu.Unlock()
			if resumes[0] != "" {
				t.Fatalf("first action resumed %q", resumes[0])
			}
			if got := resumes[1] == "sess"; got != tc.wantResume {
				t.Errorf("second action resumed = %v, want %v", got, tc.wantResume)
			}
		})
	}
}

// Codex counts its whole thread: each resumed action reports the actions before it
// again. The loop must count every token once, in its spending, its budget and its
// ledger, and measure the conversation on what each action added.
func TestRunningTotalsAreCountedOnce(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"app.txt": "ok\n"})
	var mu sync.Mutex
	calls := 0
	runner := func(ctx context.Context, req agent.Request) agent.Result {
		mu.Lock()
		defer mu.Unlock()
		calls++
		n := int64(calls)
		if req.Resume == "" && calls > 1 {
			t.Errorf("action %d started a fresh session", calls)
		}
		// A cold action of 40 000 fresh tokens, then 3 000 more at each resume.
		total := agent.Usage{Input: 40_000 + 3_000*(n-1), CacheRead: 80_000 * n, Output: 1_000 * n}
		return agent.Result{Structured: json.RawMessage(`{"confirm":[],"leads":[]}`), SessionID: "thread", Usage: total, RunningTotal: true}
	}
	m, _ := newTestManager(t, runner)
	c := Caller{Admin: true}
	v, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "codex", Person: "A"}}, Start: true}, c)
	if err != nil {
		t.Fatal(err)
	}
	waitFor(t, "two scouts", func() bool {
		got, _ := m.Get(v.ID, c)
		return got.Spent.Actions >= 2
	})
	m.Stop(v.ID, c)
	got, _ := m.Get(v.ID, c)
	n := int64(got.Spent.Actions)
	// What the thread's own counter says after n actions.
	thread := agent.Usage{Input: 40_000 + 3_000*(n-1), CacheRead: 80_000 * n, Output: 1_000 * n}
	if got.Spent.Total != thread {
		t.Errorf("spent %+v after %d actions, the thread counted %+v", got.Spent.Total, n, thread)
	}
	if got.Spent.Resumed != got.Spent.Actions-1 {
		t.Errorf("%d resumed out of %d", got.Spent.Resumed, got.Spent.Actions)
	}
	m.mu.Lock()
	s := m.loops[v.ID].Sessions[sessionKey(m.loops[v.ID].Agents[0].ID, "read")]
	m.mu.Unlock()
	if s.Total != thread {
		t.Errorf("remembered total %+v, want %+v", s.Total, thread)
	}
	// 41 000 for the cold action, then 4 000 per resume: not the sum of the totals.
	if want := 41_000 + 4_000*(n-1); s.Context != want {
		t.Errorf("conversation measured at %d tokens, want %d", s.Context, want)
	}
	raw, _ := os.ReadFile(filepath.Join(m.loopDir(v.ID), "ledger.jsonl"))
	var ledger agent.Usage
	for _, line := range strings.Split(strings.TrimSpace(string(raw)), "\n") {
		var e struct{ Usage agent.Usage }
		if json.Unmarshal([]byte(line), &e) == nil {
			ledger = ledger.Add(e.Usage)
		}
	}
	if ledger != thread {
		t.Errorf("the ledger adds up to %+v, want %+v", ledger, thread)
	}
}
