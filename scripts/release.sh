#!/usr/bin/env bash
# Build committed sources only. Keep Vite, npm and Go away from the working tree.
set -euo pipefail

if [[ $# != 1 || -z $1 || -e $1 || -L $1 ]]; then
  echo "Usage: scripts/release.sh NEW_OUTPUT_DIRECTORY" >&2
  exit 2
fi
case $1 in
  /*) out=$1 ;;
  *)  out=$PWD/$1 ;;
esac

cd "$(dirname "$0")/.."
work=$(mktemp -d)
trap 'rm -rf "$work"' EXIT
git archive HEAD LICENSE go.mod go.sum cmd internal web docs/setup/local-runner.md docs/setup/remote-agents.md docs/setup/self-hosting.md scripts/guest-wake.mjs | tar -x -C "$work"
cd "$work"
export CGO_ENABLED=0 GOWORK=off
case $(go env GOOS) in
  darwin|linux) ;;
  *) echo "Relay Park requires Linux or macOS" >&2; exit 2 ;;
esac

npm --prefix web ci --include=dev --prefer-offline --ignore-scripts --no-audit --no-fund
npm --prefix web run build
build=(go build -mod=readonly -trimpath -buildvcs=false)
"${build[@]}" -tags dashboard -o relay-park ./cmd/dashboard
"${build[@]}" -o agent ./cmd/agent
"${build[@]}" -o agent-mcp ./cmd/agent-mcp
"${build[@]}" -o agent-runner ./cmd/agent-runner
cp docs/setup/local-runner.md docs/setup/remote-agents.md docs/setup/self-hosting.md scripts/guest-wake.mjs .

files=(LICENSE agent agent-mcp agent-runner guest-wake.mjs local-runner.md relay-park remote-agents.md self-hosting.md)
if command -v sha256sum >/dev/null; then
  sha256sum "${files[@]}" > SHA256SUMS
else
  shasum -a 256 "${files[@]}" > SHA256SUMS
fi
mkdir "$out"
cp "${files[@]}" SHA256SUMS "$out"
