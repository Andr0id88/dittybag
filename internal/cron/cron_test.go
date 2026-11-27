package cron

import (
	"context"
	"errors"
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
