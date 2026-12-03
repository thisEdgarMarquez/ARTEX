package ragstore

import (
	"context"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// testStore opens a real Postgres-backed Store, skipping the test if PG is
// unavailable in this environment — same convention as agent.testDB /
// db_test.go's testDSN.
func testStore(t *testing.T) *Store {
	t.Helper()
	dsn, _, err := db.DSN()
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	d, err := db.Open(dsn)
	if err != nil {
		db.SkipPGUnavailable(t, err)
	}
	t.Cleanup(func() { d.Close() })
	return New(d.DB)
}

func TestCreateGetUpdateDeleteRoundTrip(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	created, err := s.Create(ctx, Item{
		Type:    "vulnerability_report",
		Title:   "SQLi in login form",
		Content: "## Summary\nSQL injection via the username field.\n## Impact\nFull database read.",
		Tags:    []string{"sqli", "web"},
		Source:  "engagement-123",
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	if created.ID == 0 {
		t.Fatal("Create: id not assigned")
	}
	t.Cleanup(func() { s.Delete(context.Background(), created.ID) })

	got, err := s.Get(ctx, created.ID)
	if err != nil {
		t.Fatalf("Get: %v", err)
	}
	if got.Title != created.Title || len(got.Tags) != 2 {
		t.Fatalf("Get = %+v, want title %q and 2 tags", got, created.Title)
	}

	updated, err := s.Update(ctx, created.ID, Item{
		Type:    "vulnerability_report",
		Title:   "SQLi in login form (confirmed)",
		Content: "## Summary\nConfirmed SQL injection via the username field.",
		Tags:    []string{"sqli"},
	})
	if err != nil {
		t.Fatalf("Update: %v", err)
	}
	if updated.Title != "SQLi in login form (confirmed)" || len(updated.Tags) != 1 {
		t.Fatalf("Update = %+v", updated)
	}

	items, total, err := s.List(ctx, ListFilter{Type: "vulnerability_report", Tag: "sqli"}, 10, 0)
	if err != nil {
		t.Fatalf("List: %v", err)
	}
	found := false
	for _, it := range items {
		if it.ID == created.ID {
			found = true
		}
	}
	if !found || total == 0 {
		t.Fatalf("List did not return the created item: items=%+v total=%d", items, total)
	}

	deleted, err := s.Delete(ctx, created.ID)
	if err != nil || !deleted {
		t.Fatalf("Delete: deleted=%v err=%v", deleted, err)
	}
	if _, err := s.Get(ctx, created.ID); err == nil {
		t.Fatal("Get after Delete: want error, got none")
	}
}

func TestSearchRecallAndRerank(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	sqli, err := s.Create(ctx, Item{
		Type:    "vulnerability_report",
		Title:   "SQLi in login form",
		Content: "## Summary\nSQL injection found in the login form username parameter, confirmed with a boolean-based payload.\n## Impact\nFull database read access.",
		Tags:    []string{"sqli"},
	})
	if err != nil {
		t.Fatalf("Create sqli: %v", err)
	}
	t.Cleanup(func() { s.Delete(context.Background(), sqli.ID) })

	xss, err := s.Create(ctx, Item{
		Type:    "vulnerability_report",
		Title:   "Reflected XSS in search box",
		Content: "## Summary\nReflected cross-site scripting in the search box query parameter.\n## Impact\nSession token theft via crafted link.",
		Tags:    []string{"xss"},
	})
	if err != nil {
		t.Fatalf("Create xss: %v", err)
	}
	t.Cleanup(func() { s.Delete(context.Background(), xss.ID) })

	results, err := s.Search(ctx, "SQL injection login form", SearchFilter{}, 5)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	if len(results) == 0 {
		t.Fatal("Search: no results")
	}
	if results[0].ItemID != sqli.ID {
		t.Fatalf("Search top result = item %d (%q), want the SQLi report", results[0].ItemID, results[0].Title)
	}

	filtered, err := s.Search(ctx, "SQL injection login form", SearchFilter{Tags: []string{"xss"}}, 5)
	if err != nil {
		t.Fatalf("Search with tag filter: %v", err)
	}
	for _, r := range filtered {
		if r.ItemID == sqli.ID {
			t.Fatalf("tag filter xss leaked the sqli item: %+v", r)
		}
	}
}

func TestSearchMatchesTitleOnly(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	item, err := s.Create(ctx, Item{
		Type:    "vulnerability_report",
		Title:   "Gearboxxx misconfiguration exposes internal API",
		Content: "## Summary\nAn internal service was reachable without authentication.\n## Impact\nFull read access to internal records.",
		Tags:    []string{"internal-api"},
	})
	if err != nil {
		t.Fatalf("Create: %v", err)
	}
	t.Cleanup(func() { s.Delete(context.Background(), item.ID) })

	// "Gearboxxx" and the tag "internal-api" only appear in the title/tags,
	// never in the body — recall must index them too, not just content.
	for _, q := range []string{"Gearboxxx", "internal-api"} {
		results, err := s.Search(ctx, q, SearchFilter{}, 5)
		if err != nil {
			t.Fatalf("Search(%q): %v", q, err)
		}
		if len(results) == 0 || results[0].ItemID != item.ID {
			t.Fatalf("Search(%q) = %+v, want to find the item by its title/tags", q, results)
		}
	}
}

func TestSearchFallsBackToORWhenANDTooNarrow(t *testing.T) {
	s := testStore(t)
	ctx := t.Context()

	a, err := s.Create(ctx, Item{
		Type: "technique", Title: "Zzzqux technique", Content: "## Summary\nSomething about zzzqux only.",
	})
	if err != nil {
		t.Fatalf("Create a: %v", err)
	}
	t.Cleanup(func() { s.Delete(context.Background(), a.ID) })

	b, err := s.Create(ctx, Item{
		Type: "technique", Title: "Wwwcorge technique", Content: "## Summary\nSomething about wwwcorge only.",
	})
	if err != nil {
		t.Fatalf("Create b: %v", err)
	}
	t.Cleanup(func() { s.Delete(context.Background(), b.ID) })

	// No chunk contains both terms, so the AND-of-terms recall matches
	// nothing and Search must fall back to OR to find either item.
	results, err := s.Search(ctx, "zzzqux wwwcorge", SearchFilter{}, 5)
	if err != nil {
		t.Fatalf("Search: %v", err)
	}
	found := map[int64]bool{}
	for _, r := range results {
		found[r.ItemID] = true
	}
	if !found[a.ID] || !found[b.ID] {
		t.Fatalf("Search = %+v, want both items via OR fallback", results)
	}
}

func TestSearchEmptyQuery(t *testing.T) {
	s := testStore(t)
	results, err := s.Search(t.Context(), "   ", SearchFilter{}, 5)
	if err != nil || results != nil {
		t.Fatalf("Search(empty) = %+v, %v, want nil, nil", results, err)
	}
}
