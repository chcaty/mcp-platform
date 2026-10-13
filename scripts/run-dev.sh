#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"
# Use WSL's native Go caches instead of writing them to the Windows checkout.
export GOCACHE="${GOCACHE:-$(go env GOCACHE)}"
export GOMODCACHE="${GOMODCACHE:-$(go env GOMODCACHE)}"
export GOPATH="${GOPATH:-$(go env GOPATH)}"
# Air polls the Windows-mounted checkout and rebuilds Go services on changes.
if [[ -n "${AIR_BIN:-}" ]]; then
  [[ -x "$AIR_BIN" ]] || { echo "AIR_BIN is not executable: $AIR_BIN" >&2; exit 1; }
else
  AIR_BIN="${GOPATH}/bin/air"
  air_version=""
  if [[ -x "$AIR_BIN" ]]; then air_version="$("$AIR_BIN" -v 2>/dev/null || true)"; fi
  if [[ "$air_version" != *"v1.67.3"* ]]; then
    echo "[dev:all] Installing Air v1.67.3 for Go reload in WSL..."
    GOBIN="${GOPATH}/bin" go install github.com/air-verse/air@v1.67.3
  fi
fi
export AIR_BIN
exec npm run dev:all
