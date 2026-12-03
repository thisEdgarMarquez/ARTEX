package agent

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
)

func TestKnowledgeBaseSearchUnavailableWithNoHook(t *testing.T) {
	SetKnowledgeBaseSearch(nil)
	res, err := knowledgeBaseSearchRun(t.Context(), json.RawMessage(`{"query":"sqli"}`))
	if err != nil {
		t.Fatal(err)
	}
	if !res.IsError || !strings.Contains(res.Flatten(), "unavailable") {
		t.Fatalf("result = %q (isError=%v), want an unavailable error", res.Flatten(), res.IsError)
	}
}

func TestKnowledgeBaseSearchUsesInstalledHook(t *testing.T) {
	t.Cleanup(func() { SetKnowledgeBaseSearch(nil) })
	var gotQuery, gotType string
	var gotTags []string
	var gotLimit int
	SetKnowledgeBaseSearch(func(_ context.Context, query, typ string, tags []string, limit int) ([]KnowledgeSearchResult, error) {
		gotQuery, gotType, gotTags, gotLimit = query, typ, tags, limit
		return []KnowledgeSearchResult{{ItemID: 1, Title: "SQLi report", Content: "details"}}, nil
	})
	res, err := knowledgeBaseSearchRun(t.Context(), json.RawMessage(`{"query":"sqli login","type":"vulnerability_report","tags":["web"],"limit":3}`))
	if err != nil {
		t.Fatal(err)
	}
	if res.IsError {
		t.Fatalf("result = %q, want success", res.Flatten())
	}
	if gotQuery != "sqli login" || gotType != "vulnerability_report" || gotLimit != 3 || len(gotTags) != 1 || gotTags[0] != "web" {
		t.Fatalf("hook args = query=%q type=%q tags=%v limit=%d", gotQuery, gotType, gotTags, gotLimit)
	}
	if !strings.Contains(res.Flatten(), "SQLi report") {
		t.Fatalf("result = %q, want it to carry the hook's match", res.Flatten())
	}
}

func TestKnowledgeBaseSearchDefaultsLimit(t *testing.T) {
	t.Cleanup(func() { SetKnowledgeBaseSearch(nil) })
	var gotLimit int
	SetKnowledgeBaseSearch(func(_ context.Context, _, _ string, _ []string, limit int) ([]KnowledgeSearchResult, error) {
		gotLimit = limit
		return nil, nil
	})
	if _, err := knowledgeBaseSearchRun(t.Context(), json.RawMessage(`{"query":"x","limit":500}`)); err != nil {
		t.Fatal(err)
	}
	if gotLimit != 10 {
		t.Fatalf("limit = %d, want the clamp-to-default of 10 for an out-of-range request", gotLimit)
	}
}

func TestKnowledgeBaseSearchToolIsReadOnly(t *testing.T) {
	tool := (&ToolSet{}).knowledgeBaseSearch()
	if tool.Name() != "knowledge_base_search" {
		t.Fatalf("name = %q", tool.Name())
	}
	if !tool.IsReadOnly(nil) {
		t.Fatal("tool is not read-only")
	}
}
