package guardfile_test

import (
	"reflect"
	"testing"

	"github.com/coilyco/umbra/cli/execverb"
)

const replaceKDL = `wrap example git {
    exec git
    replace
    inherit-exit-status
    global-flag "-C" takes="value"
    can run status {
        when "arg0" matches "src*" "docs*"
        deny-when "-C" matches "/etc*"
    }
    can run log {
        embed "log.sh"
    }
}
`

const replaceYAML = `
wrap:
  command: [example, git]
  exec: git
  replace: true
  inherit_exit_status: true
  global_flag:
    - {flag: -C, takes: value}
  can:
    - verb: run
      resource: status
      when:
        - {selector: arg0, matches: ["src*", "docs*"]}
      deny_when:
        - {selector: -C, matches: "/etc*"}
    - {verb: run, resource: log, embed: log.sh}
`

const replaceTOML = `
[wrap]
command = ["example", "git"]
exec = "git"
replace = true
inherit_exit_status = true
global_flag = [{flag = "-C", takes = "value"}]

[[wrap.can]]
verb = "run"
resource = "status"
when = [{selector = "arg0", matches = ["src*", "docs*"]}]
deny_when = [{selector = "-C", matches = "/etc*"}]

[[wrap.can]]
verb = "run"
resource = "log"
embed = "log.sh"
`

const gateKDL = `wrap seat rm {
    exec rm
    default-allow {
        reason "only the gated verb is the boundary"
    }
    can run sync {
        gate paths-within {
            operands "positional"
            root "/srv/a"
            root "/srv/b"
            root-env "ROOTS"
            reason "outside"
        }
        gate array-bound {
            operands "positional"
            max-items "3"
        }
    }
}
`

const gateYAML = `
wrap:
  command: [seat, rm]
  exec: rm
  default_allow: {reason: only the gated verb is the boundary}
  can:
    - verb: run
      resource: sync
      gate:
        - name: paths-within
          operands: positional
          root: [/srv/a, /srv/b]
          root_env: ROOTS
          reason: outside
        - {name: array-bound, operands: positional, max_items: 3}
`

const gateTOML = `
[wrap]
command = ["seat", "rm"]
exec = "rm"
default_allow = {reason = "only the gated verb is the boundary"}

[[wrap.can]]
verb = "run"
resource = "sync"
gate = [{name = "paths-within", operands = "positional", root = ["/srv/a", "/srv/b"], root_env = "ROOTS", reason = "outside"}, {name = "array-bound", operands = "positional", max_items = 3}]
`

const passKDL = `wrap example ssh {
    passthrough tailscale ssh {
        env "TERM" "dumb"
    }
}
`

const passYAML = `
wrap:
  command: [example, ssh]
  passthrough:
    argv: [tailscale, ssh]
    env: [{name: TERM, value: dumb}]
`

const passTOML = `
[wrap]
command = ["example", "ssh"]
passthrough = {argv = ["tailscale", "ssh"], env = [{name = "TERM", value = "dumb"}]}
`

func TestExecGuardKeysParseAsTheirKDLTwin(t *testing.T) {
	for label, twin := range map[string]struct{ kdl, yaml, toml string }{
		"replace":     {replaceKDL, replaceYAML, replaceTOML},
		"gate":        {gateKDL, gateYAML, gateTOML},
		"passthrough": {passKDL, passYAML, passTOML},
	} {
		want, err := execverb.Parse([]byte(twin.kdl))
		if err != nil {
			t.Fatalf("%s kdl twin: %v", label, err)
		}
		for name, src := range map[string]string{"g.yaml": twin.yaml, "g.toml": twin.toml} {
			got, err := execverb.Parse([]byte(lower(t, name, src)))
			if err != nil {
				t.Fatalf("%s %s: %v", label, name, err)
			}
			if !reflect.DeepEqual(want, got) {
				t.Errorf("%s %s differs from its KDL twin:\nwant %+v\ngot  %+v", label, name, want, got)
			}
		}
	}
}
