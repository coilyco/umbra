package umbra

import (
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

const gateCaseGuardfile = `wrap rm {
	exec rm
	replace
	can run "*" {
		gate paths-within {
			operands "positional"
			root-parent-env "UMBRA_TEST_SHADOW"
			%s
		}
		must-refuse "outside the shadow" {
			env "UMBRA_TEST_SHADOW" "{tmp}/shadow/projects"
			argv "{tmp}/elsewhere/x"
		}
		must-admit "inside the shadow" {
			env "UMBRA_TEST_SHADOW" "{tmp}/shadow/projects"
			argv "{tmp}/shadow/projects/x"
		}
	}
}
`

func controlsReport(t *testing.T, extra string) (string, error) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "rm.guardfile.kdl")
	if err := os.WriteFile(path, []byte(strings.Replace(gateCaseGuardfile, "%s", extra, 1)), 0o600); err != nil {
		t.Fatal(err)
	}
	results, err := Controls(t.Context(), Options{GuardfilePath: path})
	if err != nil {
		t.Fatalf("Controls: %v", err)
	}
	var out bytes.Buffer
	err = WriteControls(&out, results)
	return out.String(), err
}

func TestControlsPassesAGateThatRefuses(t *testing.T) {
	out, err := controlsReport(t, "")
	if err != nil || !strings.Contains(out, "2 of 2 rules hold") {
		t.Fatalf("err = %v, report = %q, want both cases to hold", err, out)
	}
}

// COI-5433: widening the gate to a root that holds the refused operand makes
// `umbra controls` fail.
func TestControlsFailsAWidenedPathsWithinGate(t *testing.T) {
	out, err := controlsReport(t, `root "`+filepath.ToSlash(os.TempDir())+`"`)
	if !errors.Is(err, ErrControlsFailed) {
		t.Fatalf("err = %v, want ErrControlsFailed", err)
	}
	if !strings.Contains(out, "FAILS") || !strings.Contains(out, "outside the shadow") {
		t.Fatalf("report = %q, want the refusal case named as failing", out)
	}
}
