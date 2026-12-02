package autoloop

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

func TestHTTPHandlers(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a.txt": "1\n"})
	m, _ := newTestManager(t, (&fakeAgents{}).run)
	h := NewHandler(m)

	call := func(handler http.HandlerFunc, method, target, body string) (int, map[string]any) {
		req := httptest.NewRequest(method, target, strings.NewReader(body))
		rec := httptest.NewRecorder()
		handler(rec, req)
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	code, out := call(h.Create, "POST", "/api/autoloop/create", `{"project":"`+repo+`","objective":"Corriger les bugs","agents":[{"cli":"claude","person":"A"}]}`)
	if code != http.StatusOK {
		t.Fatalf("create = %d %v", code, out)
	}
	loop := out["loop"].(map[string]any)
	id := loop["id"].(string)
	if loop["base"] != "main" || loop["state"] != LoopStopped || loop["auto_start"] != true {
		t.Errorf("created loop = %v", loop)
	}

	if code, _ := call(h.Create, "POST", "/x", `{"project":"`+repo+`","objective":"o","agents":[{"cli":"claude"}],"surprise":1}`); code != http.StatusBadRequest {
		t.Errorf("unknown field: %d, want 400", code)
	}
	if code, _ := call(h.Task, "POST", "/x", `{"loop_id":"`+id+`","task_id":"nope","action":"approve"}`); code != http.StatusNotFound {
		t.Errorf("unknown task: %d, want 404", code)
	}
	if code, _ := call(h.MergeAll, "POST", "/x", `{"id":"`+id+`"}`); code != http.StatusConflict {
		t.Errorf("merge-all with nothing ready: %d, want 409", code)
	}
	if code, out := call(h.List, "GET", "/api/autoloop", ""); code != http.StatusOK || len(out["loops"].([]any)) != 1 {
		t.Errorf("list = %d %v", code, out)
	}
	if code, out := call(h.Agent, "POST", "/x", `{"loop_id":"`+id+`","action":"add","cli":"codex","person":"B"}`); code != http.StatusOK || len(out["loop"].(map[string]any)["agents"].([]any)) != 2 {
		t.Errorf("add agent = %d %v", code, out)
	}
	if code, _ := call(h.Project, "POST", "/x", `{"project":"`+repo+`","running":true}`); code != http.StatusOK {
		t.Errorf("project on = %d", code)
	}
	if code, out := call(h.Project, "POST", "/x", `{"project":"`+repo+`","running":false}`); code != http.StatusOK || out["loops"].([]any)[0].(map[string]any)["state"] != LoopStopped {
		t.Errorf("project off = %d %v", code, out)
	}
	if code, _ := call(h.Delete, "POST", "/x", `{"id":"`+id+`"}`); code != http.StatusOK {
		t.Errorf("delete = %d", code)
	}
}

func TestProjectPaths(t *testing.T) {
	isolateGit(t)
	m, _ := newTestManager(t, (&fakeAgents{}).run)
	h := NewHandler(m)
	call := func(body string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		h.ProjectPath(rec, httptest.NewRequest("POST", "/x", strings.NewReader(body)))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	dir := filepath.Join(t.TempDir(), "nouveau", "projet")
	if code, out := call(`{"action":"add","path":"` + dir + `"}`); code != http.StatusConflict || out["missing"] != true {
		t.Fatalf("missing folder = %d %v", code, out)
	}
	code, out := call(`{"action":"add","path":"` + dir + `","create":true}`)
	if code != http.StatusOK {
		t.Fatalf("create = %d %v", code, out)
	}
	if p := out["project"].(map[string]any); p["is_git"] != true || p["branch"] != "main" {
		t.Errorf("created project = %v", p)
	}
	plain := t.TempDir()
	if code, out := call(`{"action":"add","path":"` + plain + `"}`); code != http.StatusConflict || out["needs_git"] != true {
		t.Errorf("plain folder = %d %v", code, out)
	}
	if code, _ := call(`{"action":"add","path":"relatif"}`); code != http.StatusBadRequest {
		t.Errorf("relative path = %d", code)
	}
	// Removing hides the path, the folder stays.
	code, out = call(`{"action":"remove","path":"` + dir + `"}`)
	if code != http.StatusOK || len(out["projects"].(map[string]any)["hidden"].([]any)) != 1 {
		t.Fatalf("remove = %d %v", code, out)
	}
	if _, err := os.Stat(filepath.Join(dir, ".git")); err != nil {
		t.Error("removing a path deleted the folder")
	}
	// A path used by a loop cannot be removed.
	repo := newRepo(t, map[string]string{"a": "1"})
	if _, err := m.Create(CreateRequest{Project: repo, Objective: "o", Agents: []AgentInput{{CLI: "claude"}}}, Caller{Admin: true}); err != nil {
		t.Fatal(err)
	}
	if code, _ := call(`{"action":"remove","path":"` + repo + `"}`); code != http.StatusConflict {
		t.Errorf("remove a used path = %d, want 409", code)
	}
}

func TestAgentModelAndEffortCreateAddConfigure(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a.txt": "1\n"})
	var captured []agent.Request
	m, _ := newTestManager(t, func(_ context.Context, req agent.Request) agent.Result {
		captured = append(captured, req)
		return agent.Result{SessionID: "s-1", Model: req.Model, Text: "{}"}
	})
	h := NewHandler(m)
	call := func(handler http.HandlerFunc, body string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest("POST", "/x", strings.NewReader(body)))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}

	// Reject invalid effort or model at creation.
	if code, _ := call(h.Create, `{"project":"`+repo+`","objective":"o","agents":[{"cli":"claude","person":"A","effort":"bogus"}]}`); code != http.StatusBadRequest {
		t.Fatalf("invalid effort = %d, want 400", code)
	}
	if code, _ := call(h.Create, `{"project":"`+repo+`","objective":"o","agents":[{"cli":"claude","person":"A","model":"bad;rm"}]}`); code != http.StatusBadRequest {
		t.Fatalf("invalid model = %d, want 400", code)
	}

	// Create with model & effort.
	code, out := call(h.Create, `{"project":"`+repo+`","objective":"Corriger","agents":[{"cli":"claude","person":"A","model":"opus","effort":"xhigh"}]}`)
	if code != http.StatusOK {
		t.Fatalf("create = %d %v", code, out)
	}
	loop := out["loop"].(map[string]any)
	id := loop["id"].(string)
	agentsList := loop["agents"].([]any)
	a0 := agentsList[0].(map[string]any)
	if a0["model"] != "opus" || a0["effort"] != "xhigh" {
		t.Fatalf("created agent = %v", a0)
	}
	a0ID := a0["id"].(string)

	// Add an agent live with model & effort.
	code, out = call(h.Agent, `{"loop_id":"`+id+`","action":"add","cli":"codex","person":"B","model":"gpt-5.6-terra","effort":"ultra"}`)
	if code != http.StatusOK {
		t.Fatalf("add = %d %v", code, out)
	}
	a1 := out["loop"].(map[string]any)["agents"].([]any)[1].(map[string]any)
	if a1["model"] != "gpt-5.6-terra" || a1["effort"] != "ultra" {
		t.Fatalf("added agent = %v", a1)
	}

	// Configure an active agent in place without cancelling its running action.
	actCtx, actCancel := context.WithCancel(context.Background())
	defer actCancel()
	m.mu.Lock()
	m.runs[id] = &loopRun{actions: map[string]*actionRun{
		a0ID: {Kind: ActFix, AgentID: a0ID, cancel: actCancel},
	}}
	m.mu.Unlock()

	code, out = call(h.Agent, `{"loop_id":"`+id+`","agent_id":"`+a0ID+`","action":"configure","model":"sonnet","effort":"max"}`)
	if code != http.StatusOK {
		t.Fatalf("configure = %d %v", code, out)
	}
	if actCtx.Err() != nil {
		t.Fatal("configuring an agent must not cancel its in-flight action")
	}
	updated0 := out["loop"].(map[string]any)["agents"].([]any)[0].(map[string]any)
	if updated0["model"] != "sonnet" || updated0["effort"] != "max" {
		t.Fatalf("configured agent = %v", updated0)
	}

	// Engine passes configured model & effort to Runner.
	m.mu.Lock()
	l := m.loops[id]
	spec := *l.agentSpec(a0ID)
	ar := m.runs[id].actions[a0ID]
	m.mu.Unlock()
	m.callAgent(context.Background(), l, ar, spec, repo, ActFix, "go", agent.Request{Effort: "low"})
	if len(captured) != 1 || captured[0].Model != "sonnet" || captured[0].Effort != "max" {
		t.Fatalf("runner request = %+v", captured)
	}
}

// The preview reads the project's files for a check without running anything, and the
// form sends back what it found as a candidate.
func TestPreviewSuggestsTheProjectsCheck(t *testing.T) {
	isolateGit(t)
	repo := newRepo(t, map[string]string{"README.md": "x\n", "frontend/package.json": `{"scripts":{"test":"vitest run"}}`, "frontend/package-lock.json": "{}"})
	m, _ := newTestManager(t, (&fakeAgents{}).run)
	h := NewHandler(m)
	call := func(handler http.HandlerFunc, body string) (int, map[string]any) {
		rec := httptest.NewRecorder()
		handler(rec, httptest.NewRequest("POST", "/x", strings.NewReader(body)))
		var out map[string]any
		_ = json.Unmarshal(rec.Body.Bytes(), &out)
		return rec.Code, out
	}
	code, out := call(h.Preview, `{"project":"`+repo+`","base":"","command":""}`)
	if code != http.StatusOK || out["suggestion"] != "cd frontend && npm ci && npm test" || out["base"] != "main" || out["check"] != nil {
		t.Fatalf("preview = %d %v", code, out)
	}
	// A project without tests suggests nothing.
	bare := newRepo(t, map[string]string{"README.md": "x\n"})
	if code, out := call(h.Preview, `{"project":"`+bare+`"}`); code != http.StatusOK || out["suggestion"] != nil {
		t.Errorf("preview of a project without tests = %d %v", code, out)
	}
	// With a command, the preview runs it on a copy of the project.
	if code, out := call(h.Preview, `{"project":"`+repo+`","command":"test -f frontend/package.json"}`); code != http.StatusOK || out["check"].(map[string]any)["passed"] != true {
		t.Errorf("preview with a command = %d %v", code, out)
	}
	code, out = call(h.Create, `{"project":"`+repo+`","objective":"o","agents":[{"cli":"claude","person":"A"}],"check_proposal":"cd frontend && npm ci && npm test"}`)
	if code != http.StatusOK {
		t.Fatalf("create = %d %v", code, out)
	}
	loop := out["loop"].(map[string]any)
	proposal, _ := loop["check_proposal"].(map[string]any)
	if loop["check_command"] != nil || proposal["status"] != ProposalPending || proposal["detected"] != true {
		t.Errorf("created loop: check %v, proposal %v", loop["check_command"], proposal)
	}
}
