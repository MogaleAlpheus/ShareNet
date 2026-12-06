#!/usr/bin/env bash
# Builds the native window into linux/dist/sharenet-desktop.
#
# It uses the plain Go toolchain, not the Wails CLI: the frontend is a single
# HTML file and the helper/build tags are stable, so a normal `go build` is
# enough. The WebKitGTK 4.1 development headers are required.
set -euo pipefail

here="$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)"
cd "$here/.."

version="${VERSION:-0.1.0}"
arch="${GOARCH:-amd64}"

for command in go pkg-config; do
  if ! command -v "$command" >/dev/null 2>&1; then
    echo "$command is required to build the native window." >&2
    exit 1
  fi
done
if ! command -v gcc >/dev/null 2>&1; then
  echo "gcc is required for the WebKitGTK bindings: sudo dnf install gcc" >&2
  exit 1
fi
if ! pkg-config --exists webkit2gtk-4.1; then
  echo "WebKitGTK 4.1 headers are required: sudo dnf install webkit2gtk4.1-devel" >&2
  exit 1
fi

# Wails embeds frontend/dist, so keep it in step with the source page.
mkdir -p desktop/frontend/dist dist
cp desktop/frontend/index.html desktop/frontend/dist/index.html

tmp="dist/sharenet-desktop.new"
rm -f "$tmp"
(
  cd desktop
  CGO_ENABLED=1 GOOS=linux GOARCH="$arch" go build \
    -tags "production webkit2_41" \
    -trimpath \
    -ldflags "-s -w -X main.Version=${version}" \
    -o "../$tmp" .
)
mv -f "$tmp" dist/sharenet-desktop

echo "Built linux/dist/sharenet-desktop ($version, linux/$arch)"

if command -v sha256sum >/dev/null 2>&1; then
  (cd dist && sha256sum sharenet-desktop > sharenet-desktop.sha256)
  echo "SHA-256: $(cut -d' ' -f1 dist/sharenet-desktop.sha256)  (dist/sharenet-desktop.sha256)"
fi
