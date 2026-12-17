package main

import (
	"encoding/json"
	"strings"
	"testing"
)

func TestReviewsResolvePhoneAnswerRefusesMisuseAndUnverifiedAnswers(t *testing.T) {
	t.Parallel()
	homePath := initReviewsResolveCLIHome(t)
	revision := reviewResolveRevisionFor(t, homePath, "parity", "parity_unknown_fixture")
	base := []string{"resolve", "--item", "parity_unknown_fixture", "--area", "parity", "--expected-revision", revision, "--reason", "answered on the phone"}
	before := snapshotReviewsResolveHome(t, homePath)
	for name, extra := range map[string][]string{
		"scope without answer": {"--decision", "reviewed", "--device-scope", "/scope.json"},
		"answer with agent":    {"--decision", "parked", "--phone-answer", "rq_x", "--agent-work", "work_x", "--by", "lane:agent"},
	} {
		if code, output := runReviewsResolveCLI(t, homePath, append(append([]string{}, base...), extra...)...); code != 2 || !strings.Contains(output, reviewsResolveUsage) {
			t.Fatalf("%s: exit=%d output=%s", name, code, output)
		}
	}
	code, output := runReviewsResolveCLI(t, homePath, append(base, "--decision", "reviewed", "--phone-answer", "rq_not_asked", "--json")...)
	var refused reviewsResolveErrorResult
	if code == 0 || json.Unmarshal([]byte(output), &refused) != nil || refused.ErrorCode != "phone_answer_refused" || !strings.Contains(output, "no phone question rq_not_asked") {
		t.Fatalf("an answer that does not verify must refuse: exit=%d output=%s", code, output)
	}
	assertReviewsResolveHomeUnchanged(t, before, homePath)
}
