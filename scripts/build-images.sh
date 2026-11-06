#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

args=()
if [[ -n "${1:-}" ]]; then args+=("--tag=$1"); fi
if [[ -n "${2:-}" ]]; then args+=("--prefix=$2"); fi
exec node scripts/build-images.mjs "${args[@]}"
