# Negative controls

`umbra controls` checks that every refusal a guardfile states actually refuses. For each `never run` rule and `withhold` stub in the exec dialect, and each `never` or `cannot` grant in the spec dialect, it does two things:

1. **Invoke the refused path as a caller would.** The rule holds only if the call exits `policy_denied` with that rule's own refusal text and reaches nothing. Exit 2 alone is not enough, because a call refused for some other reason also exits 2, and that is how a doc-only `never run` looked like a denial while denying nothing (`teable:coilyco-flight-deck/umbra#8120`).
2. **Invoke it again with that one rule removed.** The outcome has to change. A rule whose removal changes nothing is not load-bearing, and the run names it rather than counting it as a pass.

The run prints one line per rule and a final count, and exits non-zero when any rule does not hold. A member with no rules is printed too, so the count covers everything that was looked at.

```sh
umbra --project-root .umbra/guardfiles/aosguard controls
```

An [`allow-operand`](execverb-allow-operand.md) exit opens a path, so it is held the other way round: its tokens must reach the binary, a token with an extra byte must be refused by the metacharacter gate, and removing the node must refuse the tokens. Its gates are stripped for the check, so the caller's environment cannot answer for it.

## Gate cases

A gate's answer depends on the environment and the files it runs in, so a rule list cannot prove it. A grant carries the calls its gate must refuse or admit, beside the `gate`:

```kdl
can run "*" {
    gate paths-within { operands "positional"; root-parent-env "AOS_NATIVE_SESSION_PROJECTS" }
    must-refuse "link out of the shadow" {
        dir "{tmp}/shadow/projects"
        dir "{tmp}/outside"
        symlink "{tmp}/shadow/projects/link" "{tmp}/outside"
        env "AOS_NATIVE_SESSION_PROJECTS" "{tmp}/shadow/projects"
        cwd "{tmp}/shadow/projects"
        argv "link/f"
    }
    must-admit "inside the shadow" {
        env "AOS_NATIVE_SESSION_PROJECTS" "{tmp}/shadow/projects"
        argv "{tmp}/shadow/projects/x"
    }
}
```

* **`must-refuse`** holds when the call exits `policy_denied` with the gate's own text, spawns nothing, and reaches the binary once that gate is removed. A gate that was widened, switched off or removed fails it.
* **`must-admit`** holds when the call reaches the binary. A gate that was narrowed past a call it has to allow fails it.
* **`gate="<name>"`** says which gate a case proves. It is needed only when the grant carries more than one, and a case with no gate to prove fails the parse.
* **`env "NAME" "value"`** is the whole environment of the case apart from `HOME`, `USERPROFILE`, `PATH` and the temporary-directory variables. An ambient variable never reaches a case, so an unset one is how a case pins "inert when nothing is named".
* **`cwd`** is where the call runs, for relative operands and `..`. It defaults to the case's own directory.
* **`{tmp}`** is a fresh directory per case, removed after it. `dir`, `file` and `symlink` build files there (`file` takes an optional second argument, the content, which may name `{tmp}`), and each must sit under `{tmp}`, which is how a case pins a symlink through a parent. A symlink's target may point anywhere.
* **`argv`** is what the caller types, run through the same command tree as a live call. Any argument check that tree carries runs on a case too.

The environment and working directory are swapped for each case and restored after, so the check is not safe to run concurrently with anything that reads either.

## Action cases

An action's `reject-empty`, `read-back` and `fail-when` judge the final answer, so no gate case reaches them. The action carries canned answers instead, and nothing spawns:

```kdl
action set {
    call run put { args "$key" "$value" }
    call run get { args "$key" }
    read-back "json.value == $value" message="the value did not land"
    must-refuse "the read shows the old value" { input "value" "v1"; stdout "{\"value\": \"old\"}" }
    must-admit "the read shows the write" { input "value" "v1"; stdout "{\"value\": \"v1\"}" }
}
```

* **`input "name" "value"`** binds a declared input. **`stdout`**, **`stderr`** and **`exit`** are the final step's answer over exec, and **`body`** (JSON) is the final response over http. Absent ones are empty and 0, and the other dialect's answer fails the build.
* **`must-refuse`** holds when an assertion refuses the answer with its own exit and removing that one assertion lets it through. Two assertions that both refuse make each redundant, so neither holds. An expression that cannot evaluate is not a refusal.
* **`must-admit`** holds when every assertion passes.
* An action with a case and no assertion fails the build, as does an input it does not declare. Over http the body binds under the last call's `as`, or a poll's `as`. A `collect` action's `body` is the list its pages accumulate, so it must be a JSON array, and it binds under `collect`'s `as` the way a live run does.

## What it observes, and what it does not

Refusal is judged from the observed exit and error text of a real invocation. It is never judged from which commands happen to be mounted, since an unmounted path is refused anyway. And it is never judged from the audit log, which has no row for these calls (`teable:coilyco-flight-deck/umbra#8121`).

Every invocation goes through the same build path the generated binary uses: `execverb.Mount` for a wrap, and `BuildReplacement` plus the `default-allow` fallback for a replacement. The seams are replaced so nothing leaves the process:

* the exec runner records that the binary would have run
* `shell` selectors fail closed
* the HTTP transport records the request and answers an empty `200`
* every value provider answers a placeholder

No binary, network endpoint, or secret store is touched.

urfave adds its help command once `Run` starts, and that command exits through the package-level `cli.OsExiter`. So `negcontrol.Run` swaps that global for the length of one invocation. That makes the check unsafe to run concurrently in one process.

## Where it runs

It is authored here as a verb any consumer can run against its own project roots. Wiring it into a consumer's checks belongs to that consumer. MCP-dialect members carry no refusal rule, so they are skipped.
