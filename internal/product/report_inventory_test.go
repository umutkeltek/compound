package product

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
	"time"

	"compound/internal/candidates"
	"compound/internal/mem"
	"compound/internal/sourceobs"
)

func TestLoopInventoryIsSharedUntilNextRequest(t *testing.T) {
	home := seedLoopModelHome(t)
	const productID = "product:loop-demo"
	opts := LoopOptions{Now: loopTestNow, ProductID: productID}
	before, err := BuildLoopModel(home, opts)
	if err != nil {
		t.Fatal(err)
	}
	during, err := buildLoopModel(home, opts, func(home string, ids []string, now time.Time) (sourceobs.ReleaseObservationsReport, error) {
		if err := appendUniqueSignal(home, Signal{ID: "sig_arrival", ProductID: productID, MetricName: "arrival", ObservedAt: now.Format(time.RFC3339)}); err != nil {
			t.Fatal(err)
		}
		if err := writeHypothesisCandidate(home, HypothesisCandidate{ID: "hyp_arrival", ProductID: productID, Result: "unknown"}); err != nil {
			t.Fatal(err)
		}
		return sourceobs.LoadReleaseObservationsReport(home, ids, now)
	})
	if err != nil {
		t.Fatal(err)
	}
	if !reflect.DeepEqual(before, during) {
		t.Fatal("arrivals changed an in-flight product report")
	}
	after, err := BuildLoopModel(home, opts)
	if err != nil {
		t.Fatal(err)
	}
	loop := findProductLoop(after.Products, productID)
	if len(loop.SignalsByMetric["arrival"]) != 1 || loop.SignalsByMetric["arrival"][0].SignalID != "sig_arrival" {
		t.Fatal("next request missed the new signal")
	}
	for _, h := range loop.OpenHypotheses {
		if h.ID == "hyp_arrival" {
			return
		}
	}
	t.Fatal("next request missed the new hypothesis")
}

func TestReportInventoryKeepsAliasCountsFromItsOwnHome(t *testing.T) {
	const first = "product:tide-log"
	const second = "product:tide_log"
	products := []Bundle{registryBundle(first, "Tide Log"), registryBundle(second, "Tide Log")}
	store := whereStore(t, products...)
	home := store.HomePath()
	if err := appendUniqueSignal(home, Signal{ID: "sig_second", ProductID: second, MetricName: "visits"}); err != nil {
		t.Fatal(err)
	}
	if err := writeHypothesisCandidate(home, HypothesisCandidate{ID: "hyp_tide", ProductID: first, Verdict: "park", Result: "unknown", NextAction: "review"}); err != nil {
		t.Fatal(err)
	}
	alias := filepath.Join(t.TempDir(), "same-home")
	if err := os.Symlink(home, alias); err != nil {
		t.Fatal(err)
	}
	inventory, err := loadReportInventory(alias)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{signalsLog(home), filepath.Join(home, candidates.InboxDir(candidates.ProductHypothesis))} {
		if err := os.Rename(path, path+".previous"); err != nil {
			t.Fatal(err)
		}
	}
	otherStore := whereStore(t, products...)
	for _, tc := range []struct {
		store *mem.Store
		want  string
	}{{store, second}, {otherStore, first}} {
		report, err := inventory.authority(tc.store)
		if err != nil {
			t.Fatal(err)
		}
		if len(report.Products) != 1 || report.Products[0].ProductID != tc.want || report.SignalCount != 1 || report.HypothesisCount != 1 {
			t.Fatalf("want one row for %s with its signal and hypothesis, got %+v", tc.want, report.Products)
		}
		rows, err := inventory.resultsDue(tc.store, loopTestNow)
		if err != nil {
			t.Fatal(err)
		}
		if len(rows) != 1 || rows[0].ProductID != tc.want || rows[0].HypothesisID != "hyp_tide" {
			t.Fatalf("unexpected due results for %s: %+v", tc.want, rows)
		}
	}
}
