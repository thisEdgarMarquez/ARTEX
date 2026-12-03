package agent

import (
	"context"
	"sync"
)

// KnowledgeSearchResult mirrors ragstore.SearchResult without agent importing
// package ragstore directly: the hook below is wired from server/assembly.go,
// which already imports both, keeping ragstore (Postgres-backed) out of the
// agent package's own dependency graph — same reasoning as ToolResolveFunc.
type KnowledgeSearchResult struct {
	ItemID         int64    `json:"item_id"`
	Title          string   `json:"title"`
	Type           string   `json:"type"`
	Tags           []string `json:"tags"`
	SectionHeading string   `json:"section_heading"`
	Content        string   `json:"content"`
	Score          float64  `json:"score"`
}

// KnowledgeBaseSearchFunc is the knowledge_base_search hook: given a query and
// optional type/tags filters, return the best-matching chunks of the user's
// own knowledge base (vulnerability reports / techniques). Wired in
// server/assembly.go to ragstore.Store.Search, same pattern as
// SetToolResolve / SetFindingTrafficBindingEnabled. nil = the tool reports
// the knowledge base as unavailable instead of panicking (e.g. construction
// of the built-in tool catalog, which uses a database-less ToolSet).
type KnowledgeBaseSearchFunc func(ctx context.Context, query, typ string, tags []string, limit int) ([]KnowledgeSearchResult, error)

var (
	knowledgeBaseMu     sync.RWMutex
	knowledgeBaseSearch KnowledgeBaseSearchFunc
)

// SetKnowledgeBaseSearch installs (or, with nil, removes) the knowledge base
// search hook.
func SetKnowledgeBaseSearch(f KnowledgeBaseSearchFunc) {
	knowledgeBaseMu.Lock()
	knowledgeBaseSearch = f
	knowledgeBaseMu.Unlock()
}

// KnowledgeBaseSearch returns the current hook, or nil when none is set.
func KnowledgeBaseSearch() KnowledgeBaseSearchFunc {
	knowledgeBaseMu.RLock()
	defer knowledgeBaseMu.RUnlock()
	return knowledgeBaseSearch
}
