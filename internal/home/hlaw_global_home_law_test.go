package home

import (
	"math/rand/v2"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

func TestLaw_GlobalHome_NamesOneHomeOrRefuses(t *testing.T) {
	const envKey = "COMPOUND_HOME"
	seed := uint64(27183)
	if raw := os.Getenv("COMPOUND_LAW_SEED"); raw != "" {
		var err error
		seed, err = strconv.ParseUint(raw, 10, 64)
		if err != nil {
			t.Fatalf("COMPOUND_LAW_SEED=%q: %v", raw, err)
		}
	}
	n := 128
	if raw := os.Getenv("COMPOUND_LAW_N"); raw != "" {
		var err error
		n, err = strconv.Atoi(raw)
		if err != nil || n < 1 {
			t.Fatalf("COMPOUND_LAW_N=%q must be a positive integer", raw)
		}
	}
	rng := rand.New(rand.NewPCG(seed, ^seed))
	t.Setenv(envKey, "")
	absolute := "/home/example/alternate"
	check := func(args []string) {
		t.Helper()
		for _, initial := range []struct {
			value string
			set   bool
		}{{}, {set: true}, {" ./previous home\t", true}} {
			var setupErr error
			if initial.set {
				setupErr = os.Setenv(envKey, initial.value)
			} else {
				setupErr = os.Unsetenv(envKey)
			}
			if setupErr != nil {
				t.Fatal(setupErr)
			}
			wantArgs, wantHome, refusal := hlawExpectedGlobalHome(t, args)
			gotArgs, err := PrepareGlobalCLIArgs(slices.Clone(args))
			gotHome, gotSet := os.LookupEnv(envKey)
			fail := func(format string, values ...any) {
				t.Helper()
				t.Fatalf("COMPOUND_LAW_SEED=%d args=%q initial=%q set=%t: "+format, append([]any{seed, args, initial.value, initial.set}, values...)...)
			}
			wantSet := true
			if refusal != "" || wantHome == "" {
				wantHome, wantSet = initial.value, initial.set
			}
			if gotHome != wantHome || gotSet != wantSet {
				fail("COMPOUND_HOME=(%q, %t), want (%q, %t)", gotHome, gotSet, wantHome, wantSet)
			}
			if refusal != "" {
				if err == nil || gotArgs != nil {
					fail("returned (%q, %v), want nil args and %s refusal", gotArgs, err, refusal)
				} else if refusal == "conflict" && (!strings.Contains(err.Error(), "--home") || !strings.Contains(err.Error(), "once")) {
					fail("conflict error %q must name --home and say to pass it once", err)
				}
			} else if err != nil || !slices.Equal(gotArgs, wantArgs) {
				fail("returned (%q, %v), want (%q, nil)", gotArgs, err, wantArgs)
			}
		}
	}
	for _, args := range [][]string{
		{"--home", "y", "--home", absolute},
		{"--home", "y", "--home", ""},
		{"--home", "y", "--home", " \t\n"},
		{"--home", "y", "--home"},
		{"--home", "x/../y", "--home", "y"},
		{"--home", "y", "--home", "y"},
		{"--home=elsewhere", "-home", "--", "word\t"},
	} {
		check(args)
	}
	values := []string{"y", "x/../y", absolute, "", " \t\n"}
	other := []string{"--home=elsewhere", "-home", "--", "work", "--json", "word\t"}
	for range n {
		var groups [][]string
		for range rng.IntN(7) {
			groups = append(groups, []string{other[rng.IntN(len(other))]})
		}
		count := rng.IntN(4)
		trailing := count > 0 && rng.IntN(4) == 0
		if trailing {
			count--
		}
		for range count {
			groups = append(groups, []string{"--home", values[rng.IntN(len(values))]})
		}
		rng.Shuffle(len(groups), func(i, j int) { groups[i], groups[j] = groups[j], groups[i] })
		var args []string
		for _, group := range groups {
			args = append(args, group...)
		}
		if trailing {
			args = append(args, "--home")
		}
		check(args)
	}
}

func hlawExpectedGlobalHome(t *testing.T, args []string) ([]string, string, string) {
	t.Helper()
	var remaining []string
	homes := make(map[string]struct{})
	for len(args) > 0 {
		arg := args[0]
		args = args[1:]
		if arg != "--home" {
			remaining = append(remaining, arg)
			continue
		}
		if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
			return nil, "", "missing or blank value"
		}
		absolute, err := filepath.Abs(args[0])
		if err != nil {
			t.Fatal(err)
		}
		homes[absolute] = struct{}{}
		args = args[1:]
	}
	if len(homes) > 1 {
		return nil, "", "conflict"
	}
	for path := range homes {
		return remaining, path, ""
	}
	return remaining, "", ""
}
