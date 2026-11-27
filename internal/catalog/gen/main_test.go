package main

import (
	"strings"
	"testing"

	"github.com/Andr0id88/dittybag/internal/catalog"
)

func TestGenReplacesBetweenMarkersOnly(t *testing.T) {
	before := "# title\n\nintro text  \n<!-- tools:start -->\n"
	after := "<!-- tools:end -->\n\ntrailing *text*\n"
	doc := before + "old table\nmore old\n" + after
	tools := []catalog.Tool{
		{Name: "zeta", Description: "Last tool", Homepage: "https://z.example", Binaries: []string{"zeta"}},
		{Name: "alpha", Description: "First | tool", Homepage: "https://a.example", Binaries: []string{"a1", "a2"}},
	}
	out, err := generate([]byte(doc), tools)
	if err != nil {
		t.Fatal(err)
	}
	s := string(out)
	if !strings.HasPrefix(s, before) {
		t.Errorf("content before the start marker changed:\n%s", s)
	}
	if !strings.HasSuffix(s, after) {
		t.Errorf("content after the end marker changed:\n%s", s)
	}
	mid := strings.TrimSuffix(strings.TrimPrefix(s, before), after)
	want := "\n| Tool | What it is | Binaries |\n|---|---|---|\n" +
		"| [alpha](https://a.example) | First \\| tool | `a1`, `a2` |\n" +
		"| [zeta](https://z.example) | Last tool | `zeta` |\n\n"
	if mid != want {
		t.Errorf("table:\n got %q\nwant %q", mid, want)
	}
	again, err := generate(out, tools)
	if err != nil || string(again) != s {
		t.Errorf("not idempotent: err=%v\n%s", err, again)
	}
}

func TestGenMissingMarkersFails(t *testing.T) {
	tools := []catalog.Tool{{Name: "a", Binaries: []string{"a"}}}
	for name, doc := range map[string]string{
		"none":     "# readme\n",
		"no end":   "<!-- tools:start -->\n",
		"no start": "<!-- tools:end -->\n",
		"reversed": "<!-- tools:end -->\n<!-- tools:start -->\n",
	} {
		if _, err := generate([]byte(doc), tools); err == nil {
			t.Errorf("%s: want error, got nil", name)
		}
	}
}

func TestGenRealCatalog(t *testing.T) {
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	out, err := generate([]byte("<!-- tools:start -->\n<!-- tools:end -->\n"), cat.Tools())
	if err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"[kubectl](", "[talosctl](", "[yq]("} {
		if !strings.Contains(string(out), name) {
			t.Errorf("missing %s in\n%s", name, out)
		}
	}
}
