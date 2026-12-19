#!/usr/bin/env bash
# Build the embedded UI, then start soulseekd with config.yaml.
# Usage (from repo root):  bash scripts/dev.sh
# Extra args are passed to soulseekd, e.g. bash scripts/dev.sh --demo
set -euo pipefail

root="$(cd "$(dirname "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$root"

if [[ $# -eq 0 ]]; then
  if [[ ! -f config.yaml ]]; then
    echo "config.yaml not found. Copy config.example.yaml to config.yaml, or run: bash scripts/dev.sh --demo" >&2
    exit 1
  fi
  set -- --config config.yaml
fi

if command -v lsof >/dev/null 2>&1; then
  pids="$(lsof -tiTCP:8842 -sTCP:LISTEN 2>/dev/null || true)"
  if [[ -n "${pids}" ]]; then
    echo "Stopping process(es) on port 8842: ${pids}"
    # shellcheck disable=SC2086
    kill ${pids} 2>/dev/null || true
    sleep 0.3
  fi
fi

echo 'Building web UI…'
(
  cd web
  [[ -d node_modules ]] || npm ci
  npm run build
)

echo "Starting soulseekd ($*)…"
echo 'Open http://127.0.0.1:8842 and refresh the tab (normal reload is enough).'
exec go run ./cmd/soulseekd "$@"
