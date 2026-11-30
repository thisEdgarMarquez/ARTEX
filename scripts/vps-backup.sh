#!/usr/bin/env bash
# Daily backup for a VPS deployment: Postgres dump + keys + Claude logins.
# Usage: scripts/vps-backup.sh   (run from the repo dir; cron it, e.g. 03:15 daily)
# Keep copies OFF this machine too (rsync/rclone the backups dir elsewhere).
set -euo pipefail
cd "$(dirname "$0")/.."
STATE="${ARTEX_STATE_DIR:-/srv/artex}"
OUT="$STATE/backups"
KEEP="${BACKUP_KEEP:-14}"
STAMP="$(date +%Y%m%d-%H%M%S)"
COMPOSE=(docker compose -f docker-compose.yml -f docker-compose.vps.yml)
set -a; [ -f .env ] && . ./.env; set +a
mkdir -p "$OUT"; umask 077

"${COMPOSE[@]}" exec -T postgres pg_dump -U "${POSTGRES_USER:-artex}" -d "${POSTGRES_DB:-artex}" -Fc \
  > "$OUT/db-$STAMP.dump"
tar -C "$STATE" -czf "$OUT/keys-claude-$STAMP.tgz" keys claude_config

# Rotate: keep the newest $KEEP of each kind.
for pat in 'db-*.dump' 'keys-claude-*.tgz'; do
  ls -1t "$OUT"/$pat 2>/dev/null | tail -n +"$((KEEP + 1))" | xargs -r rm -f --
done
echo "backup ok: $OUT/db-$STAMP.dump"
# Restore:  docker compose ... exec -T postgres pg_restore -U artex -d artex --clean --if-exists < db-XXXX.dump
