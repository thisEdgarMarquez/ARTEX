package agent

import (
	"context"
	"fmt"
	"log/slog"
	"os"
	"sort"
	"strconv"
	"strings"

	"github.com/Autumn-27/artex/bm25"
	actool "github.com/Autumn-27/norma/tool"
)

// Tool RAG: a lexical PROJECTION of an agent's already-bound tool list. It runs in
// AugmentTools after ToolResolve (binding + enabled filters), so it only ever
// removes tools from that list: it cannot add an unbound or disabled tool, never
// rewrites a description or schema, and never reads the database. Off by default.

const (
	toolRAGEnv        = "ARTEX_TOOL_RAG"      // "1"/"true"/"on"/"yes" enables; anything else (incl. unset) = off
	toolRAGTopKEnv    = "ARTEX_TOOL_RAG_TOPK" // non-core tools kept; default toolRAGDefaultK
	toolRAGDefaultK   = 12
	toolRAGMinCatalog = 20 // smaller catalogs are passed through whole
)

// toolRAGCore is always kept when bound and never counts against k.
// knowledge_lookup/knowledge_base_search are here so the projection can never
// silently drop a knowledge-retrieval tool just because the round's query
// text doesn't share vocabulary with the tool's own name/description — the
// one case this projection exists for is exactly the one that would hide it.
var toolRAGCore = map[string]bool{
	"record_fact": true, "insert_assets": true, "report_finding": true, "list_findings": true,
	"graph_overview": true, "node_detail": true, "add_intent": true, "steer_work": true,
	"ask_operator": true, "prove_goal": true, "goal_met": true, "list_assets": true, "lease_status": true, "wait_for_lease": true, "task_brief": true,
	"knowledge_lookup": true, "knowledge_base_search": true,
}

type toolQueryKey struct{}

// WithToolQuery attaches the retrieval query (goal + current intent/round summary)
// read by AugmentTools. No query = no projection.
func WithToolQuery(ctx context.Context, q string) context.Context {
	return context.WithValue(ctx, toolQueryKey{}, q)
}

// ToolScorer returns one relevance score per tool (same order as tools); higher is
// more relevant. It must be pure: no network, no database.
type ToolScorer func(query string, tools []actool.CoreTool) ([]float64, error)

// projectTools keeps the tools in keep (core / harness / deferred names) plus the
// k best-scoring other tools, preserving the input order. It falls back to the full
// list (projected=false) on an empty query, a catalog under toolRAGMinCatalog, or a
// scorer error.
func projectTools(query string, tools []actool.CoreTool, keep map[string]bool, k int, score ToolScorer) (out []actool.CoreTool, projected bool, err error) {
	if strings.TrimSpace(query) == "" || len(tools) < toolRAGMinCatalog {
		return tools, false, nil
	}
	var cands []actool.CoreTool
	for _, t := range tools {
		if !keep[t.Name()] {
			cands = append(cands, t)
		}
	}
	ranked, err := rankTools(query, cands, score)
	if err != nil {
		return tools, false, err
	}
	sel := map[string]bool{}
	for i := 0; i < len(ranked) && i < k; i++ {
		sel[ranked[i].Name()] = true
	}
	for _, t := range tools {
		if keep[t.Name()] || sel[t.Name()] {
			out = append(out, t)
		}
	}
	return out, true, nil
}

// rankTools orders tools by score descending, ties broken by name ascending.
func rankTools(query string, tools []actool.CoreTool, score ToolScorer) ([]actool.CoreTool, error) {
	scores, err := score(query, tools)
	if err == nil && len(scores) != len(tools) {
		err = fmt.Errorf("scorer returned %d scores for %d tools", len(scores), len(tools))
	}
	if err != nil {
		return nil, err
	}
	idx := make([]int, len(tools))
	for i := range idx {
		idx[i] = i
	}
	sort.SliceStable(idx, func(a, b int) bool {
		if sa, sb := scores[idx[a]], scores[idx[b]]; sa != sb {
			return sa > sb
		}
		return tools[idx[a]].Name() < tools[idx[b]].Name()
	})
	out := make([]actool.CoreTool, len(idx))
	for i, j := range idx {
		out[i] = tools[j]
	}
	return out, nil
}

// bm25Score is the default ToolScorer: it builds one document string per tool
// (name + description + parameter names) and delegates the actual Okapi BM25
// ranking to the shared bm25 package (also used by the knowledge-base
// retrieval rerank).
func bm25Score(query string, tools []actool.CoreTool) ([]float64, error) {
	docs := make([]string, len(tools))
	for i, t := range tools {
		text := t.Name() + " " + t.Description()
		if props, ok := t.InputSchema()["properties"].(map[string]any); ok {
			for p := range props {
				text += " " + p
			}
		}
		docs[i] = text
	}
	return bm25.Score(query, docs)
}

// toolRAGKeep: names never hidden by the projection — the core set, the harness
// tools every agent relies on (file/shell tools, interactive shell, Skill
// meta-tool), and deferred tools (schemas already withheld; dropping them would
// desync the deferred block and the skill unlock gate).
func toolRAGKeep(deferred []string) map[string]bool {
	keep := map[string]bool{"Skill": true}
	for n := range toolRAGCore {
		keep[n] = true
	}
	for _, t := range append(actool.DefaultTools(), actool.ShellSessionTools()...) {
		keep[t.Name()] = true
	}
	for _, n := range deferred {
		keep[n] = true
	}
	return keep
}

// applyToolRAG is the AugmentTools hook. Off unless ARTEX_TOOL_RAG is enabled.
func applyToolRAG(ctx context.Context, agentKey string, tools []actool.CoreTool, deferred []string, score ToolScorer) []actool.CoreTool {
	switch strings.ToLower(strings.TrimSpace(os.Getenv(toolRAGEnv))) {
	case "1", "true", "on", "yes":
	default:
		return tools
	}
	k, kerr := strconv.Atoi(strings.TrimSpace(os.Getenv(toolRAGTopKEnv)))
	if kerr != nil || k <= 0 {
		k = toolRAGDefaultK
	}
	query, _ := ctx.Value(toolQueryKey{}).(string)
	out, projected, err := projectTools(query, tools, toolRAGKeep(deferred), k, score)
	if err != nil {
		slog.Warn("[tool-rag] scoring failed, using full catalog", "agent", agentKey, "tools", len(tools), "err", err)
	} else if !projected {
		slog.Info("[tool-rag] using full catalog (empty query or under threshold)", "agent", agentKey, "tools", len(tools), "min_catalog", toolRAGMinCatalog)
	} else {
		names := make([]string, len(out))
		for i, t := range out {
			names[i] = t.Name()
		}
		slog.Info("[tool-rag] selected tools", "agent", agentKey, "selected", len(out), "total", len(tools), "names", strings.Join(names, ", "))
	}
	return out
}
