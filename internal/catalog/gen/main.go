// Command gen writes the supported tools table from the catalog into a
// Markdown file, between the <!-- tools:start --> and <!-- tools:end -->
// markers. Usage: go run ./gen <file>
package main

import (
	"bytes"
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"

	"github.com/Andr0id88/dittybag/internal/catalog"
)

const (
	startMarker = "<!-- tools:start -->\n"
	endMarker   = "<!-- tools:end -->"
)

func main() {
	if len(os.Args) != 2 {
		fmt.Fprintln(os.Stderr, "usage: gen <markdown file>")
		os.Exit(2)
	}
	if err := run(os.Args[1]); err != nil {
		fmt.Fprintln(os.Stderr, "gen:", err)
		os.Exit(1)
	}
}

func run(path string) error {
	cat, err := catalog.Load()
	if err != nil {
		return err
	}
	doc, err := os.ReadFile(path)
	if err != nil {
		return err
	}
	out, err := generate(doc, cat.Tools())
	if err != nil {
		return fmt.Errorf("%s: %w", path, err)
	}
	if bytes.Equal(out, doc) {
		return nil
	}
	return os.WriteFile(path, out, 0o644)
}

// generate replaces the text between the markers with the tools table and
// leaves everything else byte for byte.
func generate(doc []byte, tools []catalog.Tool) ([]byte, error) {
	s := string(doc)
	start := strings.Index(s, startMarker)
	end := strings.Index(s, endMarker)
	if start < 0 || end < 0 || end < start+len(startMarker) {
		return nil, errors.New("missing or misordered <!-- tools:start --> / <!-- tools:end --> markers")
	}
	head := s[:start+len(startMarker)]
	return []byte(head + table(tools) + s[end:]), nil
}

// table renders the tools sorted by name, framed by blank lines so Markdown
// sees it as a table.
func table(tools []catalog.Tool) string {
	tools = slices.Clone(tools)
	slices.SortFunc(tools, func(a, b catalog.Tool) int { return strings.Compare(a.Name, b.Name) })
	var b strings.Builder
	b.WriteString("\n| Tool | What it is | Binaries |\n|---|---|---|\n")
	for _, t := range tools {
		bins := make([]string, len(t.Binaries))
		for i, n := range t.Binaries {
			bins[i] = "`" + n + "`"
		}
		fmt.Fprintf(&b, "| [%s](%s) | %s | %s |\n", t.Name, t.Homepage, cell(t.Description), strings.Join(bins, ", "))
	}
	b.WriteString("\n")
	return b.String()
}

// cell escapes a value for a Markdown table cell.
func cell(s string) string { return strings.ReplaceAll(s, "|", `\|`) }
