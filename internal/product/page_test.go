package product

import (
	"bytes"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/mem"
	"compound/internal/sourceobs"
)

type pageFixture struct {
	home   string
	store  *mem.Store
	cfg    PageConfig
	growth Growth
}

func writePageFile(t *testing.T, path, body string) string {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
	return path
}

func newPageFixture(t *testing.T) pageFixture {
	t.Helper()
	home, store := openEssenceStore(t)
	if _, err := Apply(home, store, essenceBundle(), "harbor.yaml", tProduct); err != nil {
		t.Fatal(err)
	}
	folder := filepath.Join(t.TempDir(), "kestrel-app")
	writePageFile(t, filepath.Join(folder, "project.yaml"), "captured: 2026-11-30\nproject:\n  status: release_candidate\n")
	kestrel := registryBundle("product:kestrel", "Kestrel", "Owlclock")
	kestrel.Product.Surfaces = append(kestrel.Product.Surfaces, Surface{ID: "local", Kind: "local", Ref: folder})
	if _, err := Apply(home, store, kestrel, "kestrel.yaml", tProduct); err != nil {
		t.Fatal(err)
	}

	files := t.TempDir()
	cfg := PageConfig{
		OwnerDefault: PageField{Value: "chief of staff", Source: "fixture order", Date: "2026-12-01"},
		WorkList: writePageFile(t, filepath.Join(files, "work.md"), strings.Join([]string{
			"# Work",
			"## Ready",
			"| Key | Area | What | State | Next step | Role |",
			"|---|---|---|---|---|---|",
			"| HB-1 | Harbor Tides, Other | Fix the moon chart | ready | Draw the new chart | worker |",
			"| KS-1 | Kestrel | Ship the alarm | ready | Send build 4 | worker |",
			"## Running",
			"| HB-2 | Harbor | Rewrite the paywall | running | Test the paywall copy | worker |",
			"## Done (since 11-01)",
			"| HB-0 | Harbor | Old done work | done | none | worker |",
		}, "\n")+"\n"),
		Due: writePageFile(t, filepath.Join(files, "due.jsonl"), strings.Join([]string{
			`{"key":"HB-DUE","due":"2026-12-05T09:00Z","what":"Read the harbor-tides price test","status":"open"}`,
			`{"key":"HB-OLD","due":"2026-11-01T09:00Z","what":"Harbor launch post","status":"done 11-02"}`,
			`{"key":"XX-1","due":"2026-12-04T09:00Z","what":"Unrelated job","status":"open"}`,
		}, "\n")+"\n"),
		Tries: writePageFile(t, filepath.Join(files, "tries.jsonl"), strings.Join([]string{
			`{"kind":"start","try_id":"t1","at":"2026-11-20T10:00:00Z","what":"Search ad for tides","growth":{"product":"harbor","channel":"search ads","read_on":["2026-12-04"]}}`,
			`{"kind":"start","try_id":"t2","at":"2026-11-10T10:00:00Z","what":"Old post","growth":{"product":"harbor","channel":"posts","read_on":["2026-11-17"]}}`,
			`{"kind":"end","try_id":"t2","at":"2026-11-18T10:00:00Z","what":"ended"}`,
			`{"kind":"shipped","try_id":"s1","at":"2026-11-25T10:00:00Z","what":"Version 2.1 with new chart","growth":{"product":"harbor"}}`,
			`{"kind":"start","try_id":"k1","at":"2026-11-21T10:00:00Z","what":"Kestrel post","growth":{"product":"kestrel","read_on":["2026-12-01"]}}`,
		}, "\n")+"\n"),
		MainNumbers: writePageFile(t, filepath.Join(files, "order.md"), strings.Join([]string{
			"## Main number per product (2026-12-01)",
			"| Product | Main number (up is good) | Read | 12-01 | Guard (must not get worse) | Read | 12-01 |",
			"|---|---|---|---|---|---|---|",
			"| Harbor | Pro sales in 7 days | A, window 7 | 11 | Rating | A | 4.5 from 30 |",
			"| Any other App Store app (Kestrel, …) | Pro sales in 28 days | A, window 28 | 0 | Refunds | D | 0 |",
		}, "\n")+"\n"),
		Customers:  writePageFile(t, filepath.Join(files, "customers", "harbor.md"), "# Harbor customers\nDraft of 2026-11-30\n"),
		MemoryTree: writePageFile(t, filepath.Join(files, "apps.md"), "## Harbor (1)\n- [Chart lesson](../chart.md) — 2026-11-29 · Anglers read the chart before the paywall\n## Other (1)\n- [x](../x.md) — 2026-11-28 · not this product\n"),
	}
	cfg.Customers = filepath.Dir(cfg.Customers)
	seven, rating := 9.0, 4.4
	growth := Growth{Apps: []GrowthApp{
		{ProductID: "product:harbor", Kind: "ios_app", Kpis: map[string]GrowthKpi{
			"iap_units": {Value: &seven, HasData: true, LatestDate: "2026-12-01", WindowStart: "2026-11-25", WindowEnd: "2026-12-01"},
		}, FunnelLens: &GrowthFunnelLens{Ratings: &GrowthLensRatings{Date: "2026-12-02", Count: 31, Average: &rating}}},
		{ProductID: "product:kestrel", Kind: "ios_app", Kpis: map[string]GrowthKpi{}},
	}}
	return pageFixture{home: home, store: store, cfg: cfg, growth: growth}
}

func (f pageFixture) options() PageOptions {
	return PageOptions{
		Now:    time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC),
		Config: &f.cfg,
		growth: func(_ string, o GrowthOptions) (Growth, error) {
			if o.WindowDays == 7 {
				return f.growth, nil
			}
			return f.monthGrowth(), nil
		},
		release: func(string, []string, time.Time) (sourceobs.ReleaseObservationsReport, error) {
			return sourceobs.ReleaseObservationsReport{}, nil
		},
	}
}

func (f pageFixture) monthGrowth() Growth {
	month := 40.0
	out := Growth{}
	for _, app := range f.growth.Apps {
		kpis := map[string]GrowthKpi{}
		if _, ok := app.Kpis["iap_units"]; ok {
			kpis["iap_units"] = GrowthKpi{Value: &month, HasData: true, LatestDate: "2026-12-01", WindowStart: "2026-11-04", WindowEnd: "2026-12-01"}
		}
		app.Kpis = kpis
		out.Apps = append(out.Apps, app)
	}
	return out
}

func (f pageFixture) page(t *testing.T, query string) ProductPage {
	t.Helper()
	page, err := BuildProductPage(f.home, f.store, query, f.options())
	if err != nil {
		t.Fatal(err)
	}
	return page
}

func renderPage(p ProductPage) string {
	var b bytes.Buffer
	RenderProductPage(&b, p)
	return b.String()
}

func TestProductPageGathersEveryFieldFromItsSource(t *testing.T) {
	f := newPageFixture(t)
	p := f.page(t, "harbor")
	if p.Status != "ok" || p.ProductID != "product:harbor" {
		t.Fatalf("status/product = %s/%s", p.Status, p.ProductID)
	}
	if p.Stage.Value != "live" || p.Stage.Date == "" || !strings.Contains(p.Stage.Source, "essence.stage") {
		t.Errorf("stage = %+v, want live from the ledger with a date", p.Stage)
	}
	if p.NextStep.Value != "Test the paywall copy" {
		t.Errorf("next step = %q, want the running row's next step", p.NextStep.Value)
	}
	var work []string
	for _, w := range p.OpenWork {
		work = append(work, w.Value)
	}
	joined := strings.Join(work, "\n")
	for _, want := range []string{"HB-2", "HB-1", "HB-DUE"} {
		if !strings.Contains(joined, want) {
			t.Errorf("open work misses %s:\n%s", want, joined)
		}
	}
	for _, unwanted := range []string{"HB-0", "HB-OLD", "KS-1", "XX-1"} {
		if strings.Contains(joined, unwanted) {
			t.Errorf("open work has %s, which is closed or not this product:\n%s", unwanted, joined)
		}
	}
	if len(p.Tries) != 1 || !strings.Contains(p.Tries[0].Value, "read 2026-12-04") {
		t.Errorf("tries = %+v, want only the open try with its read date", p.Tries)
	}
	if len(p.Shipped) != 1 || p.Shipped[0].Date != "2026-11-25" {
		t.Errorf("shipped = %+v", p.Shipped)
	}
	if len(p.Numbers) != 2 {
		t.Fatalf("numbers = %+v", p.Numbers)
	}
	if p.Numbers[0].Table.Value != "11" || p.Numbers[0].Table.Date != "2026-12-01" {
		t.Errorf("main table = %+v", p.Numbers[0].Table)
	}
	if !strings.HasPrefix(p.Numbers[0].Latest.Value, "9 (2026-11-25..2026-12-01)") {
		t.Errorf("main latest = %+v", p.Numbers[0].Latest)
	}
	if !strings.HasPrefix(p.Numbers[1].Latest.Value, "4.4 from 31") {
		t.Errorf("guard latest = %+v", p.Numbers[1].Latest)
	}
	var learned []string
	for _, l := range p.Learned {
		learned = append(learned, l.Value+" | "+l.Source)
	}
	all := strings.Join(learned, "\n")
	for _, want := range []string{"43 Pro sales", "customers page: Harbor customers", "Anglers read the chart"} {
		if !strings.Contains(all, want) {
			t.Errorf("learned misses %q:\n%s", want, all)
		}
	}
	if strings.Contains(all, "not this product") {
		t.Errorf("learned has another topic's note:\n%s", all)
	}
}

func TestProductPageEveryValueHasASourceOrSaysNoneYet(t *testing.T) {
	f := newPageFixture(t)
	for _, query := range []string{"harbor", "kestrel"} {
		p := f.page(t, query)
		fields := []PageField{p.Owner, p.Stage, p.NextStep, p.Release}
		for _, n := range p.Numbers {
			fields = append(fields, n.Table, n.Latest)
		}
		fields = append(fields, p.OpenWork...)
		fields = append(fields, p.Tries...)
		fields = append(fields, p.Shipped...)
		fields = append(fields, p.Learned...)
		for _, fl := range fields {
			if strings.HasPrefix(fl.Value, PageNoneYet) {
				continue
			}
			if fl.Value == "" || fl.Source == "" || (fl.Date == "" && fl != p.Owner) {
				t.Errorf("%s: field without value, source or date: %+v", query, fl)
			}
		}
	}
	p := f.page(t, "kestrel")
	if p.Stage.Value != "release_candidate" || p.Stage.Date != "2026-11-30" {
		t.Errorf("kestrel stage = %+v, want the contract status and captured date", p.Stage)
	}
	if len(p.Numbers) != 2 || p.Numbers[0].Table.Value != PageNoneYet || p.Numbers[0].Latest.Value != PageNoneYet {
		t.Errorf("kestrel numbers = %+v, want none yet for a shared row with no read", p.Numbers)
	}
	if len(p.Shipped) != 0 || len(p.Learned) != 0 {
		t.Errorf("kestrel shipped/learned = %+v / %+v, want empty", p.Shipped, p.Learned)
	}
	text := renderPage(p)
	if !strings.Contains(text, "Last shipped changes:\n  "+PageNoneYet) {
		t.Errorf("empty list must print none yet:\n%s", text)
	}
}

func TestProductPageAnyNameOpensTheSamePage(t *testing.T) {
	f := newPageFixture(t)
	a, b := f.page(t, "Owlclock"), f.page(t, "Kestrel")
	if a.ProductID != "product:kestrel" || a.ProductID != b.ProductID {
		t.Fatalf("alias page = %s, name page = %s", a.ProductID, b.ProductID)
	}
	a.Query, b.Query = "", ""
	if renderPage(a) != renderPage(b) {
		t.Errorf("alias and name pages differ:\n%s\n---\n%s", renderPage(a), renderPage(b))
	}
	harbor := f.page(t, "Harbor Tides")
	if harbor.ProductID != "product:harbor" {
		t.Errorf("Harbor Tides = %s", harbor.ProductID)
	}
}

func TestProductPageMissingConfigNamesTheGap(t *testing.T) {
	f := newPageFixture(t)
	opts := f.options()
	opts.Config = nil
	p, err := BuildProductPage(f.home, f.store, "harbor", opts)
	if err != nil {
		t.Fatal(err)
	}
	if len(p.OpenWork) != 0 || len(p.Tries) != 0 || len(p.Numbers) != 0 {
		t.Errorf("without config: work=%v tries=%v numbers=%v", p.OpenWork, p.Tries, p.Numbers)
	}
	if p.Owner.Value != "chief of staff" {
		t.Errorf("owner = %+v", p.Owner)
	}
	if len(p.NotRead) == 0 || !strings.Contains(p.NotRead[0], "product-page.json") {
		t.Errorf("not read = %v, want the missing config named", p.NotRead)
	}
}

func TestProductPageNamesSkippedReleaseFiles(t *testing.T) {
	f := newPageFixture(t)
	opts := f.options()
	opts.release = func(string, []string, time.Time) (sourceobs.ReleaseObservationsReport, error) {
		return sourceobs.ReleaseObservationsReport{Skipped: []string{"stray-2026-07-01.json corrupt: blank_id"}}, nil
	}
	p, err := BuildProductPage(f.home, f.store, "harbor", opts)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(p.Release.Value, PageNoneYet) {
		t.Errorf("release = %+v", p.Release)
	}
	text := renderPage(p)
	if !strings.Contains(text, "release read skipped stray-2026-07-01.json: empty id") {
		t.Errorf("page must name the skipped file and why:\n%s", text)
	}
}

func TestProductPageStaysShortAndJSONIsThePage(t *testing.T) {
	f := newPageFixture(t)
	for _, query := range []string{"harbor", "kestrel"} {
		if n := strings.Count(renderPage(f.page(t, query)), "\n"); n > 60 {
			t.Errorf("%s page is %d lines, want at most 60", query, n)
		}
	}
	var page ProductPage
	blob, err := json.Marshal(f.page(t, "harbor"))
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(blob, &page); err != nil || page.SchemaVersion != ProductPageSchemaVersion || page.Stage.Value != "live" {
		t.Errorf("json round trip = %+v, %v", page.Stage, err)
	}
	var out, errOut bytes.Buffer
	if code := RunPageCLI([]string{"no-such-product"}, f.home, f.store, &out, &errOut); code != 1 {
		t.Errorf("unknown product exit = %d, want 1", code)
	}
	if code := RunPageCLI(nil, f.home, f.store, &out, &errOut); code != 2 {
		t.Errorf("no product exit = %d, want 2", code)
	}
}

func TestProductPageMainNumberReadsOnlyItsOwnWindowAndKind(t *testing.T) {
	f := newPageFixture(t)
	opts := f.options()
	opts.growth = func(_ string, o GrowthOptions) (Growth, error) {
		if o.WindowDays == 7 {
			return Growth{}, errors.New("seven-day read failed")
		}
		return f.monthGrowth(), nil
	}
	p, err := BuildProductPage(f.home, f.store, "harbor", opts)
	if err != nil {
		t.Fatal(err)
	}
	if p.Numbers[0].Latest.Value != PageNoneYet {
		t.Errorf("a failed 7-day read showed another window's value: %+v", p.Numbers[0].Latest)
	}

	order, err := os.ReadFile(f.cfg.MainNumbers)
	if err != nil {
		t.Fatal(err)
	}
	downloads := strings.Replace(string(order), "| Harbor | Pro sales in 7 days |", "| Harbor | Downloads in 7 days |", 1)
	writePageFile(t, f.cfg.MainNumbers, downloads)
	p = f.page(t, "harbor")
	if p.Numbers[0].What != "Downloads in 7 days" || p.Numbers[0].Latest.Value != PageNoneYet {
		t.Errorf("a downloads number showed the purchase count: %+v", p.Numbers[0])
	}
}

func TestProductPageReleaseReadsEveryMemberOfTheGroup(t *testing.T) {
	store := whereStore(t,
		registryBundle("product:wren-log", "Wren Log"),
		deployedBundle("product:wrenlog", "Wren Log", "place:build-host", "make deploy"),
	)
	opts := PageOptions{
		Now:    time.Date(2026, 12, 3, 12, 0, 0, 0, time.UTC),
		Config: &PageConfig{},
		growth: func(string, GrowthOptions) (Growth, error) { return Growth{}, nil },
		release: func(_ string, ids []string, _ time.Time) (sourceobs.ReleaseObservationsReport, error) {
			if !strings.Contains(strings.Join(ids, ","), "product:wrenlog") {
				return sourceobs.ReleaseObservationsReport{}, nil
			}
			return sourceobs.ReleaseObservationsReport{Records: []sourceobs.ReleaseObservationRecord{{
				Observation: sourceobs.ReleaseObservation{ProductID: "product:wrenlog", Channel: "store", Platform: "ios", ObservedVersion: "1.0", ObservedBuild: "1", ObservedState: "live", ObservedAt: "2026-12-02T08:00:00Z", SourceRevision: "r1", EvidenceRef: "https://evidence.invalid/1"},
			}}}, nil
		},
	}
	p, err := BuildProductPage(t.TempDir(), store, "Wren Log", opts)
	if err != nil {
		t.Fatal(err)
	}
	if p.ProductID != "product:wren-log" {
		t.Fatalf("page product = %q, want product:wren-log so the observation sits under the other member", p.ProductID)
	}
	if strings.HasPrefix(p.Release.Value, PageNoneYet) || p.Release.Date != "2026-12-02" {
		t.Errorf("release observed under another member was missed: %+v", p.Release)
	}
}
