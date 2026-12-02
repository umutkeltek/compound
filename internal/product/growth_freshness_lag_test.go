package product

import (
	"bytes"
	"strings"
	"testing"

	"compound/internal/mem"
)

func growthLagHome(t *testing.T, lastDay int) string {
	t.Helper()
	home := t.TempDir()
	store, err := mem.Open(home)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := Apply(home, store, registryBundle("product:alpha", "Alpha"), "a.yaml", tProduct); err != nil {
		t.Fatal(err)
	}
	writeASCLedger(t, home, ascLedgerSignal("sig_1", "product:alpha", "111", "app_store_connect_developer_proceeds_usd", growthDay(45), 21))
	var lines []string
	for d := 40; d >= lastDay; d-- {
		lines = append(lines, ascSeriesLine("111", growthDay(d), 21, 2, 1, 1))
	}
	writeASCSeries(t, home, lines...)
	return home
}

func growthLagSource(t *testing.T, app GrowthApp) GrowthSourceFreshness {
	t.Helper()
	for _, s := range app.Freshness.Sources {
		if s.Source == "app_store_connect" {
			return s
		}
	}
	t.Fatalf("no app_store_connect freshness in %+v", app.Freshness.Sources)
	return GrowthSourceFreshness{}
}

func TestGrowthFreshnessSeparatesSourceLagFromPipelineLag(t *testing.T) {
	g := buildGrowthT(t, growthLagHome(t, 2), growthOpts())
	s := growthLagSource(t, growthApp(t, g, "product:alpha"))
	if s.Stale || s.SourceLagDays != 2 || s.PipelineLagDays != 0 || s.ExpectedLatest != growthDay(2) {
		t.Fatalf("on-time copy = %+v, want source lag 2, pipeline lag 0, expected %s, not stale", s, growthDay(2))
	}
	var out bytes.Buffer
	RenderGrowthText(&out, g)
	if !strings.Contains(out.String(), "data: app_store_connect through "+growthDay(2)) || strings.Contains(out.String(), "LATE") {
		t.Fatalf("on-time text must say how fresh the numbers are and not call them late:\n%s", out.String())
	}
}

func TestGrowthFreshnessCallsALateCopyStaleAndRefusesReadings(t *testing.T) {
	g := buildGrowthT(t, growthLagHome(t, 5), growthOpts())
	app := growthApp(t, g, "product:alpha")
	s := growthLagSource(t, app)
	if !s.Stale || !app.Freshness.Stale || s.PipelineLagDays != 3 || s.SourceLagDays != 2 {
		t.Fatalf("late copy = %+v (app stale %v), want stale with pipeline lag 3 and source lag 2", s, app.Freshness.Stale)
	}
	for _, al := range g.Portfolio.Allocation {
		if al.ProductID == "product:alpha" && al.Focus != GrowthFocusFixData {
			t.Fatalf("late sales copy focus = %q, want %q", al.Focus, GrowthFocusFixData)
		}
	}
	var out bytes.Buffer
	RenderGrowthText(&out, g)
	text := out.String()
	for _, want := range []string{"LATE app_store_connect: numbers stop at " + growthDay(5), "3 days behind", "unknown, not zero", "no reading of a change"} {
		if !strings.Contains(text, want) {
			t.Fatalf("late text lacks %q:\n%s", want, text)
		}
	}
	k := app.Kpis["proceeds_usd"]
	if k.WindowStart == "" || !strings.Contains(text, "proceeds $") || !strings.Contains(text, "("+k.WindowStart+" to "+k.WindowEnd+")") {
		t.Fatalf("proceeds must name the days they cover:\n%s", text)
	}
}
