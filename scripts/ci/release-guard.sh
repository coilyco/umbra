#!/usr/bin/env bash
# A queued older run must not release after a newer one already carried its commit.
set -euo pipefail

proceed=true
if [ "${GITHUB_REF_TYPE:-branch}" = branch ]; then
  carried=$(git tag --list 'v[0-9]*.[0-9]*.[0-9]*' --contains "${GITHUB_SHA}" | grep -v -- - || true)
  if [ -n "$carried" ]; then
    echo "already released in: $(echo "$carried" | tr '\n' ' ')"
    proceed=false
  fi
fi
echo "proceed=${proceed}" >> "${GITHUB_OUTPUT}"
