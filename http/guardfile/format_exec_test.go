package guardfile_test

import (
	"reflect"
	"strings"
	"testing"

	"github.com/coilyco/umbra/cli/execverb"
)

const execKDL = `description "d"
wrap example git {
    exec git {
        argv-prefix "-C" "repo"
        env "GIT_PAGER" "cat"
        env "GIT_TOKEN" {
            value env "TOKEN"
        }
    }
    replace
    can run status
    can run commit {
        deny-flag "--no-verify" aliases="-n"
        deny-flag "--amend" aliases="none"
        allow-flag "--message"
        value-flag "--message"
        resolve-flag "--file"
        pin "--cleanup" "strip"
        describe "record"
    }
    can run log {
        bin "git"
        argv "log" "--oneline"
        sealed
    }
    withhold push {
        reason "no remote"
        alternative "status"
        match-anywhere
    }
}
`

const execYAML = `
description: d
wrap:
  command: [example, git]
  exec:
    bin: git
    argv_prefix: ["-C", repo]
    env:
      - {name: GIT_PAGER, value: cat}
      - {name: GIT_TOKEN, value: {env: TOKEN}}
  replace: true
  can:
    - {verb: run, resource: status}
    - verb: run
      resource: commit
      deny_flag:
        - {flag: --no-verify, aliases: [-n]}
        - {flag: --amend, aliases: none}
      allow_flag: --message
      value_flag: [--message]
      resolve_flag: --file
      pin:
        - {flag: --cleanup, value: strip}
      describe: record
    - {verb: run, resource: log, bin: git, argv: [log, --oneline], sealed: true}
  withhold:
    - {tool: push, reason: no remote, alternative: status, match_anywhere: true}
`

const execTOML = `
description = "d"

[wrap]
command = ["example", "git"]
replace = true

[wrap.exec]
bin = "git"
argv_prefix = ["-C", "repo"]
env = [{name = "GIT_PAGER", value = "cat"}, {name = "GIT_TOKEN", value = {env = "TOKEN"}}]

[[wrap.can]]
verb = "run"
resource = "status"

[[wrap.can]]
verb = "run"
resource = "commit"
deny_flag = [{flag = "--no-verify", aliases = ["-n"]}, {flag = "--amend", aliases = "none"}]
allow_flag = "--message"
value_flag = ["--message"]
resolve_flag = "--file"
pin = [{flag = "--cleanup", value = "strip"}]
describe = "record"

[[wrap.can]]
verb = "run"
resource = "log"
bin = "git"
argv = ["log", "--oneline"]
sealed = true

[[wrap.withhold]]
tool = "push"
reason = "no remote"
alternative = "status"
match_anywhere = true
`

func TestExecKeysParseAsTheirKDLTwin(t *testing.T) {
	want, err := execverb.Parse([]byte(execKDL))
	if err != nil {
		t.Fatalf("kdl twin: %v", err)
	}
	for name, src := range map[string]string{"g.yaml": execYAML, "g.toml": execTOML} {
		got, err := execverb.Parse([]byte(lower(t, name, src)))
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if !reflect.DeepEqual(want, got) {
			t.Errorf("%s differs from its KDL twin:\nwant %+v\ngot  %+v", name, want, got)
		}
	}
}

func TestExecDenyFlagStillNeedsAliases(t *testing.T) {
	src := "wrap:\n  command: [x, git]\n  exec: git\n  can:\n    - {verb: run, resource: commit, deny_flag: [{flag: --no-verify}]}\n"
	_, err := execverb.Parse([]byte(lower(t, "g.yaml", src)))
	if err == nil || !strings.Contains(err.Error(), "aliases") {
		t.Fatalf("want the loader to refuse a deny_flag with no aliases, got %v", err)
	}
}
