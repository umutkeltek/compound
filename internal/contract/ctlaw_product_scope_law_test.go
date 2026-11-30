package contract

import (
	"fmt"
	"strings"
	"testing"

	"compound/internal/mem"
)

func TestLaw_ProductRecall_RequiresOneMatchingStructuralOwner(t *testing.T) {
	c := ctlawStart(t)
	for trial := 0; trial < c.cases(48); trial++ {
		stem := fmt.Sprintf("fixture%d", c.rng.IntN(1000))
		own := "product:" + stem + "_north"
		sibling := "product:" + stem + "_south"
		collision := "product:" + stem + "-north"
		owners := []mem.Claim{{Entity: own}, {Entity: sibling}, {Entity: own}, {Entity: "product:" + stem + ":noise"}}
		if trial%2 == 1 {
			owners = append(owners, mem.Claim{Entity: collision})
		}
		c.rng.Shuffle(len(owners), func(i, j int) { owners[i], owners[j] = owners[j], owners[i] })
		fence := productRecallFence{Required: true, Entity: own, products: currentProductIdentityIndex(owners)}
		if trial%3 == 1 {
			fence.Entity = ""
		}
		if trial%3 == 2 {
			fence.Required = false
		}
		fields := []struct {
			name string
			put  func(*mem.Claim, string)
		}{
			{"topics", func(claim *mem.Claim, text string) { claim.TopicRefs = []string{text} }},
			{"product qualifier", func(claim *mem.Claim, text string) { claim.Qualifiers["Product-ID"] = text }},
			{"domain qualifier", func(claim *mem.Claim, text string) { claim.Qualifiers["domain"] = text }},
			{"product predicate", func(claim *mem.Claim, text string) { claim.Predicate, claim.Object = "product_ref", text }},
		}
		separator := []string{",", " ; ", "|"}[trial%3]
		values := []struct {
			text      string
			ownership string
		}{
			{own, "own"},
			{"  " + strings.ToUpper(own) + "\t", "own"},
			{stem + " north", "own"},
			{own + separator + own, "own"},
			{sibling, "foreign"},
			{own + separator + sibling, "foreign"},
			{sibling + separator + own, "foreign"},
			{own + separator + "PRODUCT:unknown", "unknown"},
			{"PRODUCT:unknown" + separator + own, "unknown"},
			{"architecture" + separator + "PRODUCT:unknown", "unknown"},
			{"architecture" + separator + "  Product:Unknown ", "unknown"},
			{"architecture" + separator + sibling, "foreign"},
			{"product:" + stem + "/north", "unknown"},
			{"product:" + stem + ":north", "unknown"},
			{"product:" + stem + ".north", "unknown"},
			{"product:" + stem + "north", "unknown"},
		}
		for _, field := range fields {
			for _, value := range values {
				claim := mem.Claim{
					Entity: "global-rule", Predicate: "mentions", Object: "Compare " + sibling,
					Qualifiers: map[string]string{},
				}
				want := !fence.Required || value.ownership == "own" && fence.Entity == own && trial%2 == 0
				field.put(&claim, value.text)
				if got := productRecallFenceAllowsClaim(fence, claim); got != want {
					c.fail("trial %d: %s %q allowed=%t, want %t (required=%t, owner=%q, alias collision=%t)", trial, field.name, value.text, got, want, fence.Required, fence.Entity, trial%2 == 1)
				}
			}
		}
		ownClaim := mem.Claim{Entity: own, Object: "Compare " + sibling}
		globalClaim := mem.Claim{Entity: "global-rule", Object: "Compare " + sibling}
		conflictingClaim := mem.Claim{Entity: own, TopicRefs: []string{sibling}}
		aliasPrefix := []string{"workspace:", "repo:", "WORKSPACE:", "Repo:"}[trial%4]
		aliasedSibling := mem.Claim{Entity: aliasPrefix + "fixture:" + stem + "-south"}
		upperOwnClaim := mem.Claim{Entity: "  " + strings.ToUpper(own) + " "}
		strictEmpty := mem.Claim{Entity: own, Qualifiers: map[string]string{"scope_product": " \t "}}
		for _, example := range []struct {
			claim mem.Claim
			want  bool
		}{
			{ownClaim, !fence.Required || fence.Entity == own},
			{upperOwnClaim, !fence.Required || fence.Entity == own},
			{globalClaim, true},
			{conflictingClaim, !fence.Required},
			{aliasedSibling, !fence.Required},
			{strictEmpty, !fence.Required},
		} {
			if got := productRecallFenceAllowsClaim(fence, example.claim); got != example.want {
				c.fail("trial %d: claim %+v allowed=%t, want %t", trial, example.claim, got, example.want)
			}
		}
	}
}
