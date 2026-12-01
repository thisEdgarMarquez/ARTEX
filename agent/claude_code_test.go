package agent

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/Autumn-27/norma/llm"
)

// writeFakeBridgeCall simulates what the real MCP bridge subprocess
// (agent/claude_code_mcp_bridge.go) does on a native "tools/call": it locates
// the result file this Complete() call reserved (via the --mcp-config file
// passed to the CLI) and writes the captured call there, exactly as the real
// bridge would just before ending the CLI run.
func writeFakeBridgeCall(t *testing.T, args []string, toolName string, toolInput json.RawMessage) {
	t.Helper()
	idx := -1
	for i, a := range args {
		if a == "--mcp-config" {
			idx = i
			break
		}
	}
	if idx == -1 || idx+1 >= len(args) {
		t.Fatalf("missing --mcp-config in args: %v", args)
	}
	data, err := os.ReadFile(args[idx+1])
	if err != nil {
		t.Fatal(err)
	}
	var cfg struct {
		MCPServers map[string]struct {
			Env map[string]string `json:"env"`
		} `json:"mcpServers"`
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		t.Fatal(err)
	}
	srv, ok := cfg.MCPServers[claudeCodeMCPServerName]
	if !ok {
		t.Fatalf("mcp config missing %q server: %s", claudeCodeMCPServerName, data)
	}
	resultFile := srv.Env[envMCPBridgeResultFile]
	if resultFile == "" {
		t.Fatalf("mcp config missing %s", envMCPBridgeResultFile)
	}
	b, err := json.Marshal(claudeCodeBridgeCall{ToolName: toolName, ToolInput: toolInput})
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(resultFile, b, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestClaudeCodeToolRoundTrip(t *testing.T) {
	var inferenceArgs []string
	var inferenceInput string
	p := &claudeCodeProvider{model: "sonnet", run: func(_ context.Context, args []string, input string) ([]byte, error) {
		if len(args) > 1 && args[0] == "auth" {
			return []byte(`{"loggedIn":true,"authMethod":"claude.ai"}`), nil
		}
		inferenceArgs, inferenceInput = args, input
		writeFakeBridgeCall(t, args, "read_file", json.RawMessage(`{"path":"README.md"}`))
		// The real bridge ends the CLI run (SIGTERM) right after capturing the
		// call; the run error is expected and must not block the tool_use result.
		return nil, fmt.Errorf("signal: terminated")
	}}
	req := llm.CompletionRequest{
		System: []string{"You are a file reviewer."},
		Messages: []llm.Message{
			llm.UserText("Read the readme"),
		},
		Tools: []llm.ToolSchema{{Name: "read_file", Description: "Read a file", InputSchema: map[string]any{"type": "object"}}},
	}
	msg, stop, _, err := p.Complete(t.Context(), req)
	if err != nil {
		t.Fatal(err)
	}
	if stop != "tool_use" {
		t.Fatalf("stop=%q", stop)
	}
	if uses := msg.ToolUses(); len(uses) != 1 || uses[0].Name != "read_file" || string(uses[0].Input) != `{"path":"README.md"}` || uses[0].ID == "" {
		t.Fatalf("tool uses = %+v", uses)
	}
	for _, want := range []string{"--restricted", "--tools", "--setting-sources", "--strict-mcp-config", "--mcp-config", "--allowedTools", "--no-session-persistence", "--max-turns", "--system-prompt-file"} {
		if !containsString(inferenceArgs, want) {
			t.Errorf("CLI args missing %q: %v", want, inferenceArgs)
		}
	}
	for i, arg := range inferenceArgs {
		if arg == "--setting-sources" && (i+1 >= len(inferenceArgs) || inferenceArgs[i+1] != "") {
			t.Errorf("Claude Code must not load user, project, or local settings; args: %v", inferenceArgs)
		}
	}
	for i, arg := range inferenceArgs {
		if arg == "--max-turns" && (i+1 >= len(inferenceArgs) || inferenceArgs[i+1] != "8") {
			t.Errorf("want eight-turn budget; args: %v", inferenceArgs)
		}
		if arg == "--allowedTools" && (i+1 >= len(inferenceArgs) || inferenceArgs[i+1] != "mcp__"+claudeCodeMCPServerName+"__*") {
			t.Errorf("want allowedTools scoped to the artex MCP bridge; args: %v", inferenceArgs)
		}
	}
	if len(inferenceArgs) == 0 || !strings.Contains(inferenceArgs[len(inferenceArgs)-1], "stdin") {
		t.Fatalf("CLI invocation must include an explicit stdin prompt: %v", inferenceArgs)
	}
	var payload struct {
		Messages []llm.Message `json:"messages"`
	}
	if err := json.Unmarshal([]byte(inferenceInput), &payload); err != nil {
		t.Fatal(err)
	}
	if len(payload.Messages) != 1 || payload.Messages[0].Text() != "Read the readme" {
		t.Fatalf("input not preserved: %s", inferenceInput)
	}
}

func TestClaudeCodeStatusRequiresSubscriptionLogin(t *testing.T) {
	for _, tc := range []struct {
		method string
		want   bool
	}{
		{"claude.ai", true},
		{"api_key", false},
		{"third_party", false},
		{"none", false},
	} {
		t.Run(tc.method, func(t *testing.T) {
			got, err := claudeCodeLoginStatus(t.Context(), func(context.Context, []string, string) ([]byte, error) {
				return []byte(`{"loggedIn":true,"authMethod":"` + tc.method + `"}`), nil
			})
			if err != nil || got != tc.want {
				t.Fatalf("got %v, %v; want %v", got, err, tc.want)
			}
		})
	}
}

func TestClaudeCodeUsageLimitMarker(t *testing.T) {
	p := &claudeCodeProvider{model: "sonnet", run: func(_ context.Context, args []string, _ string) ([]byte, error) {
		if len(args) > 1 && args[0] == "auth" {
			return []byte(`{"loggedIn":true,"authMethod":"claude.ai"}`), nil
		}
		return []byte(`{"is_error":true,"result":"You've hit your session limit. It resets in 2 hours."}`), nil
	}}
	_, _, _, err := p.Complete(t.Context(), llm.CompletionRequest{Messages: []llm.Message{llm.UserText("hello")}})
	if err == nil || !strings.Contains(err.Error(), "claude_subscription_usage_limit_exceeded") {
		t.Fatalf("expected subscription limit marker, got %v", err)
	}
	if isClaudeSubscriptionLimit("rate limit: too many requests") {
		t.Fatal("ordinary rate limit misclassified as plan exhaustion")
	}
	if !isClaudeSubscriptionLimit("Third-party apps now draw from your extra usage") {
		t.Fatal("Claude extra-usage billing stop was not recognized")
	}
	if !isClaudeSubscriptionLimit("You're out of extra usage") {
		t.Fatal("Claude extra-usage exhaustion was not recognized")
	}
}

func TestClaudeCodeSuccessfulAnswerCanMentionUsageLimit(t *testing.T) {
	p := &claudeCodeProvider{model: "sonnet", run: func(_ context.Context, args []string, _ string) ([]byte, error) {
		if len(args) > 1 && args[0] == "auth" {
			return []byte(`{"loggedIn":true,"authMethod":"claude.ai"}`), nil
		}
		return []byte(`{"is_error":false,"result":"The message says usage limit reached."}`), nil
	}}
	msg, stop, _, err := p.Complete(t.Context(), llm.CompletionRequest{})
	if err != nil || stop != "end_turn" || msg.Text() != "The message says usage limit reached." {
		t.Fatalf("msg=%+v stop=%q err=%v", msg, stop, err)
	}
	a := llm.NewAccumulator()
	for event, err := range p.Stream(t.Context(), llm.CompletionRequest{}) {
		if err != nil {
			t.Fatal(err)
		}
		a.Add(event)
	}
	if a.StopReason != "end_turn" || a.Message().Text() != msg.Text() {
		t.Fatalf("stream result stop=%q message=%+v", a.StopReason, a.Message())
	}
}

func TestClaudeCodeStreamReassemblesToolUse(t *testing.T) {
	p := &claudeCodeProvider{model: "sonnet", run: func(_ context.Context, args []string, _ string) ([]byte, error) {
		if len(args) > 1 && args[0] == "auth" {
			return []byte(`{"loggedIn":true,"authMethod":"claude.ai"}`), nil
		}
		writeFakeBridgeCall(t, args, "read_file", json.RawMessage(`{"path":"README.md"}`))
		return nil, fmt.Errorf("signal: terminated")
	}}
	a := llm.NewAccumulator()
	for event, err := range p.Stream(t.Context(), llm.CompletionRequest{Tools: []llm.ToolSchema{{Name: "read_file"}}}) {
		if err != nil {
			t.Fatal(err)
		}
		a.Add(event)
	}
	msg := a.Message()
	if a.StopReason != "tool_use" || len(msg.ToolUses()) != 1 || msg.ToolUses()[0].Name != "read_file" {
		t.Fatalf("stop=%q message=%+v", a.StopReason, msg)
	}
}

func TestClaudeCodeRejectsUnknownTool(t *testing.T) {
	p := &claudeCodeProvider{model: "sonnet", run: func(_ context.Context, args []string, _ string) ([]byte, error) {
		if len(args) > 1 && args[0] == "auth" {
			return []byte(`{"loggedIn":true,"authMethod":"claude.ai"}`), nil
		}
		writeFakeBridgeCall(t, args, "made_up", json.RawMessage(`{}`))
		return nil, fmt.Errorf("signal: terminated")
	}}
	_, _, _, err := p.Complete(t.Context(), llm.CompletionRequest{Tools: []llm.ToolSchema{{Name: "read_file"}}})
	if err == nil || !strings.Contains(err.Error(), "unknown tool") {
		t.Fatalf("expected unknown tool error, got %v", err)
	}
}

func TestClaudeCodeScrubsAuthenticationOverrides(t *testing.T) {
	got := claudeCodeEnv([]string{
		"PATH=C:\\bin", "ANTHROPIC_API_KEY=secret", "claude_code_simple=1",
		"ANTHROPIC_BASE_URL=https://gateway.example", "CLAUDE_CODE_USE_BEDROCK=1",
		"CLAUDE_CODE_EFFORT_LEVEL=max",
		"NOT_ARTEX_KEPT=kept",
	})
	if len(got) != 2 || got[0] != "PATH=C:\\bin" || got[1] != "NOT_ARTEX_KEPT=kept" {
		t.Fatalf("unexpected child env: %v", got)
	}
}

// Regression test for a real secret-leak gap found during review: server's
// ScrubSecretEnv is the primary control (it unsets named ARTEX secrets from
// the whole process before any child can inherit them), but this bridge
// subprocess must not depend solely on that running first. A word-pattern
// denylist missed ARTEX_LLM_CUSTOM_HEADERS/PROXY/BASE_URL (none contain
// TOKEN/SECRET/PASSWORD/KEY/DSN, yet all three can carry credentials); since
// the claude-code CLI and its MCP bridge need no ARTEX_ variable at all
// (agent/claude_code_mcp_bridge.go's own two get injected through
// --mcp-config's "env" field, not inherited from this process), the fix drops
// every ARTEX_-prefixed name unconditionally rather than matching words.
func TestClaudeCodeEnvDropsAllARTEXVars(t *testing.T) {
	got := claudeCodeEnv([]string{
		"PATH=/bin",
		"ARTEX_RUNNER_TOKEN=sandbox-bearer-token",
		"ARTEX_PG_DSN=postgres://u:p@host/db",
		"ARTEX_PG_PASSWORD=hunter2",
		"ARTEX_SECRET_KEY=deadbeef",
		"ARTEX_LLM_API_KEY=sk-live",
		"ARTEX_LLM_CUSTOM_HEADERS=X-Example-Secret: s3cr3t",
		"ARTEX_LLM_PROXY=http://proxyuser:proxypass@proxy.internal:3128",
		"ARTEX_LLM_BASE_URL=https://apiuser:apipass@llm.internal/v1",
		"ARTEX_RUNNER_URL=http://artex-runner:8789",
		"ARTEX_TASK_ID=kept-but-still-dropped",
	})
	if len(got) != 1 || got[0] != "PATH=/bin" {
		t.Fatalf("unexpected child env: %v", got)
	}
}

func TestClaudeCodeEffortFromConfig(t *testing.T) {
	t.Setenv("ARTEX_CLAUDE_CODE_BIN", os.Args[0])
	for _, tc := range []struct {
		effort string
		want   bool
	}{
		{"", false},
		{"low", true},
		{"medium", true},
		{"high", true},
		{"xhigh", true},
		{"max", true},
	} {
		t.Run(tc.effort, func(t *testing.T) {
			provider, err := (Config{Format: FormatClaudeCode, Model: "sonnet", ReasoningEffort: tc.effort}).NewProvider()
			if err != nil {
				t.Fatal(err)
			}
			p, ok := provider.(*claudeCodeProvider)
			if !ok {
				t.Fatalf("provider=%T", provider)
			}
			if p.effort != tc.effort {
				t.Fatalf("effort=%q; want %q", p.effort, tc.effort)
			}
			p.run = func(_ context.Context, args []string, _ string) ([]byte, error) {
				if len(args) > 1 && args[0] == "auth" {
					return []byte(`{"loggedIn":true,"authMethod":"claude.ai"}`), nil
				}
				found := false
				for i, arg := range args {
					if arg == "--effort" {
						found = true
						if i+1 >= len(args) || args[i+1] != tc.effort {
							t.Errorf("effort args = %v", args)
						}
					}
				}
				if found != tc.want {
					t.Errorf("effort flag present = %v; want %v", found, tc.want)
				}
				return []byte(`{"is_error":false,"result":"OK"}`), nil
			}
			if _, _, _, err := p.Complete(t.Context(), llm.CompletionRequest{}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestClaudeCodeModelAndEffortValidation(t *testing.T) {
	t.Setenv("ARTEX_CLAUDE_CODE_BIN", os.Args[0])
	for _, model := range []string{"sonnet", "opus[1m]", "sonnet[1m]", "claude-sonnet-5-5", "claude-opus-4-8[1m]"} {
		if _, err := NewClaudeCodeProvider(model, "high", ""); err != nil {
			t.Fatalf("valid model %q rejected: %v", model, err)
		}
	}
	for _, model := range []string{"sonnet[2m]", "opus[bad]", "--model"} {
		if _, err := NewClaudeCodeProvider(model, "high", ""); err == nil {
			t.Fatalf("invalid model %q accepted", model)
		}
	}
	for _, effort := range []string{"ultracode", "auto", "extreme", "high --tools Bash"} {
		if _, err := NewClaudeCodeProvider("sonnet", effort, ""); err == nil {
			t.Fatalf("invalid effort %q accepted", effort)
		}
	}
}

func TestClaudeCodeListModelsInitializeOnly(t *testing.T) {
	var handshakeArgs []string
	var handshakeInput string
	run := func(_ context.Context, args []string, input string) ([]byte, error) {
		if len(args) > 1 && args[0] == "auth" {
			return []byte(`{"loggedIn":true,"authMethod":"claude.ai"}`), nil
		}
		handshakeArgs, handshakeInput = args, input
		return []byte("{\"type\":\"system\",\"subtype\":\"init\"}\n" +
			`{"type":"control_response","response":{"subtype":"success","response":{"models":[{"value":"default","resolvedModel":"claude-sonnet-5-5","displayName":"Sonnet 5.5","description":"Sonnet 5.5 · Daily coding"},{"value":"opus","resolvedModel":"claude-opus-4-8[1m]","displayName":"Opus 4.8 (1M context)","description":"Opus 4.8 · Complex tasks"},{"value":"malicious","resolvedModel":"--api-key=secret","displayName":"Unsafe"}]}}}` + "\n"), nil
	}
	models, err := claudeCodeListModels(t.Context(), run)
	if err != nil {
		t.Fatal(err)
	}
	if len(models) != 2 || models[0].ID != "claude-sonnet-5-5" || models[0].Label != "Sonnet 5.5" || models[1].ID != "claude-opus-4-8[1m]" {
		t.Fatalf("models=%+v", models)
	}
	if handshakeInput != "{\"type\":\"control_request\",\"request_id\":\"artex-model-picker\",\"request\":{\"subtype\":\"initialize\"}}\n" {
		t.Fatalf("unexpected handshake input: %q", handshakeInput)
	}
	for _, want := range []string{"-p", "--input-format", "stream-json", "--output-format", "--tools", "--setting-sources", "--strict-mcp-config", "--no-session-persistence"} {
		if !containsString(handshakeArgs, want) {
			t.Errorf("missing %q in %v", want, handshakeArgs)
		}
	}
	if containsString(handshakeArgs, "--json-schema") {
		t.Errorf("model picker must not send a model request: %v", handshakeArgs)
	}
}

func TestClaudeCodeListModelsFailsClosed(t *testing.T) {
	for _, tc := range []struct {
		name string
		out  string
	}{
		{"missing response", `{"type":"system","subtype":"init"}`},
		{"empty models", `{"type":"control_response","response":{"subtype":"success","response":{"models":[]}}}`},
		{"error with models", `{"type":"control_response","response":{"subtype":"error","response":{"models":[{"resolvedModel":"claude-sonnet-5-5"}]}}}`},
		{"invalid JSON", `not json`},
	} {
		t.Run(tc.name, func(t *testing.T) {
			models, err := claudeCodeListModels(t.Context(), func(_ context.Context, args []string, _ string) ([]byte, error) {
				if len(args) > 1 && args[0] == "auth" {
					return []byte(`{"loggedIn":true,"authMethod":"claude.ai"}`), nil
				}
				return []byte(tc.out), nil
			})
			if err == nil || len(models) != 0 {
				t.Fatalf("models=%+v err=%v", models, err)
			}
		})
	}
	if models, err := claudeCodeListModels(t.Context(), func(context.Context, []string, string) ([]byte, error) {
		return []byte(`{"loggedIn":false,"authMethod":"none"}`), nil
	}); err == nil || len(models) != 0 {
		t.Fatalf("logged-out result models=%+v err=%v", models, err)
	}
}

func TestClaudeCodeExitDiagnostics(t *testing.T) {
	for _, tc := range []struct {
		name     string
		category string
	}{
		{"auth", "auth"},
		{"network", "network"},
		{"rate-limit", "rate-limit"},
		{"model", "model"},
		{"context", "context"},
		{"max-turns", "max-turns"},
		{"auth-errors-array", "auth"},
		{"rate-limit-status-string", "rate-limit"},
		{"policy", "policy"},
		{"policy-403", "policy"},
		{"policy-stderr", "policy"},
		{"policy-prompt", "unknown"},
		{"mcp-bridge", "mcp-bridge"},
		{"unknown", "unknown"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			t.Setenv("CC_TEST_EXIT_CASE", tc.name)
			_, err := claudeCodeCommand(os.Args[0], "")(t.Context(), []string{"-test.run=^TestClaudeCodeExitHelper$"}, "")
			if err == nil || !strings.Contains(err.Error(), "category: "+tc.category) {
				t.Fatalf("exit diagnostic = %v; want category %q", err, tc.category)
			}
			for _, secret := range []string{"secret_token_123", "/private/secret/path"} {
				if strings.Contains(err.Error(), secret) {
					t.Fatalf("exit diagnostic leaked private CLI output: %v", err)
				}
			}
		})
	}
}

func TestClaudeCodeExitQuotaPreserved(t *testing.T) {
	for _, mode := range []string{"quota-stderr", "quota-stdout"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv("CC_TEST_EXIT_CASE", mode)
			out, err := claudeCodeCommand(os.Args[0], "")(t.Context(), []string{"-test.run=^TestClaudeCodeExitHelper$"}, "")
			if !isClaudeSubscriptionLimit(string(out)) {
				t.Fatalf("quota marker missing from CLI result: %s", out)
			}
			if mode == "quota-stderr" && err != nil {
				t.Fatalf("stderr quota should be normalized before returning: %v", err)
			}
			if err != nil && strings.Contains(err.Error(), "secret_token_123") {
				t.Fatalf("quota diagnostic leaked private CLI output: %v", err)
			}
		})
	}
}
func TestClaudeCodeExitHelper(t *testing.T) {
	switch os.Getenv("CC_TEST_EXIT_CASE") {
	case "auth":
		_, _ = os.Stdout.WriteString(`{"is_error":true,"subtype":"error_during_execution","result":"Authentication failed: secret_token_123 /private/secret/path"}`)
	case "network":
		_, _ = os.Stderr.WriteString("ECONNRESET: secret_token_123 /private/secret/path")
	case "rate-limit":
		_, _ = os.Stdout.WriteString(`{"is_error":true,"result":"rate_limit: too many requests; secret_token_123 /private/secret/path"}`)
	case "model":
		_, _ = os.Stdout.WriteString(`{"is_error":true,"error":{"type":"model_not_found","message":"secret_token_123 /private/secret/path"}}`)
	case "context":
		_, _ = os.Stderr.WriteString("maximum context length exceeded: secret_token_123 /private/secret/path")
	case "max-turns":
		_, _ = os.Stdout.WriteString(`{"is_error":true,"subtype":"error_max_turns","result":"secret_token_123 /private/secret/path"}`)
	case "quota-stderr":
		_, _ = os.Stderr.WriteString("You've hit your session limit. secret_token_123")
	case "quota-stdout":
		_, _ = os.Stdout.WriteString(`{"is_error":true,"result":"You've hit your session limit. secret_token_123"}`)
	case "auth-errors-array":
		_, _ = os.Stdout.WriteString(`{"is_error":true,"errors":[{"type":"authentication_failed","message":"secret_token_123 /private/secret/path"}]}`)
	case "rate-limit-status-string":
		_, _ = os.Stdout.WriteString(`{"is_error":true,"api_error_status":"429","result":"secret_token_123 /private/secret/path"}`)
	case "policy":
		_, _ = os.Stdout.WriteString(`{"is_error":true,"result":"content_filter: secret_token_123 /private/secret/path"}`)
	case "policy-403":
		_, _ = os.Stdout.WriteString(`{"is_error":true,"api_error_status":403,"result":"content_filter: secret_token_123 /private/secret/path"}`)
	case "policy-stderr":
		_, _ = os.Stderr.WriteString("content_filter: secret_token_123 /private/secret/path")
	case "policy-prompt":
		_, _ = os.Stdout.WriteString(`{"is_error":false,"result":"The user asked about a policy violation. secret_token_123 /private/secret/path"}`)
	case "mcp-bridge":
		_, _ = os.Stderr.WriteString("artex-mcp-bridge: read tools file: open /tmp/x: permission denied")
	case "print-config-dir":
		_, _ = os.Stdout.WriteString(os.Getenv("CLAUDE_CONFIG_DIR"))
		return
	case "unknown":
		_, _ = os.Stdout.WriteString("secret_token_123 /private/secret/path")
		_, _ = os.Stderr.WriteString("secret_token_123 /private/secret/path")
	default:
		return
	}
	os.Exit(1)
}
func containsString(xs []string, s string) bool {
	for _, x := range xs {
		if x == s {
			return true
		}
	}
	return false
}

func TestClaudeCodeChildEnvPinsConfigDir(t *testing.T) {
	env := []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/elsewhere", "ANTHROPIC_API_KEY=secret"}
	got := claudeCodeChildEnv(env, "/base/accounts/7")
	want := []string{"PATH=/bin", "CLAUDE_CONFIG_DIR=/base/accounts/7"}
	if strings.Join(got, "|") != strings.Join(want, "|") {
		t.Fatalf("env = %v; want %v", got, want)
	}
	// No account: the environment is only scrubbed, CLAUDE_CONFIG_DIR is kept.
	got = claudeCodeChildEnv(env, "")
	if strings.Join(got, "|") != "PATH=/bin|CLAUDE_CONFIG_DIR=/elsewhere" {
		t.Fatalf("default env = %v", got)
	}
}

func TestClaudeCodePassesConfigDirToChild(t *testing.T) {
	t.Setenv("CC_TEST_EXIT_CASE", "print-config-dir")
	t.Setenv("CLAUDE_CONFIG_DIR", "/ambient")
	args := []string{"-test.run=^TestClaudeCodeExitHelper$"}
	out, err := claudeCodeCommand(os.Args[0], "/acct/3")(t.Context(), args, "")
	if err != nil || !strings.Contains(string(out), "/acct/3") {
		t.Fatalf("account child saw %q, %v", out, err)
	}
	out, err = claudeCodeCommand(os.Args[0], "")(t.Context(), args, "")
	if err != nil || !strings.Contains(string(out), "/ambient") {
		t.Fatalf("default child saw %q, %v", out, err)
	}
}

func TestClaudeCodeConfigDirReachesEveryRun(t *testing.T) {
	// A shell stub, not os.Args[0]: re-running the test binary would take the
	// package's advisory lock a second time and hang when Postgres is reachable.
	stub := filepath.Join(t.TempDir(), "claude")
	if err := os.WriteFile(stub, []byte("#!/bin/sh\nprintf '%s' \"$CLAUDE_CONFIG_DIR\"\n"), 0o755); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ARTEX_CLAUDE_CODE_BIN", stub)
	provider, err := (Config{Format: FormatClaudeCode, Model: "sonnet", ClaudeConfigDir: "/acct/5"}).NewProvider()
	if err != nil {
		t.Fatal(err)
	}
	p := provider.(*claudeCodeProvider)
	out, err := p.run(t.Context(), nil, "")
	if err != nil || !strings.Contains(string(out), "/acct/5") {
		t.Fatalf("provider child saw %q, %v", out, err)
	}
}

func TestClaudeCodeSystemPromptDescribesRealToolCalling(t *testing.T) {
	path, err := writeClaudeCodeSystemPrompt([]string{"worker prompt"})
	if err != nil {
		t.Fatal(err)
	}
	defer os.Remove(path)
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	got := string(b)
	for _, want := range []string{"call one normally", "ARTEX executes the call", "worker prompt"} {
		if !strings.Contains(got, want) {
			t.Fatalf("system prompt lacks %q", want)
		}
	}
}
