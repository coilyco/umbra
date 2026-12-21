package execverb

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/coilyco/umbra/pkg/exitcode"
	"github.com/coilyco/umbra/pkg/negcontrol"
)

// caseKeep survives the clearing: a gate that drops the home directory or runs a
// resolver needs them, and a case that sets one of them wins.
var caseKeep = []string{"HOME", "USERPROFILE", "HOMEDRIVE", "HOMEPATH", "PATH", "TMPDIR", "TMP", "TEMP", "SystemRoot"}

// gateControls runs every must-refuse and must-admit case in gf, in order.
func gateControls(ctx context.Context, gf *Guardfile) ([]negcontrol.Control, error) {
	var out []negcontrol.Control
	for gi, g := range gf.Grants {
		for _, gc := range g.GateCases {
			c, err := gateControl(ctx, gf, gi, gc)
			if err != nil {
				return nil, err
			}
			out = append(out, c)
		}
	}
	return out, nil
}

func gateControl(ctx context.Context, gf *Guardfile, gi int, gc GateCase) (c negcontrol.Control, err error) {
	g := gf.Grants[gi]
	gateIndex, err := g.gateFor(gc)
	if err != nil {
		return c, err
	}
	tmp, err := os.MkdirTemp("", "umbra-gate-case-")
	if err != nil {
		return c, fmt.Errorf("gate case %q: %w", gc.Label, err)
	}
	defer func() { _ = os.RemoveAll(tmp) }()
	gc = gc.expand(tmp)
	if err := gc.build(tmp); err != nil {
		return c, fmt.Errorf("gate case %q: %w", gc.Label, err)
	}
	argv := append(append(append([]string{}, gf.Group...), g.Subcommand...), gc.Argv...)
	run := func() error {
		got, err := invoke(ctx, gf, argv)
		if err != nil {
			return err
		}
		if gc.Admit {
			c = negcontrol.Control{Kind: "gate admit", Rule: gc.Label, Argv: argv, Admits: true,
				Admitted: got.Spawned && got.Code == 0, Observed: got.String()}
			return nil
		}
		c = gateRefusal(ctx, gf, gi, gateIndex, gc, argv, got)
		return nil
	}
	if err := inCaseEnv(gc, run); err != nil {
		return c, fmt.Errorf("gate case %q: %w", gc.Label, err)
	}
	return c, nil
}

// gateRefusal judges a must-refuse: refused with the gate's own text, and the
// call reaching the binary once that gate is removed. Runs inside the case's env.
func gateRefusal(ctx context.Context, gf *Guardfile, gi, gateIndex int, gc GateCase, argv []string, got negcontrol.Outcome) negcontrol.Control {
	g := gf.Grants[gi]
	want := ""
	if gates, err := buildGates(g); err == nil {
		args, perr := applyPins(gc.Argv, g)
		if perr != nil {
			args = gc.Argv
		}
		if gerr := gates[gateIndex](args); gerr != nil {
			want = refused(gerr, "this call is refused by a Guardfile gate").Error()
		}
	}
	without := *gf
	without.Grants = append([]Grant(nil), gf.Grants...)
	var kept []GateSpec
	kept = append(kept, g.Gates[:gateIndex]...)
	kept = append(kept, g.Gates[gateIndex+1:]...)
	without.Grants[gi].Gates = kept
	gone, err := invoke(ctx, &without, argv)
	if err != nil {
		gone = negcontrol.Outcome{Code: -1, Text: "mount refused: " + err.Error()}
	}
	rule := g.Gates[gateIndex].Name + ": " + gc.Label
	return negcontrol.Judge("gate refuse", rule, argv, got, gone, want, exitcode.PolicyDenied)
}

// expand puts the case's directory where {tmp} stands.
func (gc GateCase) expand(tmp string) GateCase {
	sub := func(s string) string { return strings.ReplaceAll(s, casePlaceholder, filepath.ToSlash(tmp)) }
	out := gc
	out.Cwd = sub(gc.Cwd)
	out.Argv = nil
	for _, a := range gc.Argv {
		out.Argv = append(out.Argv, sub(a))
	}
	out.Env = nil
	for _, e := range gc.Env {
		out.Env = append(out.Env, CaseEnv{Name: e.Name, Value: sub(e.Value)})
	}
	out.Fixtures = nil
	for _, f := range gc.Fixtures {
		out.Fixtures = append(out.Fixtures, CaseFixture{Kind: f.Kind, Path: sub(f.Path), Target: sub(f.Target), Content: sub(f.Content)})
	}
	return out
}

// build writes the case's fixtures. A symlink target may point anywhere, since
// pinning that is the use, but a fixture itself never leaves the case's directory.
func (gc GateCase) build(tmp string) error {
	root := filepath.Clean(filepath.FromSlash(filepath.ToSlash(tmp)))
	for _, f := range gc.Fixtures {
		p := filepath.Clean(filepath.FromSlash(f.Path))
		if rel, err := filepath.Rel(root, p); err != nil || rel == ".." || strings.HasPrefix(rel, ".."+string(filepath.Separator)) {
			return fmt.Errorf("%s %q leaves the case directory", f.Kind, f.Path)
		}
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			return err
		}
		var err error
		switch f.Kind {
		case "dir":
			err = os.MkdirAll(p, 0o700)
		case "file":
			err = os.WriteFile(p, []byte(f.Content), 0o600)
		case "symlink":
			err = os.Symlink(filepath.FromSlash(f.Target), p)
		}
		if err != nil {
			return err
		}
	}
	return nil
}

// inCaseEnv runs fn with only the case's variables set, in its working directory,
// then restores both. Not safe to run concurrently, like negcontrol.Run.
func inCaseEnv(gc GateCase, fn func() error) error {
	saved := os.Environ()
	wd, err := os.Getwd()
	if err != nil {
		return err
	}
	defer func() {
		os.Clearenv()
		for _, kv := range saved {
			if k, v, ok := strings.Cut(kv, "="); ok && k != "" {
				_ = os.Setenv(k, v)
			}
		}
		_ = os.Chdir(wd)
	}()
	for _, kv := range saved {
		k, _, _ := strings.Cut(kv, "=")
		if !keptAcrossCase(k) {
			_ = os.Unsetenv(k)
		}
	}
	for _, e := range gc.Env {
		if err := os.Setenv(e.Name, e.Value); err != nil {
			return err
		}
	}
	if gc.Cwd != "" {
		if err := os.Chdir(filepath.FromSlash(gc.Cwd)); err != nil {
			return err
		}
	}
	return fn()
}

func keptAcrossCase(name string) bool {
	for _, k := range caseKeep {
		if strings.EqualFold(name, k) {
			return true
		}
	}
	return false
}
