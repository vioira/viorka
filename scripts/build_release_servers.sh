#!/usr/bin/env bash
# Read-only tag CI. Bind both binaries to the tested checkout before upload.
set -euo pipefail
test "$(git rev-parse HEAD)" = "${GITHUB_SHA:?}"
dir="${RUNNER_TEMP:?}/viorka-servers"
mkdir -p "$dir"
for arch in amd64 arm64; do
  asset="$dir/viorka-server-linux-$arch"
  CGO_ENABLED=0 GOOS=linux GOARCH="$arch" go build -buildvcs=true -trimpath -o "$asset" ./cmd/server
  metadata=$(go version -m "$asset")
  for field in "GOARCH=$arch" GOOS=linux CGO_ENABLED=0 "vcs.revision=$GITHUB_SHA" vcs.modified=false; do
    grep -Fxq $'\tbuild\t'"$field" <<< "$metadata" || {
      echo "Invalid build metadata for $arch: $field" >&2
      exit 1
    }
  done
  checksum=$(sha256sum "$asset")
  echo "$arch=${checksum%% *}" >> "${GITHUB_OUTPUT:?}"
done
