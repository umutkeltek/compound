package policy

import (
	"bytes"
	"errors"
	"fmt"
	"math/rand/v2"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"compound/internal/envelope"
	"compound/internal/eventstore"
)

func plawSamples(t *testing.T, seed uint64, count int) (*rand.Rand, int) {
	t.Helper()
	if raw := os.Getenv("COMPOUND_LAW_N"); raw != "" {
		n, err := strconv.Atoi(raw)
		if err != nil || n < 1 {
			t.Fatalf("COMPOUND_LAW_N must be positive, got %q", raw)
		}
		count = n
	}
	t.Logf("seed=%d samples=%d", seed, count)
	return rand.New(rand.NewPCG(seed, 1)), count
}

func TestLaw_ShellReads_StayWithinReadEffects(t *testing.T) {
	t.Setenv("COMPOUND_HOME", t.TempDir())
	rng, count := plawSamples(t, 2575442, 72)
	for i := 0; i < count; i++ {
		path := fmt.Sprintf("sample-%d.txt", rng.IntN(1_000_000))
		reads := []string{
			fmt.Sprintf("grep -n '^func %d' %s", rng.IntN(100), path),
			fmt.Sprintf("head -%d %s", 1+rng.IntN(50), path),
			fmt.Sprintf("git branch --contains %040x", rng.Uint64()),
		}
		writes := []string{
			fmt.Sprintf("printf 'sample' > %s", path),
			fmt.Sprintf("git branch sample-%d", rng.IntN(1_000_000)),
			fmt.Sprintf("gofmt -w %s", path),
			fmt.Sprintf("tee %s", path),
		}
		join := []string{"; ", " && ", " || ", " | ", "\n"}[i%5]
		first := reads[rng.IntN(len(reads))]
		second := reads[rng.IntN(len(reads))]
		write := writes[(i/5)%len(writes)]
		for _, pair := range []struct {
			command string
			read    bool
		}{
			{first + join + second, true},
			{first + join + write, false},
			{write + join + second, false},
		} {
			action := ClassifyToolAction(monitorRequest("Bash", map[string]any{"command": pair.command}))
			if got := action.Known && action.Operation == "local_command"; got != pair.read {
				t.Fatalf("sample %d: routine admission(%q)=%t, want %t: %+v", i, pair.command, got, pair.read, action)
			}
		}
	}
}

func TestLaw_StandingGrant_TighteningNeverAddsPermission(t *testing.T) {
	t.Setenv("COMPOUND_HOME", t.TempDir())
	rng, count := plawSamples(t, 6674669, 64)
	for _, autonomy := range []bool{false, true} {
		cfg, intent := costPolicyFixture(t, autonomy)
		for i := 0; i < count; i++ {
			usd := float64(rng.IntN(100_000)+1) / 100
			tokens := rng.IntN(100_000) + 1
			intent.EstimatedCost = envelope.EstimatedCost{USD: &usd, Tokens: &tokens}
			grant := &cfg.StandingGrants[0]
			scope := grant.TargetPath
			if !autonomy {
				intent.Target.Path = fmt.Sprintf("/fixture/project-%x/item", rng.Uint64())
				scope = filepath.Dir(intent.Target.Path) + "/**"
			}
			grant.TargetPath = scope
			grant.MaxUSD, grant.MaxTokens = &usd, &tokens
			if decision := Evaluate(intent, cfg, fixedNow); !Allowed(decision) {
				t.Fatalf("sample %d autonomy=%t: exact budget should allow: %v", i, autonomy, decision.Reasons)
			}

			grant.TargetPath = filepath.Dir(intent.Target.Path) + fmt.Sprintf("/other-%x/**", rng.Uint64())
			if decision := Evaluate(intent, cfg, fixedNow); Allowed(decision) || decision.StandingGrantID != "" {
				t.Fatalf("sample %d autonomy=%t: narrowed path still authorized: %v", i, autonomy, decision.Reasons)
			}
			grant.TargetPath = scope

			lowerUSD := float64(rng.IntN(int(usd*100+0.5))) / 100
			lowerTokens := rng.IntN(tokens)
			justUnderUSD := float64(int(usd*100+0.5)-1) / 100
			justUnderTokens := tokens - 1
			for _, tightened := range []struct {
				usd    *float64
				tokens *int
			}{
				{nil, &tokens},
				{&usd, nil},
				{&lowerUSD, &tokens},
				{&usd, &lowerTokens},
				{&lowerUSD, &lowerTokens},
				{&justUnderUSD, &tokens},
				{&usd, &justUnderTokens},
			} {
				grant.MaxUSD, grant.MaxTokens = tightened.usd, tightened.tokens
				if decision := Evaluate(intent, cfg, fixedNow); Allowed(decision) || decision.StandingGrantID != "" {
					t.Fatalf("sample %d autonomy=%t cost=(%g,%d): tightening still authorized: %v", i, autonomy, usd, tokens, decision.Reasons)
				}
			}
			zeroUSD, zeroTokens := 0.0, 0
			intent.EstimatedCost = envelope.EstimatedCost{USD: &zeroUSD, Tokens: &zeroTokens}
			grant.MaxUSD, grant.MaxTokens = nil, nil
			if decision := Evaluate(intent, cfg, fixedNow); !Allowed(decision) {
				t.Fatalf("sample %d autonomy=%t: explicit zero requires no positive budget: %v", i, autonomy, decision.Reasons)
			}
		}
	}
}

func TestLaw_StandingGrant_AuthorityEndsAtExpiry(t *testing.T) {
	t.Setenv("COMPOUND_HOME", t.TempDir())
	rng, count := plawSamples(t, 341866, 64)
	for _, autonomy := range []bool{false, true} {
		cfg, intent := costPolicyFixture(t, autonomy)
		for i := 0; i < count; i++ {
			start := fixedNow.Add(time.Duration(rng.Int64N(int64(30 * 24 * time.Hour))))
			expiry := start.Add(time.Duration(1 + rng.Int64N(int64(24*time.Hour))))
			grant := &cfg.StandingGrants[0]
			zone := time.FixedZone("fixture", (rng.IntN(25)-12)*3600)
			grant.NotBefore = start.In(zone).Format(time.RFC3339Nano)
			grant.ExpiresAt = expiry.In(zone).Format(time.RFC3339Nano)
			for _, sample := range []struct {
				at    time.Time
				allow bool
			}{
				{start.Add(-time.Nanosecond), false},
				{start, true},
				{expiry.Add(-time.Nanosecond), true},
				{expiry, false},
				{expiry.Add(time.Duration(1 + rng.Int64N(int64(time.Hour)))), false},
			} {
				decision := Evaluate(intent, cfg, sample.at)
				if Allowed(decision) != sample.allow || (!sample.allow && decision.StandingGrantID != "") {
					t.Fatalf("sample %d autonomy=%t window=[%s,%s) now=%s: allowed=%t want %t: %v", i, autonomy, grant.NotBefore, grant.ExpiresAt, sample.at.Format(time.RFC3339Nano), Allowed(decision), sample.allow, decision.Reasons)
				}
			}
		}
	}

	t.Run("unreadable-expiry", func(t *testing.T) {
		root := t.TempDir()
		configDir := filepath.Join(root, "config")
		if err := os.Mkdir(configDir, 0o700); err != nil {
			t.Fatal(err)
		}
		body := []byte(`standing_grants:
  - id: grant_fixture
    capability: filesystem.write
    mutation_class: public
    expires_at: "!"
`)
		if err := os.WriteFile(filepath.Join(configDir, "policy.yaml"), body, 0o600); err != nil {
			t.Fatal(err)
		}
		intent := mkAction("public", "manual", "fixture.txt", "narrow")
		if decision := Evaluate(intent, DefaultConfig(), fixedNow); Allowed(decision) {
			t.Fatalf("control action must require a grant: %s", decision.Outcome)
		}
		cfg, _, err := LoadConfig(root)
		if err != nil {
			return
		}
		decision := Evaluate(intent, cfg, fixedNow)
		if Allowed(decision) || decision.StandingGrantID != "" {
			t.Fatalf("unreadable expires_at conferred authority: outcome=%s grant=%q", decision.Outcome, decision.StandingGrantID)
		}
	})
}

func TestLaw_ExactApproval_ConsumptionIsTerminal(t *testing.T) {
	rng, count := plawSamples(t, 11110, 5)
	cfg := DefaultConfig()
	root := t.TempDir()
	t.Setenv("COMPOUND_HOME", root)
	store, err := eventstore.Open(root)
	if err != nil {
		t.Fatal(err)
	}
	for i := 0; i < count; i++ {
		at := fixedNow.Add(time.Duration(rng.Int64N(int64(time.Hour))))
		intent := generatedWorkIntent(fmt.Sprintf("act_fixture_%d", i), "work_fixture", "codex:fixture", fmt.Sprintf("repo-%d.example.invalid", rng.Uint64()), "synthetic preview")
		monitored := MonitoredAction{Intent: intent, Decision: holdDecisionForTest(intent), Binding: ActionBindingForIntent(intent, cfg)}
		grant, err := NewExactActionApproval(fmt.Sprintf("approval_fixture_%d", i), "operator:fixture", monitored.Binding, at.Add(time.Minute))
		if err != nil {
			t.Fatalf("sample %d: approve: %v", i, err)
		}
		decision, err := ApplyExactActionApproval(monitored, grant, eventApprovalConsumer{store: store}, at)
		if err != nil || !Allowed(decision) {
			t.Fatalf("sample %d: first use outcome=%s err=%v", i, decision.Outcome, err)
		}
		consumptionID := "approval_use_" + shortActionHash(grant.ID)
		first, err := store.Read(consumptionID)
		if err != nil {
			t.Fatalf("sample %d: accepted use left no consumption record: %v", i, err)
		}
		reopened, err := eventstore.Open(root)
		if err != nil {
			t.Fatal(err)
		}
		for _, retryAt := range []time.Time{at, at.Add(time.Duration(1+rng.IntN(59)) * time.Second)} {
			decision, err := ApplyExactActionApproval(monitored, grant, eventApprovalConsumer{store: reopened}, retryAt)
			if !errors.Is(err, ErrExactApprovalExhausted) || Allowed(decision) {
				t.Fatalf("sample %d: replay outcome=%s err=%v", i, decision.Outcome, err)
			}
			still, err := reopened.Read(consumptionID)
			if err != nil || !bytes.Equal(still.Bytes, first.Bytes) {
				t.Fatalf("sample %d: replay changed stored consumption: %v", i, err)
			}
		}
	}
}
