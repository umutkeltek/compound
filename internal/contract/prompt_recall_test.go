package contract

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/work"
)

type recallFixture struct {
	home, notes, words string
}

func newRecallFixture(t *testing.T) recallFixture {
	t.Helper()
	root := t.TempDir()
	f := recallFixture{home: filepath.Join(root, "home"), notes: filepath.Join(root, "notes"), words: filepath.Join(root, "words")}
	for _, dir := range []string{filepath.Join(f.home, "config"), f.notes, f.words} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	write := func(path, body string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write(filepath.Join(f.home, "config", "memory-notes.yaml"), "dirs:\n  - "+f.notes+"\nwords_dirs:\n  - "+f.words+"\n")
	write(filepath.Join(f.home, "config", "memory-tree.yaml"), "branches:\n  - {name: Growth, slug: growth}\nrules:\n  - {place: Growth/Ads, words: [ads]}\n")
	write(filepath.Join(f.notes, "germany-ads-budget-20261118.md"), "---\nname: germany-ads-budget-20261118\ndescription: Germany search ads budget raised to two dollars a day\n---\nbody\n")
	write(filepath.Join(f.words, "his-words-ads.md"), `---
name: his-words-ads
description: "Open when reviewing search ads."
---

## In force now
- Make the search ads earn more than they spend in every country.
  - his words, 2026-08-10: "handle the ads to make earn more than what we spent"

## Replaced by a newer rule (do not act on these)
- Stop all search ads in every country.
  - his words, 2026-06-01: "stop all the ads"
`)
	return f
}

func (f recallFixture) openWork(t *testing.T, state, predicate string) string {
	t.Helper()
	store, err := work.Open(f.home)
	if err != nil {
		t.Fatal(err)
	}
	w, err := store.Create(work.CreateInput{Owner: "fixture", SuccessPredicate: predicate, State: state}, time.Date(2026, 11, 20, 9, 0, 0, 0, time.UTC))
	if err != nil {
		t.Fatal(err)
	}
	return w.ID
}

func TestPromptRecallNamesHisEarlierWordsOpenWorkAndNotes(t *testing.T) {
	f := newRecallFixture(t)
	id := f.openWork(t, "ready", "lower the germany search ads budget when the spend does not earn")
	r := PromptRecallFor(f.home, "should we lower the germany search ads budget, the ads spend more than they earn")
	if len(r.Words) != 1 || r.Words[0].Day != "2026-08-10" || !strings.Contains(r.Words[0].Statement, "earn more than they spend") {
		t.Fatalf("words = %+v", r.Words)
	}
	if len(r.Work) != 1 || r.Work[0].ID != id || r.Work[0].State != "ready" {
		t.Fatalf("work = %+v", r.Work)
	}
	if len(r.Notes) == 0 || r.Notes[0].Branch != "Growth" {
		t.Fatalf("notes = %+v", r.Notes)
	}
	out := r.Render()
	for _, want := range []string{"The user said this before (2026-08-10)", "Open work " + id + " (ready", "Note: Growth › Ads", "continue that one instead of starting something new"} {
		if !strings.Contains(out, want) {
			t.Errorf("render lacks %q:\n%s", want, out)
		}
	}
	if len(out) > PromptRecallMaxBytes {
		t.Fatalf("render is %d bytes, cap %d", len(out), PromptRecallMaxBytes)
	}
}

func TestPromptRecallNeverServesAReplacedRuleOrUnrelatedWork(t *testing.T) {
	f := newRecallFixture(t)
	f.openWork(t, "proposed", "unrelated harbor crane maintenance schedule")
	r := PromptRecallFor(f.home, "stop all search ads in every country")
	for _, w := range r.Words {
		if strings.Contains(w.Statement, "Stop all search ads") {
			t.Fatalf("a replaced rule was served: %+v", w)
		}
	}
	if len(r.Work) != 0 {
		t.Fatalf("unrelated work was served: %+v", r.Work)
	}
}

func TestPromptRecallStaysSilentOnShortRepliesAndInjectedText(t *testing.T) {
	f := newRecallFixture(t)
	for _, prompt := range []string{"okay go ahead", "yes", "<system-reminder>search ads budget germany earn spend</system-reminder>ok"} {
		if out := PromptRecallFor(f.home, prompt).Render(); out != "" {
			t.Errorf("prompt %q served %q", prompt, out)
		}
	}
}

func TestPromptRecallWithoutConfigServesNothing(t *testing.T) {
	if out := PromptRecallFor(t.TempDir(), "should we lower the germany search ads budget").Render(); out != "" {
		t.Fatalf("an empty home served %q", out)
	}
}

func TestPromptRecallLeavesClosedWorkOut(t *testing.T) {
	for _, state := range []string{"completed", "failed", "cancelled"} {
		if promptRecallOpenStates[state] {
			t.Errorf("closed state %q is treated as open work", state)
		}
	}
	for _, state := range []string{"proposed", "ready", "claimed", "running", "verifying", "held", "blocked"} {
		if !promptRecallOpenStates[state] {
			t.Errorf("open state %q is left out", state)
		}
	}
}

func TestPromptRecallWithoutWordsLeavesHisWordsToTheHook(t *testing.T) {
	f := newRecallFixture(t)
	f.openWork(t, "ready", "lower the germany search ads budget when the spend does not earn")
	r := PromptRecallWith(f.home, "should we lower the germany search ads budget, the ads spend more than they earn", PromptRecallOptions{})
	if len(r.Words) != 0 {
		t.Fatalf("words must stay off unless asked: %+v", r.Words)
	}
	if len(r.Work) != 1 || len(r.Notes) == 0 {
		t.Fatalf("work and notes must still match: %+v", r)
	}
}

func TestPromptRecallNeedsSeveralSharedWordsForOpenWork(t *testing.T) {
	f := newRecallFixture(t)
	f.openWork(t, "ready", "harbor crane verdict canonical proof; ten minute budget")
	r := PromptRecallWith(f.home, "should we lower the fixture app search ads budget in germany", PromptRecallOptions{})
	if len(r.Work) != 0 {
		t.Fatalf("one shared word must not match open work: %+v", r.Work)
	}
}
