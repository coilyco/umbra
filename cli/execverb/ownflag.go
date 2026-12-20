// Which flags the wrapped tool itself reads. A rule that a flag be present must
// not be met by a token the tool treats as data (COI-5581).

package execverb

import "strings"

// terminator is where a tool stops reading its own flags.
func terminator(args []string) int {
	for i, a := range args {
		if a == "--" {
			return i
		}
	}
	return len(args)
}

// hasOwnFlag reports whether the tool reads flag from args: ahead of `--`, and
// not as the value of a declared `value-flag`.
func hasOwnFlag(args []string, flag string, valueFlags []string) bool {
	takesNext := map[string]bool{}
	for _, f := range valueFlags {
		takesNext[f] = true
	}
	own := args[:terminator(args)]
	for i := 0; i < len(own); i++ {
		if own[i] == flag || strings.HasPrefix(own[i], flag+"=") {
			return true
		}
		if takesNext[own[i]] {
			i++
		}
	}
	return false
}
