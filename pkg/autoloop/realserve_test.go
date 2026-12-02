//go:build realcli

package autoloop

// A manager with the real CLIs, driven like the page drives the hub: the same HTTP
// routes, on a private Unix socket. It lets a person (or an agent) run a real loop on
// a copy of a real project without touching the hub, its data or its accounts' loops.
//
//	AUTOLOOP_REAL_DATA=<folder> go test -tags realcli -run TestRealServe -v -timeout 12h ./pkg/autoloop/
//
// The folder keeps the loops' state, journals and raw outputs; the socket is
// <folder>/api.sock, readable by its owner only:
//
//	curl --unix-socket <folder>/api.sock http://atlas/api/autoloop
//	curl --unix-socket <folder>/api.sock -X POST http://atlas/__finish
//
// AUTOLOOP_REAL_PERSONS="A,B" limits the accounts a Claude agent may move to when its
// own is exhausted (the hub offers every account of the machine).

import (
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/aiaccounts"
)

func TestRealServe(t *testing.T) {
	data := os.Getenv("AUTOLOOP_REAL_DATA")
	if data == "" {
		t.Skip("AUTOLOOP_REAL_DATA non défini")
	}
	t.Setenv("TMUX", "")
	if err := os.MkdirAll(data, 0o700); err != nil {
		t.Fatal(err)
	}
	allowed := map[string]bool{}
	for _, p := range strings.Split(os.Getenv("AUTOLOOP_REAL_PERSONS"), ",") {
		if p = strings.TrimSpace(p); p != "" {
			allowed[p] = true
		}
	}
	// What the hub tells the user outside the page (push, ntfy) goes to a file here.
	var noteMu sync.Mutex
	notify := func(title, body string) {
		noteMu.Lock()
		defer noteMu.Unlock()
		f, err := os.OpenFile(filepath.Join(data, "alertes.log"), os.O_APPEND|os.O_CREATE|os.O_WRONLY, 0o600)
		if err != nil {
			return
		}
		defer f.Close()
		fmt.Fprintf(f, "%s\t%s\t%s\n", time.Now().Format(time.RFC3339), title, body)
	}
	// The hub's own options (see pkg/server): default tick and check timeout.
	m, err := NewManager(filepath.Join(data, "autoloop"), Options{
		Notify: notify,
		Persons: func(cli string) []string {
			var out []string
			for _, p := range aiaccounts.ReadStore(aiaccounts.DefaultRoot()).People(cli) {
				if len(allowed) == 0 || allowed[p] {
					out = append(out, p)
				}
			}
			return out
		},
		ConfigDir: func(cli, person string) string {
			store := aiaccounts.ReadStore(aiaccounts.DefaultRoot())
			p, ok := store.ForPerson(cli, person, nil)
			if !ok {
				return ""
			}
			dir, err := store.Dir(p)
			if err != nil {
				return ""
			}
			return filepath.Join(dir, "config")
		},
	})
	if err != nil {
		t.Fatal(err)
	}
	defer m.Shutdown()

	h := NewHandler(m)
	mux := http.NewServeMux()
	mux.HandleFunc("GET /api/autoloop", h.List)
	mux.HandleFunc("GET /api/autoloop/diff", h.Diff)
	mux.HandleFunc("GET /api/autoloop/projects", h.Projects)
	mux.HandleFunc("GET /api/autoloop/experts", h.Experts)
	mux.HandleFunc("GET /api/autoloop/journal", h.Journal)
	mux.HandleFunc("GET /api/autoloop/notes", h.Notes)
	mux.HandleFunc("POST /api/autoloop/plan", h.Plan)
	mux.HandleFunc("POST /api/autoloop/preview", h.Preview)
	mux.HandleFunc("POST /api/autoloop/projects", h.ProjectPath)
	mux.HandleFunc("POST /api/autoloop/create", h.Create)
	mux.HandleFunc("POST /api/autoloop/update", h.Update)
	mux.HandleFunc("POST /api/autoloop/delete", h.Delete)
	mux.HandleFunc("POST /api/autoloop/start", h.Start)
	mux.HandleFunc("POST /api/autoloop/stop", h.Stop)
	mux.HandleFunc("POST /api/autoloop/project", h.Project)
	mux.HandleFunc("POST /api/autoloop/agent", h.Agent)
	mux.HandleFunc("POST /api/autoloop/task", h.Task)
	mux.HandleFunc("POST /api/autoloop/merge-all", h.MergeAll)
	stop := make(chan struct{}, 1)
	mux.HandleFunc("POST /__finish", func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusNoContent)
		select {
		case stop <- struct{}{}:
		default:
		}
	})

	sock := filepath.Join(data, "api.sock")
	_ = os.Remove(sock)
	ln, err := net.Listen("unix", sock)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(sock, 0o600); err != nil {
		t.Fatal(err)
	}
	server := &http.Server{Handler: mux}
	go func() { _ = server.Serve(ln) }()
	defer server.Close()
	defer os.Remove(sock)
	t.Logf("à l’écoute sur %s", sock)

	hours := 11 * time.Hour
	if deadline, ok := t.Deadline(); ok {
		hours = time.Until(deadline) - time.Minute
	}
	select {
	case <-stop:
	case <-time.After(hours):
		t.Log("délai atteint : arrêt")
	}
}
