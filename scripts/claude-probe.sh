#!/bin/sh
# Diagnose the Claude Code model picker for one account, inside the artex container.
# Usage (from the repo dir, with your usual compose files in $F):
#   docker compose $F exec -T artex sh -s 1 < scripts/claude-probe.sh
# The argument is the Claude account id; omit it for the default login.
if [ -n "$1" ]; then
  DIR="/root/.claude/accounts/$1"
else
  DIR="/root/.claude"
fi
echo "config dir: $DIR"
echo "--- auth status"
env -u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN \
  CLAUDE_CONFIG_DIR="$DIR" claude auth status 2>&1 | head -8
echo "--- model picker (up to 60s)"
REQ='{"type":"control_request","request_id":"t","request":{"subtype":"initialize"}}'
printf '%s\n' "$REQ" | env -u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN \
  CLAUDE_CONFIG_DIR="$DIR" timeout 60 claude -p --restricted \
  --model sonnet \
  --input-format stream-json \
  --output-format stream-json \
  --verbose \
  --tools "" \
  --setting-sources "" \
  --strict-mcp-config \
  --mcp-config '{"mcpServers":{}}' \
  --disallowedTools 'mcp__*' \
  --disable-slash-commands \
  --no-session-persistence \
  --no-chrome > /tmp/probe.out 2>&1
echo "exit code: $?"
echo "bytes: $(wc -c < /tmp/probe.out)"
if grep -q '"models"' /tmp/probe.out; then
  echo "RESULT: model list present"
  grep -o '"resolvedModel":"[^"]*"' /tmp/probe.out | sort -u | head -20
else
  echo "RESULT: no model list. First lines:"
  cut -c1-300 /tmp/probe.out | head -6
fi
rm -f /tmp/probe.out
