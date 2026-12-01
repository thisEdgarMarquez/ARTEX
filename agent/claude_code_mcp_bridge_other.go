//go:build !unix

package agent

import "os"

// The MCP bridge server needs to signal the parent claude process, which
// this package only implements on unix (see claude_code_mcp_bridge.go). On
// other platforms the claude-code subscription provider itself is unsupported
// (claudeCodeCommand has no non-unix isolation path either), so this stub
// only keeps the package compiling.
func RunMCPBridgeServeMain() {
	os.Exit(1)
}
