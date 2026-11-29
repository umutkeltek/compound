package authority

import (
	"context"
	"fmt"
	"maps"
	"reflect"
	"slices"
	"testing"
	"time"
)

func TestLaw_LaunchdPlan_ArgumentEditsPreserveExecutionBoundary(t *testing.T) {
	t.Setenv("COMPOUND_HOME", t.TempDir())
	rng, count := alawSamples(t, 9047818, 24)
	for i := 0; i < count; i++ {
		f := newAdversarialLaunchdFixture(t)
		at := fixedSourceControlReviewTime.Add(time.Duration(rng.IntN(86_400)) * time.Second)
		f.env.Now = func() time.Time { return at }
		value := fmt.Sprintf("sample-%x", rng.Uint64())
		f.after["ProgramArguments"] = append(slices.Clone(f.before["ProgramArguments"].([]any)[:3]), "--fixture", value)
		adversarialWriteJSON(t, f.plist, f.before)
		adversarialWriteJSON(t, f.candidate, f.after)

		build := func() (LaunchdRepairPlan, error) {
			return BuildLaunchdRepairPlan(context.Background(), f.env, "work_fixture", "codex:fixture", f.plist, f.candidate, f.proofs)
		}
		control, err := build()
		if err != nil {
			t.Fatalf("sample %d: argument-tail edit refused: %v", i, err)
		}
		if !slices.Equal(control.CandidateArgs[3:], []string{"--fixture", value}) {
			t.Fatalf("sample %d: planned argument tail = %v", i, control.CandidateArgs[3:])
		}

		candidate := maps.Clone(f.after)
		switch i % 6 {
		case 0:
			candidate["EnvironmentVariables"] = map[string]any{"FIXTURE_MODE": value}
		case 1:
			candidate["StartCalendarInterval"] = map[string]any{"Hour": 5, "Minute": rng.IntN(60)}
		case 2:
			candidate["StandardOutPath"] = f.plist + "." + value
		default:
			args := slices.Clone(candidate["ProgramArguments"].([]any))
			args[i%6-3] = value
			candidate["ProgramArguments"] = args
		}
		adversarialWriteJSON(t, f.candidate, candidate)
		before := alawStoredBytes(t, f.env.UserHome)
		plan, err := build()
		if err == nil || plan.ID != "" || plan.AuthorizationDigest != "" {
			t.Fatalf("sample %d variant=%d: boundary change produced a plan: id=%q err=%v", i, i%6, plan.ID, err)
		}
		if after := alawStoredBytes(t, f.env.UserHome); !reflect.DeepEqual(after, before) {
			t.Fatalf("sample %d variant=%d: planning refusal changed stored bytes", i, i%6)
		}
	}
}
