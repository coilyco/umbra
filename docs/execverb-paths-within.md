# paths-within

A `gate` that refuses a call whose path operands leave a set of directories known only at run time. A glob can list paths to deny, but not "anywhere except the session shadow", because the shadow's location arrives in the environment. `paths-within` reads the environment when the call happens, so the guardfile states the rule and the launcher supplies the roots.

```kdl
wrap rm {
    exec rm
    replace
    can run "*" {
        gate paths-within {
            operands "positional"
            root-parent-env "AOS_NATIVE_SESSION_PROJECTS"
            root-env "AOS_FS_GUARD_ROOTS"
            root "/private/tmp/claude-{uid}"
            reason "work on a copy inside the shadow, or hand the operation to Kai"
        }
    }
}
```

## Options

* **`operands`** (required) - how to read the paths out of argv. `positional` is every word that is not a flag, `--` aware, for `rm`. `positional-and-target` adds the value of `-t` and `--target-directory` for `mv`, in each spelling a getopt parser accepts (`-t DIR`, `-tDIR`, `-vtDIR`, `--target-directory=DIR`, a unique prefix such as `--target=DIR`) and skips the value of `-S`/`--suffix`. `find` judges a call only when it carries `-delete`, `-exec`, `-execdir`, `-ok`, `-okdir` or an `-fprint`, `-fprint0`, `-fprintf` or `-fls` predicate. It then checks every start path (after any leading `-H`, `-L`, `-P`, `-D` and `-O`), `.` when there is none, and each file an `-fprint` family predicate names. A `find` that only reads passes anywhere. A writing `find` with `-files0-from` is refused, since its start points are in a file. So is a writing `find` with `-L` or `-follow`, which traverse links below the start points. `-H` and an `-fprint` file are resolved through a final link, and so is the destination of `mv` when it is a directory. The sources of `rm` and `mv` keep their leaf, since they act on a link.
  `chmod` reads every word after the mode word as a file, so `-x` and `755` are never judged as paths, and `--reference=F` stands in for the mode (the reference is only read, so it is not judged). A link operand is followed, since chmod acts on its target. `-R` also searches below each operand for a protected run and refuses when it finds one, or when the tree is over 200,000 directories. `-R` with `-L` is refused.
* **`root-env`** - a variable holding a `:`-separated list of allowed directories. Repeatable.
* **`root-parent-env`** - a variable holding one directory, whose parent is allowed. A shadow holds `projects/`, `home/` and `seat/` side by side, and the variable names only `projects/`. Repeatable.
* **`root`** - a fixed directory, counted only when it exists. `{uid}` expands to the numeric uid. Repeatable.
* **`exec-allow`** - for `find` only. The commands a `-exec`, `-execdir`, `-ok` or `-okdir` may run, each a bare word, so `rm`, `/usr/bin/rm`, `cp` and a nested `find` are refused. The replaced tool's child runs with the shim directory stripped from PATH, which is why `-exec rm` would otherwise reach the real `rm`. Leave it out and `-exec` is unchecked. Repeatable.
* **`protect`** - a run of path components, such as `.git/hooks`, that no operand may name or sit under, wherever it is. An operand ending at `.git` is refused too, since moving it takes the hooks along. Matching ignores case. On `operands "find"`, the shim also puts `-not -ipath` tests for each run ahead of every `-delete`, so a find from above a repository skips the hooks. Repeatable.
* **`grants-file`** and **`grants-role-env`** - role grants for one exact file outside the roots on `operands "positional"` (`rm`) and `"positional-and-target"` (`mv`). Give both. The file is absolute or starts `~/`, read per call, one `write|delete <role> <UTC end YYYY-MM-DDTHH:MMZ> <absolute path>` per line, for the role the variable names. Plain calls only (`-f`, `-v`, `mv -n`), never a directory or link to one. `rm` needs `delete` per operand. `mv` takes one regular file onto one name, `delete` on the source and `write` on the destination. Unreadable, expired or unparsed grants nothing. A case pins one with `env "HOME"` and `file` content.
* **`reason`** - appended to the refusal, so the recovery rides with the message.

At least one of `root-env` and `root-parent-env` is required, and anything unknown fails the build. A gate that no variable could switch on would never fire.

## What it does

* **Inert while every named variable is empty.** One binary can sit on a PATH shared with callers that never set them, such as CI jobs in the same image. A fixed `root` does not switch it on.
* **A root of `/` or the home directory is dropped**, so a wrongly set variable cannot turn "inside" into "anywhere". When every root is dropped, nothing is inside and every operand is refused.
* **A path is resolved the way `rm` and `mv` act on it.** Symlinks in the parent are followed and the leaf is left alone, because those tools act on a link rather than its target. A trailing slash follows the link. A `..` applies after the symlinks before it are followed, so `link/../x` is judged where the kernel would take it. A relative path resolves against the working directory, and a path that does not exist yet resolves as far as it does.
* **Refusal is `policy_denied`**, exit 2, audited as `reject`, and reaches no binary. The refusal names the offending operand.

## What it does not do

* **It reads argv, and argv is the only thing it sees.** Shell redirection, `cp`, `tee`, `dd of=`, `rsync --delete`, `git clean`, and an interpreter calling `unlink` never pass through it. The `find` arguments after `-exec` run a command the gate cannot read, unless `exec-allow` restricts which one.
* **It checks, then the real tool resolves again.** A symlink swapped between the check and the real `rm` or `mv` can leave the roots (33 of 120 runs in a pressure test, COI-5496). That race needs a deliberate background loop, and it is accepted with the same weight as the PATH bypass below.
* **It is a replacement's gate, so it is UX over an enforcement floor umbra does not own.** `/bin/rm` walks around a shim, as [the replacement doc](execverb-replacement.md) says.
* **Its refusals are proved by [gate cases](negative-controls.md#gate-cases).** A gate's answer depends on the environment it runs in, so the guardfile carries `must-refuse` and `must-admit` cases that state the environment, and `umbra controls` fails when the gate is widened or narrowed past them.

## A sibling gate: `array-bound`

The exec twin of the http dialect's `min-items` and `max-items`, for a call whose **count** is the hazard rather than its paths. It refuses a call whose operands, or whose repeats of one flag, fall outside an inclusive range.

```kdl
can run "*" {
    gate array-bound { operands "positional"; max-items "3"; reason "delete in batches of three" }
    must-refuse "four operands" { argv "a" "b" "c" "d" }
    must-admit "three operands" { argv "a" "b" "c" }
}
```

* **`operands "positional"`** counts every non-flag word, `--` aware, the same reading as `paths-within`. **`flag "--label"`** counts each `--label v` and `--label=v` instead. Name exactly one. A flag is counted by its exact spelling, so a short-flag bundle is not read.
* **`min-items`, `max-items`** are whole numbers of zero or more, and at least one is required. `max-items "0"` forbids the thing outright. A range with min above max fails the build.
* **A value-taking flag's value is an operand.** The gate sees argv only, so count that flag with `flag` instead, or keep `operands` for tools whose flags are boolean.
* **Refusal** is `policy_denied` and names the subject and the count: `operands has 4 items, more than the maximum 3`, then `reason` if set. Every misconfiguration fails the build rather than yielding a bound that cannot refuse.

Its refusals are proved by [gate cases](negative-controls.md#gate-cases), so a bound that was widened or removed fails its `must-refuse`, and one narrowed past a call it has to allow fails its `must-admit`.
