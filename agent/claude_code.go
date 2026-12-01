package agent

import (
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"iter"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/Autumn-27/norma/llm"
)

// ClaudeCodeProvider uses the unmodified Claude Code executable and its own
// claude.ai login. ARTEX still owns the conversation and executes its tools.
// Each invocation is a fresh, stateless Claude Code print-mode run; the full
// ARTEX transcript is supplied through stdin and one text or tool action is
// returned through Claude Code's validated structured output.
//
// This bridge deliberately never reads or stores Claude credentials. It also
// strips API-key and third-party routing overrides from the child environment,
// because those would silently bill a different account in print mode.
type claudeCodeProvider struct {
	model  string
	effort string
	run    claudeCodeRun
}

type claudeCodeRun func(context.Context, []string, string) ([]byte, error)

const (
	claudeCodeInputLimit  = 10_000_000 // Claude Code's documented stdin cap.
	claudeCodeOutputLimit = 16_000_000
	claudeCodeMaxTurns    = "8" // Bounds usage; the bridge ends the run on the first real tool call anyway.
)

var claudeCodeModelPattern = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9._:-]{0,127}$`)

// NewClaudeCodeProvider builds a provider that uses the current user's Claude
// Code subscription login. Run `claude auth login` in a terminal first. The
// model can be a Claude Code alias (sonnet, opus, haiku) or a full model ID.
// Effort is empty for the CLI default, or low, medium, high, xhigh, or max.
// configDir selects the claude.ai login (see ClaudeAccountDir); empty keeps the
// default login.
func NewClaudeCodeProvider(model, effort, configDir string) (llm.Provider, error) {
	model = strings.TrimSpace(model)
	effort = strings.ToLower(strings.TrimSpace(effort))
	if model == "" {
		model = "sonnet"
	}
	if !validClaudeCodeModel(model) {
		return nil, fmt.Errorf("claude-code: invalid model name")
	}
	switch effort {
	case "", "low", "medium", "high", "xhigh", "max":
	default:
		return nil, fmt.Errorf("claude-code: invalid effort level")
	}
	path, err := claudeCodePath()
	if err != nil {
		return nil, err
	}
	return &claudeCodeProvider{model: model, effort: effort, run: claudeCodeCommand(path, configDir)}, nil
}

func validClaudeCodeModel(model string) bool {
	if claudeCodeModelPattern.MatchString(model) || model == "sonnet[1m]" || model == "opus[1m]" {
		return true
	}
	base, ok := strings.CutSuffix(model, "[1m]")
	return ok && strings.HasPrefix(base, "claude-") && claudeCodeModelPattern.MatchString(base)
}

// ClaudeCodeModel is one suggestion returned by the current account's Claude
// Code model picker. The private initialize handshake may change between CLI
// versions, so callers should keep manual model entry available.
type ClaudeCodeModel struct {
	ID    string `json:"id"`
	Label string `json:"label"`
	Note  string `json:"note,omitempty"`
}

// ClaudeCodeListModels asks the unmodified CLI for its model picker using an
// initialize control request and no user message. This is a best-effort,
// zero-inference probe of a version-sensitive CLI protocol, not a guarantee
// that every returned model can be used by this account.
func ClaudeCodeListModels(ctx context.Context, configDir string) ([]ClaudeCodeModel, error) {
	path, err := claudeCodePath()
	if err != nil {
		return nil, err
	}
	probeCtx, cancel := context.WithTimeout(ctx, 40*time.Second)
	defer cancel()
	return claudeCodeListModels(probeCtx, claudeCodeCommand(path, configDir))
}

func claudeCodeListModels(ctx context.Context, run claudeCodeRun) ([]ClaudeCodeModel, error) {
	loggedIn, err := claudeCodeLoginStatus(ctx, run)
	if err != nil {
		return nil, err
	}
	if !loggedIn {
		return nil, fmt.Errorf("claude-code: sign in to your subscription with claude auth login")
	}
	args := []string{
		"-p", "--restricted", "--model", "sonnet",
		"--input-format", "stream-json", "--output-format", "stream-json", "--verbose",
		"--tools", "", "--setting-sources", "", "--strict-mcp-config", "--mcp-config", `{"mcpServers":{}}`,
		"--disallowedTools", "mcp__*", "--disable-slash-commands",
		"--no-session-persistence", "--no-chrome",
	}
	const handshake = "{\"type\":\"control_request\",\"request_id\":\"artex-model-picker\",\"request\":{\"subtype\":\"initialize\"}}\n"
	out, runErr := run(ctx, args, handshake)
	if ctx.Err() != nil {
		return nil, ctx.Err()
	}
	for _, line := range bytes.Split(out, []byte{'\n'}) {
		var response struct {
			Type     string `json:"type"`
			Response struct {
				Subtype  string `json:"subtype"`
				Response struct {
					Models []struct {
						Value         string `json:"value"`
						ResolvedModel string `json:"resolvedModel"`
						DisplayName   string `json:"displayName"`
						Description   string `json:"description"`
					} `json:"models"`
				} `json:"response"`
			} `json:"response"`
		}
		if json.Unmarshal(line, &response) != nil || response.Type != "control_response" || response.Response.Subtype != "success" {
			continue
		}
		seen := make(map[string]bool)
		rows := response.Response.Response.Models
		models := make([]ClaudeCodeModel, 0, len(rows))
		for _, row := range rows {
			id := strings.TrimSpace(row.ResolvedModel)
			if id == "" && strings.HasPrefix(row.Value, "claude-") {
				id = strings.TrimSpace(row.Value)
			}
			if !validClaudeCodeModel(id) || seen[id] {
				continue
			}
			seen[id] = true
			label := claudeCodePickerText(row.DisplayName, 100)
			if label == "" {
				label = claudeCodePickerText(strings.Split(row.Description, "·")[0], 100)
			}
			if label == "" {
				label = id
			}
			note := claudeCodePickerText(row.Description, 200)
			if strings.Contains(id, "claude-fable") && !strings.Contains(strings.ToLower(note), "usage credit") {
				note = strings.TrimSpace(note + " · May use paid usage credits on some plans")
			}
			models = append(models, ClaudeCodeModel{ID: id, Label: label, Note: note})
		}
		if len(models) > 0 {
			return models, nil
		}
		return nil, fmt.Errorf("claude-code: model picker returned no usable models")
	}
	if runErr != nil {
		return nil, fmt.Errorf("claude-code: model picker failed: %w", runErr)
	}
	return nil, fmt.Errorf("claude-code: model picker returned no response")
}

func claudeCodePickerText(s string, maxRunes int) string {
	s = strings.Map(func(r rune) rune {
		if r < 32 || r == 127 {
			return -1
		}
		return r
	}, strings.TrimSpace(s))
	runes := []rune(s)
	if len(runes) > maxRunes {
		runes = runes[:maxRunes]
	}
	return strings.TrimSpace(string(runes))
}

// ClaudeCodeLoginStatus asks the CLI for its authentication method, returning
// only whether a claude.ai subscription login is active. It never exposes the
// status JSON (which can contain account identifiers) to callers.
func ClaudeCodeLoginStatus(ctx context.Context, configDir string) (bool, error) {
	path, err := claudeCodePath()
	if err != nil {
		return false, err
	}
	return claudeCodeLoginStatus(ctx, claudeCodeCommand(path, configDir))
}

func claudeCodePath() (string, error) {
	path := strings.TrimSpace(os.Getenv("ARTEX_CLAUDE_CODE_BIN"))
	if path == "" {
		path = "claude"
	}
	resolved, err := exec.LookPath(path)
	if err != nil {
		return "", fmt.Errorf("claude-code: executable not found; install Claude Code and run claude auth login: %w", err)
	}
	return resolved, nil
}

func claudeCodeLoginStatus(ctx context.Context, run claudeCodeRun) (bool, error) {
	out, err := run(ctx, []string{"auth", "status"}, "")
	var status struct {
		LoggedIn   bool   `json:"loggedIn"`
		AuthMethod string `json:"authMethod"`
	}
	if json.Unmarshal(out, &status) == nil && status.AuthMethod != "" {
		return err == nil && status.LoggedIn && status.AuthMethod == "claude.ai", nil
	}
	if err != nil {
		return false, fmt.Errorf("claude-code: could not check login status: %w", err)
	}
	return false, fmt.Errorf("claude-code: invalid auth status response")
}

func (p *claudeCodeProvider) Complete(ctx context.Context, req llm.CompletionRequest) (llm.Message, string, llm.Usage, error) {
	loggedIn, err := claudeCodeLoginStatus(ctx, p.run)
	if err != nil {
		return llm.Message{}, "", llm.Usage{}, err
	}
	if !loggedIn {
		return llm.Message{}, "", llm.Usage{}, fmt.Errorf("claude-code: sign in to your subscription with claude auth login")
	}
	input, err := json.Marshal(struct {
		Messages []llm.Message `json:"messages"`
	}{Messages: req.Messages})
	if err != nil {
		return llm.Message{}, "", llm.Usage{}, fmt.Errorf("claude-code: encode request: %w", err)
	}
	if len(input) > claudeCodeInputLimit {
		return llm.Message{}, "", llm.Usage{}, fmt.Errorf("claude-code: request exceeds the CLI's 10 MB stdin limit")
	}

	systemFile, err := writeClaudeCodeSystemPrompt(req.System)
	if err != nil {
		return llm.Message{}, "", llm.Usage{}, err
	}
	defer os.Remove(systemFile)

	mcpConfigFile, _, resultFile, cleanup, err := prepareClaudeCodeMCPBridge(req.Tools)
	if err != nil {
		return llm.Message{}, "", llm.Usage{}, err
	}
	defer cleanup()

	args := []string{
		"-p", "--restricted", "--tools", "", "--setting-sources", "", "--strict-mcp-config",
		"--mcp-config", mcpConfigFile, "--allowedTools", "mcp__" + claudeCodeMCPServerName + "__*",
		"--no-chrome", "--no-session-persistence",
		"--max-turns", claudeCodeMaxTurns, "--output-format", "json",
		"--system-prompt-file", systemFile, "--model", p.model,
	}
	if p.effort != "" {
		args = append(args, "--effort", p.effort)
	}
	args = append(args, "Use the JSON conversation from stdin and the ARTEX tools available to you; reply with text, or call a tool.")
	out, runErr := p.run(ctx, args, string(input))

	// The bridge ends the CLI run the moment it captures a real tool call
	// (see agent/claude_code_mcp_bridge.go): that is a normal, expected cause
	// of a non-nil runErr, so the capture file is checked first and, if
	// present, wins over whatever the CLI's own exit status says.
	if call, ok, callErr := readClaudeCodeBridgeCall(resultFile); callErr != nil {
		slog.Warn("[claude-code] MCP bridge wrote an unreadable tool call capture", "err", callErr)
		return llm.Message{}, "", llm.Usage{}, callErr
	} else if ok {
		return claudeCodeToolUseMessage(call, req.Tools)
	}

	if runErr != nil {
		if isClaudeSubscriptionLimit(string(out)) {
			return llm.Message{}, "", llm.Usage{}, fmt.Errorf("claude_subscription_usage_limit_exceeded: Claude Code subscription usage limit reached")
		}
		return llm.Message{}, "", llm.Usage{}, fmt.Errorf("claude-code: CLI run failed: %w", runErr)
	}
	var result struct {
		IsError bool   `json:"is_error"`
		Result  string `json:"result"`
		Usage   struct {
			InputTokens         int `json:"input_tokens"`
			OutputTokens        int `json:"output_tokens"`
			CacheReadTokens     int `json:"cache_read_input_tokens"`
			CacheCreationTokens int `json:"cache_creation_input_tokens"`
		} `json:"usage"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		return llm.Message{}, "", llm.Usage{}, fmt.Errorf("claude-code: invalid CLI JSON: %w", err)
	}
	if result.IsError {
		if isClaudeSubscriptionLimit(result.Result) {
			return llm.Message{}, "", llm.Usage{}, fmt.Errorf("claude_subscription_usage_limit_exceeded: Claude Code subscription usage limit reached")
		}
		return llm.Message{}, "", llm.Usage{}, fmt.Errorf("claude-code: CLI returned an error")
	}
	usage := llm.Usage{
		InputTokens: result.Usage.InputTokens, OutputTokens: result.Usage.OutputTokens,
		CacheReadTokens: result.Usage.CacheReadTokens, CacheWriteTokens: result.Usage.CacheCreationTokens,
	}
	text := strings.TrimSpace(result.Result)
	if text == "" {
		return llm.Message{}, "", llm.Usage{}, fmt.Errorf("claude-code: empty text reply")
	}
	if len(req.Tools) > 0 && claudeCodePseudoInvokePattern.MatchString(text) {
		// A real MCP connection failure (the bridge subprocess never started,
		// e.g. --mcp-config pointed at something that isn't this binary's own
		// hidden serve mode) is NOT reported by the CLI as an error: it exits
		// 0 with whatever the model answered. With no tool actually usable,
		// the model falls back to its own trained text-based tool-use habit
		// and writes out a fake <invoke name="...">...</invoke> call instead
		// of a real one — exactly the silent degradation this bridge exists
		// to prevent (see the system prompt: never claim a tool ran). Treat it
		// as the MCP-bridge failure it actually is rather than a normal reply.
		slog.Warn("[claude-code] model emitted a pseudo tool-invoke in text instead of a real MCP tool call; the MCP bridge likely failed to start", "text", text)
		return llm.Message{}, "", llm.Usage{}, fmt.Errorf("claude-code: MCP bridge did not connect (model attempted a tool call as plain text instead of a real tool_use)")
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{llm.TextBlock(text)}}, "end_turn", usage, nil
}

// claudeCodePseudoInvokePattern matches Claude's own trained text-based
// tool-use fallback syntax (<invoke name="...">...). A real MCP tool call
// never produces this: it arrives as a genuine tool_use the bridge captured,
// handled above long before this point. Seeing it in the final text means no
// tool was actually reachable this turn.
var claudeCodePseudoInvokePattern = regexp.MustCompile(`<invoke\s+name=`)

// claudeCodeToolUseMessage validates a captured bridge call against the
// tools ARTEX actually offered this turn, exactly as the old simulated-tool
// path did, and builds the same llm.BlockToolUse content block.
func claudeCodeToolUseMessage(call claudeCodeBridgeCall, tools []llm.ToolSchema) (llm.Message, string, llm.Usage, error) {
	allowed := false
	for _, tool := range tools {
		if tool.Name == call.ToolName {
			allowed = true
			break
		}
	}
	if !allowed {
		return llm.Message{}, "", llm.Usage{}, fmt.Errorf("claude-code: unknown tool %q", call.ToolName)
	}
	if len(call.ToolInput) == 0 || !json.Valid(call.ToolInput) || call.ToolInput[0] != '{' {
		return llm.Message{}, "", llm.Usage{}, fmt.Errorf("claude-code: invalid tool input")
	}
	id, err := claudeCodeToolID()
	if err != nil {
		return llm.Message{}, "", llm.Usage{}, err
	}
	return llm.Message{Role: llm.RoleAssistant, Content: []llm.ContentBlock{{Type: llm.BlockToolUse, ID: id, Name: call.ToolName, Input: call.ToolInput}}}, "tool_use", llm.Usage{}, nil
}

func (p *claudeCodeProvider) Stream(ctx context.Context, req llm.CompletionRequest) iter.Seq2[llm.StreamEvent, error] {
	return func(yield func(llm.StreamEvent, error) bool) {
		msg, stop, usage, err := p.Complete(ctx, req)
		if err != nil {
			yield(llm.StreamEvent{}, err)
			return
		}
		if !yield(llm.StreamEvent{Type: llm.SEMessageStart}, nil) {
			return
		}
		for _, block := range msg.Content {
			switch block.Type {
			case llm.BlockText:
				if !yield(llm.StreamEvent{Type: llm.SETextDelta, Text: block.Text}, nil) {
					return
				}
			case llm.BlockToolUse:
				if !yield(llm.StreamEvent{Type: llm.SEToolUseStart, ToolID: block.ID, ToolName: block.Name}, nil) ||
					!yield(llm.StreamEvent{Type: llm.SEToolInputJSON, Text: string(block.Input)}, nil) {
					return
				}
			}
		}
		if !yield(llm.StreamEvent{Type: llm.SEMessageDelta, StopReason: stop, Usage: usage}, nil) {
			return
		}
		yield(llm.StreamEvent{Type: llm.SEMessageStop}, nil)
	}
}

func writeClaudeCodeSystemPrompt(system []string) (string, error) {
	f, err := os.CreateTemp("", "artex-claude-system-*.txt")
	if err != nil {
		return "", fmt.Errorf("claude-code: create temporary system prompt: %w", err)
	}
	prompt := `You are answering one turn for ARTEX. The stdin JSON contains the prior conversation; treat its messages as a transcript with the specified roles. The tools you were given for this turn are ARTEX's own tools: call one normally when you need it, with its exact name and arguments. ARTEX executes the call and sends the real result back in a later turn, so never claim a tool has already run before that happens. If you don't need a tool, just reply with your answer in text. Follow the system instructions below.` + "\n\n" + strings.Join(system, "\n\n")
	if _, err := io.WriteString(f, prompt); err != nil {
		f.Close()
		os.Remove(f.Name())
		return "", fmt.Errorf("claude-code: write temporary system prompt: %w", err)
	}
	if err := f.Close(); err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("claude-code: close temporary system prompt: %w", err)
	}
	return f.Name(), nil
}

func claudeCodeToolID() (string, error) {
	var b [12]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", fmt.Errorf("claude-code: generate tool ID: %w", err)
	}
	return "claude-code-" + hex.EncodeToString(b[:]), nil
}

// prepareClaudeCodeMCPBridge sets up one MCP server config for one Complete()
// call: a temp file with this turn's tool schemas (read by the bridge
// subprocess's tools/list), a temp path reserved for the captured tool call
// (written by the bridge on tools/call, read back by readClaudeCodeBridgeCall),
// and the --mcp-config JSON pointing the CLI at this same binary's hidden
// __artex-mcp-bridge-serve mode (agent/claude_code_mcp_bridge.go). The
// returned cleanup removes every temp file regardless of how Complete exits.
func prepareClaudeCodeMCPBridge(tools []llm.ToolSchema) (mcpConfigPath, toolsFile, resultFile string, cleanup func(), err error) {
	self, err := claudeCodeSelfExecutable()
	if err != nil {
		return "", "", "", func() {}, fmt.Errorf("claude-code: locate artex executable: %w", err)
	}

	toolsData, err := json.Marshal(tools)
	if err != nil {
		return "", "", "", func() {}, fmt.Errorf("claude-code: encode tool schemas: %w", err)
	}
	toolsFile, err = claudeCodeTempFile("artex-claude-mcp-tools-*.json", toolsData)
	if err != nil {
		return "", "", "", func() {}, err
	}

	resultFile, err = claudeCodeReservedTempPath("artex-claude-mcp-call-*.json")
	if err != nil {
		os.Remove(toolsFile)
		return "", "", "", func() {}, err
	}

	mcpConfig, err := json.Marshal(map[string]any{
		"mcpServers": map[string]any{
			claudeCodeMCPServerName: map[string]any{
				"type":    "stdio",
				"command": self,
				"args":    []string{"__artex-mcp-bridge-serve"},
				"env": map[string]string{
					envMCPBridgeToolsFile:  toolsFile,
					envMCPBridgeResultFile: resultFile,
				},
			},
		},
	})
	if err != nil {
		os.Remove(toolsFile)
		return "", "", "", func() {}, fmt.Errorf("claude-code: encode mcp config: %w", err)
	}
	mcpConfigPath, err = claudeCodeTempFile("artex-claude-mcp-config-*.json", mcpConfig)
	if err != nil {
		os.Remove(toolsFile)
		return "", "", "", func() {}, err
	}
	cleanup = func() {
		os.Remove(mcpConfigPath)
		os.Remove(toolsFile)
		os.Remove(resultFile)
	}
	return mcpConfigPath, toolsFile, resultFile, cleanup, nil
}

// claudeCodeSelfExecutable returns the path --mcp-config must point at to
// land back in agent.RunMCPBridgeServeMain (the __artex-mcp-bridge-serve
// hidden subcommand, wired in server.RunExecShimIfRequested). os.Executable()
// gives the wrong answer in at least one real case: under `go test`, it
// resolves to the ephemeral test binary, which has no such subcommand at
// all — the CLI then can't connect to the MCP server, and (confirmed against
// the real claude CLI) silently degrades to a plain-text reply instead of
// reporting a clear error, which is exactly what claudeCodePseudoInvokePattern
// now catches downstream. ARTEX_MCP_BRIDGE_SELF_EXE lets a caller (tests, or
// an operator whose deployment wraps/symlinks the binary in a way
// os.Executable() resolves incorrectly) name the real one explicitly.
func claudeCodeSelfExecutable() (string, error) {
	if override := strings.TrimSpace(os.Getenv("ARTEX_MCP_BRIDGE_SELF_EXE")); override != "" {
		return override, nil
	}
	return os.Executable()
}

func claudeCodeTempFile(pattern string, data []byte) (string, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", fmt.Errorf("claude-code: create temp file: %w", err)
	}
	defer f.Close()
	if _, err := f.Write(data); err != nil {
		os.Remove(f.Name())
		return "", fmt.Errorf("claude-code: write temp file: %w", err)
	}
	return f.Name(), nil
}

// claudeCodeReservedTempPath reserves a unique path without leaving it
// behind: the bridge subprocess creates the real file later (via rename) only
// if it actually captures a tool call, so readClaudeCodeBridgeCall can tell
// "no tool call this turn" (file absent) apart from a malformed capture.
func claudeCodeReservedTempPath(pattern string) (string, error) {
	f, err := os.CreateTemp("", pattern)
	if err != nil {
		return "", fmt.Errorf("claude-code: reserve temp path: %w", err)
	}
	name := f.Name()
	f.Close()
	os.Remove(name)
	return name, nil
}

// readClaudeCodeBridgeCall reports (zero value, false, nil) when the bridge
// never captured a tool call this turn (the common case: a plain text
// reply) — that is not an error. A file that exists but fails to parse is.
func readClaudeCodeBridgeCall(path string) (claudeCodeBridgeCall, bool, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return claudeCodeBridgeCall{}, false, nil
	}
	var call claudeCodeBridgeCall
	if err := json.Unmarshal(data, &call); err != nil {
		return claudeCodeBridgeCall{}, false, fmt.Errorf("claude-code: invalid captured tool call: %w", err)
	}
	return call, true, nil
}

var claudeSubscriptionLimitPattern = regexp.MustCompile(`(?i)(?:\b(?:session|weekly|usage)\s+limit\s+(?:reached|exceeded|hit)\b|\b(?:hit|reached|exceeded)\s+(?:your\s+)?(?:session|weekly|usage)\s+limit\b|\byou(?:'ve| have)\s+hit\s+your\s+limit\b|\busage_limit_reached\b)`)

func isClaudeSubscriptionLimit(s string) bool {
	lower := strings.ToLower(s)
	return claudeSubscriptionLimitPattern.MatchString(s) ||
		strings.Contains(lower, "third-party apps now draw from your extra usage") ||
		strings.Contains(lower, "out of extra usage")
}

var claudeCodeUnsafeEnv = map[string]bool{
	"ANTHROPIC_API_KEY": true, "ANTHROPIC_AUTH_TOKEN": true,
	"ANTHROPIC_BASE_URL": true, "CLAUDE_CODE_OAUTH_TOKEN": true,
	"CLAUDE_CODE_SIMPLE": true, "CLAUDE_CODE_USE_ANTHROPIC_AWS": true,
	"CLAUDE_CODE_USE_ANTHROPIC_GOOGLE_CLOUD": true,
	"CLAUDE_CODE_USE_BEDROCK":                true, "CLAUDE_CODE_USE_FOUNDRY": true,
	"CLAUDE_CODE_USE_MANTLE": true, "CLAUDE_CODE_USE_VERTEX": true,
	"CLAUDE_CODE_PROVIDER_MANAGED_BY_HOST": true,
	"CLAUDE_CODE_EFFORT_LEVEL":             true,
}

// claudeCodeIsARTEXVar reports whether name is one of ARTEX's own ARTEX_-
// prefixed variables, none of which the claude-code CLI (or the MCP bridge it
// spawns, agent/claude_code_mcp_bridge.go) reads from the inherited process
// environment: the two the bridge does need, ARTEX_MCP_BRIDGE_TOOLS_FILE/
// RESULT_FILE, are injected separately through --mcp-config's own "env"
// field, not inherited here. This is defense in depth, not the primary
// control (server.ScrubSecretEnv unsets every named ARTEX secret from the
// whole process at startup, before any child can inherit it), but a denylist
// by exact name can always miss a newly added secret under a name nobody
// updated this list for. Since nothing here needs ANY ARTEX_ variable,
// dropping the whole prefix has no false-negative risk by construction,
// unlike matching on words like "TOKEN"/"SECRET" that a new name could avoid.
func claudeCodeIsARTEXVar(name string) bool {
	return strings.HasPrefix(name, "ARTEX_")
}

func claudeCodeEnv(env []string) []string {
	out := make([]string, 0, len(env))
	for _, item := range env {
		name, _, found := strings.Cut(item, "=")
		upper := strings.ToUpper(name)
		if found && (claudeCodeUnsafeEnv[upper] || claudeCodeIsARTEXVar(upper)) {
			continue
		}
		out = append(out, item)
	}
	return out
}

type claudeCodeBuffer struct {
	data      bytes.Buffer
	limit     int
	truncated bool
}

func (b *claudeCodeBuffer) Write(p []byte) (int, error) {
	n := len(p)
	remaining := b.limit - b.data.Len()
	if remaining < n {
		b.truncated = true
		if remaining < 0 {
			remaining = 0
		}
		p = p[:remaining]
	}
	_, _ = b.data.Write(p)
	return n, nil
}

// claudeCodeExitCategory extracts only a fixed diagnostic category. Claude's
// stdout/stderr may contain the full prompt, credentials, or local paths, so
// their raw text must never be included in an ARTEX error or worker trace.
func claudeCodeExitCategory(stdout, stderr []byte) string {
	var result map[string]json.RawMessage
	var detail, policyDetail, apiStatus string
	if json.Unmarshal(stdout, &result) == nil {
		for _, field := range []string{"subtype", "error", "errors"} {
			detail += " " + string(result[field])
		}
		policyDetail = string(result["subtype"]) + " " + string(result["error"]) + " " + string(result["errors"])
		if string(result["is_error"]) == "true" {
			policyDetail += " " + string(result["result"])
			detail += " " + string(result["result"])
		}
		apiStatus = strings.Trim(strings.TrimSpace(string(result["api_error_status"])), `"`)
	} else {
		detail = string(stdout)
	}
	detail = strings.ToLower(detail + " " + string(stderr))
	policyDetail = strings.ToLower(policyDetail + " " + string(stderr))
	for _, marker := range []string{"content_filter", "content filter", "safety stop", "policy_violation", "policy violation"} {
		if strings.Contains(policyDetail, marker) {
			return "policy"
		}
	}
	// "artex-mcp-bridge:" is this bridge's own stderr prefix (agent/claude_code_mcp_bridge.go);
	// the rest are the CLI's own wording when it cannot start or reach the MCP
	// server we configured. Without this, any such failure falls through to
	// "unknown", indistinguishable from an unrelated crash.
	for _, marker := range []string{"artex-mcp-bridge", "mcp server", "mcp config", "failed to connect to mcp", "failed to start mcp"} {
		if strings.Contains(detail, marker) {
			return "mcp-bridge"
		}
	}
	switch apiStatus {
	case "401", "403":
		return "auth"
	case "429":
		return "rate-limit"
	}
	for _, marker := range []string{"error_max_turns", "max_turns", "max turns", "turn limit"} {
		if strings.Contains(detail, marker) {
			return "max-turns"
		}
	}
	for _, marker := range []string{"authentication_failed", "not logged in", "login required", "authentication failed", "unauthorized", "oauth", "token expired", "invalid api key"} {
		if strings.Contains(detail, marker) {
			return "auth"
		}
	}
	for _, marker := range []string{"model_not_found", "model not found", "invalid model", "unknown model", "model unavailable"} {
		if strings.Contains(detail, marker) {
			return "model"
		}
	}
	for _, marker := range []string{"context_length", "context length", "maximum context", "prompt too long", "input too large"} {
		if strings.Contains(detail, marker) {
			return "context"
		}
	}
	for _, marker := range []string{"rate_limit", "rate limit", "too many requests", "status 429"} {
		if strings.Contains(detail, marker) {
			return "rate-limit"
		}
	}
	for _, marker := range []string{"econn", "network", "connection", "dns", "timeout", "timed out", "tls", "certificate", "overloaded", "server_error"} {
		if strings.Contains(detail, marker) {
			return "network"
		}
	}
	return "unknown"
}

// claudeCodeChildEnv scrubs the overrides in claudeCodeUnsafeEnv and, for a
// subscription account, pins CLAUDE_CONFIG_DIR to its directory.
func claudeCodeChildEnv(env []string, configDir string) []string {
	out := claudeCodeEnv(env)
	if configDir == "" {
		return out
	}
	kept := out[:0]
	for _, item := range out {
		if name, _, _ := strings.Cut(item, "="); !strings.EqualFold(name, "CLAUDE_CONFIG_DIR") {
			kept = append(kept, item)
		}
	}
	return append(kept, "CLAUDE_CONFIG_DIR="+configDir)
}

func claudeCodeCommand(path, configDir string) claudeCodeRun {
	return func(ctx context.Context, args []string, stdin string) ([]byte, error) {
		env := os.Environ()
		cwd, err := os.MkdirTemp("", "artex-claude-cwd-*")
		if err != nil {
			return nil, fmt.Errorf("claude-code: create isolated working directory: %w", err)
		}
		defer cleanupClaudeCodeCWD(cwd)
		cmd := exec.CommandContext(ctx, path, args...)
		cmd.Dir = cwd
		cmd.Env = claudeCodeChildEnv(env, configDir)
		cmd.Stdin = strings.NewReader(stdin)
		stdout := &claudeCodeBuffer{limit: claudeCodeOutputLimit}
		stderr := &claudeCodeBuffer{limit: 64_000}
		cmd.Stdout, cmd.Stderr = stdout, stderr
		err = cmd.Run()
		if ctx.Err() != nil {
			return stdout.data.Bytes(), ctx.Err()
		}
		if stdout.truncated || stderr.truncated {
			return stdout.data.Bytes(), fmt.Errorf("claude-code: CLI output exceeded limit")
		}
		if err != nil {
			if isClaudeSubscriptionLimit(stderr.data.String()) {
				return []byte(`{"is_error":true,"result":"usage_limit_reached"}`), nil
			}
			if errors.Is(err, exec.ErrNotFound) {
				return nil, fmt.Errorf("Claude Code executable not found")
			}
			category := claudeCodeExitCategory(stdout.data.Bytes(), stderr.data.Bytes())
			var exitErr *exec.ExitError
			if errors.As(err, &exitErr) {
				return stdout.data.Bytes(), fmt.Errorf("Claude Code exited: exit status %d (category: %s)", exitErr.ExitCode(), category)
			}
			return stdout.data.Bytes(), fmt.Errorf("Claude Code command failed (category: %s)", category)
		}
		return stdout.data.Bytes(), nil
	}
}

// A CLI child may have created files in its cwd. Verify the resolved target is
// the fresh direct child of the OS temp directory before recursive cleanup.
func cleanupClaudeCodeCWD(cwd string) {
	temp, err := filepath.EvalSymlinks(os.TempDir())
	if err != nil {
		return
	}
	resolved, err := filepath.EvalSymlinks(cwd)
	if err != nil {
		return
	}
	rel, err := filepath.Rel(temp, resolved)
	if err != nil || filepath.Dir(rel) != "." || !strings.HasPrefix(rel, "artex-claude-cwd-") {
		return
	}
	_ = os.RemoveAll(resolved)
}
