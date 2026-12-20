# allow-operand

The shell-metacharacter gate refuses `{`, `}` and `;` in every argv word, so a shadowed `find` could not run `find . -exec grep -l x {} ;`. `allow-operand` is the scoped exit for that, on one grant. `+` is not a gated byte, and is a legal token so a guardfile can state all three terminators.

```kdl
wrap umbrafs find {
    exec find
    replace
    can run "*" {
        allow-operand "{}" ";" "+"
        gate paths-within { operands "find"; root-env "SHADOW_ROOTS" }
    }
}
```

## What it exempts

A word that equals a named token **in full**. `{}x`, `a;b`, `;rm` and `$(id)` are still read by the gate and still refused. The token set is closed to `{}`, `;` and `+`, the substitution and terminators of `-exec`, `-execdir`, `-ok` and `-okdir`. Any other token, or none, fails at parse. `find` spawns the command itself, so no shell reads these words.

The exemption is per grant, like `allow-metacharacters` is per param for an HTTP path. A call that used it stamps `policy_skipped` on its audit row.

## What still decides the call

The gate runs first, then every other check on the grant. With the `paths-within` gate above, `find <inside> -exec rm {} ;` runs and `find <outside> -exec rm {} ;` is refused with the paths-within reason. The exemption never reaches the gate, which reads `find`'s start paths and `-fprint` targets.

## Proof

`umbra controls` runs one `allow-operand` control per grant, with its gates and guards stripped so the caller's environment cannot answer for the metacharacter layer. It holds when the named tokens reach the upstream, a token with an extra byte is refused by the gate's own text, and removing the node refuses the tokens. A widened exit fails the run and names which part broke.

## Limits

* **The `-exec` command is the caller's.** `find` runs whatever follows `-exec`, and the gate reads that word like any other. A shell word such as `sh -c "..."` carries no metacharacter in `sh`, so deny it with `deny-when any-arg` where the grant must not allow it.
* **The child loses the shim directory from PATH**, as [the replacement doc](execverb-replacement.md) says. An `-exec rm` reaches the real `rm`, not a shadowed one.
