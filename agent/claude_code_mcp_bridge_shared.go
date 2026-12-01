package agent

import "encoding/json"

// Shared between claude_code.go (builds on every platform) and
// claude_code_mcp_bridge.go (unix only, where the MCP bridge server actually
// runs) / claude_code_mcp_bridge_other.go (non-unix stub).

// claudeCodeMCPServerName is the MCP server name claude_code.go registers in
// --mcp-config and the matching name in --allowedTools ("mcp__artex__*").
const claudeCodeMCPServerName = "artex"

// Env vars set by claude_code.go on the bridge subprocess. Both are temp file
// paths private to one Complete() call.
const (
	envMCPBridgeToolsFile  = "ARTEX_MCP_BRIDGE_TOOLS_FILE"
	envMCPBridgeResultFile = "ARTEX_MCP_BRIDGE_RESULT_FILE"
)

// claudeCodeBridgeCall is what the bridge server captures from exactly one
// MCP "tools/call" and what Complete() reads back after the CLI run ends.
type claudeCodeBridgeCall struct {
	ToolName  string          `json:"tool_name"`
	ToolInput json.RawMessage `json:"tool_input"`
}
