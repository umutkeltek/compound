package work

import (
	"encoding/json"
	"reflect"
	"testing"
)

func lawJSONRoundTrip[T any](c *lawCase, value T) T {
	data, err := json.Marshal(value)
	if err != nil {
		c.fatalf("marshal %T: %v", value, err)
	}
	var out T
	if err := json.Unmarshal(data, &out); err != nil {
		c.fatalf("unmarshal %T: %v", value, err)
	}
	return out
}

func TestLaw_SealedPresubmitPlan_EqualAfterJSONRoundTripAndUnequalAfterAnyEdit(t *testing.T) {
	c := lawStart(t)
	for i := 0; i < c.iterations(1500); i++ {
		var plan ProofCheckPresubmit
		c.fill(reflect.ValueOf(&plan).Elem(), 0)
		sealed := lawJSONRoundTrip(c, plan)
		if !sameSealedPresubmitPlan(&plan, &sealed) || !sameSealedPresubmitPlan(&sealed, &plan) {
			c.fatalf("plan and its sealed JSON copy compared unequal:\nplan=%#v\nsealed=%#v", plan, sealed)
		}
		edited := lawJSONRoundTrip(c, plan)
		var leaves []lawLeaf
		lawLeaves(reflect.ValueOf(&edited).Elem(), "plan", &leaves)
		if len(leaves) == 0 {
			continue
		}
		leaf := leaves[c.rng.IntN(len(leaves))]
		c.mutateLeaf(leaf)
		if sameSealedPresubmitPlan(&edited, &sealed) {
			c.fatalf("edit at %s was not seen by the sealed comparison:\nsealed=%#v\nedited=%#v", leaf.path, sealed, edited)
		}
	}
}
