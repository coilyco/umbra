#!/usr/bin/env bash
# Runs README install and guides/quickstart.md as an outsider would, in an empty
# directory with no checkout, and prints each command with its real output and exit code.
# usage: scripts/install-check.sh brew|raw
set -u
mode=${1:?usage: install-check.sh brew|raw}
work=$(mktemp -d)
cd "$work" || exit 2
fails=0

run() {
  printf '\n$ %s\n' "$*"
  bash -c "$*" 2>&1
  code=$?
  printf '[exit %s]\n' "$code"
  return "$code"
}

# expect <exit code> <command>: the transcript line plus a failure when the code differs.
expect() {
  want=$1
  shift
  run "$@"
  got=$?
  if [ "$got" -ne "$want" ]; then
    printf 'CHECK FAILED: wanted exit %s from: %s\n' "$want" "$*"
    fails=$((fails + 1))
  fi
}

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

expect 0 'umbra --version'
expect 0 'go version'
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
expect 0 'umbra lock'
expect 0 'umbra install --shim-dir ./shims'
expect 0 'which git'
export PATH="$PWD/shims:$PATH"
expect 0 'which git'
expect 0 'git --help'
expect 0 'git status --short'
expect 2 'git commit --no-verify -m x'
expect 2 'git push'
expect 2 'git rebase'
expect 2 'git fetch'
expect 0 'umbra doctor --shim-dir ./shims'

printf '\n%s check(s) failed\n' "$fails"
[ "$fails" -eq 0 ]
