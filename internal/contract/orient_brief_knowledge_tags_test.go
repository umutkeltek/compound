package contract

import (
	"math"
	"testing"

	"compound/internal/finding"
)

func TestKnowledgeRecallCountsEachTaskTagOfOneDimension(t *testing.T) {
	home := t.TempDir()
	both := recordNote(t, home, "both areas", "Weekly numbers swing with no change made.", finding.Knowledge{Kind: finding.KindObservation, Facets: lantern(map[string][]string{"area": {"reading-design", "reading-validity"}})})
	one := recordNote(t, home, "one area", "A test needs its size fixed before it starts.", finding.Knowledge{Kind: finding.KindObservation, Facets: lantern(map[string][]string{"area": {"reading-design"}})})
	recordNote(t, home, "other area", "Store pictures drive page views.", finding.Knowledge{Kind: finding.KindObservation, Facets: lantern(map[string][]string{"area": {"listing"}})})
	out := recallFor(t, home, KnowledgeQuery{Facets: []string{"product=example-lantern", "area=reading-design", "area=reading-validity"}, Limit: 10})
	b, okBoth := hitByID(out, both.ID)
	o, okOne := hitByID(out, one.ID)
	if !okBoth || !okOne {
		t.Fatalf("both area notes must be shown: %+v", out.Hits)
	}
	if b.Parts.Facet <= o.Parts.Facet {
		t.Fatalf("a note with both task areas must earn more tag credit than a note with one: both=%.3f one=%.3f", b.Parts.Facet, o.Parts.Facet)
	}
	if out.Hits[0].ID != both.ID {
		t.Fatalf("the note with both task areas must rank first: %+v", out.Hits)
	}
}

func TestKnowledgeRecallFurtherTagCreditIsAreaOnlyAndNotForMethods(t *testing.T) {
	home := t.TempDir()
	methodBoth := recordNote(t, home, "method on both areas", "Write the threshold before the test.", methodKnowledge("reading-design", func(k *finding.Knowledge) { k.Facets["area"] = append(k.Facets["area"], "reading-validity") }))
	methodOne := recordNote(t, home, "method on one area", "Fix the sample size before the test.", methodKnowledge("reading-design", nil))
	pipeTwo := recordNote(t, home, "two pipelines", "Guide pages answer the questions research found.", finding.Knowledge{Kind: finding.KindObservation, Facets: map[string][]string{"pipeline": {"research", "search"}}})
	pipeOne := recordNote(t, home, "one pipeline", "Store search follows the app name.", finding.Knowledge{Kind: finding.KindObservation, Facets: map[string][]string{"pipeline": {"research"}}})
	out := recallFor(t, home, KnowledgeQuery{Facets: []string{"area=reading-design", "area=reading-validity", "pipeline=research", "pipeline=search"}, Limit: 10})
	parts := map[string]float64{}
	for _, id := range []string{methodBoth.ID, methodOne.ID, pipeTwo.ID, pipeOne.ID} {
		h, ok := hitByID(out, id)
		if !ok {
			t.Fatalf("note %s must be shown: %+v", id, out.Hits)
		}
		parts[id] = h.Parts.Facet
	}
	if math.Abs(parts[methodBoth.ID]-parts[methodOne.ID]) > 1e-9 {
		t.Fatalf("a method earns no credit for a second area: both=%.3f one=%.3f", parts[methodBoth.ID], parts[methodOne.ID])
	}
	if math.Abs(parts[pipeTwo.ID]-parts[pipeOne.ID]) > 1e-9 {
		t.Fatalf("a second pipeline earns no credit: two=%.3f one=%.3f", parts[pipeTwo.ID], parts[pipeOne.ID])
	}
}

func TestKnowledgeRecallTagScoreIsTheSameOnEveryRun(t *testing.T) {
	home := t.TempDir()
	note := recordNote(t, home, "many tags", "Weekly digest swings with no change made.", finding.Knowledge{Kind: finding.KindObservation, Facets: lantern(map[string][]string{"area": {"reading-design", "reading-validity"}, "channel": {"email"}, "audience": {"night-readers"}})})
	recordNote(t, home, "shared audience", "Night readers buy gift copies.", finding.Knowledge{Kind: finding.KindObservation, Facets: map[string][]string{"audience": {"night-readers"}, "channel": {"search"}}})
	recordNote(t, home, "search", "Store search follows the app name.", finding.Knowledge{Kind: finding.KindObservation, Facets: map[string][]string{"channel": {"search"}}})
	recordNote(t, home, "social", "Posts drew few clicks.", finding.Knowledge{Kind: finding.KindObservation, Facets: map[string][]string{"channel": {"social"}}})
	q := KnowledgeQuery{Facets: []string{"product=example-lantern", "area=reading-design", "area=reading-validity", "channel=email", "audience=night-readers"}, Limit: 10}
	seen := map[uint64]bool{}
	for i := 0; i < 64; i++ {
		h, ok := hitByID(recallFor(t, home, q), note.ID)
		if !ok {
			t.Fatalf("note must be shown")
		}
		seen[math.Float64bits(h.Parts.Facet)] = true
	}
	if len(seen) != 1 {
		t.Fatalf("the tag score must not depend on map order: %d different values in 64 runs", len(seen))
	}
}
