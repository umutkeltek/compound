package contract

import (
	"fmt"
	"slices"
	"strings"
	"testing"

	"compound/internal/mem"
)

func TestLaw_AddressedRecall_RejectsOnlyUnscopedOperationalStatus(t *testing.T) {
	c := ctlawStart(t)
	fields := []struct {
		name string
		set  func(*mem.Claim, string)
	}{
		{"entity", func(claim *mem.Claim, text string) { claim.Entity = text }},
		{"predicate", func(claim *mem.Claim, text string) { claim.Predicate = text }},
		{"object", func(claim *mem.Claim, text string) { claim.Object = text }},
		{"qualifier key", func(claim *mem.Claim, text string) { claim.Qualifiers = map[string]string{text: "fixture"} }},
		{"qualifier value", func(claim *mem.Claim, text string) { claim.Qualifiers = map[string]string{"scope": text} }},
		{"evidence", func(claim *mem.Claim, text string) { claim.EvidenceRefs = []string{text} }},
	}
	for trial := 0; trial < c.cases(48); trial++ {
		address := fmt.Sprintf("work_product_%x", c.rng.Uint32())
		another := fmt.Sprintf("work_system_%x", c.rng.Uint32())
		task := "Read [" + strings.ToUpper(address) + "], " + another + " and (" + address + ")."
		if got := memoryWorkAddresses(task); !slices.Equal(got, []string{address, another}) {
			c.fail("trial %d: addresses %v, want [%s %s]", trial, got, address, another)
		}
		tokens := memoryTaskTokens(task)
		if !tokens[address] || !tokens[another] || tokens["work"] || tokens["product"] || tokens["system"] {
			c.fail("trial %d: opaque work addresses split into task scope: %v", trial, tokens)
		}
		selected := []struct {
			text  string
			exact bool
		}{
			{strings.ToUpper(address), true},
			{"compound://work/" + another + "#detail", true},
			{"[" + address + "].", true},
			{"other-" + address, false},
			{address + "-other", false},
			{"x" + address, false},
			{address + "_", false},
			{address + "0", false},
			{"work_unrelated", false},
			{" \t ", false},
		}
		for _, field := range fields {
			for _, value := range selected {
				claim := mem.Claim{Entity: "unrelated", ClaimType: "status", Visibility: " Operational "}
				field.set(&claim, value.text)
				for _, scope := range []string{"none", "entity", "topic", "semantic", "ordinary", "architecture", "contextual", "override-to-status"} {
					candidate := claim
					var entities map[string]bool
					taskTokens := tokens
					var score float64
					var explicit bool
					want := !value.exact
					switch scope {
					case "entity":
						entities = map[string]bool{memoryKey(claim.Entity): true}
						want = false
					case "topic":
						explicit, want = true, false
					case "semantic":
						score, want = 0.001, false
					case "ordinary":
						taskTokens, want = memoryTaskTokens("Read the product status"), false
					case "architecture":
						candidate.CanonClass, want = "architecture", false
					case "contextual":
						candidate.Visibility, want = "contextual", false
					case "override-to-status":
						candidate.ClaimType, candidate.CanonClass = "architecture", "status"
					}
					if got := addressedWorkStatusExclusionReason(candidate, entities, taskTokens, score, explicit); (got != "") != want {
						c.fail("trial %d: %s=%q with %s returned %q; want exclusion=%t", trial, field.name, value.text, scope, got, want)
					}
				}
			}
		}
	}
}
