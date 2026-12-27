// The process-scope gate: refuse a pkill or killall whose matches include a process
// outside the calling seat. On a shared host a pattern such as `pkill -f 'git
// commit'` also names every other seat's commits, so the gate lists what the
// call would signal and admits it only when every match descends from the seat.
// The seat is the topmost ancestor sharing the `session-env` value, else the
// calling shell. The caller's own ancestors are refused too, since signalling
// the shell that typed the command ends the session. Options: `style` (pkill
// or killall), `session-env`, `reason`.

package execverb

import (
	"fmt"
	"os"
	"os/exec"
	"strconv"
	"strings"
)

const gateProcessScope = "process-scope"

func init() { gateRegistry[gateProcessScope] = buildProcessScope }

type processScope struct {
	style      string // "pkill" or "killall"
	sessionEnv string // names the variable whose value marks one seat's processes
	reason     string
	table      procTable
	list       func(args []string) ([]int, error)
}

func buildProcessScope(gs GateSpec) (gateFunc, error) {
	if len(gs.Patterns) > 0 || len(gs.Allow) > 0 {
		return nil, fmt.Errorf("%s takes `style`, `session-env` and `reason`, not pattern or allow", gateProcessScope)
	}
	p := processScope{table: hostProcs{}, list: pgrepList}
	for key, values := range gs.Options {
		if len(values) != 1 {
			return nil, fmt.Errorf("%s: %q expects exactly one value, got %d", gateProcessScope, key, len(values))
		}
		switch key {
		case "style":
			p.style = values[0]
		case "session-env":
			p.sessionEnv = values[0]
		case "reason":
			p.reason = values[0]
		default:
			return nil, fmt.Errorf("%s: unknown node %q", gateProcessScope, key)
		}
	}
	if p.style != "pkill" && p.style != "killall" {
		return nil, fmt.Errorf("%s needs `style \"pkill\"` or `style \"killall\"`: it must say which argv grammar it reads", gateProcessScope)
	}
	return p.check, nil
}

// check refuses on the first match outside the seat, and refuses a call it cannot
// read or list, since a kill that cannot be bounded is the one this gate stops.
func (p processScope) check(argv []string) error {
	lists, err := p.selectors(argv)
	if err != nil {
		return p.refuse(err.Error())
	}
	self := os.Getpid()
	seat := p.seatRoot()
	ancestors := p.ancestors(self)
	for _, args := range lists {
		pids, err := p.list(args)
		if err != nil {
			return p.refuse("the matches could not be listed: " + err.Error())
		}
		for _, pid := range pids {
			if pid == self {
				continue
			}
			if msg := p.judge(pid, seat, ancestors); msg != "" {
				return p.refuse(msg)
			}
		}
	}
	return nil
}

// judge names why pid is out of scope, or returns "" when it is the seat's own.
func (p processScope) judge(pid, seat int, ancestors map[int]bool) string {
	name := p.table.comm(pid)
	if ancestors[pid] {
		return fmt.Sprintf("the pattern matches the calling shell or seat (pid %d %s). Write the pattern so its own command line does not match, such as '[s]leep 99'", pid, name)
	}
	if !p.descends(pid, seat) {
		return fmt.Sprintf("the pattern matches pid %d (%s), which is not a descendant of this seat. Signal a pid you started, or `pkill -P <your shell pid>`", pid, name)
	}
	return ""
}

func (p processScope) refuse(msg string) error {
	if p.reason != "" {
		msg += ": " + p.reason
	}
	return fmt.Errorf("%s", msg)
}

// seatRoot is the topmost ancestor whose environment carries the caller's
// session-env value. Without that variable it is the calling shell.
func (p processScope) seatRoot() int {
	root := os.Getppid()
	want := ""
	if p.sessionEnv != "" {
		want = os.Getenv(p.sessionEnv)
	}
	for want != "" {
		up, ok := p.table.parent(root)
		if !ok || up <= 1 {
			break
		}
		if got, ok := p.table.envValue(up, p.sessionEnv); !ok || got != want {
			break
		}
		root = up
	}
	return root
}

// maxDepth bounds every parent walk, so a table that loops cannot hang the gate.
const maxDepth = 256

func (p processScope) ancestors(pid int) map[int]bool {
	out := map[int]bool{}
	for i := 0; i < maxDepth; i++ {
		up, ok := p.table.parent(pid)
		if !ok || up <= 1 {
			break
		}
		out[up] = true
		pid = up
	}
	return out
}

// descends reports whether root is a strict ancestor of pid.
func (p processScope) descends(pid, root int) bool {
	for i := 0; i < maxDepth; i++ {
		up, ok := p.table.parent(pid)
		if !ok || up <= 1 {
			return false
		}
		if up == root {
			return true
		}
		pid = up
	}
	return false
}

// pgrepList asks the system pgrep which processes a selector names. Exit 1 is
// no match, which signals nothing.
func pgrepList(args []string) ([]int, error) {
	out, err := exec.Command("pgrep", args...).Output()
	if ee, ok := err.(*exec.ExitError); ok && ee.ExitCode() == 1 { //nolint:errorlint // ExitError is returned unwrapped by Output
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var pids []int
	for _, f := range strings.Fields(string(out)) {
		n, err := strconv.Atoi(f)
		if err != nil {
			return nil, fmt.Errorf("pgrep printed %q, not a pid", f)
		}
		pids = append(pids, n)
	}
	return pids, nil
}
