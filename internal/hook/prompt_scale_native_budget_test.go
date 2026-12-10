package hook

import (
	"fmt"
	"runtime"
	"strings"
	"testing"
	"time"
)

const (
	promptScaleP95Budget                    = 1200 * time.Millisecond
	promptScaleMaxBudget                    = 1500 * time.Millisecond
	promptScaleNativeBudgetCalibrationLimit = 110 * time.Millisecond
)

const (
	promptScaleNativeOneLanePrompts     = "717.98ms 727.388ms 697.024ms 716.609ms 728.554ms 715.233ms 720.889ms 714.491ms 729.194ms 697.435ms 719.386ms 742.262ms 737.105ms 727.593ms 731.656ms 722.797ms 717.811ms 726.854ms 748.323ms 725.958ms"
	promptScaleNativeOneLaneCalibration = "99.763ms 103.344ms 99.64ms 96.999ms 96.976ms 97.05ms 102.768ms 101.749ms 94.571ms 104.398ms 89.147ms 104.466ms 92.057ms 91.409ms 96.922ms 92.451ms 105.201ms 105.411ms 94.781ms 95.515ms 100.098ms"

	promptScaleNativeThreeLanePrompts1     = "1.396942s 1.408946s 1.462179s 1.535714s 1.851164s 1.443225s 1.512125s 1.549306s 1.379198s 1.562162s 1.596269s 1.4496s 1.483444s 1.252294s 1.30255s 1.270045s 1.348905s 1.282233s 1.322496s 1.281825s"
	promptScaleNativeThreeLaneCalibration1 = "196.25ms 213.441ms 183.192ms 228.776ms 198.169ms 231.808ms 247.987ms 251.797ms 248.034ms 263.866ms 301ms 206.547ms 237.457ms 224.368ms 210.547ms 183.898ms 246.371ms 223.829ms 161.414ms 198.921ms 164.356ms"
	promptScaleNativeThreeLanePrompts2     = "1.420333s 1.448805s 1.54867s 1.508418s 1.712937s 1.492723s 1.5963s 1.515962s 1.425208s 1.603761s 1.557684s 1.353002s 1.384048s 1.215432s 1.315361s 1.320165s 1.310161s 1.289674s 1.337966s 1.254943s"
	promptScaleNativeThreeLaneCalibration2 = "215.841ms 209.195ms 223.991ms 227.438ms 307.017ms 294.557ms 219.702ms 230.419ms 226.903ms 220.365ms 289.973ms 251.29ms 212.914ms 187.988ms 216.951ms 182.126ms 222.29ms 201.687ms 241.298ms 175.451ms 207.774ms"
	promptScaleNativeThreeLanePrompts3     = "1.440545s 1.439363s 1.497557s 1.564696s 1.565033s 1.71862s 1.572722s 1.486151s 1.425745s 1.488596s 1.713466s 1.391579s 1.426777s 1.298729s 1.337569s 1.3152s 1.278959s 1.312641s 1.330336s 1.267343s"
	promptScaleNativeThreeLaneCalibration3 = "183.282ms 230.692ms 191.084ms 259.504ms 244.051ms 212.708ms 240.769ms 237.258ms 253.175ms 199.616ms 245.579ms 210.138ms 208.265ms 239.23ms 209.294ms 190.069ms 177.419ms 231.771ms 192.944ms 235.333ms 201.496ms"
)

type promptScaleNativeBudgetRun struct {
	Prompts, Calibration string
}

var promptScaleNativeBudgetRecordedRuns = map[string]promptScaleNativeBudgetRun{
	"one_lane":           {promptScaleNativeOneLanePrompts, promptScaleNativeOneLaneCalibration},
	"three_lanes_lane_1": {promptScaleNativeThreeLanePrompts1, promptScaleNativeThreeLaneCalibration1},
	"three_lanes_lane_2": {promptScaleNativeThreeLanePrompts2, promptScaleNativeThreeLaneCalibration2},
	"three_lanes_lane_3": {promptScaleNativeThreeLanePrompts3, promptScaleNativeThreeLaneCalibration3},
}

var promptScaleNativeBudgetRecordedOrder = []string{"one_lane", "three_lanes_lane_1", "three_lanes_lane_2", "three_lanes_lane_3"}

func promptScaleNativeCalibrationSample(t *testing.T) time.Duration {
	t.Helper()
	return loadTestsProcessTreeCPUTime(t, func() {
		promptScaleCalibrationWork()
		runtime.GC()
	})
}

type promptScaleNativeBudgetReading struct {
	Prompts, Calibration, Normalized []time.Duration
	Factors                          []float64
	P95, Max, RawP95, RawMax         time.Duration
	CalibrationLow, CalibrationHigh  time.Duration
	FactorLow, FactorHigh            float64
}

func judgePromptScaleNativeBudget(prompts, calibration []time.Duration) (promptScaleNativeBudgetReading, error) {
	normalized, factors, err := promptScaleNormalizeCPU(prompts, calibration, promptScaleNativeBudgetCalibrationLimit)
	if err != nil {
		return promptScaleNativeBudgetReading{}, err
	}
	p95, maxCPU := promptScaleP95AndMax(normalized)
	rawP95, rawMax := promptScaleP95AndMax(prompts)
	reading := promptScaleNativeBudgetReading{
		Prompts: prompts, Calibration: calibration, Normalized: normalized, Factors: factors,
		P95: p95, Max: maxCPU, RawP95: rawP95, RawMax: rawMax,
		CalibrationLow: calibration[0], CalibrationHigh: calibration[0], FactorLow: factors[0], FactorHigh: factors[0],
	}
	for _, sample := range calibration[1:] {
		if sample < reading.CalibrationLow {
			reading.CalibrationLow = sample
		}
		if sample > reading.CalibrationHigh {
			reading.CalibrationHigh = sample
		}
	}
	for _, factor := range factors[1:] {
		if factor < reading.FactorLow {
			reading.FactorLow = factor
		}
		if factor > reading.FactorHigh {
			reading.FactorHigh = factor
		}
	}
	return reading, nil
}

func promptScaleBudgetFailure(p95, maxCPU time.Duration) string {
	switch {
	case p95 > promptScaleP95Budget:
		return "p95"
	case maxCPU >= promptScaleMaxBudget:
		return "max"
	}
	return ""
}

func (r promptScaleNativeBudgetReading) failure() string {
	return promptScaleBudgetFailure(r.P95, r.Max)
}

func (r promptScaleNativeBudgetReading) rawFailure() string {
	return promptScaleBudgetFailure(r.RawP95, r.RawMax)
}

func (r promptScaleNativeBudgetReading) evidence() string {
	return fmt.Sprintf("raw p95=%s raw max=%s samples=%v calibration=%v host factors=%.2f normalized=%v",
		r.RawP95, r.RawMax, r.Prompts, r.Calibration, r.Factors, r.Normalized)
}

func (r promptScaleNativeBudgetReading) problem() string {
	switch r.failure() {
	case "p95":
		return fmt.Sprintf("prompt CPU p95 = %s, want <= 1.2s; %s", r.P95, r.evidence())
	case "max":
		return fmt.Sprintf("prompt CPU max = %s, want < 1.5s; %s", r.Max, r.evidence())
	}
	return ""
}

func (r promptScaleNativeBudgetReading) summary() string {
	return fmt.Sprintf("raw p95=%s raw max=%s calibration %s..%s host factors %.2f..%.2f calibrated p95=%s max=%s",
		r.RawP95, r.RawMax, r.CalibrationLow, r.CalibrationHigh, r.FactorLow, r.FactorHigh, r.P95, r.Max)
}

func promptScaleRecordedSamples(t *testing.T, text string) []time.Duration {
	t.Helper()
	fields := strings.Fields(text)
	samples := make([]time.Duration, 0, len(fields))
	for _, field := range fields {
		sample, err := time.ParseDuration(field)
		if err != nil {
			t.Fatalf("recorded sample %q: %v", field, err)
		}
		samples = append(samples, sample)
	}
	return samples
}

func promptScaleScaledSamples(samples []time.Duration, factor float64) []time.Duration {
	if factor == 1 {
		return samples
	}
	scaled := make([]time.Duration, len(samples))
	for i, sample := range samples {
		scaled[i] = time.Duration(float64(sample) * factor)
	}
	return scaled
}

func recordedPromptScaleNativeBudgetReading(t *testing.T, name string, hook, host float64, slowest time.Duration) promptScaleNativeBudgetReading {
	t.Helper()
	run := promptScaleNativeBudgetRecordedRuns[name]
	prompts := promptScaleScaledSamples(promptScaleRecordedSamples(t, run.Prompts), hook*host)
	calibration := promptScaleScaledSamples(promptScaleRecordedSamples(t, run.Calibration), host)
	if slowest > 0 {
		longest := 0
		for i, sample := range prompts {
			if sample > prompts[longest] {
				longest = i
			}
		}
		prompts[longest] = slowest
	}
	reading, err := judgePromptScaleNativeBudget(prompts, calibration)
	if err != nil {
		t.Fatal(err)
	}
	return reading
}

func TestPromptScaleNativeBudgetRecordedRunsPass(t *testing.T) {
	for _, name := range promptScaleNativeBudgetRecordedOrder {
		t.Run(name+"_20261210", func(t *testing.T) {
			reading := recordedPromptScaleNativeBudgetReading(t, name, 1, 1, 0)
			if problem := reading.problem(); problem != "" {
				t.Fatal(problem)
			}
			for i, normalized := range reading.Normalized {
				if normalized > reading.Prompts[i] {
					t.Fatalf("sample %d: calibrated %s is above the measured %s", i, normalized, reading.Prompts[i])
				}
			}
			t.Log(reading.summary())
		})
	}
}

func TestPromptScaleNativeBudgetThreeLaneRunsShowTheOldFlake(t *testing.T) {
	oneLane := recordedPromptScaleNativeBudgetReading(t, "one_lane", 1, 1, 0)
	if oneLane.rawFailure() != "" || oneLane.FactorHigh != 1 {
		t.Fatalf("the one-lane run must be a quiet host under the raw budget: %s", oneLane.summary())
	}
	for _, lane := range promptScaleNativeBudgetRecordedOrder[1:] {
		t.Run(lane+"_20261210", func(t *testing.T) {
			reading := recordedPromptScaleNativeBudgetReading(t, lane, 1, 1, 0)
			if got := reading.rawFailure(); got != "p95" {
				t.Fatalf("the rule before 2026-12-10 fails this recorded run on %q, want p95", got)
			}
			if problem := reading.problem(); problem != "" {
				t.Fatal(problem)
			}
			if reading.FactorLow < 1.5 {
				t.Fatalf("the host was not measurably slower: %s", reading.summary())
			}
			if reading.P95 > oneLane.P95*5/4 {
				t.Fatalf("same hook under three lanes: calibrated p95 is more than a quarter above the one-lane %s: %s", oneLane.P95, reading.summary())
			}
		})
	}
}

func TestPromptScaleNativeBudgetFailsARealSlowdown(t *testing.T) {
	for _, tc := range []struct {
		name, run  string
		hook, host float64
		slowest    time.Duration
		want       string
	}{
		{name: "quiet_host_same_hook_passes", run: "one_lane", hook: 1, host: 1},
		{name: "quiet_host_hook_1_6_times_slower_passes", run: "one_lane", hook: 1.6, host: 1},
		{name: "quiet_host_hook_1_65_times_slower_fails_on_p95", run: "one_lane", hook: 1.65, host: 1, want: "p95"},
		{name: "quiet_host_hook_2_times_slower_fails_on_p95", run: "one_lane", hook: 2, host: 1, want: "p95"},
		{name: "quiet_host_one_prompt_at_1_5s_fails_on_max", run: "one_lane", hook: 1, host: 1, slowest: 1500 * time.Millisecond, want: "max"},
		{name: "host_2_5_times_slower_same_hook_passes", run: "one_lane", hook: 1, host: 2.5},
		{name: "host_2_5_times_slower_hook_1_65_times_slower_fails_on_p95", run: "one_lane", hook: 1.65, host: 2.5, want: "p95"},
		{name: "three_lanes_lane_1_same_hook_passes", run: "three_lanes_lane_1", hook: 1, host: 1},
		{name: "three_lanes_lane_1_hook_1_6_times_slower_fails_on_p95", run: "three_lanes_lane_1", hook: 1.6, host: 1, want: "p95"},
		{name: "three_lanes_lane_2_same_hook_passes", run: "three_lanes_lane_2", hook: 1, host: 1},
		{name: "three_lanes_lane_2_hook_1_6_times_slower_fails_on_p95", run: "three_lanes_lane_2", hook: 1.6, host: 1, want: "p95"},
		{name: "three_lanes_lane_3_same_hook_passes", run: "three_lanes_lane_3", hook: 1, host: 1},
		{name: "three_lanes_lane_3_hook_1_6_times_slower_fails_on_p95", run: "three_lanes_lane_3", hook: 1.6, host: 1, want: "p95"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			reading := recordedPromptScaleNativeBudgetReading(t, tc.run, tc.hook, tc.host, tc.slowest)
			if got := reading.failure(); got != tc.want {
				t.Fatalf("failure = %q, want %q: %s", got, tc.want, reading.summary())
			}
			if tc.run == "one_lane" && tc.host == 1 && reading.rawFailure() != tc.want {
				t.Fatalf("on a quiet host the raw rule must give the same verdict: raw %q, want %q: %s", reading.rawFailure(), tc.want, reading.summary())
			}
		})
	}
}
