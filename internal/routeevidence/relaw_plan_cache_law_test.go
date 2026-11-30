package routeevidence

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/candidates"
	"compound/internal/writeback"
)

const relawPlanCacheManifest = `version: 1
purpose: plan cache law fixture
capability_classes: [judge-critique]
models:
  fixture-codex:
    lane: fixture codex lane
    harness: codex
    provider_route: codex
    tier: premium
    packet_ceiling: single-shot
    capabilities: {judge-critique: {level: primary, evidence: fixture}}
  fixture-claude:
    lane: fixture claude lane
    harness: claude-code
    provider_route: claude
    tier: premium
    packet_ceiling: single-shot
    capabilities: {judge-critique: {level: primary, evidence: fixture}}
routing_defaults:
  judge-critique: [fixture-codex, fixture-claude]
`

func relawPlanJSON(t *testing.T, plan CapabilityRoutePlan, err error) string {
	t.Helper()
	if err != nil {
		return "error: " + err.Error()
	}
	body, marshalErr := json.Marshal(plan)
	if marshalErr != nil {
		t.Fatal(marshalErr)
	}
	return string(body)
}

func relawUsageLine(t *testing.T, provider string, used float64, now time.Time) string {
	t.Helper()
	body, err := json.Marshal(map[string]any{
		"provider": provider, "windowKind": "session", "windowMinutes": 300, "usedPercent": used,
		"resetsAt": now.Add(5 * time.Hour).Format(time.RFC3339), "sampledAt": now.Add(-time.Minute).Format(time.RFC3339),
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(body) + "\n"
}

func TestLaw_CapabilityRoutePlan_CachedPlanEqualsFreshPlanAfterAnyInputWrite(t *testing.T) {
	c := relawStart(t)
	now := relawNow()
	for _, name := range []string{
		"model-capabilities", "source-authority", "lane-speed", "latency-budget",
		"account-admission", "account-capacity", "usage-history", "usage-supplement", "quota-cache", "lane-aliases",
		"observation-membership", "observation-body", "no-promote", "refusal-ledger", "refusal-claim",
	} {
		t.Run(name, func(t *testing.T) {
			home := relawHome(t)
			t.Setenv("COMPOUND_HOME", home)
			paths := relawCapacityPaths(relawHome(t))
			opts := CapabilityRoutePlanOptions{
				SuppressRefusalEvidence: true, CapacityConfig: &LaneCapacityConfig{Paths: paths}, Confirm: true,
			}
			relawWritePlanInput(t, ModelCapabilitiesPath(home), relawPlanCacheManifest)
			observationID := "fixture-observation"
			observation := filepath.Join(home, candidates.InboxDir(candidates.RouteObservation), observationID+".json")
			observationBody := `{"id":"fixture-observation","kind":"route_observation","subject":"judge-critique","statement":"observed a change"}`
			projection, err := json.Marshal(AccountProjection{
				ImportedAt: now.Add(-time.Minute).Format(time.RFC3339),
				Providers:  map[string]AccountProjectionEntry{"codex": {TotalAccountCount: 1}},
			})
			if err != nil {
				t.Fatal(err)
			}
			var path, newBody string
			switch name {
			case "model-capabilities":
				path, newBody = ModelCapabilitiesPath(home), strings.Replace(relawPlanCacheManifest, "fixture codex lane", "fixture Codex lane", 1)
			case "source-authority":
				path, newBody = ModelCapabilitiesSourceAuthorityPath(home), "malformed\n"
			case "lane-speed":
				path, newBody = LaneSpeedLedgerPath(home), "malformed\n"
			case "latency-budget":
				budget, err := json.Marshal(DefaultLatencyBudget())
				if err != nil {
					t.Fatal(err)
				}
				path, newBody = LatencyBudgetPath(home), string(budget)
			case "account-admission":
				path, newBody = AccountProjectionPath(home), string(projection)
			case "account-capacity":
				path, newBody = paths.AccountProjectionPath, string(projection)
			case "usage-history":
				path, newBody = paths.UsageHistoryPath, relawUsageLine(t, "codex", 100, now)
			case "usage-supplement":
				path, newBody = paths.SupplementUsagePath, relawUsageLine(t, "codex", 100, now)
			case "quota-cache":
				path, newBody = paths.QuotaCachePath, `{"byAccountId":{"acct-a":{"status":429}}}`
			case "lane-aliases":
				path, newBody = paths.AliasesPath, `{"aliases":[}`
			case "observation-membership":
				path, newBody = observation, observationBody
			case "observation-body":
				path, newBody = observation, strings.Replace(observationBody, "observed", "reported", 1)
				relawWritePlanInput(t, path, observationBody)
				if err := os.Chtimes(path, now, now); err != nil {
					t.Fatal(err)
				}
			case "no-promote":
				relawWritePlanInput(t, observation, observationBody)
				decision, err := json.Marshal(writeback.NoPromoteDecision{
					ID: "fixture-no-promote", CandidateRef: observationID, Basis: "fixture",
				})
				if err != nil {
					t.Fatal(err)
				}
				path, newBody = filepath.Join(home, "ledger", "no-promote-decisions.jsonl"), string(decision)+"\n"
			case "refusal-ledger", "refusal-claim":
				opts.SuppressRefusalEvidence = false
				relawWritePlanInput(t, paths.UsageHistoryPath, relawUsageLine(t, "codex", 100, now))
				path, newBody = filepath.Join(home, "ledger", executionRouteEvidenceLedger), "malformed\n"
				if _, err := PlanCapabilityRoute(home, "judge-critique", opts, now); err != nil {
					t.Fatal(err)
				}
				if name == "refusal-claim" {
					rows, _, err := LoadRouteEvidenceLedger(home)
					if err != nil || len(rows) != 1 {
						t.Fatalf("expected one initial refusal, got %d rows and error %v", len(rows), err)
					}
					path = requestClaimPath(home, rows[0].RequestID)
					if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
						t.Fatal(err)
					}
				}
			}

			ResetPlanCapabilityRouteCache()
			defer ResetPlanCapabilityRouteCache()
			snapshot := func() string {
				plan, err := PlanCapabilityRoute(home, "judge-critique", opts, now)
				return relawPlanJSON(t, plan, err)
			}
			key := func() string {
				if !opts.SuppressRefusalEvidence {
					return planRefusalInputSignature(home)
				}
				return planCapabilityRouteCacheKey(home, "judge-critique", opts, planCapacityConfig(home, opts), planCapabilityRouteCacheBuckets(now))
			}
			before := snapshot()
			if repeated := snapshot(); before != repeated {
				t.Fatalf("same initial plan changed: %s", relawFirstDiff(before, repeated))
			}
			if hits, misses := PlanCapabilityRouteCacheStats(); hits != 1 || misses != 1 {
				t.Fatalf("fixture did not warm the cache: hits=%d misses=%d", hits, misses)
			}
			seen := map[string]string{}
			if _, err := os.Stat(path); os.IsNotExist(err) {
				seen[key()] = "missing"
			}
			for _, phase := range []string{"present", "empty", "missing"} {
				previousKey := key()
				switch phase {
				case "present":
					relawWritePlanInput(t, path, newBody)
					if name == "quota-cache" || name == "observation-body" {
						if err := os.Chtimes(path, now, now); err != nil {
							t.Fatal(err)
						}
					}
				case "empty":
					relawWritePlanInput(t, path, "")
				case "missing":
					if err := os.Remove(path); err != nil {
						t.Fatal(err)
					}
				}
				nextKey := key()
				if nextKey == previousKey {
					t.Errorf("[law seed=%d] %s %s had the same input signature before and after the write", c.seed, name, phase)
				}
				if prior, ok := seen[nextKey]; ok && prior != phase {
					t.Errorf("[law seed=%d] %s %s and %s reused one input signature", c.seed, name, phase, prior)
				}
				seen[nextKey] = phase
				cached := snapshot()
				ResetPlanCapabilityRouteCache()
				fresh := snapshot()
				if phase == "present" && before == fresh {
					t.Errorf("[law seed=%d] %s fixture write did not change the fresh plan", c.seed, name)
				}
				if cached != fresh {
					t.Errorf("[law seed=%d] %s %s: cached plan differs from fresh plan\n cached %s\n fresh  %s",
						c.seed, name, phase, relawFirstDiff(cached, fresh), relawFirstDiff(fresh, cached))
				}
			}
		})
	}
}

func relawWritePlanInput(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
		t.Fatal(err)
	}
}

func relawFirstDiff(a, b string) string {
	i := 0
	for i < len(a) && i < len(b) && a[i] == b[i] {
		i++
	}
	start := max(i-60, 0)
	end := min(i+140, len(a))
	return a[start:end]
}
