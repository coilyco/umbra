package guardfile_test

import (
	"testing"

	"github.com/coilyco/umbra/cli/execverb"
	"github.com/coilyco/umbra/http/guardfile"
)

const execActionKDL = `wrap ward server {
    exec kvtool
    can run put { argv put; }
    can run get { argv get; }
    action set {
        describe "Set a key and read it back"
        input key { positional; required; }
        input value {
            positional
            required
            help "the value"
            matches "v*" "w*" message="start with v or w"
        }
        call run put { args "$key" "$value"; }
        call run get { args "$key"; as "got"; }
        read-back "got.value == 'v1'" message="the write did not land"
        must-refuse "stale" {
            input "value" "v1"
            stdout "{\"value\": \"old\"}"
            exit "1"
        }
        must-admit "landed" {
            input "value" "v1"
            stdout "{\"value\": \"v1\"}"
        }
    }
}
`

const execActionYAML = `
wrap:
  command: [ward, server]
  exec: kvtool
  can:
    - {verb: run, resource: put, argv: [put]}
    - {verb: run, resource: get, argv: [get]}
  action:
    - name: set
      describe: Set a key and read it back
      input:
        - {name: key, positional: true, required: true}
        - name: value
          positional: true
          required: true
          help: the value
          matches: [{globs: ["v*", "w*"], message: start with v or w}]
      call:
        - {verb: run, resource: put, args: [$key, $value]}
        - {verb: run, resource: get, args: [$key], as: got}
      read_back: [{expr: "got.value == 'v1'", message: the write did not land}]
      must_refuse:
        - {label: stale, input: {value: v1}, stdout: '{"value": "old"}', exit: 1}
      must_admit:
        - {label: landed, input: {value: v1}, stdout: '{"value": "v1"}'}
`

const execActionTOML = `
[wrap]
command = ["ward", "server"]
exec = "kvtool"
can = [{verb = "run", resource = "put", argv = ["put"]}, {verb = "run", resource = "get", argv = ["get"]}]

[[wrap.action]]
name = "set"
describe = "Set a key and read it back"
call = [{verb = "run", resource = "put", args = ["$key", "$value"]}, {verb = "run", resource = "get", args = ["$key"], as = "got"}]
read_back = [{expr = "got.value == 'v1'", message = "the write did not land"}]
must_refuse = [{label = "stale", input = {value = "v1"}, stdout = '{"value": "old"}', exit = 1}]
must_admit = [{label = "landed", input = {value = "v1"}, stdout = '{"value": "v1"}'}]

[[wrap.action.input]]
name = "key"
positional = true
required = true

[[wrap.action.input]]
name = "value"
positional = true
required = true
help = "the value"
matches = [{globs = ["v*", "w*"], message = "start with v or w"}]
`

const httpActionKDL = `wrap example ops tracker {
    spec "tracker.json"
    base-url "https://example.com"
    auth none
    can read job
    can list issue
    action watch job {
        input id { positional; required; }
        poll read job {
            args { id "$id"; }
            until "status == 'done'"
            every "10s"
            timeout "30m"
            as "job"
        }
        fail-when "job.failed"
        reject-empty
    }
    action sweep {
        input labels { flag; array; }
        collect list issue {
            args { labels "$labels"; }
            page-param "page"
            limit-param "limit"
            default-limit "50"
            as "issues"
        }
    }
}
`

const httpActionYAML = `
wrap:
  command: [example, ops, tracker]
  spec: tracker.json
  base_url: https://example.com
  auth: {scheme: none}
  can:
    - {verb: read, resource: job}
    - {verb: list, resource: issue}
  action:
    - verb: watch
      resource: job
      input: [{name: id, positional: true, required: true}]
      poll:
        - {verb: read, resource: job, args: {id: $id}, until: "status == 'done'", every: 10s, timeout: 30m, as: job}
      fail_when: job.failed
      reject_empty: true
    - name: sweep
      input: [{name: labels, flag: true, array: true}]
      collect:
        - {verb: list, resource: issue, args: {labels: $labels}, page_param: page, limit_param: limit, default_limit: 50, as: issues}
`

const httpActionTOML = `
[wrap]
command = ["example", "ops", "tracker"]
spec = "tracker.json"
base_url = "https://example.com"
auth = {scheme = "none"}
can = [{verb = "read", resource = "job"}, {verb = "list", resource = "issue"}]

[[wrap.action]]
verb = "watch"
resource = "job"
input = [{name = "id", positional = true, required = true}]
poll = [{verb = "read", resource = "job", args = {id = "$id"}, until = "status == 'done'", every = "10s", timeout = "30m", as = "job"}]
fail_when = "job.failed"
reject_empty = true

[[wrap.action]]
name = "sweep"
input = [{name = "labels", flag = true, array = true}]
collect = [{verb = "list", resource = "issue", args = {labels = "$labels"}, page_param = "page", limit_param = "limit", default_limit = 50, as = "issues"}]
`

func TestActionKeysParseAsTheirKDLTwin(t *testing.T) {
	sameParse(t, execverb.Parse, execActionKDL, map[string]string{"g.yaml": execActionYAML, "g.toml": execActionTOML})
	sameParse(t, guardfile.Parse, httpActionKDL, map[string]string{"g.yaml": httpActionYAML, "g.toml": httpActionTOML})
}
