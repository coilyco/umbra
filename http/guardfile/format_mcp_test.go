package guardfile_test

import (
	"reflect"
	"testing"

	"github.com/coilyco/umbra/http/mcpverb"
)

const mcpKDL = `wrap example ops tracker {
    mcp http {
        url "https://example.com/mcp"
        auth header-token {
            header "Authorization"
            value env "TOKEN"
        }
    }
    can call list_issue {
        name "list"
        describe "List issues"
        fail-when "length(issues) == ` + "`0`" + `"
        allow owner matches "^example$"
        deny repo matches "^secret"
        post-call owner matches "^example$"
        widget {
            can call get_issue {
                allow owner matches "^example$"
            }
            can connect "https://api.example.com"
            cannot read "^file:"
        }
    }
    can call delete_issue {
        destructive
    }
    never call drop_all
}
`

const mcpYAML = `
wrap:
  command: [example, ops, tracker]
  mcp:
    transport: http
    url: https://example.com/mcp
    auth: {scheme: header-token, header: Authorization, value: {env: TOKEN}}
  can:
    - verb: call
      resource: list_issue
      name: list
      describe: List issues
      fail_when: "length(issues) == ` + "`0`" + `"
      allow: [{field: owner, matches: "^example$"}]
      deny: [{field: repo, matches: "^secret"}]
      post_call: [{field: owner, matches: "^example$"}]
      widget:
        can:
          - {verb: call, resource: get_issue, allow: [{field: owner, matches: "^example$"}]}
          - {verb: connect, resource: "https://api.example.com"}
        cannot:
          - {verb: read, resource: "^file:"}
    - {verb: call, resource: delete_issue, destructive: true}
  never:
    - {verb: call, resource: drop_all}
`

const mcpTOML = `
[wrap]
command = ["example", "ops", "tracker"]

[wrap.mcp]
transport = "http"
url = "https://example.com/mcp"
auth = {scheme = "header-token", header = "Authorization", value = {env = "TOKEN"}}

[[wrap.can]]
verb = "call"
resource = "list_issue"
name = "list"
describe = "List issues"
fail_when = "length(issues) == ` + "`0`" + `"
allow = [{field = "owner", matches = "^example$"}]
deny = [{field = "repo", matches = "^secret"}]
post_call = [{field = "owner", matches = "^example$"}]

[wrap.can.widget]
can = [{verb = "call", resource = "get_issue", allow = [{field = "owner", matches = "^example$"}]}, {verb = "connect", resource = "https://api.example.com"}]
cannot = [{verb = "read", resource = "^file:"}]

[[wrap.can]]
verb = "call"
resource = "delete_issue"
destructive = true

[[wrap.never]]
verb = "call"
resource = "drop_all"
`

const stdioKDL = `wrap example tool {
    mcp stdio {
        command "npx"
        argv "-y" "server"
        env "TOKEN" {
            value env "TOKEN"
        }
    }
    can call search
}
`

const stdioYAML = `
wrap:
  command: [example, tool]
  mcp:
    transport: stdio
    command: npx
    argv: [-y, server]
    env: [{name: TOKEN, value: {env: TOKEN}}]
  can: [{verb: call, resource: search}]
`

const stdioTOML = `
[wrap]
command = ["example", "tool"]
mcp = {transport = "stdio", command = "npx", argv = ["-y", "server"], env = [{name = "TOKEN", value = {env = "TOKEN"}}]}
can = [{verb = "call", resource = "search"}]
`

const upstreamKDL = `description "Search the docs."

mcp-upstream "example/docs" {
    url "https://example.com/mcp"
    transport streamable-http
    annotation-coverage partial annotated=7 silent=6
    auth header-token {
        header "Authorization"
        value env "TOKEN"
    }
    can "search_docs"
    can "read_page"
}
`

const upstreamYAML = `
description: Search the docs.
mcp_upstream:
  name: example/docs
  url: https://example.com/mcp
  transport: streamable-http
  annotation_coverage: {kind: partial, annotated: 7, silent: 6}
  auth: {scheme: header-token, header: Authorization, value: {env: TOKEN}}
  can: [search_docs, read_page]
`

const upstreamTOML = `
description = "Search the docs."

[mcp_upstream]
name = "example/docs"
url = "https://example.com/mcp"
transport = "streamable-http"
annotation_coverage = {kind = "partial", annotated = 7, silent = 6}
auth = {scheme = "header-token", header = "Authorization", value = {env = "TOKEN"}}
can = ["search_docs", "read_page"]
`

func sameParse[T any](t *testing.T, parse func([]byte) (T, error), kdl string, twins map[string]string) {
	t.Helper()
	want, err := parse([]byte(kdl))
	if err != nil {
		t.Fatalf("kdl twin: %v", err)
	}
	for name, src := range twins {
		got, err := parse([]byte(lower(t, name, src)))
		if err != nil {
			t.Fatalf("%s: %v\n%s", name, err, lower(t, name, src))
		}
		if !reflect.DeepEqual(want, got) {
			t.Errorf("%s differs from its KDL twin:\nwant %+v\ngot  %+v", name, want, got)
		}
	}
}

func TestMCPKeysParseAsTheirKDLTwin(t *testing.T) {
	sameParse(t, mcpverb.Parse, mcpKDL, map[string]string{"g.yaml": mcpYAML, "g.toml": mcpTOML})
	sameParse(t, mcpverb.Parse, stdioKDL, map[string]string{"g.yaml": stdioYAML, "g.toml": stdioTOML})
	sameParse(t, mcpverb.ParseUpstream, upstreamKDL, map[string]string{"g.yaml": upstreamYAML, "g.toml": upstreamTOML})
}
