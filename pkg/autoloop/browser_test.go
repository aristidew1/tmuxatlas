package autoloop

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/autoloop/agent"
)

func TestAutoLoopBrowserFixture(t *testing.T) {
	if os.Getenv("ATLAS_BROWSER_FIXTURE") != "1" {
		t.Skip("started by the Boucles Playwright test")
	}
	isolateGit(t)
	repo := newRepo(t, map[string]string{"a": "0\n", "b": "0\n"})
	base := mustGit(t, repo, "rev-parse", "main")
	other := newRepo(t, map[string]string{"app.txt": "ok\n"})
	// A project whose tests live in a subfolder, and whose check nobody typed.
	service := newRepo(t, map[string]string{"README.md": "Service\n", "svc/go.mod": "module example.com/svc\n", "svc/svc.go": "package svc\n"})
	scout := &fakeAgents{scoutAnswers: map[string][]string{
		agent.FamilyAnthropic: {`{"confirm":[],"leads":[
			{"kind":"bug","title":"Corriger l’écriture","problem":"Régler A","files":["a"],"importance":3,"proof":"A vaut 0"},
			{"kind":"bug","title":"Corriger la lecture","problem":"Régler B","files":["b"],"importance":2,"proof":"B vaut 0"}]}`},
	}}
	m, _ := newTestManager(t, func(ctx context.Context, req agent.Request) agent.Result {
		if strings.Contains(req.Prompt, "[Tâche") {
			name, content := "a", "1\n"
			if strings.Contains(req.Prompt, "Corriger la lecture") {
				name = "b"
				if strings.Contains(req.Prompt, "compatibilité") {
					content = "2\n"
				}
			}
			if err := os.WriteFile(filepath.Join(req.Dir, name), []byte(content), 0o644); err != nil {
				return agent.Result{Err: err.Error()}
			}
			return agent.Result{Structured: json.RawMessage(`{"status":"done","summary":"Correction préparée."}`)}
		}
		return scout.run(ctx, req)
	})
	h := NewHandler(m)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/autoloop", h.List)
	mux.HandleFunc("GET /api/autoloop/projects", h.Projects)
	mux.HandleFunc("GET /api/autoloop/experts", h.Experts)
	mux.HandleFunc("GET /api/autoloop/diff", h.Diff)
	mux.HandleFunc("GET /api/autoloop/journal", h.Journal)
	mux.HandleFunc("POST /api/autoloop/projects", h.ProjectPath)
	mux.HandleFunc("POST /api/autoloop/create", h.Create)
	mux.HandleFunc("POST /api/autoloop/update", h.Update)
	mux.HandleFunc("POST /api/autoloop/task", h.Task)
	mux.HandleFunc("POST /api/autoloop/merge-all", h.MergeAll)
	mux.HandleFunc("POST /api/autoloop/preview", h.Preview)
	mux.HandleFunc("GET /api/loops/meta", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, 200, map[string]any{
			"projects": []ProjectEntry{
				{Name: "Dépôt A", Path: repo, IsGit: true, Branch: "main"},
				{Name: "Dépôt B", Path: other, IsGit: true, Branch: "main"},
				{Name: "Dépôt C", Path: service, IsGit: true, Branch: "main"},
			},
			"clis": []map[string]any{
				{"cli": "claude", "label": "Claude Code", "available": true},
				{"cli": "codex", "label": "Codex", "available": true},
				{"cli": "agy", "label": "AGY", "available": false},
			},
			"accounts": map[string][]map[string]any{
				"claude": {{"id": "c", "person": "e2e", "connected": true}},
				"codex":  {{"id": "x", "person": "e2e", "connected": true}},
			},
		})
	})
	mux.HandleFunc("GET /__git", func(w http.ResponseWriter, r *http.Request) {
		head, _ := revParse(repo, "main")
		a, _ := git(repo, "show", "main:a")
		b, _ := git(repo, "show", "main:b")
		writeJSON(w, 200, map[string]string{"base": base, "head": head, "a": a, "b": b})
	})
	stop := make(chan struct{}, 1)
	mux.HandleFunc("POST /__finish", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(204)
		select {
		case stop <- struct{}{}:
		default:
		}
	})
	server := httptest.NewServer(mux)
	defer server.Close()
	fmt.Printf("ATLAS_TEST_URL=%s\n", server.URL)
	select {
	case <-stop:
	case <-time.After(2 * time.Minute):
		t.Fatal("Playwright did not close the test backend")
	}
}
