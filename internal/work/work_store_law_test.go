package work

import (
	"encoding/json"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
)

func TestLaw_WorkList_EveryWorkFileIsListedOrReportedNeverDropped(t *testing.T) {
	c := lawStart(t)
	for i := 0; i < c.iterations(60); i++ {
		home := t.TempDir()
		store, err := Open(home)
		if err != nil {
			t.Fatal(err)
		}
		dir := filepath.Join(home, "work", "work")
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
		wantIDs := []string{}
		corrupt := map[string]bool{}
		jsonFiles := 0
		for n := c.rng.IntN(8); n > 0; n-- {
			name := "work_law_" + c.token(3, 10)
			switch c.rng.IntN(6) {
			case 0, 1, 2:
				var w envelope.WorkEnvelope
				w.ID = name
				w.State = c.pick("proposed", "running", "completed")
				data, err := json.Marshal(w)
				if err != nil {
					t.Fatal(err)
				}
				if _, exists := os.Stat(filepath.Join(dir, name+".json")); exists == nil {
					continue
				}
				if err := os.WriteFile(filepath.Join(dir, name+".json"), data, 0o644); err != nil {
					t.Fatal(err)
				}
				wantIDs = append(wantIDs, name)
				jsonFiles++
			case 3, 4:
				if _, exists := os.Stat(filepath.Join(dir, name+".json")); exists == nil {
					continue
				}
				body := c.pick("", "{", `{"id":`, "[1,2]", `{"id":7}`, "\x00\x01", `{"state":"running"`)
				if err := os.WriteFile(filepath.Join(dir, name+".json"), []byte(body), 0o644); err != nil {
					t.Fatal(err)
				}
				corrupt[name+".json"] = true
				jsonFiles++
			case 5:
				if c.coin() {
					_ = os.WriteFile(filepath.Join(dir, name+".txt"), []byte("{"), 0o644)
				} else {
					_ = os.MkdirAll(filepath.Join(dir, name+".json.d"), 0o755)
				}
			}
		}
		out, warnings, err := store.list(false)
		if err != nil {
			c.fatalf("list over %d files: %v", jsonFiles, err)
		}
		if len(out)+len(warnings) != jsonFiles {
			c.fatalf("%d work files on disk but %d listed and %d reported: %v", jsonFiles, len(out), len(warnings), warnings)
		}
		gotIDs := []string{}
		for _, w := range out {
			gotIDs = append(gotIDs, w.ID)
		}
		sort.Slice(wantIDs, func(a, b int) bool { return wantIDs[a]+".json" < wantIDs[b]+".json" })
		if !reflect.DeepEqual(gotIDs, wantIDs) {
			c.fatalf("listed ids %v, want readable ids in file order %v", gotIDs, wantIDs)
		}
		for name := range corrupt {
			hits := 0
			for _, warning := range warnings {
				if strings.Contains(warning, name) {
					hits++
				}
			}
			if hits != 1 {
				c.fatalf("unreadable %s named in %d warnings, want exactly 1: %v", name, hits, warnings)
			}
		}
	}
}

type lawAdvanceFixture struct {
	store  *Store
	home   string
	repo   string
	base   string
	tip    string
	bound  string
	loose  string
	actors []string
}

func lawNewAdvanceFixture(t *testing.T, now time.Time) lawAdvanceFixture {
	t.Helper()
	repo, base, tip := sharedLandingLandedRepo(t)
	home := t.TempDir()
	store, err := Open(home)
	if err != nil {
		t.Fatal(err)
	}
	store.advanceClock = func(logical time.Time) time.Time { return logical }
	bound, err := store.Create(CreateInput{Owner: "codex", SuccessPredicate: "law fixture bound to one repository", GitDelivery: localGitDelivery(repo, base)}, now)
	if err != nil {
		t.Fatal(err)
	}
	activateLandingWork(t, store, bound.ID, now)
	loose, err := store.Create(CreateInput{Owner: "codex", SuccessPredicate: "law fixture with no delivery"}, now.Add(3*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	return lawAdvanceFixture{store: store, home: home, repo: repo, base: base, tip: tip, bound: bound.ID, loose: loose.ID, actors: []string{"codex", "operator:law", "other-actor", ""}}
}

func lawGenerateAdvance(c *lawCase, f lawAdvanceFixture, bound envelope.GitDeliveryContract, state string) AdvanceInput {
	in := AdvanceInput{
		To:    c.pick("proposed", "ready", "claimed", "running", "verifying", "blocked", "completed", "failed", "cancelled", "held", "bogus", ""),
		Actor: f.actors[c.rng.IntN(len(f.actors))],
	}
	if state != "" && c.rng.IntN(3) == 0 {
		in.To, in.Actor = state, "operator:law"
	}
	if c.coin() {
		delivery := bound
		switch c.rng.IntN(7) {
		case 0:
			delivery.ExpectedBaseSHA = c.hex(40)
		case 6:
			delivery.ExpectedBaseSHA = f.tip
		case 1:
			delivery.TargetLocalRef = "refs/heads/" + c.token(1, 8)
		case 2:
			delivery.PublicationMode = "required"
			delivery.PublicationRef = "refs/remotes/origin/main"
		case 3:
			delivery.TargetWorktreeRoot = filepath.Join(f.home, "elsewhere-"+c.token(1, 6))
		case 4:
			delivery.RepositoryFingerprint = c.hex(64)
		}
		in.GitDelivery = &delivery
	}
	if c.rng.IntN(4) == 0 {
		in.ExpectedWorkState = c.pick("proposed", "running", "blocked")
	}
	if c.rng.IntN(5) == 0 {
		in.ArtifactID = c.pick("commit:"+f.tip, "commit:"+c.hex(12), "note:"+c.token(1, 6), "")
	}
	if c.rng.IntN(6) == 0 {
		in.RunAttemptIDs = []string{"ratt_law_" + c.token(4, 8)}
	}
	if c.rng.IntN(8) == 0 {
		in.PreviousOrigin = "git@example.invalid:org/" + c.token(1, 4) + ".git"
	}
	if c.rng.IntN(8) == 0 {
		in.VerificationID = "ver_law_" + c.token(4, 8)
	}
	if c.rng.IntN(8) == 0 {
		in.LaneRef = c.pick("lane:"+c.token(1, 6), c.token(1, 6))
	}
	return in
}

func TestLaw_GitDeliveryBinding_BoundContractIsNeverRebound(t *testing.T) {
	c := lawStart(t)
	now := time.Date(2026, 3, 4, 5, 0, 0, 0, time.UTC)
	f := lawNewAdvanceFixture(t, now)
	bound, err := f.store.Get(f.bound)
	if err != nil || bound.GitDelivery == nil {
		t.Fatalf("fixture lost its delivery binding: %v", err)
	}
	for i := 0; i < c.iterations(40); i++ {
		in := lawGenerateAdvance(c, f, *bound.GitDelivery, bound.State)
		if in.GitDelivery == nil {
			continue
		}
		next, _, err := f.store.preflightGitDeliveryBinding(bound, in.Actor, in.To, in.GitDelivery, in.PreviousOrigin)
		if err != nil || next == nil {
			continue
		}
		got, want := *next, *bound.GitDelivery
		if in.PreviousOrigin != "" {
			got.RepositoryFingerprint, want.RepositoryFingerprint = "", ""
		}
		if got != want {
			c.fatalf("bound delivery %+v was admitted for rebinding to %+v by actor %q to %q", *bound.GitDelivery, *next, in.Actor, in.To)
		}
	}
}

func lawRunAdvance(t *testing.T, c *lawCase, checkRefusals bool) {
	t.Helper()
	now := time.Date(2026, 3, 4, 5, 0, 0, 0, time.UTC)
	f := lawNewAdvanceFixture(t, now)
	original, err := f.store.Get(f.bound)
	if err != nil || original.GitDelivery == nil {
		t.Fatalf("fixture lost its delivery binding: %v", err)
	}
	contract := *original.GitDelivery
	for i := 0; i < c.iterations(60); i++ {
		now = now.Add(time.Minute)
		target := f.bound
		if c.rng.IntN(4) == 0 {
			target = f.loose
		}
		before, err := f.store.Get(target)
		if err != nil {
			t.Fatal(err)
		}
		in := lawGenerateAdvance(c, f, contract, "")
		var tree map[string][]byte
		if checkRefusals {
			tree = lawTreeBytes(t, f.home)
		}
		after, err := f.store.Advance(target, in, now)
		if err != nil && !checkRefusals {
			continue
		}
		if err != nil {
			allowedAppend := "\x00"
			if strings.Contains(err.Error(), "is held by") {
				allowedAppend = "events" + string(filepath.Separator)
			}
			if diff := lawNonAppendChanges(tree, lawTreeBytes(t, f.home), allowedAppend); len(diff) > 0 {
				c.fatalf("refused advance of %s (state %s) with %+v (delivery %+v) changed stored bytes: %v; refusal: %v", target, before.State, in, in.GitDelivery, diff, err)
			}
			continue
		}
		if before.GitDelivery == nil {
			continue
		}
		if after.GitDelivery == nil {
			c.fatalf("accepted advance %+v dropped the delivery binding of %s", in, target)
		}
		got, want := *after.GitDelivery, *before.GitDelivery
		if in.PreviousOrigin != "" {
			got.RepositoryFingerprint, want.RepositoryFingerprint = "", ""
		}
		if got != want {
			c.fatalf("accepted advance %+v rebound delivery of %s from %+v to %+v", in, target, *before.GitDelivery, *after.GitDelivery)
		}
	}
}
