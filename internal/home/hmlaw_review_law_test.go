package home_test

import (
	"math/rand/v2"
	"os"
	"strconv"
	"strings"
	"testing"

	"compound/internal/home"
	"compound/internal/reviewartifact"
)

func TestLaw_ArchiveReview_UsesTheReviewOwnersExactTerminalVocabulary(t *testing.T) {
	const seed = 6239
	trials := 180
	if raw := os.Getenv("COMPOUND_LAW_N"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			t.Fatalf("invalid COMPOUND_LAW_N %q", raw)
		}
		trials = max(trials, n)
	}
	rng := rand.New(rand.NewPCG(seed, 27))
	terms := append(reviewartifact.TerminalStatuses(), "", " ", "pending", "superseded", "review_required")
	var candidates []string
	for _, term := range terms {
		candidates = append(candidates, term, " \t"+term+"\n", strings.ToUpper(term), term+"/", term+" "+term, "pre-"+term)
	}
	for range trials {
		word := terms[rng.IntN(len(terms))]
		cut := rng.IntN(len(word) + 1)
		candidates = append(candidates, word[:cut]+terms[rng.IntN(len(terms))]+word[cut:])
	}
	for i, candidate := range candidates {
		want := reviewartifact.TerminalStatus(candidate)
		if got := home.TerminalReviewStatus(candidate); got != want {
			t.Fatalf("seed=%d trial=%d archive classifies %q as %t, review owner says %t", seed, i, candidate, got, want)
		}
	}
}
