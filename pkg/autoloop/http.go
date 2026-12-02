package autoloop

import (
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"

	"github.com/LosFurina/tmuxatlas/pkg/auth"
)

// Enabled reads TMUXATLAS_AUTOLOOP: on unless "off", "0", "false" or "no".
func Enabled(value string) bool {
	switch strings.ToLower(strings.TrimSpace(value)) {
	case "off", "0", "false", "no":
		return false
	}
	return true
}

// EnabledFromEnv reads the switch from the environment.
func EnabledFromEnv() bool { return Enabled(os.Getenv("TMUXATLAS_AUTOLOOP")) }

// Handler serves /api/autoloop.
type Handler struct{ mgr *Manager }

// NewHandler returns the HTTP handlers of a manager.
func NewHandler(m *Manager) *Handler { return &Handler{mgr: m} }

func caller(r *http.Request) Caller {
	identity, ok := auth.AccountFromContext(r.Context())
	if !ok {
		return Caller{Admin: true}
	}
	return Caller{ID: identity.User.ID, Name: identity.User.Username, Admin: identity.User.Role == "admin"}
}

func writeJSON(w http.ResponseWriter, status int, v any) {
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(v)
}

func writeErr(w http.ResponseWriter, err error) {
	status := http.StatusInternalServerError
	switch {
	case errors.Is(err, ErrNotFound):
		status = http.StatusNotFound
	case errors.Is(err, ErrForbidden):
		status = http.StatusForbidden
	case errors.Is(err, ErrConflict):
		status = http.StatusConflict
	case errors.Is(err, ErrInvalid):
		status = http.StatusBadRequest
	}
	writeJSON(w, status, map[string]string{"error": err.Error()})
}

func decode(r *http.Request, v any) error {
	dec := json.NewDecoder(r.Body)
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return errors.Join(ErrInvalid, err)
	}
	return nil
}

// respond writes a loop view, or the error; a view that comes with an error (a merge
// with conflicts) is sent with the error message.
func respond(w http.ResponseWriter, v *LoopView, err error) {
	if err != nil && v == nil {
		writeErr(w, err)
		return
	}
	if err != nil {
		writeJSON(w, http.StatusOK, map[string]any{"loop": v, "warning": err.Error()})
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"loop": v})
}

// List serves GET /api/autoloop.
func (h *Handler) List(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, map[string]any{"loops": h.mgr.List(caller(r))})
}

// Create serves POST /api/autoloop/create.
func (h *Handler) Create(w http.ResponseWriter, r *http.Request) {
	var req CreateRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	v, err := h.mgr.Create(req, caller(r))
	respond(w, v, err)
}

// Update serves POST /api/autoloop/update.
func (h *Handler) Update(w http.ResponseWriter, r *http.Request) {
	var req SettingsRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	v, err := h.mgr.Update(req, caller(r))
	respond(w, v, err)
}

type idRequest struct {
	ID string `json:"id"`
}

// Delete serves POST /api/autoloop/delete.
func (h *Handler) Delete(w http.ResponseWriter, r *http.Request) {
	var req idRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	if err := h.mgr.Delete(req.ID, caller(r)); err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]bool{"ok": true})
}

// Start serves POST /api/autoloop/start.
func (h *Handler) Start(w http.ResponseWriter, r *http.Request) {
	var req idRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	v, err := h.mgr.Start(req.ID, caller(r))
	respond(w, v, err)
}

// Stop serves POST /api/autoloop/stop.
func (h *Handler) Stop(w http.ResponseWriter, r *http.Request) {
	var req idRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	v, err := h.mgr.Stop(req.ID, caller(r))
	respond(w, v, err)
}

// Project serves POST /api/autoloop/project: every loop of a project on or off.
func (h *Handler) Project(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Project string `json:"project"`
		Running bool   `json:"running"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	loops, err := h.mgr.SetProject(req.Project, req.Running, caller(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"loops": loops})
}

// Agent serves POST /api/autoloop/agent.
func (h *Handler) Agent(w http.ResponseWriter, r *http.Request) {
	var req AgentRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	v, err := h.mgr.AgentAction(req, caller(r))
	respond(w, v, err)
}

// Task serves POST /api/autoloop/task.
func (h *Handler) Task(w http.ResponseWriter, r *http.Request) {
	var req TaskRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	v, err := h.mgr.TaskAction(req, caller(r))
	respond(w, v, err)
}

// MergeAll serves POST /api/autoloop/merge-all.
func (h *Handler) MergeAll(w http.ResponseWriter, r *http.Request) {
	var req idRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	v, err := h.mgr.MergeAll(req.ID, caller(r))
	respond(w, v, err)
}

// Diff serves GET /api/autoloop/diff?loop=…&task=….
func (h *Handler) Diff(w http.ResponseWriter, r *http.Request) {
	stat, patch, truncated, err := h.mgr.Diff(r.URL.Query().Get("loop"), r.URL.Query().Get("task"), caller(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"stat": stat, "patch": patch, "truncated": truncated})
}

// Experts serves GET /api/autoloop/experts: the ready-made experts, and what the
// caller's loops did with each of them.
func (h *Handler) Experts(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.mgr.ExpertsFor(caller(r)))
}

// Projects serves GET /api/autoloop/projects: the caller's added and hidden paths.
func (h *Handler) Projects(w http.ResponseWriter, r *http.Request) {
	writeJSON(w, http.StatusOK, h.mgr.Projects(caller(r)))
}

// ProjectPath serves POST /api/autoloop/projects: add (optionally creating the
// folder and its repository) or remove a path from the caller's list.
func (h *Handler) ProjectPath(w http.ResponseWriter, r *http.Request) {
	var req ProjectRequest
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	v, entry, err := h.mgr.ProjectAction(req, caller(r))
	switch {
	case errors.Is(err, ErrMissingFolder):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "missing": true})
	case errors.Is(err, ErrNotRepository):
		writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "needs_git": true})
	case err != nil:
		writeErr(w, err)
	default:
		writeJSON(w, http.StatusOK, map[string]any{"projects": v, "project": entry})
	}
}

// Journal serves GET /api/autoloop/journal?loop=…: the engine's decisions, newest first.
func (h *Handler) Journal(w http.ResponseWriter, r *http.Request) {
	d, err := h.mgr.Journal(r.URL.Query().Get("loop"), caller(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]any{"decisions": d})
}

// Notes serves GET /api/autoloop/notes?loop=…: the team's notes and the reviewers' memory.
func (h *Handler) Notes(w http.ResponseWriter, r *http.Request) {
	notes, memory, err := h.mgr.TeamNotes(r.URL.Query().Get("loop"), caller(r))
	if err != nil {
		writeErr(w, err)
		return
	}
	writeJSON(w, http.StatusOK, map[string]string{"notes": notes, "memory": memory})
}

// Plan serves POST /api/autoloop/plan: accept the plan or ask for a revision.
func (h *Handler) Plan(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID     string `json:"id"`
		Action string `json:"action"`
		Note   string `json:"note,omitempty"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	v, err := h.mgr.PlanAction(req.ID, req.Action, req.Note, caller(r))
	respond(w, v, err)
}

// Preview runs a user-selected command on the project's current revision.
func (h *Handler) Preview(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Project string `json:"project"`
		Base    string `json:"base,omitempty"`
		Command string `json:"command,omitempty"`
	}
	if err := decode(r, &req); err != nil {
		writeErr(w, err)
		return
	}
	project, err := validateProject(req.Project)
	if err != nil {
		writeErr(w, err)
		return
	}
	ref := "HEAD"
	if req.Base != "" {
		ref = "refs/heads/" + req.Base
	}
	head, err := revParse(project, ref)
	if err != nil {
		writeErr(w, fmt.Errorf("%w : branche de référence introuvable", ErrInvalid))
		return
	}
	command, err := validateObjectiveCheck(req.Command)
	if err != nil {
		writeErr(w, err)
		return
	}
	resp := map[string]any{"head": head, "base": firstNonEmpty(req.Base, currentBranch(project))}
	if command != "" {
		dir, err := os.MkdirTemp(h.mgr.dir, "preview-")
		if err != nil {
			writeErr(w, err)
			return
		}
		defer os.RemoveAll(dir)
		ws := filepath.Join(dir, "worktree")
		defer removeWorkspace(project, ws)
		if err := ensureWorkspace(project, ws, head); err != nil {
			writeErr(w, err)
			return
		}
		resp["check"] = runCheck(r.Context(), ws, command, h.mgr.opts.CheckTimeout)
	} else if suggestion := detectCheck(project, head); suggestion != "" {
		// Read from the project's files, root then direct subfolders; nothing is run.
		resp["suggestion"] = suggestion
	}
	writeJSON(w, http.StatusOK, resp)
}
