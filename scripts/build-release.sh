#!/usr/bin/env bash
set -euo pipefail

cd "$(dirname "$0")/.."
out=${DIST_DIR:-dist}
mkdir -p "$out"

version=${VERSION:-dev}
case "$version" in
  *[[:space:]]*)
    echo "VERSION must not contain whitespace" >&2
    exit 2
    ;;
esac

commit=$(git rev-parse HEAD 2>/dev/null || echo dev)
if [ "$commit" != "dev" ] && [ -n "$(git status --porcelain 2>/dev/null)" ]; then
  commit="${commit}-dirty"
fi
date=$(git log -1 --format=%cI 2>/dev/null || echo dev)
pkg=$(go list -f '{{.ImportPath}}' ./internal/cli)
flags="-X $pkg.version=$version -X $pkg.commit=$commit -X $pkg.date=$date"

binaries=()
for target in linux/arm64 linux/amd64 darwin/arm64 darwin/amd64; do
  name="envelane-${target/\//-}"
  CGO_ENABLED=0 GOOS=${target%/*} GOARCH=${target#*/} \
    go build -trimpath -buildvcs=false -ldflags "$flags" -o "$out/$name" ./cmd/envelane
  binaries+=("$name")
done

cd "$out"
if command -v sha256sum >/dev/null; then
  sha256sum "${binaries[@]}" > SHA256SUMS
else
  shasum -a 256 "${binaries[@]}" > SHA256SUMS
fi
