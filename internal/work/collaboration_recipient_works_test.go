package work

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"compound/internal/envelope"
)

func writeCollaborationWorkFile(t *testing.T, s *Store, name string, body any) {
	t.Helper()
	var blob []byte
	switch value := body.(type) {
	case string:
		blob = []byte(value)
	default:
		var err error
		if blob, err = json.Marshal(value); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.WriteFile(filepath.Join(s.home, "work", "work", name), blob, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestCollaborationWorksMatchListForEveryRecordShape(t *testing.T) {
	s := newStore(t)
	dir := filepath.Join(s.home, "work", "work")
	writeCollaborationWorkFile(t, s, "W-ready.json", envelope.WorkEnvelope{ID: "W-ready", State: "ready", RunAttemptIDs: []string{"ra_1"}})
	writeCollaborationWorkFile(t, s, "W-running.json", envelope.WorkEnvelope{ID: "W-running", State: "running"})
	writeCollaborationWorkFile(t, s, "W-held.json", envelope.WorkEnvelope{ID: "W-held", State: "held"})
	for _, state := range []string{"done", "canceled", "superseded", "failed", "closed"} {
		id := "W-" + state
		writeCollaborationWorkFile(t, s, id+".json", envelope.WorkEnvelope{ID: id, State: state})
	}
	writeCollaborationWorkFile(t, s, "W-torn.json", `{"id":"W-torn","state":"ready"`)
	writeCollaborationWorkFile(t, s, "W-empty.json", ``)
	writeCollaborationWorkFile(t, s, "W-array.json", `[]`)
	writeCollaborationWorkFile(t, s, "W-badtype.json", `{"id":"W-badtype","state":"ready","run_attempt_ids":"ra_1"}`)
	writeCollaborationWorkFile(t, s, "W-renamed.json", envelope.WorkEnvelope{ID: "W-other", State: "ready"})
	writeCollaborationWorkFile(t, s, "W-noid.json", envelope.WorkEnvelope{State: "ready"})
	writeCollaborationWorkFile(t, s, "W-text.txt", envelope.WorkEnvelope{ID: "W-text", State: "ready"})
	if err := os.Mkdir(filepath.Join(dir, "W-dir.json"), 0o700); err != nil {
		t.Fatal(err)
	}
	outside := filepath.Join(s.home, "work", "W-escape.json")
	if err := os.WriteFile(outside, []byte(`{"id":"../W-escape","state":"ready"}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(filepath.Join(dir, "W-ready.json"), filepath.Join(dir, "W-link.json")); err != nil {
		t.Fatal(err)
	}

	want := s.nonTerminalWorkByID(t)
	works, err := s.openCollaborationWorks()
	if err != nil {
		t.Fatal(err)
	}
	probes := []string{"W-ready", "W-running", "W-held", "W-done", "W-canceled", "W-superseded", "W-failed", "W-closed",
		"W-torn", "W-empty", "W-array", "W-badtype", "W-renamed", "W-noid", "W-text", "W-dir", "../W-escape", "w-ready",
		"W-link", "W-missing", "W-ready.json", "work/W-ready", "/W-ready"}
	for round := 0; round < 2; round++ {
		for _, id := range probes {
			got, ok := works.nonTerminalWork(id)
			expected, expectedOK := want[id]
			if ok != expectedOK || !reflect.DeepEqual(got, expected) {
				t.Fatalf("round %d id %q: lazy=(%+v,%v) list=(%+v,%v)", round, id, got, ok, expected, expectedOK)
			}
		}
	}
	for _, id := range []string{"W-other", ""} {
		if _, ok := works.nonTerminalWork(id); ok {
			t.Fatalf("a record is the file named for its id: no other file may answer for %q", id)
		}
	}
}

func TestCollaborationWorksMissingDirectoryReadsAsNoWork(t *testing.T) {
	s := newStore(t)
	if err := os.RemoveAll(filepath.Join(s.home, "work", "work")); err != nil {
		t.Fatal(err)
	}
	works, err := s.openCollaborationWorks()
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := works.nonTerminalWork("W-any"); ok {
		t.Fatal("missing work directory must read as no work")
	}
}

func TestCollaborationWorksUnreadableDirectoryFailsLikeList(t *testing.T) {
	s := newStore(t)
	dir := filepath.Join(s.home, "work", "work")
	if err := os.RemoveAll(dir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(dir, []byte("not a directory"), 0o600); err != nil {
		t.Fatal(err)
	}
	_, listErr := s.List()
	_, lazyErr := s.openCollaborationWorks()
	if listErr == nil || lazyErr == nil {
		t.Fatalf("a work path that is not a directory must fail both reads: list=%v lazy=%v", listErr, lazyErr)
	}
}

func BenchmarkCollaborationWorksLookup(b *testing.B) {
	s, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	for i := 0; i < 2000; i++ {
		id := fmt.Sprintf("W-%04d", i)
		blob, _ := json.Marshal(envelope.WorkEnvelope{ID: id, State: "ready", SuccessPredicate: "benchmark work item body"})
		if err := os.WriteFile(filepath.Join(s.home, "work", "work", id+".json"), blob, 0o600); err != nil {
			b.Fatal(err)
		}
	}
	b.Run("list", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			works, err := s.List()
			if err != nil || len(works) != 2000 {
				b.Fatal(err)
			}
		}
	})
	b.Run("lazy", func(b *testing.B) {
		for i := 0; i < b.N; i++ {
			works, err := s.openCollaborationWorks()
			if err != nil {
				b.Fatal(err)
			}
			if _, ok := works.nonTerminalWork("W-0042"); !ok {
				b.Fatal("missing")
			}
		}
	})
}
