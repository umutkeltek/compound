package product

import (
	"reflect"
	"testing"
	"time"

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
