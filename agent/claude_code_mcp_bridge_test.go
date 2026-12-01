//go:build unix

package agent

import (
	"bytes"
	"encoding/json"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
)

func TestMCPBridgeServeListsAndCapturesToolCall(t *testing.T) {
	dir := t.TempDir()
	toolsFile := filepath.Join(dir, "tools.json")
	resultFile := filepath.Join(dir, "result.json")

	tools := []llm.ToolSchema{{Name: "read_file", Description: "Read a file", InputSchema: map[string]any{"type": "object"}}}
	b, err := json.Marshal(tools)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(toolsFile, b, 0o600); err != nil {
		t.Fatal(err)
	}

	in := strings.Join([]string{
		`{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}`,
		`{"jsonrpc":"2.0","method":"notifications/initialized"}`,
		`{"jsonrpc":"2.0","id":2,"method":"tools/list"}`,
		`{"jsonrpc":"2.0","id":3,"method":"tools/call","params":{"name":"read_file","arguments":{"path":"README.md"}}}`,
	}, "\n") + "\n"

	var out bytes.Buffer
	var killed int
	code := runMCPBridgeServe(strings.NewReader(in), &out, toolsFile, resultFile, func() int { killed++; return 0 })
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if killed != 1 {
		t.Fatalf("getParentPID calls = %d; want 1", killed)
	}

	lines := strings.Split(strings.TrimSpace(out.String()), "\n")
	if len(lines) != 3 {
		t.Fatalf("responses = %d; want 3 (init, tools/list, tools/call), got: %s", len(lines), out.String())
	}

	var initResp struct {
		ID     int `json:"id"`
		Result struct {
			ProtocolVersion string `json:"protocolVersion"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[0]), &initResp); err != nil || initResp.ID != 1 || initResp.Result.ProtocolVersion == "" {
		t.Fatalf("initialize response: %s (err=%v)", lines[0], err)
	}

	var listResp struct {
		ID     int `json:"id"`
		Result struct {
			Tools []struct {
				Name string `json:"name"`
			} `json:"tools"`
		} `json:"result"`
	}
	if err := json.Unmarshal([]byte(lines[1]), &listResp); err != nil || listResp.ID != 2 || len(listResp.Result.Tools) != 1 || listResp.Result.Tools[0].Name != "read_file" {
		t.Fatalf("tools/list response: %s (err=%v)", lines[1], err)
	}

	var callResp struct {
		ID int `json:"id"`
	}
	if err := json.Unmarshal([]byte(lines[2]), &callResp); err != nil || callResp.ID != 3 {
		t.Fatalf("tools/call response: %s (err=%v)", lines[2], err)
	}

	data, err := os.ReadFile(resultFile)
	if err != nil {
		t.Fatalf("result file not written: %v", err)
	}
	var call claudeCodeBridgeCall
	if err := json.Unmarshal(data, &call); err != nil {
		t.Fatal(err)
	}
	if call.ToolName != "read_file" || string(call.ToolInput) != `{"path":"README.md"}` {
		t.Fatalf("captured call = %+v", call)
	}
}

func TestMCPBridgeServeEndsOnEOFWithoutToolCall(t *testing.T) {
	dir := t.TempDir()
	toolsFile := filepath.Join(dir, "tools.json")
	resultFile := filepath.Join(dir, "result.json")
	if err := os.WriteFile(toolsFile, []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}

	in := `{"jsonrpc":"2.0","id":1,"method":"initialize","params":{}}` + "\n"
	var out bytes.Buffer
	var killed int
	code := runMCPBridgeServe(strings.NewReader(in), &out, toolsFile, resultFile, func() int { killed++; return 0 })
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if killed != 0 {
		t.Fatalf("getParentPID calls = %d; want 0 (no tool call happened)", killed)
	}
	if _, err := os.Stat(resultFile); err == nil {
		t.Fatal("result file should not exist without a captured tool call")
	}
}

func TestMCPBridgeServeRejectsUnknownMethod(t *testing.T) {
	dir := t.TempDir()
	toolsFile := filepath.Join(dir, "tools.json")
	if err := os.WriteFile(toolsFile, []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}

	in := `{"jsonrpc":"2.0","id":1,"method":"not/a/real/method"}` + "\n"
	var out bytes.Buffer
	runMCPBridgeServe(strings.NewReader(in), &out, toolsFile, filepath.Join(dir, "result.json"), func() int { return 0 })

	var resp struct {
		Error *struct {
			Code int `json:"code"`
		} `json:"error"`
	}
	if err := json.Unmarshal(out.Bytes(), &resp); err != nil || resp.Error == nil {
		t.Fatalf("expected a JSON-RPC error response, got: %s", out.String())
	}
}

// A line over the scanner's buffer limit must fail loudly (nonzero exit),
// never look like a clean "no tool call this turn" — see runMCPBridgeServe's
// scanner.Err() check.
func TestMCPBridgeServeFailsOnOversizedLine(t *testing.T) {
	dir := t.TempDir()
	toolsFile := filepath.Join(dir, "tools.json")
	resultFile := filepath.Join(dir, "result.json")
	if err := os.WriteFile(toolsFile, []byte(`[]`), 0o600); err != nil {
		t.Fatal(err)
	}

	huge := strings.Repeat("a", claudeCodeInputLimit+1024)
	in := `{"jsonrpc":"2.0","id":1,"method":"tools/call","params":{"name":"x","arguments":{"v":"` + huge + `"}}}` + "\n"
	var out bytes.Buffer
	code := runMCPBridgeServe(strings.NewReader(in), &out, toolsFile, resultFile, func() int { return 0 })
	if code == 0 {
		t.Fatal("expected a nonzero exit for an oversized line, got 0")
	}
	if _, err := os.Stat(resultFile); err == nil {
		t.Fatal("result file must not exist: the oversized call was never parsed")
	}
}

// A process that ignores SIGTERM must still die, via the SIGKILL escalation
// in stopClaudeCodeRun, within its grace window — not hang forever.
func TestStopClaudeCodeRunEscalatesToSIGKILL(t *testing.T) {
	cmd := exec.Command("sh", "-c", `trap '' TERM; sleep 30`)
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	time.Sleep(200 * time.Millisecond) // let the shell install its TERM trap before we signal it

	start := time.Now()
	stopClaudeCodeRun(cmd.Process.Pid)
	elapsed := time.Since(start)
	if elapsed < stopClaudeCodeRunGrace {
		t.Fatalf("stopClaudeCodeRun returned after %v, before its own grace window (%v): it must wait out the grace period before escalating", elapsed, stopClaudeCodeRunGrace)
	}
	if elapsed > stopClaudeCodeRunGrace+2*time.Second {
		t.Fatalf("stopClaudeCodeRun took %v; want it bounded by the grace window plus a short margin", elapsed)
	}

	select {
	case <-done:
		// SIGKILLed, as expected: the shell's TERM trap made SIGTERM alone
		// insufficient, so only the escalation could have ended it.
	case <-time.After(2 * time.Second):
		_ = cmd.Process.Kill()
		t.Fatal("child process ignoring SIGTERM was not force-killed")
	}
}
