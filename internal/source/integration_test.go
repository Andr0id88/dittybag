//go:build integration

package source

import (
	"context"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"

	"github.com/Andr0id88/dittybag/internal/catalog"
	"github.com/Andr0id88/dittybag/internal/github"
)

// TestFetchAllCatalogTools downloads the newest stable release of every
// catalog tool for the host target. Opt-in: needs network.
func TestFetchAllCatalogTools(t *testing.T) {
	cat, err := catalog.Load()
	if err != nil {
		t.Fatal(err)
	}
	home, err := os.UserHomeDir()
	if err != nil {
		t.Fatal(err)
	}
	root := filepath.Join(home, ".cache", "dittybag-it")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	base, err := os.MkdirTemp(root, "run-")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { os.RemoveAll(base) })

	tg := catalog.Target{OS: runtime.GOOS, Arch: runtime.GOARCH}
	gh := &github.Client{Token: os.Getenv("GITHUB_TOKEN")}
	s := New(gh, &http.Client{})

	for _, tool := range cat.Tools() {
		if !tool.Supports(tg) {
			continue
		}
		t.Run(tool.Name, func(t *testing.T) {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
			defer cancel()
			vs, err := s.Versions(ctx, tool)
			if err != nil {
				t.Fatalf("versions: %v", err)
			}
			var newest *string
			for _, v := range vs {
				if !v.IsPre() {
					x := v.String()
					newest = &x
					dest, err := os.MkdirTemp(base, tool.Name+"-")
					if err != nil {
						t.Fatal(err)
					}
					if err := s.Fetch(ctx, tool, v, tg, dest, nil); err != nil {
						t.Fatalf("fetch %s %s: %v", tool.Name, v, err)
					}
					for _, bin := range tool.Binaries {
						fi, err := os.Stat(filepath.Join(dest, bin))
						if err != nil {
							t.Fatalf("%s: %v", bin, err)
						}
						if !fi.Mode().IsRegular() || fi.Mode().Perm()&0o111 == 0 {
							t.Fatalf("%s not an executable file: %v", bin, fi.Mode())
						}
					}
					t.Logf("OK %s %s", tool.Name, v)
					break
				}
			}
			if newest == nil {
				t.Fatalf("no stable version found among %d", len(vs))
			}
		})
	}
}
