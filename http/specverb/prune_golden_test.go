package specverb

import (
	"bytes"
	"compress/gzip"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"testing"

	"github.com/coilyco/umbra/http/guardfile"
)

// TestPruneMatchesTheKinV0142Locks holds pruning to the bytes kin-openapi v0.142.0
// produced, the last version COI-3135 found correct, for every operation in each fixture.
func TestPruneMatchesTheKinV0142Locks(t *testing.T) {
	for _, name := range []string{"tailscale.openapi.yaml", "trello.openapi.json"} {
		t.Run(name, func(t *testing.T) {
			full := readSpec(t, name)
			pruned, err := Prune(full, grantEveryOperation(t, name, full))
			if err != nil {
				t.Fatalf("Prune: %v", err)
			}
			want := readGolden(t, name+".all.json.gz")
			if !bytes.Equal(pruned, want) {
				t.Fatalf("pruned lock drifted from the v0.142.0 golden: %s", firstDiff(pruned, want))
			}
		})
	}
}

// grantEveryOperation builds a guardfile granting every operation in the spec.
func grantEveryOperation(t *testing.T, name string, full []byte) *guardfile.Guardfile {
	t.Helper()
	typed, err := parseOpenAPI3(full)
	if err != nil {
		t.Fatalf("parse: %v", err)
	}
	// By method and path, since a spec may reuse one operationId (trello does, three times).
	var addrs []string
	for _, methods := range typed.ops {
		for _, op := range methods {
			addrs = append(addrs, fmt.Sprintf("op method=%q path=%q", op.method, op.path))
		}
	}
	sort.Strings(addrs)
	var b strings.Builder
	fmt.Fprintf(&b, "wrap ward ops x {\n\tspec %s\n\tauth bearer { value env \"X\" }\n", name)
	for i, a := range addrs {
		fmt.Fprintf(&b, "\tcan get op%d { %s }\n", i, a)
	}
	b.WriteString("}\n")
	gf, err := guardfile.Parse([]byte(b.String()))
	if err != nil {
		t.Fatalf("guardfile: %v", err)
	}
	return gf
}

func readGolden(t *testing.T, name string) []byte {
	t.Helper()
	f, err := os.Open(filepath.Join("testdata", "prune-golden", name))
	if err != nil {
		t.Fatalf("open golden: %v", err)
	}
	defer f.Close()
	zr, err := gzip.NewReader(f)
	if err != nil {
		t.Fatalf("gunzip golden: %v", err)
	}
	out, err := io.ReadAll(zr)
	if err != nil {
		t.Fatalf("read golden: %v", err)
	}
	return out
}

// firstDiff names the first differing line, so a drift points at its field.
func firstDiff(got, want []byte) string {
	g, w := strings.Split(string(got), "\n"), strings.Split(string(want), "\n")
	for i := 0; i < len(g) && i < len(w); i++ {
		if g[i] != w[i] {
			return fmt.Sprintf("line %d: got %q, want %q", i+1, g[i], w[i])
		}
	}
	return fmt.Sprintf("length: got %d lines, want %d", len(g), len(w))
}
