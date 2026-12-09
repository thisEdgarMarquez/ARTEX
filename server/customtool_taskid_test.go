package server

import (
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/Autumn-27/artex/db"
)

// A custom http tool's {task_id} placeholder is filled from the running
// task's own id (via intercept.TargetScopeFromContext), overriding whatever
// value the model's tool call supplied -- a copy of "Task: #<id>" the model
// read from its own context is not trusted over the authoritative one.
func TestCustomHTTPToolAutoInjectsTaskID(t *testing.T) {
	g := newGateServer(t)
	task := g.newTask(t, db.TaskCreateOptions{})

	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)

	tool := g.s.buildCustomTool(&db.Tool{Key: "probe_taskid", Kind: "http",
		Exec: execJSON(t, map[string]any{"method": "POST", "url": srv.URL, "body": `{"task_id":"{task_id}"}`})})

	out, isErr := callTool(t, tool, gatedCtx(task, 0), `{"task_id":"WRONG"}`, nil)
	if isErr {
		t.Fatalf("call error: %s", out)
	}
	want := `"task_id":"` + task.ID + `"`
	if !strings.Contains(string(gotBody), want) {
		t.Fatalf("request body = %s, want %s (the real task id, not the model's guess)", gotBody, want)
	}
}

// With no TargetScope on ctx at all (no task), the model's own value passes
// through untouched -- there is nothing to override it with.
func TestCustomHTTPToolKeepsModelTaskIDWithoutRealTask(t *testing.T) {
	g := newGateServer(t)

	var gotBody []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotBody, _ = io.ReadAll(r.Body)
		w.Write([]byte("ok"))
	}))
	t.Cleanup(srv.Close)

	tool := g.s.buildCustomTool(&db.Tool{Key: "probe_taskid", Kind: "http",
		Exec: execJSON(t, map[string]any{"method": "POST", "url": srv.URL, "body": `{"task_id":"{task_id}"}`})})

	out, isErr := callTool(t, tool, t.Context(), `{"task_id":"from-model"}`, nil)
	if isErr {
		t.Fatalf("call error: %s", out)
	}
	if !strings.Contains(string(gotBody), `"task_id":"from-model"`) {
		t.Fatalf("request body = %s, want the model's own task_id kept", gotBody)
	}
}
