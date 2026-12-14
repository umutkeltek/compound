package doctor

import (
	"fmt"
	"io"
	"sort"
	"strings"
	"sync"

	"compound/internal/harness"
)

type HarnessVersionDrift struct {
	Harness  string `json:"harness"`
	Expected string `json:"expected,omitempty"`
	Observed string `json:"observed,omitempty"`
	Status   string `json:"status"`
	Note     string `json:"note,omitempty"`
}

type HarnessVersionDriftReport struct {
	Rows            []HarnessVersionDrift `json:"rows"`
	DriftCount      int                   `json:"drift_count"`
	UnobservedCount int                   `json:"unobserved_count"`
	Note            string                `json:"note,omitempty"`
}

func ComputeHarnessVersionDrift(reg harness.Registry) HarnessVersionDriftReport {
	return ComputeHarnessVersionDriftWithRunner(reg, harness.ObservedVersion)
}

func ComputeHarnessVersionDriftWithRunner(
	reg harness.Registry,
	observedFn func(name string) string,
) HarnessVersionDriftReport {
	report := HarnessVersionDriftReport{}
	names := reg.Names()
	sort.Strings(names)
	observedAll := make([]string, len(names))
	if observedFn != nil {
		var probes sync.WaitGroup
		for i, name := range names {
			probes.Go(func() { observedAll[i] = strings.TrimSpace(observedFn(name)) })
		}
		probes.Wait()
	}
	for i, name := range names {
		h, _ := reg.Get(name)
		expected := strings.TrimSpace(h.ExpectedVersion)
		observed := observedAll[i]
		row := HarnessVersionDrift{
			Harness:  name,
			Expected: expected,
			Observed: observed,
			Status:   classifyDrift(expected, observed),
		}
		switch row.Status {
		case "drift":
			report.DriftCount++
		case "unobserved":
			report.UnobservedCount++
		}
		report.Rows = append(report.Rows, row)
	}
	return report
}

func classifyDrift(expected, observed string) string {
	if expected == "" {
		return "unpinned"
	}
	if observed == "" {
		return "unobserved"
	}
	if strings.EqualFold(expected, observed) {
		return "match"
	}
	return "drift"
}

func RenderHarnessVersionDrift(stdout io.Writer, rep HarnessVersionDriftReport) {
	fmt.Fprintln(stdout, "\n## harness version drift (installed vs expected)")
	if len(rep.Rows) == 0 {
		if rep.Note != "" {
			fmt.Fprintf(stdout, "- %s\n", rep.Note)
		} else {
			fmt.Fprintln(stdout, "- (no harnesses registered)")
		}
		return
	}
	notHere := 0
	for _, row := range rep.Rows {
		if row.Observed == "" {
			if row.Status == "unobserved" {
				notHere++
			}
			continue
		}
		switch row.Status {
		case "match":
			fmt.Fprintf(stdout, "- match: %s=%s\n", row.Harness, row.Expected)
		case "drift":
			fmt.Fprintf(stdout, "- DRIFT: %s installed=%s expected=%s\n", row.Harness, row.Observed, row.Expected)
		case "unpinned":
			fmt.Fprintf(stdout, "- unpinned: %s installed=%s (no expected version)\n", row.Harness, row.Observed)
		default:
			fmt.Fprintf(stdout, "- unknown: %s\n", row.Harness)
		}
	}
	if rep.DriftCount > 0 {
		fmt.Fprintf(stdout, "- %d harness(es) drifted from expected\n", rep.DriftCount)
	} else if notHere > 0 {
		fmt.Fprintf(stdout, "- %d pinned harness(es) not installed on this machine (`compound doctor --json` names them)\n", notHere)
	}
}
