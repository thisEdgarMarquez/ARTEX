#!/bin/sh
# Verify the VPS state directory is mounted where ARTEX expects it.
# Usage, from the repo dir:  F="$F" scripts/vps-check.sh
# Prints no secrets. Writes and removes one marker file under data/tasks.
F="${F:--f docker-compose.yml}"
DC="docker compose $F"
STATE="${ARTEX_STATE_DIR:-/srv/artex}"
ok()   { echo "  OK   $*"; }
bad()  { echo "  FAIL $*"; FAILED=1; }
FAILED=0

echo "== 1. host directories under $STATE"
for d in pgdata data data/tasks keys claude_config backups; do
  if [ -d "$STATE/$d" ]; then
    ok "$d  ($(stat -c '%U:%G %a' "$STATE/$d"))"
  else
    bad "$d missing"
  fi
done
df -h "$STATE" | tail -1 | awk '{print "  disk: " $4 " free of " $2 " (" $5 " used)"}'

echo "== 2. containers running"
$DC ps --format '{{.Service}} {{.Status}}'

echo "== 3. mounts really point at $STATE"
for svc in postgres artex artex-runner; do
  cid=$($DC ps -q $svc 2>/dev/null)
  [ -z "$cid" ] && { echo "  skip $svc (not running)"; continue; }
  docker inspect "$cid" \
    --format '{{range .Mounts}}{{.Type}} {{.Source}} -> {{.Destination}}{{"\n"}}{{end}}' \
    | grep -E "pgdata|/app/data|/app/keys|/root/.claude|/var/lib/postgresql" \
    | while read -r type src arrow dst; do
        case "$src" in
          "$STATE"/*) echo "  OK   $svc: $dst <- $src" ;;
          *)          echo "  FAIL $svc: $dst <- $src ($type, not under $STATE)" ;;
        esac
      done
done

if $DC config 2>/dev/null | grep -q "source: $STATE/pgdata"; then
  ok "compose config maps pgdata to $STATE/pgdata"
else
  bad "compose config does not map pgdata to $STATE (is docker-compose.vps.yml in F?)"
fi

echo "== 4. panel and runner share data/tasks"
M="vps-check-$(date +%s)"
if $DC exec -T artex sh -c "mkdir -p /app/data/tasks && echo ok > /app/data/tasks/$M"; then
  [ -f "$STATE/data/tasks/$M" ] && ok "panel writes land on host" \
    || bad "panel write not visible on host"
  if $DC exec -T artex-runner test -f "/app/data/tasks/$M" 2>/dev/null; then
    ok "runner sees the same file"
  else
    bad "runner does NOT see it (sandbox overlay not aligned, or runner off)"
  fi
  $DC exec -T artex rm -f "/app/data/tasks/$M"
else
  bad "could not write from the artex container"
fi

echo "== 5. runner host paths (must be absolute and under $STATE)"
$DC exec -T artex-runner sh -c \
  'echo "  workspace: $ARTEX_HOST_WORKSPACE_ROOT"; echo "  audit:     $ARTEX_HOST_AUDIT_ROOT"' \
  2>/dev/null || echo "  skip (runner not running)"

echo "== 6. keys and Claude logins persisted"
[ -f "$STATE/keys/secret.key" ] && ok "keys/secret.key present" || bad "keys/secret.key missing"
[ -f "$STATE/keys/jwt.key" ]    && ok "keys/jwt.key present"    || bad "keys/jwt.key missing"
n=$(ls -d "$STATE"/claude_config/accounts/* 2>/dev/null | wc -l)
echo "  Claude account dirs: $n"

echo "== 7. sandbox state"
$DC logs artex 2>&1 | grep -i "\[sandbox\]" | tail -2

[ "$FAILED" = 0 ] && echo "RESULT: all checks passed" || echo "RESULT: some checks FAILED"
