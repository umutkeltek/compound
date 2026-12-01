package home

import (
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"testing"
)

const hmlawSeed = 70631

func hmlawTrials(t *testing.T, defaults int) (*rand.Rand, int) {
	t.Helper()
	trials := defaults
	if raw := os.Getenv("COMPOUND_LAW_N"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil || parsed < 1 {
			t.Fatalf("invalid COMPOUND_LAW_N %q", raw)
		}
		trials = max(defaults, parsed)
	}
	t.Logf("seed=%d", hmlawSeed)
	return rand.New(rand.NewPCG(hmlawSeed, 61)), trials
}

func hmlawFail(t *testing.T, trial int, message string, args ...any) {
	t.Helper()
	t.Fatalf("seed=%d trial=%d: %s", hmlawSeed, trial, fmt.Sprintf(message, args...))
}

func hmlawTemp(t *testing.T) string {
	t.Helper()
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	return root
}

func hmlawOK(t *testing.T, err error) {
	t.Helper()
	if err != nil {
		t.Fatal(err)
	}
}
