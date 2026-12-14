package mem

import (
	"os"
	"strings"
	"testing"
)

func TestLargeCurrentViewDecodePreservesOrderAndErrors(t *testing.T) {
	store := newStore(t)
	write := func(path, text string) {
		t.Helper()
		if err := os.WriteFile(path, []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	claims := "\n" + `{"id":"one","seq":1}` + "\n \n" + `{"id":"two","seq":2}` + "\n"
	edge := `{"kind":"related","seq":3,"from":"one","to":"two"}` + "\n"
	edges := strings.Repeat(edge, 1+(1<<20)/len(edge))
	write(store.claimsLog(), claims)
	write(store.edgesLog(), edges)
	view, err := store.CurrentView()
	if err != nil {
		t.Fatal(err)
	}
	got := view.Claims()
	if len(got) != 2 || got[0].ID != "one" || got[1].ID != "two" || len(view.edges) != len(edges)/len(edge) {
		t.Fatalf("claims=%v edges=%d", got, len(view.edges))
	}
	write(store.edgesLog(), "\ninvalid\n"+edges)
	if _, err := store.CurrentView(); err == nil || !strings.Contains(err.Error(), "edges row 2") {
		t.Fatalf("missing edge error: %v", err)
	}
	write(store.claimsLog(), "invalid\n"+claims)
	if _, err := store.CurrentView(); err == nil || !strings.Contains(err.Error(), "claims row 1") {
		t.Fatalf("claim error must take precedence: %v", err)
	}
	lessons, err := store.CurrentViewForLessons()
	if err != nil {
		t.Fatal(err)
	}
	skipped := lessons.SkippedRows()
	if len(skipped) != 2 || !strings.HasPrefix(skipped[0], "claims.jsonl row 1: ") || !strings.HasPrefix(skipped[1], "edges.jsonl row 2: ") {
		t.Fatalf("skipped rows: %v", skipped)
	}
}

func BenchmarkLargeCurrentViewDecode(b *testing.B) {
	store, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	claims := strings.Repeat(`{"id":"one","seq":1,"entity":"test"}`+"\n", 2500)
	edges := strings.Repeat(`{"kind":"related","seq":2,"from":"one","to":"two"}`+"\n", 25000)
	for path, rows := range map[string]string{store.claimsLog(): claims, store.edgesLog(): edges} {
		if err := os.WriteFile(path, []byte(rows), 0600); err != nil {
			b.Fatal(err)
		}
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, err := store.CurrentView(); err != nil {
			b.Fatal(err)
		}
	}
}
