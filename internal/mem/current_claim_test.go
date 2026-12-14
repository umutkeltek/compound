package mem

import (
	"os"
	"reflect"
	"strings"
	"testing"
)

func TestCurrentClaimUsesClaimCutoffAndLatestReview(t *testing.T) {
	store := newStore(t)
	for _, c := range []Claim{
		{Seq: 1, ID: "old", Entity: "source", Predicate: "current_path"},
		{Seq: 2, ID: "next", Entity: "source", Predicate: "current_path", Supersedes: "old"},
		{Seq: 3, ID: "newest", Entity: "source", Predicate: "current_path"},
		{Seq: 4, ID: "other", Entity: "other", Predicate: "current_path"},
	} {
		if err := appendJSONL(store.claimsLog(), c); err != nil {
			t.Fatal(err)
		}
	}
	for _, e := range []Edge{
		{Seq: 4, Kind: EdgeKindSupersedes, From: "other", To: "newest"},
		{Seq: 5, Kind: EdgeKindSupersedes, From: "future", To: "next"},
		{Seq: 6, Kind: EdgeKindNeedsReview, From: "review", To: "next", ConfidenceDelta: -0.2},
	} {
		if err := appendJSONL(store.edgesLog(), e); err != nil {
			t.Fatal(err)
		}
	}
	got, ok, err := store.CurrentClaim("source", "current_path")
	if err != nil || !ok || got.ID != "next" || got.State != ClaimStateNeedsReview || got.ConfidenceDelta != -0.2 || !reflect.DeepEqual(got.ReviewRefs, []string{"review"}) {
		t.Fatalf("current path with newer review = %+v, %v, %v", got, ok, err)
	}
	for seq, want := range map[int64]string{1: "old", 2: "next", 3: "newest", 4: "next"} {
		got, ok, err := store.currentClaim("source", "current_path", seq)
		if err != nil || !ok || got.ID != want || got.State != ClaimStatePromoted {
			t.Fatalf("as of %d got %+v, %v, %v", seq, got, ok, err)
		}
	}
	if err := appendJSONL(store.claimsLog(), Claim{Seq: 7, ID: "later", Entity: "other"}); err != nil {
		t.Fatal(err)
	}
	if _, ok, err := store.CurrentClaim("source", "current_path"); err != nil || ok {
		t.Fatalf("superseded claims resurfaced: %v, %v", ok, err)
	}
}

func BenchmarkCurrentPathClaim(b *testing.B) {
	store, err := Open(b.TempDir())
	if err != nil {
		b.Fatal(err)
	}
	if err := appendJSONL(store.claimsLog(), Claim{Seq: 1, ID: "root", Entity: "source", Predicate: "current_path"}); err != nil {
		b.Fatal(err)
	}
	edges := strings.Repeat(`{"seq":1,"kind":"related","from":"a","to":"b"}`+"\n", 10000)
	if err := os.WriteFile(store.edgesLog(), []byte(edges), 0600); err != nil {
		b.Fatal(err)
	}
	b.ReportAllocs()
	for b.Loop() {
		if _, ok, err := store.CurrentClaim("source", "current_path"); err != nil || !ok {
			b.Fatalf("found=%v err=%v", ok, err)
		}
	}
}
