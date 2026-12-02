package autoloop

import (
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

// Sessions are kept warm per agent and role: a scout keeps what it read of the project,
// a coder keeps the project's conventions. Resuming only pays off while the provider's
// prompt cache holds the conversation, and while the conversation stays short enough
// that re-reading it costs less than starting over.
const (
	// sessionIdle: after this, the provider's cache is cold and a resumed session would
	// re-read its whole history at full price. Claude writes its cache for one hour.
	sessionIdle = 50 * time.Minute
	// sessionMaxContext: beyond this context size, a fresh session is cheaper than
	// carrying the history: every model call of a resumed action reads it again
	// (measured in prompt tokens of the session's last model call).
	sessionMaxContext = 160_000
	// sessionMaxCalls bounds a conversation even when it stays small.
	sessionMaxCalls = 25
	// Claude compacts its conversation instead: past compactAt, Atlas asks for a
	// /compact before the next message, and the session lives longer.
	compactAt              = 110_000
	sessionMaxCallsCompact = 80
)

// Session is a conversation an agent can resume.
type Session struct {
	ID       string    `json:"id"`
	Model    string    `json:"model,omitempty"`
	Context  int64     `json:"context"` // size of the conversation: prompt tokens of its last model call
	Calls    int       `json:"calls"`
	LastUsed time.Time `json:"last_used"`
	// Total is the CLI's own running total for the conversation after its last
	// action, when the CLI counts that way (Codex): the next action's usage is what
	// the total grew by.
	Total agent.Usage `json:"total,omitempty"`
}

// SessionBook maps "agentID|role" to the session to resume.
type SessionBook map[string]Session

func sessionKey(agentID, role string) string { return agentID + "|" + role }

// Resumable returns the session to resume for an agent and role, or "" for a fresh
// session, with the reason when a session exists but is not reused. A compactable
// session (Claude) is not dropped for its size: it is compacted before use.
func (b SessionBook) Resumable(agentID, role, model string, now time.Time, compactable ...bool) (string, string) {
	canCompact := len(compactable) > 0 && compactable[0]
	s, ok := b[sessionKey(agentID, role)]
	if !ok || s.ID == "" {
		return "", ""
	}
	switch {
	case s.Model != model:
		return "", "modèle changé"
	case now.Sub(s.LastUsed) > sessionIdle:
		return "", "session refroidie"
	case !canCompact && s.Context > sessionMaxContext:
		return "", "session trop longue"
	case !canCompact && s.Calls >= sessionMaxCalls, canCompact && s.Calls >= sessionMaxCallsCompact:
		return "", "session trop longue"
	}
	return s.ID, ""
}

// PerAction turns a CLI's running total into the usage of one action: what the total
// grew by since the conversation's last action. A fresh conversation, or a total that
// went down (the CLI started counting again), is taken as it is.
func (b SessionBook) PerAction(agentID, role, id string, total agent.Usage) agent.Usage {
	if s, ok := b[sessionKey(agentID, role)]; ok && s.ID != "" && s.ID == id {
		if used, later := total.Sub(s.Total); later {
			return used
		}
	}
	return total
}

// SetTotal remembers a conversation's running total after an action.
func (b SessionBook) SetTotal(agentID, role, id string, total agent.Usage) {
	key := sessionKey(agentID, role)
	if s, ok := b[key]; ok && s.ID == id && id != "" {
		s.Total = total
		b[key] = s
	}
}

// ContextAfter returns the size of a conversation after an action. last is the prompt
// size of the action's last model call, when the CLI reports it. Otherwise added, what
// the action sent uncached plus what it wrote, is put on top of what the same
// conversation already held. It is an estimate: tokens sent twice uncached count
// twice, and a prefix the provider already had in cache (the CLI's own instructions)
// is not counted. An action that reports neither keeps the size known so far.
func (b SessionBook) ContextAfter(agentID, role, id string, last, added int64) int64 {
	if last > 0 {
		return last
	}
	if s, ok := b[sessionKey(agentID, role)]; ok && s.ID != "" && s.ID == id {
		return s.Context + added
	}
	return added
}

// Record stores the session after a call. A failed resume forgets the session.
func (b SessionBook) Record(agentID, role, model, id string, context int64, resumed bool, now time.Time) {
	key := sessionKey(agentID, role)
	if id == "" {
		delete(b, key)
		return
	}
	s := b[key]
	if !resumed || s.ID != id {
		s = Session{ID: id, Model: model}
	}
	s.Context = context
	s.Calls++
	s.LastUsed = now
	b[key] = s
}

// NeedsCompaction reports a resumable session whose context passed compactAt.
func (b SessionBook) NeedsCompaction(agentID, role string) bool {
	s, ok := b[sessionKey(agentID, role)]
	return ok && s.ID != "" && s.Context > compactAt
}

// Compacted records that a session's context was just compacted.
func (b SessionBook) Compacted(agentID, role string, now time.Time) {
	key := sessionKey(agentID, role)
	if s, ok := b[key]; ok {
		s.Context = 0
		s.LastUsed = now
		b[key] = s
	}
}

// Forget drops the session of an agent and role.
func (b SessionBook) Forget(agentID, role string) { delete(b, sessionKey(agentID, role)) }

// ForgetAgent drops every session of an agent (removed from the loop, or its folder
// was rebuilt: Claude cannot resume a session from another folder).
func (b SessionBook) ForgetAgent(agentID string) {
	for key := range b {
		if len(key) > len(agentID) && key[:len(agentID)+1] == agentID+"|" {
			delete(b, key)
		}
	}
}
