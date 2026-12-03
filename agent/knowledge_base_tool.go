package agent

import (
	"context"
	"encoding/json"

	actool "github.com/Autumn-27/norma/tool"
)

// knowledgeBaseSearch is a read-only lexical search over the user's own
// knowledge base (vulnerability reports and techniques entered through the
// web UI) — distinct from knowledge_lookup, which searches the embedded
// ATT&CK/WSTG/CWE taxonomy. Backed by ragstore (tsvector recall + BM25
// rerank); wired at runtime via SetKnowledgeBaseSearch, so this file never
// imports package ragstore or the database directly.
func (t *ToolSet) knowledgeBaseSearch() actool.CoreTool {
	return readTool("knowledge_base_search",
		"Search the user's own knowledge base of past vulnerability reports and techniques (entered via the web UI). Use it to check whether a similar finding or technique was already documented, or to recall remediation/exploitation notes from a past engagement. Lexical search (BM25): matches on exact words, not paraphrase. Read-only.",
		obj(map[string]any{
			"query": str("search text, e.g. a vulnerability name, CVE id, technology or technique"),
			"type":  str("optional filter: vulnerability_report or technique"),
			"tags":  map[string]any{"type": "array", "items": map[string]any{"type": "string"}, "description": "optional tag filter (any match)"},
			"limit": intp("maximum matching chunks, default 10, max 50"),
		}, "query"),
		knowledgeBaseSearchRun)
}

func knowledgeBaseSearchRun(ctx context.Context, in json.RawMessage) (actool.Result, error) {
	var a struct {
		Query string   `json:"query"`
		Type  string   `json:"type"`
		Tags  []string `json:"tags"`
		Limit int      `json:"limit"`
	}
	if err := json.Unmarshal(in, &a); err != nil {
		return actool.Errorf("invalid input: " + err.Error()), nil
	}
	search := KnowledgeBaseSearch()
	if search == nil {
		return actool.Errorf("the knowledge base is unavailable in this environment"), nil
	}
	limit := a.Limit
	if limit <= 0 || limit > 50 {
		limit = 10
	}
	results, err := search(ctx, a.Query, a.Type, a.Tags, limit)
	if err != nil {
		return actool.Errorf(err.Error()), nil
	}
	return jsonResult(map[string]any{
		"query":   a.Query,
		"matches": results,
		"total":   len(results),
	})
}
