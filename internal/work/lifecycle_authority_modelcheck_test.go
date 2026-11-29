package work

import "testing"

func TestLaw_WorkLifecycle_ClaimedOwnerHoldsLease(t *testing.T) {
	r := mcLifecycle(t)
	mcRequire(t, r, mcLawOwnerHolder)
}

func TestLaw_WorkLifecycle_NoReachableWedge(t *testing.T) {
	w, st, found := mcShortestWedge(mcLawBound(6, 8))
	if !found {
		return
	}
	t.Errorf("depth %d: %s reaches %s, where the model refuses every advance and close by every actor, with or without --steal", len(w.Path), w.Path.String(w.Initial), st)
}
