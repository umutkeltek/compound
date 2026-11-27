package contract

import (
	"strings"
	"testing"

	"compound/internal/envelope"
)

func TestRenderOrientBriefServedReturnsPrintedItemsAsData(t *testing.T) {
	dirA, dirB := "/notes/shared", "/notes/own"
	base := []BriefNote{
		{Dir: dirB, File: "own-shelf.md", Line: "own shelf note", DirOrder: 1},
		{Dir: dirA, File: "shared-shelf.md", Line: "shared shelf note", DirOrder: 0},
	}
	picked := append(append([]BriefNote(nil), base...), BriefNote{Dir: dirA, File: "picked-shelf.md", Line: "picked shelf note", DirOrder: 0})
	recall := &OrientBriefRecall{
		Decisions:         []BriefMemoryItem{{Ref: "decision:shelf-one", Text: "shelves rotate weekly"}},
		Lessons:           []BriefMemoryItem{{Ref: "claim_lesson1", Text: "check the shelf before a move"}, {Ref: "claim_lesson2", Text: "label each copy", AgentJudged: true}},
		Notes:             picked,
		NotesBeforePicker: base,
	}
	in := OrientBriefInput{Input: Input{Harness: "codex", Cwd: "/work/example", Task: "rotate the shelf"}, Pack: envelope.ContextPack{Header: envelope.Header{ID: "ctx_0123456789abcdef"}}, Now: briefTestNow, Recall: recall}
	out, served := RenderOrientBriefServed(in)
	if out != RenderOrientBrief(in) {
		t.Fatal("RenderOrientBriefServed must print exactly what RenderOrientBrief prints")
	}
	var got []string
	for _, n := range served.Notes {
		got = append(got, n.File)
	}
	if strings.Join(got, ",") != "shared-shelf.md,picked-shelf.md,own-shelf.md" {
		t.Fatalf("served notes must follow printed order (folder order), got %v\n%s", got, out)
	}
	at := -1
	for _, f := range got {
		i := strings.Index(out, "- "+f+": ")
		if i <= at {
			t.Fatalf("note %s not printed in served order:\n%s", f, out)
		}
		at = i
	}
	if len(served.Picked) != 1 || served.Picked[0].File != "picked-shelf.md" {
		t.Fatalf("picked must be only the note the picker added, got %+v", served.Picked)
	}
	if strings.Join(served.MemoryRefs, ",") != "decision:shelf-one,claim_lesson1,claim_lesson2" {
		t.Fatalf("memory refs = %v\n%s", served.MemoryRefs, out)
	}
	rec := NewBriefServedRecord(in, served, out)
	if rec.Notes[0] != "/notes/shared/shared-shelf.md" || rec.Picked[0] != "/notes/shared/picked-shelf.md" || rec.PackID != "ctx_0123456789abcdef" || rec.BriefBytes != len(out) {
		t.Fatalf("record = %+v", rec)
	}
}

func TestOrientBriefServedDropsNotesCutAtTheCap(t *testing.T) {
	notes := []BriefNote{
		{Dir: "/a", File: "one.md", DirOrder: 0},
		{Dir: "/a", File: "two.md", DirOrder: 0},
		{Dir: "/b", File: "three.md", DirOrder: 1},
	}
	cases := map[int]string{-3: "", 0: "", 1: "", 2: "one.md", 3: "one.md,two.md", 4: "one.md,two.md", 5: "one.md,two.md,three.md", 9: "one.md,two.md,three.md"}
	for lines, want := range cases {
		served := orientBriefServed(OrientBriefRecall{}, notes, nil, lines)
		var got []string
		for _, n := range served.Notes {
			got = append(got, n.File)
		}
		if strings.Join(got, ",") != want {
			t.Errorf("%d note lines written: got %v, want %q", lines, got, want)
		}
	}
}

func TestOrientBriefServedOmitsLessonDroppedAtTheCap(t *testing.T) {
	recall := OrientBriefRecall{Lessons: []BriefMemoryItem{{Ref: "claim_kept", Text: "kept"}, {Ref: "claim_dropped", Text: "dropped"}}}
	written := []string{"- " + briefLessonLine(recall.Lessons[0])}
	served := orientBriefServed(recall, nil, written, 0)
	if strings.Join(served.MemoryRefs, ",") != "claim_kept" {
		t.Fatalf("only printed lessons count, got %v", served.MemoryRefs)
	}
}
