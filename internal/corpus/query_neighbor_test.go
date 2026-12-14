package corpus

import (
	"testing"

	"compound/internal/sourceobs"
)

func TestQueryWithOptionsRadiusZeroIsByteIdenticalDefault(t *testing.T) {
	hit := QueryHit{ItemID: "i", ChunkID: "i#0"}
	if hit.Neighbors != nil {
		t.Fatalf("zero-value QueryHit.Neighbors must be nil, got %v", hit.Neighbors)
	}
}

func TestQueryOptionsNegativeRadiusIsRejected(t *testing.T) {
	if err := (QueryOptions{NeighborRadius: -1}).validate(); err == nil {
		t.Fatalf("expected negative radius to be rejected")
	}
}

func TestQueryOptionsRadiusBeyondMaxIsRejected(t *testing.T) {
	if err := (QueryOptions{NeighborRadius: MaxNeighborRadius + 1}).validate(); err == nil {
		t.Fatalf("expected radius above max to be rejected")
	}
}

func TestQueryOptionsRadiusZeroAndCapAccept(t *testing.T) {
	for _, r := range []int{0, 1, MaxNeighborRadius} {
		if err := (QueryOptions{NeighborRadius: r}).validate(); err != nil {
			t.Fatalf("radius %d should validate clean: %v", r, err)
		}
	}
}

func TestNeighborOrdinalsMidAnchor(t *testing.T) {
	manifest := fixtureManifestWithChunks("item", 5)
	_, ordinals, err := neighborOrdinalsFor(manifest, "item#2", 5)
	if err != nil {
		t.Fatalf("neighborOrdinalsFor: %v", err)
	}
	want := []int{0, 1, 3, 4}
	if !equalInts(ordinals, want) {
		t.Fatalf("ordinals = %v, want %v", ordinals, want)
	}
}

func TestNeighborOrdinalsLowAnchor(t *testing.T) {
	manifest := fixtureManifestWithChunks("edge", 5)
	_, ordinals, err := neighborOrdinalsFor(manifest, "edge#0", 5)
	if err != nil {
		t.Fatalf("low anchor: %v", err)
	}
	want := []int{1, 2, 3, 4}
	if !equalInts(ordinals, want) {
		t.Fatalf("low-anchor ordinals = %v, want %v", ordinals, want)
	}
}

func TestNeighborOrdinalsHighAnchor(t *testing.T) {
	manifest := fixtureManifestWithChunks("edge", 5)
	_, ordinals, err := neighborOrdinalsFor(manifest, "edge#4", 5)
	if err != nil {
		t.Fatalf("high anchor: %v", err)
	}
	want := []int{0, 1, 2, 3}
	if !equalInts(ordinals, want) {
		t.Fatalf("high-anchor ordinals = %v, want %v", ordinals, want)
	}
}

func TestNeighborOrdinalsItemNotInManifest(t *testing.T) {
	manifest := fixtureManifestWithChunks("present", 3)
	_, ordinals, err := neighborOrdinalsFor(manifest, "absent#1", 2)
	if err != nil {
		t.Fatalf("absent item anchor: %v", err)
	}
	if len(ordinals) != 0 {
		t.Fatalf("absent item should have no neighbors, got %v", ordinals)
	}
}

func TestBuildChunkIDIsInverseOfSplit(t *testing.T) {
	for _, tt := range []struct{ id string }{
		{"paper#0"}, {"book.pdf#7"}, {"dir/sub#99"},
	} {
		item, ord, err := splitChunkID(tt.id)
		if err != nil {
			t.Fatalf("split(%q) err: %v", tt.id, err)
		}
		if buildChunkID(item, ord) != tt.id {
			t.Fatalf("split→build != %q", tt.id)
		}
	}
}

func fixtureManifestWithChunks(itemID string, n int) Manifest {
	item := sourceobs.SourceManifestItem{ID: itemID}
	for i := 0; i < n; i++ {
		item.Chunks = append(item.Chunks, sourceobs.SourceManifestChunk{Ordinal: i})
	}
	return Manifest{
		SchemaVersion:       ManifestSchemaVersion,
		PrefixSchemaVersion: PrefixSchemaVersion,
		Lane:                "neighbor-test",
		Items:               []sourceobs.SourceManifestItem{item},
	}
}

func equalInts(a, b []int) bool {
	if len(a) != len(b) {
		return false
	}
	for i := range a {
		if a[i] != b[i] {
			return false
		}
	}
	return true
}
