package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// Each test below verifies a real demo end to end, so each builds umbra once and
// locks and builds a binary per format. They are skipped under -short.

const thingsSpec = `openapi: 3.0.3
info: {title: things, version: "1"}
paths:
  /things/{id}:
    get:
      operationId: getThing
      parameters:
        - {name: id, in: path, required: true, schema: {type: string}}
      responses:
        "200": {description: ok}
    delete:
      operationId: deleteThing
      parameters:
        - {name: id, in: path, required: true, schema: {type: string}}
      responses:
        "204": {description: gone}
`

// writeDemo lays a demo out under a temp dir named for its slug. Its workspace
// still lands in the real demos/.render, which is ignored, and is removed after.
func writeDemo(t *testing.T, slug, manifest string, files map[string]string) *Demo {
	t.Helper()
	dir := filepath.Join(t.TempDir(), slug)
	files["../demo.kdl"] = manifest
	for name, body := range files {
		p := filepath.Join(dir, ".umbra", name)
		if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	d, err := loadDemo(dir)
	if err != nil {
		t.Fatal(err)
	}
	return d
}

func verifyDemo(t *testing.T, d *Demo) *Result {
	t.Helper()
	if testing.Short() {
		t.Skip("builds umbra and a binary per demo")
	}
	root, err := filepath.Abs("..")
	if err != nil {
		t.Fatal(err)
	}
	res, w, err := verify(root, d)
	t.Cleanup(func() { _ = os.RemoveAll(w.root) })
	if err != nil {
		t.Fatalf("verify %s: %v", d.Slug, err)
	}
	if !res.Pass {
		t.Fatalf("verify %s failed: %s\nsteps: %+v", d.Slug, strings.Join(res.Failures, "; "), res.Steps)
	}
	return res
}

func TestVerifyExecTransport(t *testing.T) {
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("no git on PATH")
	}
	d := writeDemo(t, "txtest-exec", `demo txtest-exec {
    tool git
    state minted
    formats kdl
    step "git push" exit=2 shows="is withheld"
}`, map[string]string{"git.guardfile.kdl": `wrap demo git {
    exec git
    replace
    can run status
    withhold push {
        reason "nothing here reaches a remote"
        alternative "status"
    }
}`})
	if d.Transport != "exec" {
		t.Fatalf("a manifest with no transport node is %q, want exec", d.Transport)
	}
	verifyDemo(t, d)
}

// The vendored spec sits beside the guardfile, so verify has to carry it into
// the build project or lock goes to the network for the upstream's own copy.
func TestVerifySpecTransport(t *testing.T) {
	d := writeDemo(t, "txtest-spec", `demo txtest-spec {
    tool demo
    transport spec
    state minted
    formats kdl
    frame cols=100 rows=40
    step "demo ops things thing get --help" exit=0 shows="get"
    step "demo ops things thing delete 1" exit=5 shows="unknown verb"
}`, map[string]string{
		"demo.guardfile.kdl": `wrap demo ops things {
    spec things.openapi.yaml
    base-url "http://127.0.0.1:9/api"
    auth none
    can get thing
}`,
		"things.openapi.yaml": thingsSpec,
	})
	verifyDemo(t, d)
}

// Lock lists the upstream's tools, so the demo names a live stdio server. It is
// built here rather than fetched, and the guardfile carries its absolute path.
func TestVerifyMCPTransport(t *testing.T) {
	if testing.Short() {
		t.Skip("builds umbra and a binary per demo")
	}
	server := filepath.Join(t.TempDir(), "mcpfixture")
	if out, err := exec.Command("go", "build", "-o", server, "./testdata/mcpfixture").CombinedOutput(); err != nil {
		t.Fatalf("build the fixture server: %v\n%s", err, out)
	}
	d := writeDemo(t, "txtest-mcp", `demo txtest-mcp {
    tool demo
    transport mcp
    state minted
    formats kdl
    frame cols=200 rows=40
    step "demo ops things --help" exit=0 shows="echo"
    step "demo ops things drop_table" exit=5 shows="unknown verb"
}`, map[string]string{"demo.guardfile.kdl": `wrap demo ops things {
    mcp stdio {
        command "` + server + `"
    }
    can call echo
    never call drop_table
}`})
	verifyDemo(t, d)
}

func TestLoadDemoRejectsAnUnknownTransport(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "bad")
	if err := os.MkdirAll(filepath.Join(dir, ".umbra"), 0o755); err != nil {
		t.Fatal(err)
	}
	for name, body := range map[string]string{
		"demo.kdl":               "demo bad {\n    tool t\n    transport soap\n    state minted\n    formats kdl\n    step \"t x\" exit=0 shows=\"x\"\n}\n",
		".umbra/t.guardfile.kdl": "wrap t t {\n}\n",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := loadDemo(dir); err == nil || !strings.Contains(err.Error(), "transport") {
		t.Fatalf("err = %v, want a refusal naming the transport", err)
	}
}

// Only the format being installed goes into the build project: discovery would
// see three members for one tool if the twins came along.
func TestCopyProjectFilesTakesOneFormatAndTheSiblings(t *testing.T) {
	d := writeDemo(t, "txtest-copy", "demo txtest-copy {\n    tool demo\n    state minted\n    formats kdl yaml\n    step \"demo x\" exit=0 shows=\"x\"\n}\n",
		map[string]string{
			"demo.guardfile.kdl":  "wrap demo demo {\n}\n",
			"demo.guardfile.yaml": "wrap: {}\n",
			"spec.yaml":           "openapi: 3.0.3\n",
		})
	dst := t.TempDir()
	if err := copyProjectFiles(d, "yaml", dst); err != nil {
		t.Fatal(err)
	}
	var got []string
	entries, _ := os.ReadDir(dst)
	for _, e := range entries {
		got = append(got, e.Name())
	}
	if want := "demo.guardfile.yaml spec.yaml"; strings.Join(got, " ") != want {
		t.Fatalf("copied %v, want %s", got, want)
	}
}
