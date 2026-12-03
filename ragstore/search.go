package ragstore

import (
	"context"
	"fmt"
	"sort"
	"strings"

	"github.com/Autumn-27/artex/bm25"
)

// recallLimit is how many candidate chunks the tsvector/GIN stage hands to
// the BM25 rerank. At ~15k-35k chunks (the knowledge base's real scale),
// loading every chunk into Go per query is wasted work once most of them
// share no term with the query; Postgres does cheap, index-backed recall,
// and BM25 does the precise rerank over a small candidate set instead.
const recallLimit = 300

// searchMaxLimit caps the limit a caller can request, independent of
// recallLimit. The only caller today (agent/knowledge_base_tool.go) already
// clamps to 50 before calling Search; this is defense in depth for any
// future direct caller of the package.
const searchMaxLimit = 50

// andRecallMinCandidates: below this many candidates, an AND-of-terms
// tsquery is too narrow to trust (e.g. a query whose words don't all land
// in the same chunk) — recall falls back to OR for that query.
const andRecallMinCandidates = 20

// SearchFilter narrows retrieval to a type and/or a set of tags (any match —
// an OR, same semantics as the UI's tag filter chips).
type SearchFilter struct {
	Type string
	Tags []string
}

// SearchResult is one retrieved chunk plus enough of its parent item's
// metadata that the agent isn't handed decontextualized text.
type SearchResult struct {
	ItemID         int64    `json:"item_id"`
	Title          string   `json:"title"`
	Type           string   `json:"type"`
	Tags           []string `json:"tags"`
	SectionHeading string   `json:"section_heading"`
	Content        string   `json:"content"`
	Score          float64  `json:"score"`
}

// Search does two-stage retrieval: Postgres tsvector recall (GIN-indexed,
// 'simple' config — no stemming) narrows knowledge_chunks to recallLimit
// candidates, then the shared bm25 package reranks those candidates' content
// against query for the final order. limit <= 0 defaults to 10; limit above
// searchMaxLimit is clamped to it.
//
// Recall tries an AND-of-terms tsquery first: with common pentest vocabulary
// ("acceso", "seguridad", ...), an OR-of-terms query can match most of the
// table, and Postgres correctly abandons the GIN index for a full seq scan
// at that selectivity — that's where tail latency came from at ~2500
// reports/~19k chunks. AND is far more selective (always index-backed) and
// covers the common case: a multi-word query whose terms co-occur in one
// chunk. Only when AND is too narrow (fewer than andRecallMinCandidates
// candidates — e.g. the query's words land in different chunks, or it's a
// single rare term) does Search fall back to the broader OR query.
func (s *Store) Search(ctx context.Context, query string, filter SearchFilter, limit int) ([]SearchResult, error) {
	if limit <= 0 {
		limit = 10
	} else if limit > searchMaxLimit {
		limit = searchMaxLimit
	}
	terms := bm25.Tokenize(query)
	if len(terms) == 0 {
		return nil, nil
	}

	candidates, err := s.recall(ctx, strings.Join(terms, " & "), filter)
	if err != nil {
		return nil, err
	}
	if len(candidates) < andRecallMinCandidates {
		candidates, err = s.recall(ctx, strings.Join(terms, " | "), filter)
		if err != nil {
			return nil, err
		}
	}
	if len(candidates) == 0 {
		return nil, nil
	}

	docs := make([]string, len(candidates))
	for i, c := range candidates {
		docs[i] = c.Title + " " + c.SectionHeading + " " + c.Content
	}
	scores, err := bm25.Score(query, docs)
	if err != nil {
		return nil, fmt.Errorf("rerank: %w", err)
	}
	for i := range candidates {
		candidates[i].Score = scores[i]
	}
	sort.SliceStable(candidates, func(i, j int) bool { return candidates[i].Score > candidates[j].Score })
	if len(candidates) > limit {
		candidates = candidates[:limit]
	}
	return candidates, nil
}

// recall runs the tsvector-filtered, ts_rank-ordered query for one tsquery
// string (an AND or OR join of terms — see Search) and returns up to
// recallLimit candidates.
func (s *Store) recall(ctx context.Context, tsquery string, filter SearchFilter) ([]SearchResult, error) {
	var where []string
	args := []any{tsquery}
	arg := func(v any) string {
		args = append(args, v)
		return fmt.Sprintf("$%d", len(args))
	}
	where = append(where, "kc.tsv @@ to_tsquery('simple', $1)")
	if t := strings.TrimSpace(filter.Type); t != "" {
		where = append(where, "ki.type = "+arg(t))
	}
	if len(filter.Tags) > 0 {
		where = append(where, "ki.tags && "+arg(marshalStringArray(filter.Tags))+"::text[]")
	}

	rows, err := s.db.QueryContext(ctx, `
SELECT kc.knowledge_item_id, ki.title, ki.type, array_to_json(ki.tags)::text,
       kc.section_heading, kc.content
FROM knowledge_chunks kc
JOIN knowledge_items ki ON ki.id = kc.knowledge_item_id
WHERE `+strings.Join(where, " AND ")+`
ORDER BY ts_rank(kc.tsv, to_tsquery('simple', $1)) DESC
LIMIT `+fmt.Sprintf("%d", recallLimit), args...)
	if err != nil {
		return nil, fmt.Errorf("recall: %w", err)
	}
	defer rows.Close()
	var candidates []SearchResult
	for rows.Next() {
		var c SearchResult
		var tagsJSON string
		if err := rows.Scan(&c.ItemID, &c.Title, &c.Type, &tagsJSON, &c.SectionHeading, &c.Content); err != nil {
			return nil, fmt.Errorf("scan recall candidate: %w", err)
		}
		c.Tags = unmarshalTags(tagsJSON)
		candidates = append(candidates, c)
	}
	return candidates, rows.Err()
}
