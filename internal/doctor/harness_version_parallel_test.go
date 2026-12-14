package doctor

import (
	"slices"
	"testing"
	"testing/synctest"
	"time"

	"compound/internal/harness"
)

func TestComputeHarnessVersionDriftProbesAtOnceAndKeepsSortedRows(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		reg := harness.Registry{Harnesses: map[string]harness.Harness{
			"alpha": {Name: "alpha", ExpectedVersion: "1.0.0"},
			"bravo": {Name: "bravo", ExpectedVersion: "2.0.0"},
			"delta": {Name: "delta", ExpectedVersion: "4.0.0"},
			"echo":  {Name: "echo"},
		}}
		delay := map[string]time.Duration{"alpha": 3 * time.Second, "bravo": 2 * time.Second, "delta": time.Second}
		observed := map[string]string{"alpha": " 1.0.0\n", "bravo": "2.1.0", "echo": "9.9.9"}
		start := time.Now()
		report := ComputeHarnessVersionDriftWithRunner(reg, func(name string) string {
			time.Sleep(delay[name])
			return observed[name]
		})
		if elapsed := time.Since(start); elapsed != 3*time.Second {
			t.Fatalf("version probes took %s, want the slowest single probe (3s)", elapsed)
		}
		want := []HarnessVersionDrift{
			{Harness: "alpha", Expected: "1.0.0", Observed: "1.0.0", Status: "match"},
			{Harness: "bravo", Expected: "2.0.0", Observed: "2.1.0", Status: "drift"},
			{Harness: "delta", Expected: "4.0.0", Status: "unobserved"},
			{Harness: "echo", Observed: "9.9.9", Status: "unpinned"},
		}
		if !slices.Equal(report.Rows, want) {
			t.Fatalf("rows = %+v, want %+v", report.Rows, want)
		}
		if report.DriftCount != 1 || report.UnobservedCount != 1 {
			t.Fatalf("counts = drift %d unobserved %d, want 1 and 1", report.DriftCount, report.UnobservedCount)
		}
	})
}

func TestComputeHarnessVersionDriftWithoutRunnerLeavesEveryRowUnobserved(t *testing.T) {
	reg := harness.Registry{Harnesses: map[string]harness.Harness{
		"bravo": {Name: "bravo", ExpectedVersion: "2.0.0"},
		"alpha": {Name: "alpha"},
	}}
	report := ComputeHarnessVersionDriftWithRunner(reg, nil)
	want := []HarnessVersionDrift{
		{Harness: "alpha", Status: "unpinned"},
		{Harness: "bravo", Expected: "2.0.0", Status: "unobserved"},
	}
	if !slices.Equal(report.Rows, want) {
		t.Fatalf("rows = %+v, want %+v", report.Rows, want)
	}
}
