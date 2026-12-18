package routeevidence

import (
	"strings"
	"testing"
)

func TestClassifyCapabilityTaskUsesOwnedOrderedRules(t *testing.T) {
	tests := []struct {
		task string
		want string
	}{
		{task: "bulk rename these files", want: "mechanical-edit"},
		{task: "write regression tests from the spec", want: "tests-from-spec"},
		{task: "translate the app into Turkish", want: "localization"},
		{task: "repair an expired oauth refresh token", want: "certify"},
		{task: "continue the Compound context packet loop", want: "plan-decompose"},
		{task: "improve the frontend interface", want: "build-implement"},
		{task: "extract metrics from the export", want: "classify-extract"},
		{task: "draft a sales email", want: "draft-prose"},
		{task: "audit this authorization design", want: "judge-critique"},
		{task: "plan the release architecture", want: "plan-decompose"},
		{task: "ship the app to production", want: "certify"},
		{task: "implement the cache fix", want: "build-implement"},
		{task: "sort these records", want: "classify-extract"},
		{task: "extract metrics from the report", want: "classify-extract"},
	}

	for _, tt := range tests {
		t.Run(tt.want+"/"+tt.task, func(t *testing.T) {
			got := ClassifyCapabilityTask(tt.task)
			if got.CapabilityClass != tt.want {
				t.Fatalf("ClassifyCapabilityTask(%q) class=%q, want %q", tt.task, got.CapabilityClass, tt.want)
			}
			if got.DeterministicFirst == "" || got.EvaluationMethod == "" || got.RuleID == "" {
				t.Fatalf("classification must explain its deterministic and evaluation contract: %+v", got)
			}
			if got.SchemaVersion != CapabilityTaskClassifierSchemaVersion || got.AuthorityRef != CapabilityTaskClassifierAuthorityRef || !strings.HasPrefix(got.AuthorityRevision, "sha256:") {
				t.Fatalf("classification must bind its versioned authority contract: %+v", got)
			}
		})
	}
}

func TestCapabilityTaskClassifierRevisionChangesWithRules(t *testing.T) {
	baseline := taskClassifierRevision(taskClassificationRules, defaultTaskClassificationRule)
	changed := append([]taskClassificationRule{}, taskClassificationRules...)
	changed[0].evaluationMethod += " plus changed proof"
	if got := taskClassifierRevision(changed, defaultTaskClassificationRule); got == baseline {
		t.Fatal("classifier authority revision did not change with rule contract")
	}
	changedDefault := defaultTaskClassificationRule
	changedDefault.evaluationMethod += " plus changed default proof"
	if got := taskClassifierRevision(taskClassificationRules, changedDefault); got == baseline {
		t.Fatal("classifier authority revision did not change with default rule contract")
	}
}

func TestClassifyCapabilityTaskPreservesPrecedence(t *testing.T) {
	got := ClassifyCapabilityTask("audit the test coverage")
	if got.CapabilityClass != "tests-from-spec" {
		t.Fatalf("first matching rule must win, got %+v", got)
	}
}

func TestClassifyCapabilityTaskSpendChangeIsNotCheapExtraction(t *testing.T) {
	for _, task := range []string{
		"adjust Apple Search Ads bids and negative keywords",
		"raise the daily ad budget",
		"pause the campaign with the worst CPI",
		"refund the duplicate purchase",
		"change the price of the lifetime unlock",
	} {
		got := ClassifyCapabilityTask(task)
		if got.RuleID != "spend-change" || got.CapabilityClass != "certify" {
			t.Fatalf("ClassifyCapabilityTask(%q) = rule %q class %q, want spend-change/certify", task, got.RuleID, got.CapabilityClass)
		}
	}
	if got := ClassifyCapabilityTask("extract metrics from the report"); got.RuleID != "classify-extract" {
		t.Fatalf("plain extraction must stay classify-extract, got %+v", got)
	}
}

func TestClassifyCapabilityTaskDistributionDirectionIsNotCheapExtraction(t *testing.T) {
	for _, task := range []string{
		"do something about SEO and ASO for my apps",
		"how do we rank better in store search",
		"get our apps into AI answers",
		"what should the GEO direction be for the sample app",
		"keyword research for the sample app",
		"fix our distribution",
	} {
		got := ClassifyCapabilityTask(task)
		if got.RuleID != "distribution-direction" || got.CapabilityClass != "plan-decompose" {
			t.Fatalf("ClassifyCapabilityTask(%q) = rule %q class %q, want distribution-direction/plan-decompose", task, got.RuleID, got.CapabilityClass)
		}
		if !strings.Contains(got.DeterministicFirst, "tries.py board") || !strings.Contains(got.DeterministicFirst, "distribution-director") {
			t.Fatalf("ClassifyCapabilityTask(%q) deterministic_first = %q, want the board then the distribution-director recipe", task, got.DeterministicFirst)
		}
	}
	if got := ClassifyCapabilityTask("raise the Apple Search Ads budget for our ASO keywords"); got.RuleID != "spend-change" || got.CapabilityClass != "certify" {
		t.Fatalf("an ad budget change must stay spend-change/certify, got %+v", got)
	}
	if got := ClassifyCapabilityTask("extract the metrics"); got.RuleID != "classify-extract" || got.CapabilityClass != "classify-extract" {
		t.Fatalf("plain extraction must stay classify-extract, got %+v", got)
	}
}
