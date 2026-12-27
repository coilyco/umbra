// The argv grammars the process-scope gate reads: a pkill or killall call becomes
// the pgrep selections that list what it would signal. A flag the gate does not
// know fails the call, since an unread flag could widen the match.

package execverb

import (
	"fmt"
	"strings"
)

var signalNames = map[string]bool{
	"HUP": true, "INT": true, "QUIT": true, "ILL": true, "TRAP": true, "ABRT": true,
	"BUS": true, "FPE": true, "KILL": true, "USR1": true, "SEGV": true, "USR2": true,
	"PIPE": true, "ALRM": true, "TERM": true, "STKFLT": true, "CHLD": true, "CONT": true,
	"STOP": true, "TSTP": true, "TTIN": true, "TTOU": true, "URG": true, "XCPU": true,
	"XFSZ": true, "VTALRM": true, "PROF": true, "WINCH": true, "IO": true, "POLL": true,
	"PWR": true, "SYS": true,
}

// isSignalToken reads `-9`, `-KILL` and `-SIGTERM`, the way both tools take a
// leading signal.
func isSignalToken(tok string) bool {
	name := strings.TrimPrefix(tok, "-")
	if len(tok) < 2 || tok[0] != '-' || name == "" {
		return false
	}
	if strings.Trim(name, "0123456789") == "" {
		return true
	}
	return signalNames[strings.TrimPrefix(name, "SIG")]
}

// selectors turns the call into pgrep argument lists, one per name it selects.
func (p processScope) selectors(argv []string) ([][]string, error) {
	if p.style == "killall" {
		return killallSelectors(argv)
	}
	return pkillSelectors(argv)
}

var (
	helpFlags        = set("-h", "--help", "-V", "--version")
	pkillDropValue   = set("--signal", "-q", "--queue")
	pkillDropAlone   = set("-e", "--echo")
	killallDropValue = set("-s", "--signal", "-o", "--older-than", "-y", "--younger-than")
	killallQuiet     = set("--exact", "--quiet", "--verbose", "--wait", "--interactive")
)

var killallToggle = map[string]func(*killallArgs){
	"-r": func(k *killallArgs) { k.regex = true }, "--regexp": func(k *killallArgs) { k.regex = true },
	"-I": func(k *killallArgs) { k.ignoreCase = true }, "--ignore-case": func(k *killallArgs) { k.ignoreCase = true },
}

func set(words ...string) map[string]bool {
	out := map[string]bool{}
	for _, w := range words {
		out[w] = true
	}
	return out
}

// valueAfter is the word following argv[i], if the call has one.
func valueAfter(argv []string, i int) (string, bool) {
	if i+1 < len(argv) {
		return argv[i+1], true
	}
	return "", false
}

// pkillSelectors drops what only the signal step reads and keeps every selector.
// Help and version select nothing and signal nothing.
func pkillSelectors(argv []string) ([][]string, error) {
	var keep []string
	for i := 0; i < len(argv); i++ {
		tok := argv[i]
		switch {
		case helpFlags[tok]:
			return nil, nil
		case i == 0 && isSignalToken(tok), pkillDropAlone[tok],
			strings.HasPrefix(tok, "--signal="), strings.HasPrefix(tok, "--queue="):
		case pkillDropValue[tok]:
			i++
		default:
			keep = append(keep, tok)
		}
	}
	if len(keep) == 0 {
		return nil, fmt.Errorf("pkill without a pattern or selector")
	}
	return [][]string{keep}, nil
}

// killallArgs is what a killall call selects: exact names, or patterns under -r.
type killallArgs struct {
	names, user       []string
	regex, ignoreCase bool
}

// killallSelectors reads names as exact process names, or as patterns under -r.
func killallSelectors(argv []string) ([][]string, error) {
	var k killallArgs
	for i := 0; i < len(argv); i++ {
		if helpFlags[argv[i]] {
			return nil, nil
		}
		used, err := k.take(argv, i)
		if err != nil {
			return nil, err
		}
		i += used
	}
	return k.lists(), nil
}

// take reads argv[i] and returns how many words after it the flag consumed.
func (k *killallArgs) take(argv []string, i int) (int, error) {
	tok := argv[i]
	switch {
	case i == 0 && isSignalToken(tok), strings.HasPrefix(tok, "--signal="), killallQuiet[tok], isQuiet(tok):
	case killallDropValue[tok]:
		return 1, nil
	case tok == "-u" || tok == "--user":
		who, ok := valueAfter(argv, i)
		if !ok {
			return 0, fmt.Errorf("killall %s needs a user", tok)
		}
		k.user = []string{"-u", who}
		return 1, nil
	case killallToggle[tok] != nil:
		killallToggle[tok](k)
	case tok == "--":
		k.names = append(k.names, argv[i+1:]...)
		return len(argv) - i - 1, nil
	case strings.HasPrefix(tok, "-") && tok != "-":
		return 0, fmt.Errorf("killall flag %q is not one this guard reads", tok)
	default:
		k.names = append(k.names, tok)
	}
	return 0, nil
}

// isQuiet is a short flag cluster that only changes how killall reports: -e -i -q -v -w.
func isQuiet(tok string) bool {
	return len(tok) > 1 && tok[0] == '-' && tok[1] != '-' && strings.Trim(tok[1:], "eiqvw") == ""
}

func (k *killallArgs) lists() [][]string {
	var lists [][]string
	for _, name := range k.names {
		args := append([]string{}, k.user...)
		if !k.regex {
			args = append(args, "-x")
		}
		if k.ignoreCase {
			args = append(args, "-i")
		}
		lists = append(lists, append(args, "--", name))
	}
	return lists
}
