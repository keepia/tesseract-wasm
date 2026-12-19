#!/usr/bin/env bash
# Builds tesseract.wasm (and copies the pinned traineddata files) with
# build/Dockerfile and writes them to the output directory.
#
#   scripts/build.sh [OUTDIR]          default OUTDIR: ./out
#
# Environment:
#   PLATFORM   build host platform for Docker (default linux/amd64, the
#              platform CI uses; linux/arm64 gives the same bytes)
#   NO_CACHE=1 rebuild every stage from scratch
set -euo pipefail

cd "$(dirname "$0")/.."
OUTDIR="${1:-out}"
PLATFORM="${PLATFORM:-linux/amd64}"
args=(build -f build/Dockerfile --platform "$PLATFORM" --target out --output "type=local,dest=$OUTDIR")
if [ "${NO_CACHE:-0}" = 1 ]; then
  args+=(--no-cache)
fi
docker "${args[@]}" .
(cd "$OUTDIR" && sha256sum tesseract.wasm deu.traineddata eng.traineddata 2>/dev/null ||
  shasum -a 256 tesseract.wasm deu.traineddata eng.traineddata)
