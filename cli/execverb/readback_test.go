package execverb

import (
	"context"
	"strings"
	"testing"

	"github.com/coilyco/umbra/pkg/exitcode"
)

// kvGuardfile writes a key, then reads it back independently and asserts what
// the write was asked to do. readBack is spliced in so a test can change it.
func kvGuardfile(readBack string) string {
	return `wrap ward server {
	exec kvtool
	can run put { argv put }
	can run get { argv get }
	action set {
		input key { positional; required }
		input value { positional; required }
		call run put { args "$key" "$value" }
		call run get { args "$key" }
		` + readBack + `
	}
}`
}

const landed = `read-back "json.value == $value" message="the value did not land"`

// kvStore fakes the tool: put answers success and stores only when it should,
// get answers whatever the store holds, as the given text.
type kvStore struct {
	storeOnPut bool
	readAs     string // "" renders {"value": <stored>}
	stored     string
	calls      []string
}

func (k *kvStore) run(_ context.Context, _ string, argv, _ []string) ([]byte, []byte, int, error) {
	k.calls = append(k.calls, strings.Join(argv, " "))
	switch argv[0] {
	case "put":
		if k.storeOnPut {
			k.stored = argv[2]
		}
		return []byte("ok"), nil, 0, nil // 200 whether or not it landed
	default:
		if k.readAs != "" {
			return []byte(k.readAs), nil, 0, nil
		}
		return []byte(`{"value": "` + k.stored + `"}`), nil, 0, nil
	}
}

func TestReadBackPassesWhenTheWriteLanded(t *testing.T) {
	kv := &kvStore{storeOnPut: true}
	if err := runKV(t, kvGuardfile(landed), kv, "set", "k", "v1"); err != nil {
		t.Fatalf("a landed write was refused: %v", err)
	}
	if len(kv.calls) != 2 {
		t.Fatalf("calls = %v, want a write then a read", kv.calls)
	}
}

// The failure mode this exists for: the write answered ok and applied nothing.
func TestReadBackRefusesAWriteThatReportedSuccessAndDidNotLand(t *testing.T) {
	kv := &kvStore{storeOnPut: false, stored: "old"}
	err := runKV(t, kvGuardfile(landed), kv, "set", "k", "v1")
	coded := exitcode.From(err)
	if coded == nil || coded.Kind() != "readback_failed" {
		t.Fatalf("error = %v, want readback_failed", err)
	}
	if !strings.Contains(err.Error(), "the value did not land") {
		t.Fatalf("refusal does not carry the author's message: %v", err)
	}
}

// fail-when passes silently on these: null, an empty read, prose, a missing key.
func TestReadBackRefusesAnUnreadableAnswer(t *testing.T) {
	for name, read := range map[string]string{
		"a missing key": `{"other": 1}`,
		"null":          `null`,
		"prose":         `not json at all`,
		"empty":         `{}`,
	} {
		t.Run(name, func(t *testing.T) {
			kv := &kvStore{storeOnPut: true, readAs: read}
			err := runKV(t, kvGuardfile(landed), kv, "set", "k", "v1")
			if coded := exitcode.From(err); coded == nil || coded.Kind() != "readback_failed" {
				t.Fatalf("error = %v, want readback_failed", err)
			}
		})
	}
}

func TestReadBackRefusalNeverPrintsTheRead(t *testing.T) {
	kv := &kvStore{readAs: `{"value": "s3cr3t-token"}`}
	err := runKV(t, kvGuardfile(landed), kv, "set", "k", "v1")
	if err == nil || strings.Contains(err.Error(), "s3cr3t-token") {
		t.Fatalf("the refusal carried response content, or did not refuse: %v", err)
	}
}

func TestReadBacksStackAndEachRefusesOnItsOwn(t *testing.T) {
	both := landed + `
		read-back "json.version > ` + "`1`" + `" message="the version did not move"`
	kv := &kvStore{readAs: `{"value": "v1", "version": 1}`}
	err := runKV(t, kvGuardfile(both), kv, "set", "k", "v1")
	if err == nil || !strings.Contains(err.Error(), "the version did not move") {
		t.Fatalf("error = %v, want the second assertion named", err)
	}
}

func TestReadBackWithoutAMessageNamesItsExpression(t *testing.T) {
	kv := &kvStore{readAs: `{"value": "other"}`}
	err := runKV(t, kvGuardfile(`read-back "json.value == $value"`), kv, "set", "k", "v1")
	if err == nil || !strings.Contains(err.Error(), "json.value == $value") {
		t.Fatalf("error = %v, want the expression as the reason", err)
	}
}

func TestReadBackFailsTheBuildWhereItCouldNotMeanARead(t *testing.T) {
	for name, src := range map[string]string{
		"one call": `wrap ward server {
	exec kvtool
	can run get { argv get }
	action peek { call run get; read-back "json.value" }
}`,
		"a bad expression": kvGuardfile(`read-back "json.value =="`),
		"unknown property": kvGuardfile(`read-back "json.value" because="x"`),
	} {
		t.Run(name, func(t *testing.T) {
			gf, err := Parse([]byte(src))
			if err == nil {
				_, err = Build(Config{Guardfile: gf})
			}
			if err == nil {
				t.Fatal("a read-back that could not mean one built")
			}
		})
	}
}

func TestStepResponseCarriesParsedJSONOnlyWhenStdoutIsOneDocument(t *testing.T) {
	if got := execStepResponse([]byte(`{"a": [1]}`+"\n"), nil, 0)["json"]; got == nil {
		t.Fatal("a JSON document was not exposed")
	}
	for _, out := range []string{"", "ok", `{"a":1} trailing`, `{"a":1}{"b":2}`} {
		if _, has := execStepResponse([]byte(out), nil, 0)["json"]; has {
			t.Errorf("stdout %q exposed as json", out)
		}
	}
}

func TestReadBackShowsInTheDryRunPlan(t *testing.T) {
	kv := &kvStore{}
	if err := runKV(t, kvGuardfile(landed), kv, "set", "--dry-run", "k", "v1"); err != nil {
		t.Fatalf("dry-run: %v", err)
	}
	if len(kv.calls) != 0 {
		t.Fatalf("dry-run fired %v", kv.calls)
	}
}

func runKV(t *testing.T, src string, kv *kvStore, argv ...string) error {
	t.Helper()
	return runAction(t, src, kv.run, argv...)
}
