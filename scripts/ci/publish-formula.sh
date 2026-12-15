#!/usr/bin/env bash
# Temporary (COI-4983): the fleet still installs Formula/umbra.rb. Delete this once
# its hosts are on the cask. Renders from the published bytes and checks them first.
set -euo pipefail
: "${TAG:?TAG is required}"

# Relative, because release-publish-package.sh resolves the file from where it started.
bridge=dist/formula-bridge
gh release download "$TAG" --dir "$bridge" --pattern 'umbra-*'
./scripts/render-umbra-packaging.sh "$TAG" "$bridge"

chmod +x "$bridge/umbra-linux-amd64"
actual=$("$bridge/umbra-linux-amd64" --version)
expected="umbra version ${TAG} (umbra ref ${TAG})"
if [ "$actual" != "$expected" ]; then
  echo "::error::the published binary reports $actual, expected $expected" >&2
  exit 1
fi

bash scripts/ci/release-publish-package.sh homebrew-tap "$bridge/umbra.rb" Formula/umbra.rb
