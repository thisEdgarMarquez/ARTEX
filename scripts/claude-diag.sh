#!/bin/sh
# Diagnose Claude account/profile wiring. Prints no secrets (no keys, no env).
# Usage, from the repo dir:  F="$F" scripts/claude-diag.sh
# (F holds your compose flags, e.g. "-f docker-compose.yml -f docker-compose.vps.yml ...";
#  without it only docker-compose.yml is used.)
F="${F:--f docker-compose.yml}"
DC="docker compose $F"
echo "=== profiles (id, name, format, model, account)"
$DC exec -T postgres psql -U "${POSTGRES_USER:-artex}" -d "${POSTGRES_DB:-artex}" \
  -c "select id,name,format,model,subscription_account_id as acct from llm_profiles order by id"
echo "=== accounts"
$DC exec -T postgres psql -U "${POSTGRES_USER:-artex}" -d "${POSTGRES_DB:-artex}" \
  -c "select id,label,provider from subscription_accounts order by id"
echo "=== which profile the global provider uses"
$DC logs artex 2>&1 | grep -E "LLM configured from DB|built provider for LLM profile" | tail -6
echo "=== login status per config dir"
for d in $($DC exec -T artex sh -c 'ls -d /root/.claude /root/.claude/accounts/* 2>/dev/null'); do
  printf '%s: ' "$d"
  $DC exec -T artex env -u ANTHROPIC_API_KEY -u ANTHROPIC_AUTH_TOKEN \
    CLAUDE_CONFIG_DIR="$d" claude auth status 2>&1 | tr -d '\n ' | cut -c1-160
  echo
done
echo "=== recent claude-code errors"
$DC logs artex --since 2h 2>&1 | grep -i "claude" | grep -iE "error|warn|sign in|usage|subscription|fail" | tail -10
