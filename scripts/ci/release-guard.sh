#!/usr/bin/env bash
# Decides what this run releases: an existing tag (a retry or a rehearsal), a new
# bump, or nothing because a newer commit already shipped.
set -euo pipefail

tag=""
bump=false
if [ "${GITHUB_REF_TYPE:-branch}" = tag ]; then
  tag="${GITHUB_REF_NAME}"
else
  release_tags() { git tag --list 'v[0-9]*.[0-9]*.[0-9]*' "$@" | grep -v -- - | sort -V || true; }
  here=$(release_tags --points-at "${GITHUB_SHA}" | tail -n 1)
  newer=$(comm -23 <(release_tags --contains "${GITHUB_SHA}" | sort) <(release_tags --points-at "${GITHUB_SHA}" | sort))
  if [ -n "$newer" ]; then
    echo "a newer commit already shipped in: $(echo "$newer" | tr '\n' ' ')"
  elif [ -n "$here" ]; then
    echo "retrying ${here}"
    tag="$here"
  else
    bump=true
  fi
fi
{
  echo "tag=${tag}"
  echo "bump=${bump}"
} >> "${GITHUB_OUTPUT}"
