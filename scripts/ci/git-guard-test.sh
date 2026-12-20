#!/usr/bin/env bash
# Builds the git-guard guardfile into a real replacement binary and runs every
# refusal against it. Needs Go and git on PATH. UMBRA names a prebuilt driver,
# else one is built from this checkout.
# See docs/execverb-replacement.md.
set -u
here=$(cd "$(dirname "$0")" && pwd)
repo=$(cd "$here/../.." && pwd)
work=$(mktemp -d)
trap '/bin/rm -rf "$work"' EXIT
fails=0
umbra=${UMBRA:-}
if [ -z "$umbra" ]; then
  umbra="$work/umbra"
  (cd "$repo" && go build -o "$umbra" ./cmd/umbra) || exit 2
fi

mkdir -p "$work/proj" && cp -R "$here/git-guard/.umbra" "$work/proj/" || exit 2
(cd "$work/proj" && "$umbra" lock --umbra-replace "$repo" && "$umbra" install --shim-dir "$work/shims") || exit 2

# Only the shim and the system git, so the binary under test is the one that runs.
export PATH="$work/shims:/usr/bin:/bin"
export GIT_CONFIG_GLOBAL=/dev/null GIT_CONFIG_SYSTEM=/dev/null
export GIT_AUTHOR_NAME=t GIT_AUTHOR_EMAIL=t@example.test GIT_COMMITTER_NAME=t GIT_COMMITTER_EMAIL=t@example.test
tree="$work/tree"
/usr/bin/git init -q "$tree" || exit 2
: >"$tree/f" && /usr/bin/git -C "$tree" add f

footer="is denied (umbra git guard, COI-2724)"

# refused <reason> <git args...>: rc 2 and the retired guard's exact stderr line.
# extra_env holds NAME=value words to set for the next call.
extra_env=
refused() {
  reason=$1
  shift
  # shellcheck disable=SC2086 # extra_env is a list of words by design
  err=$(cd "$tree" && env $extra_env git "$@" 2>&1 >/dev/null)
  rc=$?
  if [ "$rc" -eq 2 ] && [ "$err" = "git: $reason $footer" ]; then
    printf 'ok   refused: git %s\n' "$*"
  else
    printf 'FAIL git %s (rc=%s): %s\n' "$*" "$rc" "$err"
    fails=$((fails + 1))
  fi
}

refused '--delete on `push`' push --delete origin main
refused '-d on `push`' push -d origin main
refused '--prune on `push`' push --prune origin
refused 'the deleting refspec :main on `push`' push origin :main
refused 'a write to remote.origin.push as the forcing refspec +main:main' config remote.origin.push +main:main
refused 'a write to alias.p' config alias.p 'push --force'
refused '`commit-tree`, which writes a commit or ref without running a hook,' commit-tree HEAD
refused '`update-ref`, which writes a commit or ref without running a hook,' update-ref HEAD x
refused '-n on `commit`' commit -n -m x
refused '-n on `commit`' commit -an -m x
refused '--no-verify on `commit`' commit --no-verify -m x
refused '--no-verify on `commit`' commit --no-v -m x
refused '--no-verify on `merge`' merge --no-verify x
refused '--force on `push`' push --force origin main
refused '-f on `push`' push -f origin main
refused '--forc on `push`' push --forc origin main
refused '--mirror on `push`' push --mirror origin
refused '--mirror on `push`' push --mir origin
refused 'the forcing refspec +main on `push`' push origin +main
refused '--no-verify on `commit`' -C "$tree" commit --no-verify -m x
refused 'a write to core.hooksPath' config core.hooksPath /x
refused 'a write to remote.o.mirror' config remote.o.mirror true
refused 'core.hooksPath on the command line' -c core.hooksPath=/x status
refused 'an alias defined on the command line' -c alias.x=commit status
refused 'a mirror remote set on the command line' --config-env remote.o.mirror=V status
extra_env="GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=core.hooksPath GIT_CONFIG_VALUE_0=/x"
refused 'GIT_CONFIG_KEY_0 setting core.hooksPath' status
extra_env="GIT_CONFIG_COUNT=1 GIT_CONFIG_KEY_0=alias.ci GIT_CONFIG_VALUE_0=commit"
refused 'GIT_CONFIG_KEY_0 defining an alias' status
extra_env=

# An effective hooksPath written straight into .git/config, outside the tree.
printf '[core]\n\thooksPath = %s\n' "$work" >>"$tree/.git/config"
refused "an effective core.hooksPath of '$work', outside the work tree" commit -m x
refused "an effective core.hooksPath of '$work', outside the work tree" push origin main
/usr/bin/git -C "$tree" config --unset core.hooksPath

# A forcing refspec and an alias written straight into .git/config, past argv.
printf '[remote "origin"]\n\tpush = +main:main\n' >>"$tree/.git/config"
refused "an effective remote.origin.push of '+main:main' (the forcing refspec +main:main)" push
refused "an effective remote.origin.push of '+main:main' (the forcing refspec +main:main)" -c remote.origin.url=x push origin
/usr/bin/git -C "$tree" config --unset remote.origin.push
printf '[alias]\n\tc = commit --no-verify\n\tsh = !git status\n' >>"$tree/.git/config"
refused 'the alias `c` (--no-verify on `commit`)' c -m x
refused 'the shell alias `sh`' sh
/usr/bin/git -C "$tree" config --unset alias.c
/usr/bin/git -C "$tree" config --unset alias.sh

# Passes: the attributed commit that made the Python guard necessary, and a pre-verb flag.
msg='Name <a@b.c> (d); $x'
(cd "$tree" && git commit -q -m "$msg") && got=$(/usr/bin/git -C "$tree" log -1 --format=%s)
if [ "${got:-}" = "$msg" ]; then echo "ok   attributed commit with <, (, ; and \$ passes"; else printf 'FAIL attributed commit: got %q\n' "${got:-}"; fails=$((fails + 1)); fi
if git -C "$tree" status >/dev/null 2>&1; then echo "ok   git -C <dir> status passes"; else echo "FAIL git -C <dir> status"; fails=$((fails + 1)); fi
# git's own status and silence: a miss is 1 and a fatal is 128, never umbra's 3.
err=$(cd "$tree" && git config --get core.hooksPath 2>&1); rc=$?
if [ "$rc" -eq 1 ] && [ -z "$err" ]; then echo "ok   a config miss exits 1 and prints nothing"; else printf 'FAIL config miss (rc=%s): %s\n' "$rc" "$err"; fails=$((fails + 1)); fi
err=$(cd "$work" && git status 2>&1 >/dev/null); rc=$?
if [ "$rc" -eq 128 ] && [ "$err" = "fatal: not a git repository (or any of the parent directories): .git" ]; then echo "ok   a fatal exits 128 with git's own line"; else printf 'FAIL fatal (rc=%s): %s\n' "$rc" "$err"; fails=$((fails + 1)); fi
(cd "$tree" && git diff --quiet --cached); rc=$?
if [ "$rc" -eq 0 ]; then echo "ok   a clean index exits 0"; else echo "FAIL diff --quiet (rc=$rc)"; fails=$((fails + 1)); fi
: >"$tree/g" && /usr/bin/git -C "$tree" add g
(cd "$tree" && git diff --quiet --cached); rc=$?
if [ "$rc" -eq 1 ]; then echo "ok   git diff --quiet exits 1 on a difference"; else echo "FAIL diff --quiet (rc=$rc)"; fails=$((fails + 1)); fi

printf '\n%s case(s) failed\n' "$fails"
[ "$fails" -eq 0 ]
