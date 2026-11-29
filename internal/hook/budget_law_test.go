package hook

import (
	"strconv"
	"strings"
	"testing"
	"time"
)

func hlawGenerateBudgetRaw(c *hlawCase) string {
	units := []string{"ns", "us", "µs", "ms", "s", "m", "h"}
	fixed := []string{"", " ", "\t\n", "0", "0s", "-1s", "5s", "6s", "7s", "45s", "46s", "1m", "1h30m", "999999999999999999999999h", "abc", "1.5h", "10", " 7s ", "+3s", "0.5s", ".5s", "4.5e10ns", "1h0m0s", " " + c.token(1, 4), c.token(1, 4), "9" + units[c.rng.IntN(len(units))] + " "}
	if c.coin() {
		return fixed[c.rng.IntN(len(fixed))]
	}
	return strconv.Itoa(c.rng.IntN(120)) + units[c.rng.IntN(len(units))]
}

func hlawGenerateHarnessBudget(c *hlawCase) time.Duration {
	fixed := []time.Duration{0, -1, time.Nanosecond, 6 * time.Second, 8 * time.Second, 10 * time.Second, 30 * time.Second, 44 * time.Second, DefaultBudget, 46 * time.Second, time.Hour}
	if c.coin() {
		return fixed[c.rng.IntN(len(fixed))]
	}
	return time.Duration(c.rng.Int64N(int64(2*time.Hour)) - int64(time.Minute))
}

func hlawBudgetCeiling(harness time.Duration) time.Duration {
	if harness > 0 && harness < DefaultBudget {
		return harness
	}
	return DefaultBudget
}

func TestLaw_BudgetOverride_NeverExtendsTheSafetyCeiling(t *testing.T) {
	c := hlawStart(t)
	for i := 0; i < c.iterations(20000); i++ {
		raw := hlawGenerateBudgetRaw(c)
		harness := hlawGenerateHarnessBudget(c)
		got := ResolveBudget(raw, harness)
		ceiling := hlawBudgetCeiling(harness)
		if got.Budget <= 0 || got.Budget > ceiling {
			c.fatalf("override %q with harness deadline %s resolved to budget %s, outside (0, %s]", raw, harness, got.Budget, ceiling)
		}
		text := strings.TrimSpace(raw)
		requested, parseErr := time.ParseDuration(text)
		switch {
		case text == "":
			if got.State != BudgetEnvAbsent || got.Budget != ceiling || got.Requested != 0 || got.Clamped {
				c.fatalf("absent override with harness deadline %s resolved to %+v", harness, got)
			}
		case parseErr != nil || requested <= 0:
			if got.State != BudgetEnvInvalid || got.Budget != ceiling || got.Requested != 0 || got.Clamped {
				c.fatalf("invalid override %q with harness deadline %s resolved to %+v", raw, harness, got)
			}
		default:
			if got.State != BudgetEnvValid || got.Requested != requested || got.Clamped != (requested > ceiling) || got.Budget != min(requested, ceiling) {
				c.fatalf("override %q with harness deadline %s resolved to %+v; the ceiling is %s", raw, harness, got, ceiling)
			}
		}
		untimed := ResolveBudget(raw, 0)
		if untimed.Budget < got.Budget {
			c.fatalf("override %q: harness deadline %s raised the budget to %s above the undated %s", raw, harness, got.Budget, untimed.Budget)
		}
		if harness <= 0 && untimed != got {
			c.fatalf("override %q: harness deadline %s resolved to %+v, not the undated %+v", raw, harness, got, untimed)
		}
		if harness > 0 {
			if tighter := ResolveBudget(raw, harness/2); harness/2 > 0 && tighter.Budget > got.Budget {
				c.fatalf("override %q: halving the harness deadline to %s allowed a longer budget %s than %s", raw, harness/2, tighter.Budget, got.Budget)
			}
		}
		if again := ResolveBudget(raw, harness); again != got {
			c.fatalf("override %q with harness deadline %s resolved twice differently: %+v and %+v", raw, harness, got, again)
		}
		fromEnv := BudgetFromEnv(func(key string) string {
			if key == "COMPOUND_HOOK_BUDGET" {
				return raw
			}
			return "1h"
		})
		if fromEnv != untimed.Budget || BudgetFromEnv(nil) != DefaultBudget {
			c.fatalf("override %q: the environment budget %s disagrees with the undated resolution %+v", raw, fromEnv, untimed)
		}
	}
}
