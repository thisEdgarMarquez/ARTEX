package server

import (
	"net/http"

	"github.com/Autumn-27/artex/db"
)

// --- global egress allowlist CRUD ---
//
// Domains/CIDRs every task's sandboxed worker may reach, independent of that
// task's own Task Scope (operator-registered tool-backend infrastructure,
// not pentest targets). This layer only persists entries; db.TaskEgressGrants
// and server.taskSandboxRunInfoChecked merge them into the per-task egress
// allowlist.

func (s *Server) globalEgressAllowlistList(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	entries, err := pg.ListGlobalEgressAllowlist()
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if entries == nil {
		entries = []db.GlobalEgressEntry{}
	}
	writeJSON(w, 200, map[string]any{"entries": entries})
}

func (s *Server) globalEgressAllowlistCreate(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	var req globalEgressEntryReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	entry, err := pg.AddGlobalEgressEntry(req.Kind, req.Value, req.Note, req.Enabled)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, entry)
}

func (s *Server) globalEgressAllowlistUpdate(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad entry id")
		return
	}
	var req globalEgressEntryReq
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	entry, err := pg.UpdateGlobalEgressEntry(int64(id), req.Kind, req.Value, req.Note, req.Enabled)
	if err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	writeJSON(w, 200, entry)
}

func (s *Server) globalEgressAllowlistDelete(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad entry id")
		return
	}
	if err := pg.DeleteGlobalEgressEntry(int64(id)); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"deleted": id})
}

func (s *Server) globalEgressAllowlistToggle(w http.ResponseWriter, r *http.Request) {
	pg := s.pg(w)
	if pg == nil {
		return
	}
	id, ok := pathInt(r, "id")
	if !ok {
		writeErr(w, 400, "bad entry id")
		return
	}
	var req struct {
		Enabled bool `json:"enabled"`
	}
	if err := decode(w, r, &req); err != nil {
		writeErr(w, 400, err.Error())
		return
	}
	if err := pg.ToggleGlobalEgressEntry(int64(id), req.Enabled); err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, map[string]any{"ok": true, "enabled": req.Enabled})
}

type globalEgressEntryReq struct {
	Enabled bool   `json:"enabled"`
	Kind    string `json:"kind"`
	Value   string `json:"value"`
	Note    string `json:"note"`
}
