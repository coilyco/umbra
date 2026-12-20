package execverb

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/urfave/cli/v3"

	"github.com/coilyco/umbra/http/guardfile"
)

// umbra#6821: absence carries four meanings at once - withheld by policy, not
// implemented, not offered upstream, or the search missed it. A stub states one.
const withholdGuardfile = `wrap ward repo {
    exec gh
    can run list
    can run archive
    withhold delete {
        reason "Deleting a repo exceeds what this audit trail can reconstruct."
        alternative "archive"
    }
}`

func buildWithhold(t *testing.T, src string) (*cli.Command, error) {
	t.Helper()
	gf, err := Parse([]byte(src))
	if err != nil {
		return nil, err
	}
	return Build(Config{Guardfile: gf, Run: func(context.Context, string, []string, []string) error {
		t.Error("a withheld verb must reach no binary")
		return nil
	}})
}

func TestWithheldVerbIsVisibleInTheTree(t *testing.T) {
	root, err := buildWithhold(t, withholdGuardfile)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	leaf := findChild(root, "delete")
	if leaf == nil {
		t.Fatal("a withheld verb must be mounted: an absent one is the silence it replaces")
	}
	// The refusal leads, so a reader scanning the first clause rules it out.
	if !strings.HasPrefix(leaf.Usage, "NOT AVAILABLE") {
		t.Errorf("usage should lead with the refusal, got %q", leaf.Usage)
	}
	for _, want := range []string{"audit trail", "archive"} {
		if !strings.Contains(leaf.Usage, want) {
			t.Errorf("usage missing %q: %s", want, leaf.Usage)
		}
	}
}

func TestWithheldVerbRefusesAndSpawnsNothing(t *testing.T) {
	root, err := buildWithhold(t, withholdGuardfile)
	if err != nil {
		t.Fatalf("Build: %v", err)
	}
	// The Run above fails the test if anything spawns.
	err = root.Run(context.Background(), []string{"repo", "delete", "kai/demo"})
	if err == nil {
		t.Fatal("a withheld verb must refuse every call")
	}
	var coded interface{ Kind() string }
	if !asCoded(err, &coded) || coded.Kind() != "policy_denied" {
		t.Errorf("kind = %v, want policy_denied: a refusal is not a failure to spawn", err)
	}
	for _, want := range []string{"withheld", "audit trail"} {
		if !strings.Contains(err.Error(), want) {
			t.Errorf("error missing %q: %v", want, err)
		}
	}
}

// A stub shadowing a live grant would advertise a working verb as refused, and
// the grant would look revoked with nothing revoking it.
func TestWithholdCannotShadowAGrantedVerb(t *testing.T) {
	src := `wrap ward repo {
    exec gh
    can run delete
    withhold delete {
        reason "x"
    }
}`
	if _, err := buildWithhold(t, src); err == nil {
		t.Fatal("a stub over a granted verb must fail closed")
	}
}

// A named alternative that does not exist sends a caller hunting for a verb
// they will never find, which is the second failure the stub exists to prevent.
func TestWithholdRefusesAnUngrantedAlternative(t *testing.T) {
	src := `wrap ward repo {
    exec gh
    can run list
    withhold delete {
        reason "x"
        alternative "archive"
    }
}`
	_, err := buildWithhold(t, src)
	if err == nil {
		t.Fatal("an alternative no grant mints must fail closed")
	}
	if !strings.Contains(err.Error(), "archive") {
		t.Errorf("error should name the missing alternative: %v", err)
	}
}

func TestWithholdNeedsAReason(t *testing.T) {
	src := `wrap ward repo {
    exec gh
    can run list
    withhold delete
}`
	if _, err := buildWithhold(t, src); err == nil {
		t.Fatal("a stub with no reason restates the absence it replaces and must fail closed")
	}
}

// A funnel takes the whole group, so a stub under one is unreachable. Refusing
// beats mounting something no caller can ever see.
func TestWithholdRefusedBesideAFunnel(t *testing.T) {
	for name, src := range map[string]string{
		"wildcard": `wrap ward repo {
    exec gh
    can run *
    withhold delete { reason "x" }
}`,
		"allow": `wrap "ward" "repo" {
    allow gh
    withhold delete { reason "x" }
}`,
	} {
		if _, err := buildWithhold(t, src); err == nil {
			t.Errorf("%s: a stub under a funnel is unreachable and must fail closed", name)
		}
	}
}

func TestWithholdRefusesUnknownChildAndDuplicate(t *testing.T) {
	cases := map[string]string{
		"unknown child": `wrap ward repo {
    exec gh
    can run list
    withhold delete { reason "x"; because "y" }
}`,
		"duplicate stub": `wrap ward repo {
    exec gh
    can run list
    withhold delete { reason "x" }
    withhold delete { reason "y" }
}`,
	}
	for name, src := range cases {
		if _, err := buildWithhold(t, src); err == nil {
			t.Errorf("%s must fail closed", name)
		}
	}
}

// asCoded is errors.As over the coded-error interface the exitcode package mints.
func asCoded(err error, target *interface{ Kind() string }) bool {
	return errors.As(err, target)
}

const anywhereGuardfile = `wrap aws {
    exec aws
    default-allow { reason "aws is broadly safe, one verb is not" }
    withhold ssm delete-parameter {
        match-anywhere
        reason "a deleted parameter cannot be brought back"
    }
}`

// COI-5452: a global flag before or between the words must not carry the verb
// past the stub, which matches by position without match-anywhere.
func TestMatchAnywhereRefusesAVerbPathWhateverFlagsSurroundIt(t *testing.T) {
	refused := [][]string{
		{"ssm", "delete-parameter", "--name", "x"},
		{"--region", "us-east-1", "ssm", "delete-parameter", "--name", "x"},
		{"ssm", "--region", "us-east-1", "delete-parameter", "--name", "x"},
		{"--reg", "us-east-1", "ssm", "delete-parameter", "--name", "x"},
	}
	forwarded := [][]string{
		{"ssm", "get-parameter", "--name", "x"},
		{"--region", "us-east-1", "ssm", "get-parameter"},
		{"s3", "ls"},
		{"delete-parameter", "ssm"},
	}
	gf := parseOrFail(t, anywhereGuardfile)
	var reached [][]string
	fb, err := NewFallback(Config{Guardfile: gf, Run: func(_ context.Context, _ string, argv, _ []string) error {
		reached = append(reached, argv)
		return nil
	}})
	if err != nil {
		t.Fatalf("NewFallback: %v", err)
	}
	for _, argv := range refused {
		if err := fb.Forward(context.Background(), argv); err == nil {
			t.Errorf("%v must be refused", argv)
		}
	}
	if len(reached) != 0 {
		t.Errorf("a refused call reached the binary: %v", reached)
	}
	for _, argv := range forwarded {
		if err := fb.Forward(context.Background(), argv); err != nil {
			t.Errorf("%v must be forwarded: %v", argv, err)
		}
	}
	if len(reached) != len(forwarded) {
		t.Errorf("forwarded %d calls, want %d", len(reached), len(forwarded))
	}
}

func TestMatchAnywhereNeedsDefaultAllow(t *testing.T) {
	_, err := buildWithhold(t, `wrap ward repo {
    exec gh
    can run list
    withhold delete { match-anywhere; reason "x" }
}`)
	if err == nil {
		t.Fatal("match-anywhere without default-allow must fail closed")
	}
}

func TestWithoutMatchAnywhereTheStubStaysPositional(t *testing.T) {
	gf := parseOrFail(t, strings.Replace(anywhereGuardfile, "        match-anywhere\n", "", 1))
	reached := 0
	fb, err := NewFallback(Config{Guardfile: gf, Run: func(context.Context, string, []string, []string) error {
		reached++
		return nil
	}})
	if err != nil {
		t.Fatalf("NewFallback: %v", err)
	}
	_ = fb.Forward(context.Background(), []string{"--region", "x", "ssm", "delete-parameter"})
	if reached != 1 {
		t.Errorf("the keyword is opt-in, so a plain stub forwards this call (reached=%d)", reached)
	}
}

func TestTopLevelWithholdReachesTheExecWrap(t *testing.T) {
	src, err := guardfile.Lower("git.guardfile.yaml", []byte(`wrap:
  command: [demo, git]
  kdl: |
    exec git
    replace
  can:
    - verb: run
      resource: status
withhold:
  - tool: push
    reason: nothing in this demo reaches a remote
    alternative: status
`))
	if err != nil {
		t.Fatalf("Lower: %v", err)
	}
	gf, err := Parse(src)
	if err != nil {
		t.Fatalf("Parse: %v", err)
	}
	if len(gf.Withheld) != 1 || gf.Withheld[0].Label() != "push" ||
		gf.Withheld[0].Reason != "nothing in this demo reaches a remote" {
		t.Fatalf("Withheld = %+v, want the top-level push stub", gf.Withheld)
	}
}

func TestTopLevelDenyNodesAreNeverDropped(t *testing.T) {
	const wrap = "wrap demo git {\n  exec git\n  can run status\n}\n"
	for name, tc := range map[string]struct{ node, want string }{
		"stub with no reason":  {`withhold "push"`, "needs a `reason`"},
		"served MCP only node": {`reject-empty-argument "create_issue" field="title"`, "reject-empty-argument"},
	} {
		t.Run(name, func(t *testing.T) {
			_, err := Parse([]byte(wrap + tc.node + "\n"))
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Parse err = %v, want it to mention %q", err, tc.want)
			}
		})
	}
}

func TestTopLevelWithholdCannotShadowAGrantedVerb(t *testing.T) {
	src := "wrap ward repo {\n  exec gh\n  can run delete\n}\nwithhold delete { reason \"x\"; }\n"
	if _, err := buildWithhold(t, src); err == nil {
		t.Fatal("a top-level stub over a granted verb must fail closed, not leave the verb running")
	}
}
