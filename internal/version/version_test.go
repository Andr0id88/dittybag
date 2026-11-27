package version

import "testing"

func must(t *testing.T, s string) V {
	t.Helper()
	v, err := Parse(s)
	if err != nil {
		t.Fatalf("Parse(%q): %v", s, err)
	}
	return v
}

func TestParse(t *testing.T) {
	for in, want := range map[string]string{
		"v1.2.3": "1.2.3", "1.2.3": "1.2.3", "1.12.0-beta.1": "1.12.0-beta.1",
		"kustomize/v5.4.3": "5.4.3",
	} {
		if got := must(t, in).String(); got != want {
			t.Errorf("Parse(%q)=%s want %s", in, got, want)
		}
	}
	for _, bad := range []string{"1.2", "latest", "", "1.2.x", "1.2.3-"} {
		if _, err := Parse(bad); err == nil {
			t.Errorf("Parse(%q) should fail", bad)
		}
	}
}

func TestDashed(t *testing.T) {
	if got := must(t, "v1.11.3").Dashed(); got != "1-11-3" {
		t.Fatal(got)
	}
	if got := must(t, "1.12.0-beta.1").Dashed(); got != "1-12-0-beta-1" {
		t.Fatal(got)
	}
}

func TestLessPrerelease(t *testing.T) {
	if !must(t, "1.12.0-beta.1").Less(must(t, "1.12.0")) {
		t.Fatal("prerelease should be less than release")
	}
	if must(t, "1.12.0").Less(must(t, "1.12.0-beta.1")) {
		t.Fatal("release should not be less than prerelease")
	}
	if !must(t, "1.0.0-beta.2").Less(must(t, "1.0.0-beta.11")) {
		t.Fatal("numeric prerelease ids compare numerically")
	}
	if !must(t, "1.9.0").Less(must(t, "1.10.0")) {
		t.Fatal("numeric minor compare")
	}
}

func TestIsPre(t *testing.T) {
	if !must(t, "1.0.0-rc.1").IsPre() || must(t, "1.0.0").IsPre() {
		t.Fatal("IsPre wrong")
	}
}

func TestSortDescending(t *testing.T) {
	vs := []V{must(t, "1.10.7"), must(t, "1.12.0-beta.1"), must(t, "1.11.3"), must(t, "1.12.0")}
	Sort(vs)
	want := []string{"1.12.0", "1.12.0-beta.1", "1.11.3", "1.10.7"}
	for i, w := range want {
		if vs[i].String() != w {
			t.Fatalf("pos %d: %s want %s", i, vs[i], w)
		}
	}
}
