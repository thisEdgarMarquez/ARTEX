package server

import (
	"database/sql"
	"errors"
	"net/http"
	"strconv"

	"github.com/Autumn-27/artex/ragstore"
)

// knowledgeStore returns the knowledge base store, or nil when PG is
// unavailable — same convention as assetStore/companyStore (assets.go).
func (s *Server) knowledgeStore() *ragstore.Store {
	if s.m.pg == nil {
		return nil
	}
	return ragstore.New(s.m.pg.DB)
}

// knowledgeItemDTO is the wire shape of a knowledge_items row (the contract
// web/src/lib/api.ts's knowledge* methods and web/src/lib/types.ts's
// KnowledgeItem depend on).
type knowledgeItemDTO struct {
	ID        int64    `json:"id"`
	Type      string   `json:"type"`
	Title     string   `json:"title"`
	Content   string   `json:"content"`
	Tags      []string `json:"tags"`
	Source    *string  `json:"source"`
	CreatedBy string   `json:"created_by"`
	CreatedAt string   `json:"created_at"`
	UpdatedAt string   `json:"updated_at"`
}

func knowledgeItemFromStore(it *ragstore.Item) knowledgeItemDTO {
	dto := knowledgeItemDTO{
		ID: it.ID, Type: it.Type, Title: it.Title, Content: it.Content,
		Tags: it.Tags, CreatedBy: it.CreatedBy,
		CreatedAt: it.CreatedAt.Format(timeFormatRFC3339), UpdatedAt: it.UpdatedAt.Format(timeFormatRFC3339),
	}
	if it.Source != "" {
		src := it.Source
		dto.Source = &src
	}
	return dto
}

const timeFormatRFC3339 = "2006-01-02T15:04:05.999999999Z07:00"

// knowledgeMutationRequest is the body shape POST/PUT share.
type knowledgeMutationRequest struct {
	Type    string   `json:"type"`
	Title   string   `json:"title"`
	Content string   `json:"content"`
	Tags    []string `json:"tags"`
	Source  string   `json:"source"`
}

// =====================================================================
// GET /api/knowledge-base
// =====================================================================

func (s *Server) listKnowledgeItems(w http.ResponseWriter, r *http.Request) {
	ks := s.knowledgeStore()
	if ks == nil {
		writeErr(w, 503, "database unavailable")
		return
	}
	q := r.URL.Query()
	limit := atoiDefault(q.Get("limit"), 50)
	offset := atoiDefault(q.Get("offset"), 0)
	items, total, err := ks.List(r.Context(), ragstore.ListFilter{
		Type: q.Get("type"), Tag: q.Get("tag"), Query: q.Get("q"),
	}, limit, offset)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	out := make([]knowledgeItemDTO, len(items))
	for i := range items {
		out[i] = knowledgeItemFromStore(&items[i])
	}
	writeJSON(w, 200, map[string]any{"items": out, "total": total})
}

// =====================================================================
// POST /api/knowledge-base
// =====================================================================

func (s *Server) createKnowledgeItem(w http.ResponseWriter, r *http.Request) {
	ks := s.knowledgeStore()
	if ks == nil {
		writeErr(w, 503, "database unavailable")
		return
	}
	var req knowledgeMutationRequest
	if !decodeCompanyMutationRequest(w, r, &req) {
		return
	}
	// "api": same operator-actor convention as createCompany/insertAssets — ARTEX
	// has one admin session, not per-user accounts, so there is no username to
	// resolve from the request beyond that.
	it, err := ks.Create(r.Context(), ragstore.Item{
		Type: req.Type, Title: req.Title, Content: req.Content, Tags: req.Tags, Source: req.Source, CreatedBy: "api",
	})
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, http.StatusCreated, knowledgeItemFromStore(it))
}

// =====================================================================
// GET /api/knowledge-base/{id}
// =====================================================================

func (s *Server) getKnowledgeItem(w http.ResponseWriter, r *http.Request) {
	ks := s.knowledgeStore()
	if ks == nil {
		writeErr(w, 503, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "invalid id")
		return
	}
	it, err := ks.Get(r.Context(), id)
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, 404, "knowledge item not found")
		return
	}
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	writeJSON(w, 200, knowledgeItemFromStore(it))
}

// =====================================================================
// PUT /api/knowledge-base/{id}
// =====================================================================

func (s *Server) updateKnowledgeItem(w http.ResponseWriter, r *http.Request) {
	ks := s.knowledgeStore()
	if ks == nil {
		writeErr(w, 503, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "invalid id")
		return
	}
	var req knowledgeMutationRequest
	if !decodeCompanyMutationRequest(w, r, &req) {
		return
	}
	it, err := ks.Update(r.Context(), id, ragstore.Item{
		Type: req.Type, Title: req.Title, Content: req.Content, Tags: req.Tags, Source: req.Source,
	})
	if errors.Is(err, sql.ErrNoRows) {
		writeErr(w, 404, "knowledge item not found")
		return
	}
	if err != nil {
		writeErr(w, http.StatusBadRequest, err.Error())
		return
	}
	writeJSON(w, 200, knowledgeItemFromStore(it))
}

// =====================================================================
// DELETE /api/knowledge-base/{id}
// =====================================================================

func (s *Server) deleteKnowledgeItem(w http.ResponseWriter, r *http.Request) {
	ks := s.knowledgeStore()
	if ks == nil {
		writeErr(w, 503, "database unavailable")
		return
	}
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil {
		writeErr(w, 400, "invalid id")
		return
	}
	deleted, err := ks.Delete(r.Context(), id)
	if err != nil {
		writeErr(w, 500, err.Error())
		return
	}
	if !deleted {
		writeErr(w, 404, "knowledge item not found")
		return
	}
	w.WriteHeader(http.StatusNoContent)
}
