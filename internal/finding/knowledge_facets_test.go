package finding_test

import (
	"slices"
	"strings"
	"testing"
	"time"

	"compound/internal/contract"
	"compound/internal/finding"
)

func TestKnowledgeTaskAreaPhrases(t *testing.T) {
	home := t.TempDir()
	now := time.Now()
	areas := []string{"analytics", "analytics_memory", "customer_requests", "release", "work"}
	_, err := finding.RecordWithStatus(home, finding.Finding{
		Topic: "area vocabulary", Body: "Known areas for recall.", ProducedBy: "agent:example",
		Knowledge: &finding.Knowledge{Kind: finding.KindObservation, Facets: map[string][]string{"area": areas}},
	}, now)
	if err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		task string
		want []string
	}{
		{"Did the Example Lantern store page change work on downloads?", []string{"acquisition_listing", "analytics"}},
		{"Did the last release work?", []string{"analytics"}},
		{"A past test showed a big lift.", []string{"analytics_memory"}},
		{"A user emailed asking us to add a feature to Example Lantern.", []string{"customer_requests"}},
		{"Check the customer inbox. Refund requests go to the billing desk.", nil},
		{"Review analytics and reduce the report's memory use.", []string{"analytics"}},
		{"Plan the release. Did the last release work?", []string{"analytics", "release"}},
		{"Review the customer_requests queue.", []string{"customer_requests"}},
		{"Add a feature to the release build.", []string{"release"}},
	} {
		t.Run(tc.task, func(t *testing.T) {
			recall := contract.RecallKnowledge(home, contract.KnowledgeQuery{Task: tc.task, Now: now})
			var got []string
			for _, facet := range recall.TaskFacets {
				if area, ok := strings.CutPrefix(facet, "area="); ok {
					got = append(got, area)
				}
			}
			slices.Sort(got)
			if len(recall.Problems) != 0 || !slices.Equal(got, tc.want) {
				t.Fatalf("areas = %v, want %v (problems %v)", got, tc.want, recall.Problems)
			}
		})
	}
}
