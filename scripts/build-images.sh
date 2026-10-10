#!/usr/bin/env bash
set -euo pipefail

ROOT="$(cd -- "$(dirname -- "${BASH_SOURCE[0]}")/.." && pwd)"
cd "$ROOT"

image_tag="${1:-latest}"
image_prefix="${2:-mcp-platform}"
node scripts/build-images.mjs --tag="$image_tag" --prefix="$image_prefix"
