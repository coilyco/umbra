#!/usr/bin/env bash
# Follows the README install and guides/quickstart.md in an empty directory, no checkout,
# and prints each command with its real output and exit code.
# usage: scripts/install-check.sh brew|raw|scoop
# scoop expects umbra already installed, since Scoop installs from PowerShell.
set -u
mode=${1:?usage: install-check.sh brew|raw|scoop}
work=$(mktemp -d)
cd "$work" || exit 2
fails=0

run() {
  printf '\n$ %s\n' "$*"
  out=$(bash -c "$*" 2>&1)
  code=$?
  printf '%s\n[exit %s]\n' "$out" "$code"
  return "$code"
}

# expect <exit code> <command> [text the output must contain]: fails when either differs.
expect() {
  want=$1
  cmd=$2
  need=${3:-}
  run "$cmd"
  got=$?
  if [ "$got" -ne "$want" ]; then
    printf 'CHECK FAILED: wanted exit %s from: %s\n' "$want" "$cmd"
    fails=$((fails + 1))
  elif [ -n "$need" ] && ! printf '%s' "$out" | grep -qF -- "$need"; then
    printf 'CHECK FAILED: output of %s lacks: %s\n' "$cmd" "$need"
    fails=$((fails + 1))
  fi
}

# brew exits 0 without installing when a cask named umbra is already there, so a
# machine that has umbra proves nothing.
if [ "$mode" != scoop ] && command -v umbra >/dev/null 2>&1; then
  printf 'NOT A CLEAN MACHINE: umbra is already at %s. Uninstall it first.\n' "$(command -v umbra)"
  exit 2
fi

case $mode in
brew)
  expect 0 'brew tap coilyco/tap'
  expect 0 'brew install coilyco/tap/umbra'
  ;;
raw)
  os=linux
  arch=$(uname -m | sed 's/x86_64/amd64/;s/aarch64/arm64/')
  base=https://github.com/coilyco/umbra/releases/latest/download
  expect 0 "curl -fsSL -o umbra $base/umbra-$os-$arch && curl -fsSL -o SHA256SUMS $base/SHA256SUMS"
  expect 0 "grep \" umbra-$os-$arch\$\" SHA256SUMS | sed 's/umbra-$os-$arch/umbra/' | sha256sum -c -"
  expect 0 'chmod +x umbra && mkdir -p bin && mv umbra bin/ && export PATH="$PWD/bin:$PATH" && umbra --version'
  export PATH="$work/bin:$PATH"
  ;;
esac

expect 0 'umbra --version' 'umbra version v'
expect 0 'go version' 'go version go'
expect 0 'mkdir -p demo/.umbra'
cd demo || exit 2
cat > .umbra/git.guardfile.kdl <<'KDL'
description "A git that only reads, plus a commit that cannot skip the hooks."

wrap example git {
    exec git
    replace

    can run status
    can run log
    can run diff
    can run commit {
        deny-flag "--no-verify" aliases="-n"
    }

    withhold push {
        reason "This example occludes a local git: nothing here should reach a remote."
        alternative "status"
    }
}
KDL
expect 0 'umbra lock' 'umbra: locked specverb.lock'
expect 0 'git init -q repo && touch repo/a.txt'
expect 0 'umbra install --shim-dir ./shims' 'umbra: installed git as shims/git'
expect 0 'which git'
export PATH="$PWD/shims:$PATH"
expect 0 'which git'
expect 0 'git --help' 'push     NOT AVAILABLE - withheld by policy.'
cd repo || exit 2
expect 0 'git status --short' '?? a.txt'
expect 2 'git commit --no-verify -m x' 'git: flag "--no-verify" is denied for `commit`'
expect 2 'git push' 'git: `push` is withheld:'
expect 2 'git rebase' 'git: `git rebase` is not granted'
expect 2 'git fetch' 'git: `git fetch` is not granted'
cd .. || exit 2
expect 0 'umbra doctor --shim-dir ./shims' '3 of 4 checks hold'

printf '\n%s check(s) failed\n' "$fails"
[ "$fails" -eq 0 ]
