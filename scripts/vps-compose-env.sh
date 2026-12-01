#!/bin/sh
# Pin the VPS compose file list in .env (COMPOSE_FILE), so a plain
# `docker compose up -d` always includes the VPS and sandbox overlays and
# nobody depends on a shell variable that disappears with the SSH session.
# Idempotent. Usage, from the repo dir:  scripts/vps-compose-env.sh
cd "$(dirname "$0")/.." || exit 1
[ -f .env ] || { echo ".env not found in $(pwd)"; exit 1; }
LINE='COMPOSE_FILE=docker-compose.yml:docker-compose.vps.yml:docker-compose.sandbox.yml:docker-compose.vps-sandbox.yml'
if grep -q '^COMPOSE_FILE=' .env; then
  sed -i "s|^COMPOSE_FILE=.*|$LINE|" .env
  echo "updated COMPOSE_FILE in .env"
else
  printf '\n%s\n' "$LINE" >> .env
  echo "added COMPOSE_FILE to .env"
fi
echo "effective files:"
docker compose config --format json 2>/dev/null \
  | python3 -c 'import sys,json; print(" ", ", ".join(json.load(sys.stdin).get("services",{}).keys()))' \
  || echo "  (could not read the config; check .env)"
docker compose config 2>/dev/null | grep -E "source: /srv/artex" | head -8
