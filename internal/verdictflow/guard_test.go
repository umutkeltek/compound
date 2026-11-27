package verdictflow

import (
	"os"
	"regexp"
	"strings"
	"testing"
)

const oneImplementationLaw = "one implementation of the extracted verdict helpers lives in internal/verdictflow — " +
	"delegate to it, or consciously update internal/verdictflow/guard_test.go in the SAME diff"

type verdictBridge struct {
	path     string
	name     string
	required []string
}

var verdictBridges = []verdictBridge{
	{
		path: "../product/observation_verdict.go",
		name: "internal/product/observation_verdict.go",
		required: []string{
			"verdictflow.RecordPlan(",
			"verdictflow.LoadReview[ObservationVerdictReview](",
			"verdictflow.LatestReviewedFromExtras(",
		},
	},
	{
		path: "../sourceobs/observation_verdict.go",
		name: "internal/sourceobs/observation_verdict.go",
		required: []string{
			"verdictflow.LoadReviewWithContext[SourceObservationVerdictReview](",
			"verdictflow.RecordPlan(",
			"verdictflow.AnnotateQueue(",
			"verdictflow.LatestReviewedFromExtras(",
			"verdictflow.Compact(",
			"verdictflow.OneOf(",
			"verdictflow.ShellJoin(",
			"reviewartifact.UniqueSorted(",
		},
	},
	{
		path: "../capgraph/outbound_distribution_verdict.go",
		name: "internal/capgraph/outbound_distribution_verdict.go",
		required: []string{
			"verdictflow.DecodeReview(",
			"verdictflow.RecordPlan(",
			"verdictflow.AnnotateQueue(",
			"verdictflow.LatestReviewedFromExtras(",
		},
	},
}

var forbiddenHelperDef = regexp.MustCompile(`(?i)func\s+[A-Za-z0-9_]*(compact|oneof|shelljoin|joinshell|shellarg|shellquote)[A-Za-z0-9_]*\s*\(`)

var forbiddenBodyTells = []struct {
	tell   string
	helper string
}{
	{`yaml.Unmarshal(`, "DecodeReview"},
	{`!strings.HasPrefix(value, "TODO")`, "Compact"},
	{`strings.ReplaceAll(arg, "'", "'\"'\"'")`, "shellArg"},
}

func readBridge(t *testing.T, b verdictBridge) string {
	t.Helper()
	src, err := os.ReadFile(b.path)
	if err != nil {
		t.Fatalf("read bridge source %s (%s): %v", b.name, b.path, err)
	}
	return string(src)
}

func TestVerdictBridgesStillDelegate(t *testing.T) {
	for _, b := range verdictBridges {
		t.Run(b.name, func(t *testing.T) {
			text := readBridge(t, b)
			for _, want := range b.required {
				if !strings.Contains(text, want) {
					t.Errorf("%s no longer contains the required delegation call %q.\n%s",
						b.name, want, oneImplementationLaw)
				}
			}
		})
	}
}

func TestVerdictBridgesDoNotReimplementHelpers(t *testing.T) {
	for _, b := range verdictBridges {
		t.Run(b.name, func(t *testing.T) {
			text := readBridge(t, b)
			if m := forbiddenHelperDef.FindString(text); m != "" {
				t.Errorf("%s defines a local copy of an extracted helper: %q.\n%s",
					b.name, strings.TrimSpace(m), oneImplementationLaw)
			}
			for _, bt := range forbiddenBodyTells {
				if strings.Contains(text, bt.tell) {
					t.Errorf("%s contains the retired %s body tell %q — the extracted logic was copied back.\n%s",
						b.name, bt.helper, bt.tell, oneImplementationLaw)
				}
			}
		})
	}
}
