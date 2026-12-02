package finding

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"
	"sync"
	"testing"
	"time"
)

func TestKnowledgeBriefReaderSeesCompletedDeferredWriters(t *testing.T) {
	home := t.TempDir()
	cat := mustCatalog(t, home)
	base := mustRecordKnowledge(t, home, knowledgeNote("base", "Earlier newsletter reading.", Knowledge{Kind: KindSuggestion}))

	const writers = 24
	var wg sync.WaitGroup
	start := make(chan struct{})
	results := make(chan RecordResult, writers*2)
	errs := make(chan error, writers*2)
	err := withKnowledgeLock(home, func() error {
		for i := range writers {
			note := knowledgeNote(fmt.Sprintf("deferred-%02d", i), "A newsletter reading.", Knowledge{Kind: KindSuggestion})
			for range 2 {
				wg.Go(func() {
					<-start
					rec, err := RecordWithStatus(home, note, fixedNow)
					results <- rec
					errs <- err
				})
			}
		}
		close(start)
		wg.Wait()
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	close(errs)
	for err := range errs {
		if err != nil {
			t.Fatal(err)
		}
	}
	want := map[string]bool{base.ID: true}
	close(results)
	for rec := range results {
		want[rec.Finding.ID] = true
	}
	if len(want) != writers+1 {
		t.Fatalf("got %d unique records, want %d", len(want), writers+1)
	}
	if pending := KnowledgeMarkersOlderThan(home, 0, time.Now()); len(pending) != writers {
		t.Fatalf("expected %d fresh pending markers, got %d", writers, len(pending))
	}
	later := mustRecordKnowledge(t, home, knowledgeNote("later", "Another newsletter reading.", Knowledge{Kind: KindSuggestion}))
	want[later.ID] = true
	index := knowledgeIndexPath(home)
	before, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	for _, line := range bytes.Split(bytes.TrimSuffix(before, []byte("\n")), []byte("\n")) {
		if !json.Valid(line) {
			t.Fatalf("torn index line %q", line)
		}
	}
	if got := bytes.Count(before, []byte("\n")); got != 2 {
		t.Fatalf("fixture index contains %d lines, want only the base and later records", got)
	}
	if err := writeKnowledgeMarker(home, later.ID); err != nil {
		t.Fatal(err)
	}

	type readResult struct {
		entries  []KnowledgeEntry
		problems []string
	}
	result := make(chan readResult, 1)
	err = withKnowledgeLock(home, func() error {
		ctx, cancel := context.WithTimeout(context.Background(), 150*time.Millisecond)
		defer cancel()
		go func() {
			entries, problems := LoadKnowledgeContext(ctx, home, cat)
			result <- readResult{entries, problems}
		}()
		select {
		case got := <-result:
			if len(got.problems) != 0 {
				t.Errorf("knowledge reader reported problems: %v", got.problems)
			}
			seen := map[string]bool{}
			for _, entry := range got.entries {
				if !want[entry.ID] || seen[entry.ID] || entry.Topic == "" || entry.Body == "" {
					t.Errorf("unexpected, duplicate, or incomplete entry: %+v", entry)
				}
				seen[entry.ID] = true
			}
			if len(seen) != len(want) {
				t.Errorf("brief reader saw %d of %d completed records", len(seen), len(want))
			}
		case <-ctx.Done():
			t.Error("brief reader waited for the writer lock")
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	after, err := os.ReadFile(index)
	if err != nil || !bytes.Equal(before, after) {
		t.Fatalf("brief reader changed the on-disk index: %v", err)
	}
	if stale, err := KnowledgeIndexStale(home); err != nil || !stale {
		t.Errorf("background refresh would miss the fresh markers: stale=%t, err=%v", stale, err)
	}
	state, problems, err := RefreshKnowledgeIndex(home)
	if err != nil || state != "rebuilt: 26 notes" || len(problems) != 0 {
		t.Fatalf("background refresh returned %q, problems %v, err %v", state, problems, err)
	}
}

func TestKnowledgeBriefReaderSeesPendingNoteWithoutAnIndex(t *testing.T) {
	home := t.TempDir()
	var saved Finding
	err := withKnowledgeLock(home, func() error {
		var err error
		saved, err = Record(home, knowledgeNote("deferred", "The newsletter reached readers.", Knowledge{Kind: KindSuggestion}), fixedNow)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	entries, problems := LoadKnowledgeContext(t.Context(), home, mustCatalog(t, home))
	if len(entries) != 1 || entries[0].ID != saved.ID {
		t.Fatalf("brief reader lost the pending note on an unindexed home: %v", entries)
	}
	if len(problems) != 1 || problems[0] != KnowledgeIndexMissing {
		t.Fatalf("brief reader lost the missing-index diagnostic: %v", problems)
	}
	if _, err := os.Stat(knowledgeIndexPath(home)); !os.IsNotExist(err) {
		t.Fatalf("brief reader created the index: %v", err)
	}
	marker, err := os.ReadFile(knowledgeMarkerPath(home, saved.ID))
	header, row, _ := bytes.Cut(marker, []byte("\n"))
	if err != nil || string(header) != saved.ID || !json.Valid(row) || !bytes.Contains(row, []byte(saved.Body)) {
		t.Fatalf("deferred writer did not leave a compact knowledge row: %q (%v)", marker, err)
	}
	if err := os.WriteFile(knowledgeMarkerPath(home, saved.ID), append(header, []byte("\n{\"body\":")...), 0o600); err != nil {
		t.Fatal(err)
	}
	entries, _ = LoadKnowledgeContext(t.Context(), home, mustCatalog(t, home))
	if len(entries) != 1 || entries[0].ID != saved.ID {
		t.Fatalf("an interrupted compact row hid its published note: %v", entries)
	}
}

func TestKnowledgeDuplicateRepairDoesNotResurfaceOlderNote(t *testing.T) {
	home := t.TempDir()
	cat := mustCatalog(t, home)
	older := knowledgeNote("older", "An earlier newsletter count.", Knowledge{Kind: KindSuggestion})
	saved := mustRecordKnowledge(t, home, older)
	index := knowledgeIndexPath(home)
	prefix, err := os.ReadFile(index)
	if err != nil {
		t.Fatal(err)
	}
	filler := strings.Repeat(strings.Repeat(" ", 1<<19)+"\n", 9)
	if err := os.WriteFile(index, append(prefix, filler...), 0o600); err != nil {
		t.Fatal(err)
	}
	later := mustRecordKnowledge(t, home, knowledgeNote("latest", "The latest newsletter count.", Knowledge{Kind: KindSuggestion}))
	if result, err := RecordWithStatus(home, older, fixedNow); err != nil || result.Status != StatusDuplicate {
		t.Fatalf("duplicate returned %+v (%v)", result, err)
	}
	if _, err := os.Stat(knowledgeMarkerPath(home, saved.ID)); err != nil {
		t.Fatalf("older note lost its repair marker: %v", err)
	}
	entries, _ := LoadKnowledgeContext(t.Context(), home, cat)
	if len(entries) != 1 || entries[0].ID != later.ID {
		t.Fatalf("duplicate repair resurfaced a note outside the index window: %+v", entries)
	}
}
