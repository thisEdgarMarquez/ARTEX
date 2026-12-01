//go:build unix

package agent

import (
	"bufio"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"strconv"
	"syscall"
	"time"

	"github.com/Autumn-27/norma/llm"
)

// The Claude Code print-mode CLI (used by the claude-code subscription
// provider) has no way to receive ARTEX's own domain tools except by
// simulating them through plain-text/JSON instructions in the prompt. Over a
// long, stateless-but-replayed transcript the model drifts back to its
// trained native tool-use reflex and tries to invoke them directly; since the
// CLI runs with --tools "" (no native tool registered), every such attempt is
// rejected by the CLI itself with the same generic "No such tool available",
// regardless of which ARTEX tool it was.
//
// This file gives the model a REAL MCP server to call instead, so tool
// invocation goes through its normal, well-trained tool-use path rather than
// a custom JSON convention. It never executes the tool itself: ARTEX still
// owns execution (agent/claude_code.go only ever produced a tool_use request
// for the harness to execute in a later turn, never executed a tool inline).
// This server only captures the (name, input) the model asked for, through
// one real MCP "tools/call", and hands it back the same way: by writing it to
// a result file and ending the run, so claudeCodeProvider.Complete can build
// the exact same llm.BlockToolUse content block it always has.
//
// The process is spawned per-request by claude_code.go via --mcp-config,
// pointed at this binary with the hidden __artex-mcp-bridge-serve argument
// (see server.RunExecShimIfRequested). It talks newline-delimited JSON-RPC 2.0
// over stdin/stdout, matching the transport Claude Code's stdio MCP client
// expects.

type jsonrpcRequest struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Method  string          `json:"method"`
	Params  json.RawMessage `json:"params,omitempty"`
}

type jsonrpcError struct {
	Code    int    `json:"code"`
	Message string `json:"message"`
}

type jsonrpcResponse struct {
	JSONRPC string          `json:"jsonrpc"`
	ID      json.RawMessage `json:"id,omitempty"`
	Result  any             `json:"result,omitempty"`
	Error   *jsonrpcError   `json:"error,omitempty"`
}

// RunMCPBridgeServeMain is the terminal entry point for the hidden
// "__artex-mcp-bridge-serve" subcommand (wired from
// server.RunExecShimIfRequested). It never returns to the caller's normal
// startup path: it always ends the process.
func RunMCPBridgeServeMain() {
	os.Exit(runMCPBridgeServe(os.Stdin, os.Stdout, os.Getenv(envMCPBridgeToolsFile), os.Getenv(envMCPBridgeResultFile), os.Getppid))
}

// runMCPBridgeServe is the testable core: it speaks MCP over r/w until the
// peer closes the connection, EOF is reached, or a "tools/call" is captured
// (at which point it writes the capture file and asks getParentPID's process
// to stop, since the CLI has no API to end a tool call without executing it).
// Returns the process exit code RunMCPBridgeServeMain should use.
func runMCPBridgeServe(r io.Reader, w io.Writer, toolsFile, resultFile string, getParentPID func() int) int {
	tools, err := loadBridgeToolSchemas(toolsFile)
	if err != nil {
		fmt.Fprintln(os.Stderr, "artex-mcp-bridge:", err)
		return 1
	}
	scanner := bufio.NewScanner(r)
	scanner.Buffer(make([]byte, 0, 64*1024), claudeCodeInputLimit)
	for scanner.Scan() {
		line := scanner.Bytes()
		if len(line) == 0 {
			continue
		}
		var req jsonrpcRequest
		if json.Unmarshal(line, &req) != nil || req.Method == "" {
			continue
		}
		// Notifications (no id) never get a response.
		isNotification := len(req.ID) == 0 || string(req.ID) == "null"
		switch req.Method {
		case "initialize":
			if !isNotification {
				writeRPCResult(w, req.ID, map[string]any{
					"protocolVersion": "2024-11-05",
					"capabilities":    map[string]any{"tools": map[string]any{}},
					"serverInfo":      map[string]any{"name": "artex", "version": "1.0.0"},
				})
			}
		case "notifications/initialized":
			// No response required or allowed for a notification.
		case "tools/list":
			if !isNotification {
				writeRPCResult(w, req.ID, map[string]any{"tools": mcpToolDefs(tools)})
			}
		case "tools/call":
			name, input, perr := parseToolCallParams(req.Params)
			if perr != nil {
				if !isNotification {
					writeRPCError(w, req.ID, -32602, perr.Error())
				}
				continue
			}
			if err := writeBridgeCall(resultFile, name, input); err != nil {
				fmt.Fprintln(os.Stderr, "artex-mcp-bridge: write capture:", err)
				return 1
			}
			// The CLI is blocked reading our response; give it one, then end the
			// run immediately. There is no real tool result to continue with:
			// execution happens later, outside this process, exactly as it always
			// has for this provider.
			if !isNotification {
				writeRPCResult(w, req.ID, map[string]any{
					"content": []map[string]any{{"type": "text", "text": "Deferred to ARTEX for execution."}},
				})
			}
			stopClaudeCodeRun(getParentPID())
			return 0
		default:
			if !isNotification {
				writeRPCError(w, req.ID, -32601, "method not found")
			}
		}
	}
	if err := scanner.Err(); err != nil {
		// A line over the buffer limit (bufio.ErrTooLong) or any other scan
		// failure must not look like a clean "no tool call this turn": that
		// would silently drop a real tools/call attempt.
		fmt.Fprintln(os.Stderr, "artex-mcp-bridge: read stdin:", err)
		return 1
	}
	return 0
}

func loadBridgeToolSchemas(path string) ([]llm.ToolSchema, error) {
	if path == "" {
		return nil, fmt.Errorf("missing %s", envMCPBridgeToolsFile)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read tools file: %w", err)
	}
	var tools []llm.ToolSchema
	if err := json.Unmarshal(data, &tools); err != nil {
		return nil, fmt.Errorf("decode tools file: %w", err)
	}
	return tools, nil
}

func mcpToolDefs(tools []llm.ToolSchema) []map[string]any {
	out := make([]map[string]any, 0, len(tools))
	for _, t := range tools {
		schema := t.InputSchema
		if schema == nil {
			schema = map[string]any{"type": "object"}
		}
		out = append(out, map[string]any{
			"name":        t.Name,
			"description": t.Description,
			"inputSchema": schema,
		})
	}
	return out
}

func parseToolCallParams(raw json.RawMessage) (string, json.RawMessage, error) {
	var params struct {
		Name      string          `json:"name"`
		Arguments json.RawMessage `json:"arguments"`
	}
	if err := json.Unmarshal(raw, &params); err != nil {
		return "", nil, fmt.Errorf("invalid tools/call params: %w", err)
	}
	if params.Name == "" {
		return "", nil, fmt.Errorf("tools/call missing tool name")
	}
	if len(params.Arguments) == 0 {
		params.Arguments = json.RawMessage("{}")
	}
	return params.Name, params.Arguments, nil
}

// writeBridgeCall writes atomically (temp file + rename) so Complete() never
// observes a partially written capture file.
func writeBridgeCall(path, toolName string, toolInput json.RawMessage) error {
	if path == "" {
		return fmt.Errorf("missing %s", envMCPBridgeResultFile)
	}
	data, err := json.Marshal(claudeCodeBridgeCall{ToolName: toolName, ToolInput: toolInput})
	if err != nil {
		return err
	}
	tmp := path + ".tmp-" + strconv.Itoa(os.Getpid())
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, path)
}

func writeRPCResult(w io.Writer, id json.RawMessage, result any) {
	writeRPCLine(w, jsonrpcResponse{JSONRPC: "2.0", ID: id, Result: result})
}

func writeRPCError(w io.Writer, id json.RawMessage, code int, msg string) {
	writeRPCLine(w, jsonrpcResponse{JSONRPC: "2.0", ID: id, Error: &jsonrpcError{Code: code, Message: msg}})
}

func writeRPCLine(w io.Writer, resp jsonrpcResponse) {
	data, err := json.Marshal(resp)
	if err != nil {
		return
	}
	_, _ = w.Write(append(data, '\n'))
}

// stopClaudeCodeRunGrace bounds how long stopClaudeCodeRun waits for SIGTERM
// to take effect before escalating to SIGKILL. Without this escalation, a
// claude process that ignores or delays on SIGTERM (its own graceful-shutdown
// handler, a wedged child, a stuck network call) would leave claude_code.go's
// cmd.Run() blocked indefinitely, since nothing else in that call path bounds
// it once the bridge has already captured the tool call.
const stopClaudeCodeRunGrace = 2 * time.Second

// stopClaudeCodeRun ends the parent claude process (which is blocked reading
// our stdio response right now) rather than letting it continue the
// conversation on our placeholder content: there is no real tool result yet,
// and continuing would make the CLI itself synthesize a final answer instead
// of handing the tool_use request back to ARTEX. A failure to signal (e.g. the
// parent already exited) is not an error here: the capture file is already
// written, which is all Complete() needs.
func stopClaudeCodeRun(parentPID int) {
	if parentPID <= 1 {
		return
	}
	if err := syscall.Kill(parentPID, syscall.SIGTERM); err != nil {
		return // already gone
	}
	deadline := time.Now().Add(stopClaudeCodeRunGrace)
	for time.Now().Before(deadline) {
		// Signal 0 sends nothing; it only reports whether the PID is still ours
		// to signal (ESRCH once it is gone, or reused by an unrelated process).
		if syscall.Kill(parentPID, 0) != nil {
			return
		}
		time.Sleep(50 * time.Millisecond)
	}
	_ = syscall.Kill(parentPID, syscall.SIGKILL)
}
