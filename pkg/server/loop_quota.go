package server

import (
	"context"
	"encoding/json"
	"net/http"
	"time"

	"github.com/LosFurina/tmuxatlas/pkg/loops"
	"github.com/LosFurina/tmuxatlas/pkg/monitor"
)

func newLoopQuotaChecker(hostMonitor *monitor.Monitor) func(cli, person, model string, now time.Time) (bool, time.Time, string) {
	if hostMonitor == nil {
		return nil
	}
	return func(cli, person, model string, now time.Time) (bool, time.Time, string) {
		return monitor.IsAccountExhausted(hostMonitor.CLIAccounts(), cli, person, model, now)
	}
}

func newLoopQuotaRechecker(hostMonitor *monitor.Monitor) func(ctx context.Context, cli, person, model string) (bool, time.Time, string) {
	if hostMonitor == nil {
		return nil
	}
	return hostMonitor.RecheckAccountQuota
}

func registerLoopsLocalRoutes(mux *http.ServeMux, mgr *loops.Manager) {
	if mux == nil || mgr == nil {
		return
	}
	mux.HandleFunc("POST /loops/start", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			ID string `json:"id"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil || req.ID == "" {
			http.Error(w, "invalid request", http.StatusBadRequest)
			return
		}
		loop, err := mgr.Start(req.ID, "", true)
		if err != nil {
			http.Error(w, err.Error(), http.StatusConflict)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_ = json.NewEncoder(w).Encode(loop)
	})
}
