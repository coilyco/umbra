# the MCP Apps host (mcpapps)

An MCP App is untrusted remote HTML holding a JS bridge that can call tools. `pkg/mcpapps` is the host half of that bridge: it answers the frames a view sends over `postMessage`, and lets one through only when the guardfile declared it.

```kdl
wrap aosguard ops monitor {
    mcp stdio { command "monitor-server" }
    can call get_system_info {
        widget {
            can call poll_system_stats {
                deny scope matches "^secret"
            }
            never call reboot_host
            can read "^ui://"
            can open "^https://"
            never open "^https://evil\."
            can save "^ui://"
            can connect "https://api.example.com"
        }
    }
    can call wipe_disk { destructive }
}
```

`get_system_info` returns a view. That view may call `poll_system_stats`, read a `ui://` resource, open an `https://` link, save a `ui://` resource, and reach `api.example.com` from its own HTML. Nothing else. `wipe_disk` is a CLI leaf in the same guardfile and the view still cannot reach it: a `widget` block is its own surface rather than an inherited one.

**`connect` takes a CSP source expression, not a regex, and has no deny form.** Its neighbours gate frames the view sends, and `connect-src` governs traffic it never announces. CSP is an allowlist, so `never connect` is refused at parse rather than accepted and ignored.

Walkthrough: [`guides/mcpapps.md`](../guides/mcpapps.md) replays a real widget's frame sequence against a server it starts itself.

## Why a widget needs its own policy

A measured widget fired **eleven unprompted `tools/call` frames** in its first seconds (inbox#505 comment 82130), so per-call consent is not consent. The grant is declarative and the default is nothing:

- **A grant with no `widget` block gates nothing in.** An undeclared widget renders and reaches no upstream.
- **`can call *` is a parse error inside `widget`**, though the outer block takes one. A wildcard over a view is the unconditional forwarding this block exists to replace.
- **`tools/list` answers from the grant, not the upstream.** The same deny-by-absence rule as [descriptors](specverb-descriptors.md).
- **`resources/list` is filtered through the same check `resources/read` uses**, so an enumeration and a read agree.

Guards inside a `widget` grant are checked against the **called** tool's locked schema, not the instantiating one's, and a selector that tool does not take fails the build. A guard matching nothing reads as one that passed.

## Three URI verbs, three grants

`read`, `open`, and `save` gate `resources/read`, `ui/open-link`, and `ui/download-file`, each by an unanchored regex over the whole URI. Each is its own sentence because they reach different places, and with no sentence for a verb the view gets none of it.

`ui/download-file` carries either a resource link or an inline resource. Both are addressed by URI, both are gated, and one permitted item in a request cannot carry an unpermitted one alongside it.

**A capability is declared only when the host wired a handler for it.** `Host.OpenLink` and `Host.SaveFile` are the consumer's. Leaving one nil keeps `openLinks` or `downloadFile` out of `hostCapabilities`, so a view learns rather than asking for what never happens.

## A refusal is a reply

Every request frame gets exactly one reply. A refused call comes back as a JSON-RPC error carrying the frame's own id, code `-32001`, and a message naming the sentence that would permit it:

```
policy_denied: tool "wipe_disk" is not granted to the view of get_system_info;
add `can call wipe_disk` to its `widget` block
```

A dropped frame would leave the view waiting forever, the silent-failure class below. `mcpverb` guards reuse `opcore.CheckProxyRules`, so a view call and a CLI leaf refuse on identical regex semantics rather than two implementations that drift.

## Progress, under the view's own token

A view-initiated call may carry `_meta.progressToken`. The host does not forward that token upstream: it mints one of its own, maps it back, and rewrites each `notifications/progress` into the view's token before emitting. Minting keeps two views from colliding on a token, and an unminted token is dropped.

Wire it in two places, because the sink belongs to the session and the mapping belongs to the host:

```go
host := &mcpapps.Host{ /* ... */ }
host.Emit = func(r mcpapps.Reply) { post(r) }
sess, err := mcpclient.ConnectWith(ctx, server,
    mcpclient.Options{OnProgress: host.HandleProgress})
host.Session = sess
```

**`Emit` is called from the SDK's own goroutine**, so it must be safe for concurrent use. `Page.Emit` is.

## Four ways this fails silently

Each of these produces no error frame and no console warning: a widget that renders and does nothing. All four are encoded in the package rather than left to a caller.

1. **`ui/notifications/initialized` is View to Host**, not Host to View. The view emits it when its SDK is ready, and it is the correct trigger for pushing the instantiating tool result.
2. **`McpUiInitializeResult` requires both `hostCapabilities` and `hostContext`.** Omit either and the view's SDK never becomes ready, dropping every later notification without complaint.
3. **`hostCapabilities.serverTools` is load-bearing.** Omit it and the view will not send `tools/call` at all.
4. **`postMessage` is structured clone, not JSON**, so a key holding an empty value survives the hop. A reply carrying `error` beside a valid `result` reads as a failure, and the widget renders `Error` while receiving correct data. `Reply` has unexported members and three constructors, so both cannot be set.

Source: inbox#505 comments 82102 and 82130, and `spec.types.d.ts` in `@modelcontextprotocol/ext-apps`.

## The host page

`Page` serves the two frames the spec's topology wants, embedded with `go:embed`, with no new `go.mod` require. umbra binds no listener and launches no browser: the consumer mounts `HostHandler` and `SandboxHandler` on two origins and names both.

```go
page := &mcpapps.Page{Host: host, View: html, Sources: sources,
    HostOrigin: "http://127.0.0.1:8080", SandboxOrigin: "http://127.0.0.1:8081"}
if err := page.Validate(); err != nil { /* equal origins are refused */ }
host.Emit = page.Emit
```

- **Two origins, enforced.** The view runs in an inner `srcdoc` frame under `allow-scripts allow-same-origin`, which the spec requires, so it holds the sandbox's origin. With one origin that would be the host's. `Validate` refuses equal origins, so separation is a precondition rather than advice.
- **The page relays and decides nothing.** Each frame goes to `Host.Handle` and each reply comes back as the host built it, so a refusal is the host's. `Log` gets every frame and reply, and a refused call is a line rather than an inference.
- **The policy is the sandbox page's header.** `CSP` builds it from `Sources` and the inner frame inherits it. The page adds `frame-ancestors` for the host and a `report-uri` to its own collector.
- **A violation is the browser's report.** A view cannot suppress it, and `Log` records it. Chrome 159 honoured `report-uri`, and `report-to` delivered nothing in 80 seconds, so the header uses `report-uri`. A view allowed its own origin can post there too, so a report is evidence, not authority.
- **`/frame` is a localhost POST target**, so it needs the host's exact `Origin`, `application/json`, and the mounted `Host` header.

`page_browser_test.go` runs a hostile view in a real browser and skips where none is installed.

`ui/message`, `ui/update-model-context`, `ui/request-display-mode`, and `ui/resource-teardown` are unimplemented and undeclared: a view asking for one gets `-32601`. Each needs a model turn or a layout this host lacks.

## See also

- [mcpverb.md](mcpverb.md) - the dialect this extends, and the lock that preserves `_meta`.
- [specverb-descriptors.md](specverb-descriptors.md) - the deny-by-absence rule the widget surface inherits.
