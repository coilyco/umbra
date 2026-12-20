package execverb

import (
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/coilyco/umbra/pkg/exitcode"
)

const findExecGuardfile = `wrap ward fs find {
    exec find
    can run "*" {
        allow-operand "{}" ";" "+"
        gate paths-within {
            operands "find"
            root-env "TEST_FS_ROOTS"
            reason "work on a copy inside the shadow"
        }
    }
}`

func TestFindExecRunsInsideTheRootsAndStampsTheSkip(t *testing.T) {
	inside, _ := shadow(t)
	for _, tail := range [][]string{
		{"-exec", "rm", "{}", ";"},
		{"-exec", "grep", "-l", "x", "{}", "+"},
	} {
		argv := append([]string{filepath.Join(inside, "projects")}, tail...)
		records, cp, err := runAudited(t, findExecGuardfile, append([]string{"fs", "find"}, argv...)...)
		if err != nil {
			t.Fatalf("%v: %v", tail, err)
		}
		if !reflect.DeepEqual(cp.argv, argv) {
			t.Fatalf("the tokens must reach find untouched: got %q, want %q", cp.argv, argv)
		}
		if len(records) != 1 || !records[0].PolicySkipped {
			t.Fatalf("%v: want one row stamped policy_skipped, got %+v", tail, records)
		}
	}
}

func TestFindExecOutsideTheRootsRefusesWithThePathsWithinReason(t *testing.T) {
	_, outside := shadow(t)
	_, cp, err := runAudited(t, findExecGuardfile, "fs", "find", outside, "-exec", "rm", "{}", ";")
	if err == nil || exitcode.Of(err) != exitcode.PolicyDenied {
		t.Fatalf("want policy_denied, got %v", err)
	}
	if !strings.Contains(err.Error(), "is outside the directories this call may touch") ||
		!strings.Contains(err.Error(), "work on a copy inside the shadow") {
		t.Fatalf("want the paths-within refusal, got %v", err)
	}
	if cp.bin != "" {
		t.Fatalf("a refused call must not spawn, ran %q", cp.bin)
	}
}

func TestAnOperandWithMoreThanTheTokenIsStillGated(t *testing.T) {
	inside, _ := shadow(t)
	for _, bad := range []string{"{}x", "a;b", ";rm", "+&", "$(id)", "{} ", "`id`"} {
		_, cp, err := runAudited(t, findExecGuardfile, "fs", "find", filepath.Join(inside, "projects"), "-exec", "echo", bad, ";")
		if err == nil || exitcode.Of(err) != exitcode.PolicyDenied || !strings.Contains(err.Error(), "shell metacharacter rejected") {
			t.Errorf("%q: want the metacharacter refusal, got %v", bad, err)
		}
		if cp.bin != "" {
			t.Errorf("%q: a refused call must not spawn", bad)
		}
	}
}

func TestWithoutAllowOperandTheTokensStillRefuse(t *testing.T) {
	inside, _ := shadow(t)
	src := strings.Replace(findExecGuardfile, `allow-operand "{}" ";" "+"`, "", 1)
	for _, tok := range []string{"{}", ";", "+"} {
		_, _, err := runAudited(t, src, "fs", "find", filepath.Join(inside, "projects"), "-exec", "rm", tok)
		wantRefused := tok != "+"
		if wantRefused != (err != nil) {
			t.Errorf("%q: refused=%v, want %v (%v)", tok, err != nil, wantRefused, err)
		}
	}
}

func TestAllowOperandNamesOnlyTheClosedSet(t *testing.T) {
	for _, body := range []string{`allow-operand "$"`, `allow-operand "{}x"`, `allow-operand`, `allow-operand "|"`} {
		src := `wrap ward fs find { exec find; can run "*" { ` + body + ` } }`
		if _, err := Parse([]byte(src)); err == nil {
			t.Errorf("%s: want a parse refusal", body)
		}
	}
}
