package atomicfile

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWrite(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "a", "f.yaml")
	if err := Write(p, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	fi, err := os.Stat(p)
	if err != nil || fi.Mode().Perm() != 0o600 {
		t.Fatalf("%v %v", fi, err)
	}
	if ents, _ := os.ReadDir(filepath.Dir(p)); len(ents) != 1 {
		t.Fatalf("%d entries: a temp file was left", len(ents))
	}
	// Through a relative symlink.
	link := filepath.Join(dir, "link.yaml")
	if err := os.Symlink("a/f.yaml", link); err != nil {
		t.Fatal(err)
	}
	if err := Write(link, []byte("y"), 0o644); err != nil {
		t.Fatal(err)
	}
	if fi, _ := os.Lstat(link); fi.Mode()&os.ModeSymlink == 0 {
		t.Fatal("link replaced")
	}
	if data, _ := os.ReadFile(p); string(data) != "y" {
		t.Fatalf("target %q", data)
	}
}
