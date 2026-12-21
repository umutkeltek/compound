package contract

import (
	"strings"
	"testing"

	"compound/internal/finding"
)

func TestSmallRecallKeepsStrongestMatch(t *testing.T) {
	ranked := []KnowledgeHit{
		{ID: "task", group: knowledgeGroupMethod, Score: 5},
		{ID: "commitment", group: knowledgeGroupCommitment, Score: 2},
		{ID: "evidence", group: knowledgeGroupEvidence, Score: 1},
		{ID: "other", group: knowledgeGroupEvidence, Score: 0.5},
	}
	for _, n := range []int{1, 2, 3, 4} {
		hits := selectKnowledge(ranked, KnowledgeQuery{Mix: true, Floors: true}, n)
		if len(hits) != n || hits[0].ID != "task" || !hits[0].floor {
			t.Fatalf("limit %d lost top match: %+v", n, hits)
		}
	}
}

func TestPromptRecallsExactTopicCorrectionWithoutVectors(t *testing.T) {
	home := t.TempDir()
	k := finding.Knowledge{Kind: finding.KindObservation, Facets: map[string][]string{"area": {"agents"}}}
	topic := "cobalt lantern compass calibration"
	old := recordNote(t, home, topic, "Use the silver mark.", k)
	k.Correction = "new calibration"
	fresh := recordNote(t, home, topic, "Use the bronze mark.", k, func(f *finding.Finding) { f.Supersedes = old.ID })
	for _, task := range []string{"Please check the " + topic, "cobalt lantern alone", "unrelated winter walks"} {
		r := PromptRecallWith(home, task, PromptRecallOptions{Now: knowledgeTestNow})
		if r.KnowledgeTimedOut {
			t.Fatal("timed out")
		}
		found := RecallQuestion(home, task, knowledgeTestNow)
		for _, list := range [][]KnowledgeHit{r.Knowledge, found.Knowledge} {
			if strings.Contains(task, topic) {
				if len(list) != 1 || list[0].ID != fresh.ID {
					t.Fatalf("missing correction for %q: %+v", task, list)
				}
			} else if len(list) != 0 {
				t.Fatalf("unrelated recall for %q: %+v", task, list)
			}
		}
	}
}

func TestPromptReservesBestKnowledgeWhenNotesFillBudget(t *testing.T) {
	r := PromptRecall{Knowledge: []KnowledgeHit{{Line: "current correction " + strings.Repeat("h", 185)}}}
	for i := 0; i < 8; i++ {
		r.Notes = append(r.Notes, MemoryTreeHit{Title: strings.Repeat("t", 175)})
	}
	if out := r.Render(); len(out) > PromptRecallMaxBytes || !strings.Contains(out, r.Knowledge[0].Line) {
		t.Fatalf("prompt lost the corrected note: %s", out)
	}
}
