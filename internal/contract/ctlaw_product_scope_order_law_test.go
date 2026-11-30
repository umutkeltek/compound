package contract

import (
	"fmt"
	"strings"
	"testing"

	"compound/internal/mem"
)

func ctlawPermutations(tokens []string) [][]string {
	if len(tokens) <= 1 {
		return [][]string{append([]string(nil), tokens...)}
	}
	var out [][]string
	for i := range tokens {
		rest := append(append([]string(nil), tokens[:i]...), tokens[i+1:]...)
		for _, tail := range ctlawPermutations(rest) {
			out = append(out, append([]string{tokens[i]}, tail...))
		}
	}
	return out
}

func TestLaw_ProductRecall_ScopeQualifierOrderDoesNotChangeOwnership(t *testing.T) {
	c := ctlawStart(t)
	fields := []struct {
		name string
		put  func(*mem.Claim, []string, string)
	}{
		{"scope", func(claim *mem.Claim, tokens []string, sep string) {
			claim.Qualifiers["scope"] = strings.Join(tokens, sep)
		}},
		{"domain", func(claim *mem.Claim, tokens []string, sep string) {
			claim.Qualifiers["domain"] = strings.Join(tokens, sep)
		}},
		{"topic", func(claim *mem.Claim, tokens []string, sep string) {
			claim.Qualifiers["topic"] = strings.Join(tokens, sep)
		}},
		{"topic ref", func(claim *mem.Claim, tokens []string, sep string) {
			claim.TopicRefs = []string{strings.Join(tokens, sep)}
		}},
		{"topic refs", func(claim *mem.Claim, tokens []string, _ string) { claim.TopicRefs = tokens }},
	}
	var mismatches []string
	for trial := 0; trial < c.cases(24); trial++ {
		product, other := "product:a", "product:b"
		if trial != 0 {
			n := c.rng.IntN(1000)
			product, other = fmt.Sprintf("product:fixture-%d", n), fmt.Sprintf("product:fixture-%d-other", n)
		}
		fence := productRecallFence{
			Required: true,
			Entity:   product,
			products: currentProductIdentityIndex([]mem.Claim{{Entity: product}, {Entity: other}}),
		}
		sets := []struct {
			tokens []string
			want   bool
		}{
			{[]string{product}, true},
			{[]string{"architecture"}, true},
			{[]string{product, "architecture"}, true},
			{[]string{product, "architecture", "retention"}, true},
			{[]string{product, "product:missing"}, false},
			{[]string{"architecture", " PRODUCT:missing "}, false},
			{[]string{product, other}, false},
			{[]string{"architecture", product, other}, false},
		}
		separator := []string{",", ";", "|", " ; "}[trial%4]
		for _, field := range fields {
			for _, set := range sets {
				for _, order := range ctlawPermutations(set.tokens) {
					claim := mem.Claim{Entity: "rule", Qualifiers: map[string]string{}}
					field.put(&claim, order, separator)
					if got := productRecallFenceAllowsClaim(fence, claim); got != set.want {
						mismatches = append(mismatches, fmt.Sprintf("trial %d: %s %q allowed=%t, want %t", trial, field.name, strings.Join(order, separator), got, set.want))
					}
				}
			}
		}
	}
	if len(mismatches) > 0 {
		c.fail("%d mismatches, first %d:\n%s", len(mismatches), min(len(mismatches), 6), strings.Join(mismatches[:min(len(mismatches), 6)], "\n"))
	}
}
