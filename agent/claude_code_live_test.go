package agent

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/Autumn-27/norma/llm"
)

// These tests hit the real `claude` CLI and your actual claude.ai subscription
// (real network calls, real usage). They never run by default: set
// ARTEX_CLAUDE_CODE_LIVE_TEST=1 to opt in, after `claude auth login`. They
// exist to verify the MCP bridge (agent/claude_code_mcp_bridge.go) end to end
// against the real CLI, not just against stubs.
func skipUnlessLiveClaudeCode(t *testing.T) {
	t.Helper()
	if os.Getenv("ARTEX_CLAUDE_CODE_LIVE_TEST") != "1" {
		t.Skip("set ARTEX_CLAUDE_CODE_LIVE_TEST=1 to run against the real claude CLI and your subscription")
	}
	// os.Executable() inside `go test`'s own binary resolves to that ephemeral
	// test binary, which has none of cmd/artex's __artex-mcp-bridge-serve
	// dispatch — the real deployed artex binary is what must be pointed at.
	// Build it once per test binary run and point every claude-code provider
	// at it via ARTEX_MCP_BRIDGE_SELF_EXE (agent/claude_code.go).
	t.Setenv("ARTEX_MCP_BRIDGE_SELF_EXE", claudeCodeLiveTestBinary(t))
}

// Rebuilt per test (not cached across tests): t.TempDir() is cleaned up when
// the test that created it ends, so a path cached from an earlier test would
// dangle for a later one.
func claudeCodeLiveTestBinary(t *testing.T) string {
	t.Helper()
	out := filepath.Join(t.TempDir(), "artex-live-test-bin")
	cmd := exec.Command("go", "build", "-o", out, "github.com/Autumn-27/artex/cmd/artex")
	cmd.Dir = ".."
	if output, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("build cmd/artex for live test: %v\n%s", err, output)
	}
	return out
}

func TestClaudeCodeLiveToolCallViaRealMCP(t *testing.T) {
	skipUnlessLiveClaudeCode(t)
	provider, err := NewClaudeCodeProvider("sonnet", "", "")
	if err != nil {
		t.Fatalf("NewClaudeCodeProvider: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	req := llm.CompletionRequest{
		System: []string{"You are a tool-calling test harness. Always use a tool when one fits the request; never answer from your own knowledge when a matching tool exists."},
		Messages: []llm.Message{
			llm.UserText("What is the weather in Paris? You must call the get_weather tool to answer; do not guess."),
		},
		Tools: []llm.ToolSchema{{
			Name:        "get_weather",
			Description: "Get the current weather for a city.",
			InputSchema: map[string]any{
				"type":       "object",
				"properties": map[string]any{"city": map[string]any{"type": "string"}},
				"required":   []any{"city"},
			},
		}},
	}
	msg, stop, _, err := provider.Complete(ctx, req)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	t.Logf("stop=%q content=%+v", stop, msg.Content)
	if stop != "tool_use" {
		t.Fatalf("stop = %q; want %q (model replied: %q)", stop, "tool_use", msg.Text())
	}
	uses := msg.ToolUses()
	if len(uses) != 1 {
		t.Fatalf("tool uses = %d; want 1: %+v", len(uses), uses)
	}
	if uses[0].Name != "get_weather" {
		t.Fatalf("tool name = %q; want get_weather", uses[0].Name)
	}
	if !strings.Contains(strings.ToLower(string(uses[0].Input)), "paris") {
		t.Fatalf("tool input doesn't mention Paris: %s", uses[0].Input)
	}
	t.Logf("real MCP tool call captured: %s(%s)", uses[0].Name, uses[0].Input)
}

func TestClaudeCodeLivePlainTextReply(t *testing.T) {
	skipUnlessLiveClaudeCode(t)
	provider, err := NewClaudeCodeProvider("sonnet", "", "")
	if err != nil {
		t.Fatalf("NewClaudeCodeProvider: %v", err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	req := llm.CompletionRequest{
		System: []string{"You are a terse test harness. Reply with exactly the digits 42 and nothing else."},
		Messages: []llm.Message{
			llm.UserText("Reply with exactly: 42"),
		},
	}
	msg, stop, _, err := provider.Complete(ctx, req)
	if err != nil {
		t.Fatalf("Complete: %v", err)
	}
	t.Logf("stop=%q text=%q", stop, msg.Text())
	if stop != "end_turn" {
		t.Fatalf("stop = %q; want end_turn", stop)
	}
	if !strings.Contains(msg.Text(), "42") {
		t.Fatalf("reply = %q; want it to contain 42", msg.Text())
	}
}
