import { createInitialKnowledgePageState, knowledgePageReducer } from "./knowledge-page.reducer.ts";
import assert from "node:assert/strict";
import test from "node:test";

const reduce = (actions, state = createInitialKnowledgePageState()) => actions.reduce(knowledgePageReducer, state);

const item = {
  id: 7,
  type: "technique",
  title: "SUID privilege escalation",
  content: "# SUID\nFind binaries with the SUID bit set.",
  tags: ["linux", "privesc"],
  source: "internal",
  created_at: "2026-01-01T00:00:00Z",
  updated_at: "2026-01-01T00:00:00Z",
};

test("filter change resets to the first page", () => {
  const s = reduce([
    { type: "pagination/pageChanged", page: 3 },
    { type: "filterChanged", patch: { type: "technique" } },
  ]);
  assert.equal(s.filters.type, "technique");
  assert.equal(s.pagination.page, 1);
});

test("search is debounced into query, trimmed", () => {
  const s = reduce([{ type: "filterChanged", patch: { search: "  suid  " } }, { type: "searchDebounced" }]);
  assert.equal(s.filters.search, "  suid  ");
  assert.equal(s.filters.query, "suid");
});

test("opening the form with an item populates the buffer; without one it resets", () => {
  const opened = reduce([{ type: "formOpened", item }]);
  assert.equal(opened.form.open, true);
  assert.equal(opened.form.editingId, 7);
  assert.equal(opened.form.title, item.title);
  assert.equal(opened.form.tagsText, "linux, privesc");
  assert.equal(opened.form.source, "internal");

  const created = reduce([{ type: "formOpened" }], opened);
  assert.equal(created.form.open, true);
  assert.equal(created.form.editingId, null);
  assert.equal(created.form.title, "");
});

test("closing the form resets its buffer entirely", () => {
  const s = reduce([{ type: "formOpened", item }, { type: "formClosed" }]);
  assert.equal(s.form.open, false);
  assert.equal(s.form.editingId, null);
  assert.equal(s.form.title, "");
});

test("formChanged merges a patch without touching open/editingId", () => {
  const s = reduce([
    { type: "formOpened", item },
    { type: "formChanged", patch: { title: "New title" } },
  ]);
  assert.equal(s.form.title, "New title");
  assert.equal(s.form.editingId, 7);
  assert.equal(s.form.open, true);
});

test("deleteTargetChanged tracks the pending delete confirmation", () => {
  const s = reduce([{ type: "deleteTargetChanged", item }]);
  assert.equal(s.deleteTarget, item);
  const cleared = reduce([{ type: "deleteTargetChanged", item: null }], s);
  assert.equal(cleared.deleteTarget, null);
});

test("list and request actions route through the shared slices", () => {
  const s = reduce([
    { type: "list/loaded", items: [item], total: 1 },
    { type: "list/loadFinished" },
    { type: "request/started", key: "save" },
  ]);
  assert.deepEqual(s.list.items, [item]);
  assert.equal(s.list.total, 1);
  assert.equal(s.list.loaded, true);
  assert.equal(s.requests.save.pending, true);
});
