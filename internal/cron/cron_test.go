package cron

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/Andr0id88/dittybag/internal/runner"
)

func TestReadReturnsCrontab(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{"crontab -l": {Stdout: "0 * * * * x # dittybag\n"}}}
	got, err := Read(context.Background(), f)
	if err != nil || got != "0 * * * * x # dittybag\n" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestReadNoCrontabIsEmpty(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{"crontab -l": {
		Stderr: "no crontab for user\n", Err: errors.New("crontab: exit status 1"),
	}}}
	got, err := Read(context.Background(), f)
	if err != nil || got != "" {
		t.Fatalf("got %q, %v", got, err)
	}
}

func TestReadOtherErrorIsError(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{"crontab -l": {
		Stderr: "permission denied", Err: errors.New("crontab: exit status 1"),
	}}}
	if _, err := Read(context.Background(), f); err == nil {
		t.Fatal("want error")
	}
}

func TestFind(t *testing.T) {
	tab := "MAILTO=x\n0 * * * * /a/b # other\n17 */6 * * * /home/u/dittybag sync # dittybag  \n"
	line, ok := Find(tab)
	if !ok || line != "17 */6 * * * /home/u/dittybag sync # dittybag" {
		t.Fatalf("got %q %v", line, ok)
	}
	if _, ok := Find("0 * * * * x # dittybag-not\n"); ok {
		t.Fatal("suffix must be exact")
	}
	if _, ok := Find(""); ok {
		t.Fatal("empty")
	}
}

const userTab = `# Cleanup trash first monday in the month at 10 o'clock
0 10 * * 1 [ "$(date +\%d)" -le 07 ] && /usr/bin/find "$HOME/.trash" -type f -mtime +30 -delete 2>/dev/null

# Auto updates for krew k8s plugins
10 11 * * 1-5 /home/user/.local/krew-sync.sh
`

func fakeTab(tab string) *runner.Fake {
	return &runner.Fake{Results: map[string]runner.Result{
		"crontab -l": {Stdout: tab},
		"crontab -":  {},
	}}
}

func TestCronInstallPreservesOtherLines(t *testing.T) {
	f := fakeTab(userTab)
	newTab, changed, err := Install(context.Background(), f, "/home/u/.local/bin/dittybag")
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	want := userTab + "10 11 * * 1-5 /home/u/.local/bin/dittybag sync # dittybag\n"
	if newTab != want {
		t.Fatalf("got\n%q\nwant\n%q", newTab, want)
	}
	if !strings.HasPrefix(newTab, userTab) {
		t.Fatal("original bytes not preserved as a prefix")
	}
	if string(f.Stdin["crontab -"]) != want {
		t.Fatalf("written %q", f.Stdin["crontab -"])
	}
}

func TestCronInstallReplacesOld(t *testing.T) {
	old := "0 1 * * * /old/dittybag sync # dittybag\n" + userTab + "5 5 * * * /older/dittybag sync # dittybag  \n"
	f := fakeTab(old)
	newTab, changed, err := Install(context.Background(), f, "/new/dittybag")
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	want := userTab + "10 11 * * 1-5 /new/dittybag sync # dittybag\n"
	if newTab != want || string(f.Stdin["crontab -"]) != want {
		t.Fatalf("got %q", newTab)
	}
}

func TestCronInstallIdempotentNoWrite(t *testing.T) {
	tab := userTab + Line("/b/dittybag") + "\n"
	f := fakeTab(tab)
	newTab, changed, err := Install(context.Background(), f, "/b/dittybag")
	if err != nil || changed || newTab != tab {
		t.Fatalf("changed=%v err=%v tab=%q", changed, err, newTab)
	}
	if _, wrote := f.Stdin["crontab -"]; wrote {
		t.Fatal("wrote although nothing changed")
	}
}

func TestCronInstallAddsMissingTrailingNewlineOnly(t *testing.T) {
	f := fakeTab("0 1 * * * a")
	newTab, _, err := Install(context.Background(), f, "/b/dittybag")
	if err != nil || newTab != "0 1 * * * a\n"+Line("/b/dittybag")+"\n" {
		t.Fatalf("%q %v", newTab, err)
	}
}

func TestCronInstallEmptyTab(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{
		"crontab -l": {Stderr: "no crontab for u\n", Err: errors.New("crontab: exit status 1")},
		"crontab -":  {},
	}}
	newTab, changed, err := Install(context.Background(), f, "/b/dittybag")
	if err != nil || !changed || newTab != Line("/b/dittybag")+"\n" {
		t.Fatalf("%q %v %v", newTab, changed, err)
	}
}

func TestCronInstallReadErrorDoesNotWrite(t *testing.T) {
	f := &runner.Fake{Results: map[string]runner.Result{"crontab -l": {Stderr: "denied", Err: errors.New("x")}}}
	if _, _, err := Install(context.Background(), f, "/b/dittybag"); err == nil {
		t.Fatal("want error")
	}
	if len(f.Stdin) != 0 {
		t.Fatal("wrote after failed read")
	}
}

func TestCronRemove(t *testing.T) {
	f := fakeTab(userTab + Line("/b/dittybag") + "\n")
	changed, err := Remove(context.Background(), f)
	if err != nil || !changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if string(f.Stdin["crontab -"]) != userTab {
		t.Fatalf("written %q", f.Stdin["crontab -"])
	}
}

func TestCronRemoveNothingNoWrite(t *testing.T) {
	f := fakeTab(userTab)
	changed, err := Remove(context.Background(), f)
	if err != nil || changed {
		t.Fatalf("changed=%v err=%v", changed, err)
	}
	if len(f.Stdin) != 0 {
		t.Fatal("wrote although nothing to remove")
	}
}

func TestLineQuoting(t *testing.T) {
	if got := Line("/home/u/.local/bin/dittybag"); got != "10 11 * * 1-5 /home/u/.local/bin/dittybag sync # dittybag" {
		t.Fatal(got)
	}
	if got := Line("/home/my user/100%/db"); got != `10 11 * * 1-5 '/home/my user/100\%/db' sync # dittybag` {
		t.Fatal(got)
	}
}

func TestCronPreservesCommentsAndCRLF(t *testing.T) {
	for name, tab := range map[string]string{
		"crlf":            "0 1 * * * a\r\n\r\n# note\r\n5 5 * * * b\r\n",
		"mid-line marker": "0 1 * * * a # dittybag is great\n",
		"comment marker":  "# dittybag\n  # dittybag\n0 1 * * * a\n",
	} {
		f := fakeTab(tab)
		newTab, changed, err := Install(context.Background(), f, "/b/dittybag")
		if err != nil || !changed || !strings.HasPrefix(newTab, tab) {
			t.Errorf("%s: install %q %v %v", name, newTab, changed, err)
		}
		f = fakeTab(tab)
		if changed, err := Remove(context.Background(), f); err != nil || changed || len(f.Stdin) != 0 {
			t.Errorf("%s: remove changed=%v err=%v", name, changed, err)
		}
		if _, ok := Find(tab); ok {
			t.Errorf("%s: Find matched", name)
		}
	}
	// CRLF dittybag line is removed, the rest kept byte for byte.
	f := fakeTab("0 1 * * * a\r\n" + Line("/b/d") + "\r\n5 5 * * * b\r\n")
	if _, err := Remove(context.Background(), f); err != nil || string(f.Stdin["crontab -"]) != "0 1 * * * a\r\n5 5 * * * b\r\n" {
		t.Fatalf("%q %v", f.Stdin["crontab -"], err)
	}
}
