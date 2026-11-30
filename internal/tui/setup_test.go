package tui

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"testing"

	"github.com/Andr0id88/kgear/internal/apply"
	"github.com/Andr0id88/kgear/internal/config"
	"github.com/Andr0id88/kgear/internal/krew"
	"github.com/Andr0id88/kgear/internal/plan"
)

func TestMissingKrewCanBeSetUpWithoutSelectingAPlugin(t *testing.T) {
	d, st := kubectlInstalled(t)
	m := press(t, newTestModel(t, d, st), fmt.Sprint(tabKrew+1))
	if !strings.Contains(plain(view(m)), "enter") {
		t.Fatal("missing setup action")
	}
	m = press(t, m, "enter", "s")
	if m.mode != modeConfirm {
		t.Fatalf("no review: mode %v status %s", m.mode, m.status)
	}
	bootstrap := false
	for _, a := range m.run.plan.Actions {
		bootstrap = bootstrap || a.Kind == plan.BootstrapKrew
	}
	if !bootstrap {
		t.Fatalf("no krew install in plan: %+v", m.run.plan)
	}
	if len(m.Draft().Krew.Plugins) != 0 {
		t.Fatal("setup selected unwanted plugins")
	}
	m = press(t, m, "n", "ctrl+z", "s")
	for _, a := range m.run.plan.Actions {
		if m.mode == modeConfirm && a.Kind == plan.BootstrapKrew {
			t.Fatal("undo left krew queued")
		}
	}
}

func TestMissingHelmExplainsHowToAddRepository(t *testing.T) {
	d, st := kubectlInstalled(t)
	delete(d.Config.CLIs, "helm")
	m := press(t, newTestModel(t, d, st), fmt.Sprint(tabRepos+1))
	if v := flat(view(m)); !strings.Contains(v, "helm not installed") || !strings.Contains(v, "add repository") {
		t.Fatalf("no dependency guidance: %s", v)
	}
	m = press(t, m, "a")
	m.add.fields[0].SetValue("example")
	m.add.fields[1].SetValue("https://charts.example.com")
	m.add.focus = 1
	m = press(t, m, "enter")
	if m.Draft().Helm.Repos["example"] != "https://charts.example.com" {
		t.Fatal("repo not selected")
	}
	if _, ok := m.Draft().CLIs["helm"]; !ok {
		t.Fatal("helm dependency not selected")
	}
	// The observation returned before Helm was selected. Review must still
	// resolve the dependency from the current draft, including pinned CLIs.
	v := mustV(t, "3.19.0")
	m.draft.CLIs["helm"] = config.Policy{Kind: config.Pin, Pin: v}
	m.loading = false
	st.CLIs["helm"] = plan.CLIState{}
	st.HaveHelm = false
	m.st = &st
	m = press(t, m, "s")
	if len(m.run.plan.Errors) > 0 {
		t.Fatalf("new dependency blocked review: %v", m.run.plan.Errors)
	}
}

func TestKrewIndexRefreshesAfterSetup(t *testing.T) {
	d, st := kubectlInstalled(t)
	calls := 0
	d.KrewIndex = func(context.Context) ([]krew.IndexEntry, error) {
		calls++
		return []krew.IndexEntry{{Name: "neat", Description: "Clean up manifests"}}, nil
	}
	m := newTestModel(t, d, st)
	m.krewIdxErr = errors.New("krew not installed")
	next, cmd := m.Update(applyDoneMsg{res: apply.Result{Done: []plan.Action{{Kind: plan.BootstrapKrew}}}})
	m = drive(t, next.(Model), cmd)
	if calls != 1 || m.krewIdxErr != nil || len(m.krewIdx) != 1 {
		t.Fatalf("index stayed stale: calls %d err %v entries %v", calls, m.krewIdxErr, m.krewIdx)
	}
}
