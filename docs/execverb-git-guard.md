# A guarded git

A seat's `git` is a replacement that refuses the spellings which skip a hook or rewrite a remote. Three primitives carry it, each general to any replaced tool:

- **`gate git-guard`** - refuses on the full argv, so a pre-verb `-c` or `-C` is seen. It reads the environment too, and for a hook-running verb asks git itself for the effective `core.hooksPath`. Its one option is `footer`, the text after `is denied`.
- **`allow-metacharacters { reason "..." }`** on a grant - lifts the shell-metacharacter screen for that grant's argv. A commit message with `<a@b.c>` or `(x)` is otherwise refused. The reason is mandatory, and the audit row stamps `policy_skipped`. Use it only for a tool that never hands argv to a shell.
- **`inherit-exit-status`** on the wrap - the replacement exits with the tool's own status and prints nothing for it, so `git diff --quiet` answers 1. It needs `replace`. The audit row still reads the failure as `upstream_failed`.

```kdl
wrap seat git {
    exec git
    replace
    inherit-exit-status
    can run "*" {
        allow-metacharacters { reason "git reads its argv without a shell" }
        gate git-guard { footer "umbra git guard, COI-2724" }
    }
}
```

A `can run "*"` funnel is the whole binary, so `git -C /elsewhere status` passes and the gate sees every flag. `default-allow` is not needed.

## What it refuses

A refusal prints `git: <reason> is denied (<footer>)` and exits 2.

- `--no-verify` on commit, push, merge, rebase, am, cherry-pick, revert and pull, including an abbreviation from `--no-v`. `commit -n`, alone or in a bundle such as `-an`.
- On `push`: `--force` and any `--forc...`, `-f` in a bundle, `--mirror` from `--m`, and a `+refspec`.
- `git config` writes of `core.hooksPath` or a `remote.*.mirror` set to anything but false, no, off or 0. Reads and unsets pass.
- `-c` or `--config-env` carrying a hooksPath, an alias or a mirror key.
- `GIT_CONFIG_*` carrying hooksPath, an alias or a mirror key.
- An effective `core.hooksPath` outside the work tree. A relative path or one inside the tree passes.

A value is never read as a flag, so `commit -m -n` and `commit -mnothing` pass, and `--` ends the options.

## Testing

`scripts/ci/git-guard-test.sh` builds `scripts/ci/git-guard/` into a real binary and runs each refusal and its wording against it. `umbra controls` does not run gates ([COI-5433](https://linear.app/coilyco/issue/COI-5433)), so this script is the check.
