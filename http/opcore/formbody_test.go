package opcore_test

import (
	"context"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"reflect"
	"testing"

	"github.com/coilyco/umbra/http/opcore"
	"github.com/coilyco/umbra/pkg/valuesource"
)

const formGrantSrc = `wrap example api {
    base-url "https://example.invalid"
    auth bearer { value env "T" }
    can create file-detail {
        path "/details"
        method "POST"
        body {
            field "itemcount" type="integer"
            array "publishedfileids" items="string"
            field "since" type="number"
        }
        set format="json"
        form-encoded arrays="indexed"
    }
}
`

// The Steam GetPublishedFileDetails shape COI-5582 could not write.
func TestFormEncodedGrantSendsAForm(t *testing.T) {
	var gotType string
	var got url.Values
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotType = r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		got, _ = url.ParseQuery(string(raw))
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	t.Cleanup(srv.Close)
	descs, cfg, err := opcore.ParseInline([]byte(formGrantSrc))
	if err != nil {
		t.Fatalf("ParseInline: %v", err)
	}
	cfg.BaseURL, cfg.Client = srv.URL, srv.Client()
	cfg.Auth, cfg.Providers = tokenAuth("s3cret"), valuesource.Merge(nil)
	op := opcore.Operation{RT: opcore.NewRuntime(cfg), Desc: descs[0]}
	if _, err := op.Execute(context.Background(), opcore.Args{Body: map[string]any{
		"itemcount":        2,
		"publishedfileids": []any{"11", "22 & more"},
		"since":            1700000060.5,
	}}); err != nil {
		t.Fatalf("Execute: %v", err)
	}
	want := url.Values{
		"itemcount":           {"2"},
		"publishedfileids[0]": {"11"},
		"publishedfileids[1]": {"22 & more"},
		"since":               {"1700000060.5"},
		"format":              {"json"},
	}
	if gotType != "application/x-www-form-urlencoded" || !reflect.DeepEqual(got, want) {
		t.Fatalf("sent %q %v, want a form of %v", gotType, got, want)
	}
}

func TestEncodeBodyShapes(t *testing.T) {
	form := opcore.Descriptor{Form: &opcore.FormEncoding{}}
	body, _, err := opcore.EncodeBody(form, []byte(`{"id":["a","b"],"on":true,"big":12345678901234567890}`))
	if err != nil || string(body) != "big=12345678901234567890&id=a&id=b&on=true" {
		t.Fatalf("body = %q (error %v)", body, err)
	}
	for _, nested := range []string{`{"a":{"b":1}}`, `{"a":[[1]]}`, `{"a":null}`, `[1]`} {
		if _, _, err := opcore.EncodeBody(form, []byte(nested)); err == nil {
			t.Errorf("%s: encoded, want a refusal", nested)
		}
	}
	plain, contentType, err := opcore.EncodeBody(opcore.Descriptor{}, []byte(`{"a":1}`))
	if err != nil || contentType != "application/json" || string(plain) != `{"a":1}` {
		t.Fatalf("an undeclared grant changed: %q %q %v", plain, contentType, err)
	}
}

func TestParseInlineFormEncodedFailsClosed(t *testing.T) {
	for name, child := range map[string]string{
		"nothing to encode": `form-encoded`,
		"unknown property":  `body "a"; form-encoded style="x"`,
		"bad arrays":        `body "a"; form-encoded arrays="csv"`,
		"an argument":       `body "a"; form-encoded "yes"`,
		"declared twice":    `body "a"; form-encoded; form-encoded`,
	} {
		src := "wrap example api {\n base-url \"https://example.invalid\"\n auth bearer { value env \"T\" }\n can create thing {\n path \"/t\"\n " + child + "\n }\n}\n"
		if _, _, err := opcore.ParseInline([]byte(src)); err == nil {
			t.Errorf("%s: parsed, want a load error", name)
		}
	}
}
