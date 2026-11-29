package machine

import (
	"context"
	"errors"
	"strconv"
	"strings"
	"testing"
	"time"

	"compound/internal/work"
)

const (
	servicePath  = "/System/Library/Frameworks/CoreServices.framework/Versions/A/Frameworks/FSEvents.framework/Versions/A/Support/fseventsd"
	serviceStats = "  573     1     0 100.0 12523504 14-07:11:10 " + servicePath
	serviceArgs  = "  573 " + servicePath
)

func serviceRule() ServiceRestart {
	return ServiceRestart{Name: "fseventsd", MaxGB: 12, UrgentGB: 24, QuietMinutes: 30, CooldownHours: 6,
		Command: []string{"sudo", "-n", "/usr/bin/killall", "fseventsd"}}
}

func topOut(pid, mem string) string { return "\nPID  MEM\n" + pid + "  " + mem + "\n" }

func ioregOut(idleSeconds int64) string {
	return "+-o IOHIDSystem  <class IOHIDSystem>\n    | | |   \"HIDIdleTime\" = " + strconv.FormatInt(idleSeconds*1e9, 10) + "\n"
}

func serviceRunner(mem string, idleSeconds int64) *fakeRunner {
	r := newRunner()
	r.out["ps pid=,p"] = psStatsOut() + "\n" + serviceStats
	r.out["ps pid=,a"] = psArgsOut() + "\n" + serviceArgs
	r.out["top"] = topOut("573", mem)
	r.out["ioreg"] = ioregOut(idleSeconds)
	return r
}

func TestProbeReadsServiceFootprintAndInputIdle(t *testing.T) {
	clock := t0
	r := serviceRunner("37G", 2700)
	p := testProbe(r, t.TempDir(), &clock)
	p.Services = []string{"fseventsd"}
	s := p.Sample(context.Background())
	if s.Footprints["fseventsd"] != 37*gib || s.InputIdleSeconds != 2700 {
		t.Fatalf("footprint and idle must come from top and ioreg: %v %d", s.Footprints, s.InputIdleSeconds)
	}
	if !strings.Contains(strings.Join(r.calls, "\n"), "top -l 1 -s 0 -pid 573 -stats pid,mem") {
		t.Fatalf("the footprint is read for the service's own pid: %v", r.calls)
	}
	for _, c := range []struct {
		in   string
		want int64
		ok   bool
	}{{topOut("573", "512M+"), 512 << 20, true}, {topOut("573", "1024K-"), 1 << 20, true}, {topOut("999", "37G"), 0, false}, {topOut("573", "37"), 0, false}} {
		got, ok := parseTopMem(c.in, 573)
		if got != c.want || ok != c.ok {
			t.Fatalf("parseTopMem(%q) = %d %v, want %d %v", c.in, got, ok, c.want, c.ok)
		}
	}
	delete(r.out, "top")
	delete(r.out, "ioreg")
	s = p.Sample(context.Background())
	if _, ok := s.Footprints["fseventsd"]; ok || s.InputIdleSeconds != -1 {
		t.Fatalf("a failed read leaves the size unmeasured and idle unknown: %v %d", s.Footprints, s.InputIdleSeconds)
	}
	p.Services = nil
	r.calls = nil
	p.Sample(context.Background())
	if strings.Contains(strings.Join(r.calls, "\n"), "top ") || strings.Contains(strings.Join(r.calls, "\n"), "ioreg") {
		t.Fatalf("without a watched service the probe runs no extra command: %v", r.calls)
	}
}

func TestServiceRestartWaitsForQuietOrUrgentAndHonoursCooldown(t *testing.T) {
	l := DefaultLimits()
	l.ServiceRestarts = []ServiceRestart{serviceRule()}
	proc := Process{PID: 573, UID: 0, Path: servicePath}
	sample := func(gbs float64, idle int64) Sample {
		return Sample{Processes: []Process{proc}, Footprints: map[string]int64{"fseventsd": int64(gbs * float64(gib))}, InputIdleSeconds: idle}
	}
	recent := observed(LevelOK, 1)
	recent.Restarted = map[string]time.Time{"fseventsd": t0.Add(-time.Hour)}
	old := observed(LevelOK, 1)
	old.Restarted = map[string]time.Time{"fseventsd": t0.Add(-7 * time.Hour)}
	cases := []struct {
		name string
		s    Sample
		st   State
		want int
	}{
		{"under the limit", sample(10, 3600), observed(LevelOK, 1), 0},
		{"over the limit while someone uses the Mac", sample(20, 60), observed(LevelOK, 1), 0},
		{"over the limit, idle unknown", sample(20, -1), observed(LevelOK, 1), 0},
		{"over the limit after the quiet window", sample(20, 1800), observed(LevelOK, 1), 1},
		{"past the urgent size while someone uses the Mac", sample(30, 60), observed(LevelOK, 1), 1},
		{"inside the cooldown", sample(30, 3600), recent, 0},
		{"after the cooldown", sample(30, 3600), old, 1},
		{"not measured", Sample{Processes: []Process{proc}, InputIdleSeconds: 3600}, observed(LevelOK, 1), 0},
		{"service not running", Sample{Footprints: map[string]int64{"fseventsd": 30 * gib}, InputIdleSeconds: 3600}, observed(LevelOK, 1), 0},
	}
	for _, c := range cases {
		steps := actionsOf(Plan(context.Background(), c.s, Reading{}, c.st, l, nil, t0))[ActionServiceRestart]
		if len(steps) != c.want {
			t.Fatalf("%s: want %d restart(s), got %v", c.name, c.want, steps)
		}
	}
	steps := Plan(context.Background(), sample(20, 1800), Reading{}, observed(LevelOK, 1), l, nil, t0)
	if len(steps) != 1 || steps[0].PID != 573 || strings.Join(steps[0].Command, " ") != "sudo -n /usr/bin/killall fseventsd" ||
		!strings.Contains(steps[0].Why, "20.0 GB") || !strings.Contains(steps[0].Why, "30m") {
		t.Fatalf("the step names the old pid, the exact command and why: %+v", steps)
	}
}

type restartRunner struct {
	pgrep []string
	fail  error
	calls []string
}

func (r *restartRunner) Run(_ context.Context, _ time.Duration, name string, args ...string) (string, error) {
	r.calls = append(r.calls, name+" "+strings.Join(args, " "))
	if name == "pgrep" {
		out := r.pgrep[0]
		if len(r.pgrep) > 1 {
			r.pgrep = r.pgrep[1:]
		}
		return out, nil
	}
	return "", r.fail
}

func TestServiceRestartFailsUnlessANewProcessAppears(t *testing.T) {
	step := Step{Action: ActionServiceRestart, Target: "fseventsd", PID: 573, Command: serviceRule().Command}
	waits := 0
	wait := func(time.Duration) { waits++ }
	back := &restartRunner{pgrep: []string{"573\n", "", "9001\n"}}
	if err := (CommandExecutor{Runner: back, Wait: wait}).Do(context.Background(), step); err != nil {
		t.Fatalf("a new pid means the service came back: %v", err)
	}
	if back.calls[0] != "sudo -n /usr/bin/killall fseventsd" {
		t.Fatalf("the restart runs exactly the configured command: %v", back.calls)
	}
	gone := &restartRunner{pgrep: []string{"573\n"}}
	waits = 0
	err := (CommandExecutor{Runner: gone, Wait: wait}).Do(context.Background(), step)
	if err == nil || !strings.Contains(err.Error(), "did not come back") || waits != 15 {
		t.Fatalf("only the old pid for 30 s is a failed restart: %v (waited %d times)", err, waits)
	}
	refused := &restartRunner{pgrep: []string{"9001\n"}, fail: errors.New("exit status 1")}
	if err := (CommandExecutor{Runner: refused, Wait: wait}).Do(context.Background(), step); err == nil {
		t.Fatal("a refused command (no permission) must fail the step")
	}
}

func TestContainRestartsAServiceOnceAndRecordsIt(t *testing.T) {
	h := initHome(t)
	workID := openWork(t, h)
	clock := t0
	r := serviceRunner("37G", 3600)
	l := DefaultLimits()
	l.ServiceRestarts = []ServiceRestart{serviceRule()}
	ex := &restartRunner{pgrep: []string{"9001\n"}}
	svc := Service{Home: h, Limits: l, Exec: CommandExecutor{Runner: ex, Wait: func(time.Duration) {}}, Now: func() time.Time { return clock },
		Sleep: func(d time.Duration) { clock = clock.Add(d) }, Probe: Probe{Runner: r, LocksDir: t.TempDir(), DataVolume: "/", Services: l.serviceNames()}}
	svc.Probe.Now, svc.Probe.Sleep = svc.Now, svc.Sleep
	rep, err := svc.Contain(context.Background(), true, workID)
	if err != nil {
		t.Fatal(err)
	}
	restarts := 0
	for _, o := range rep.Outcomes {
		if o.Step.Action == ActionServiceRestart {
			restarts++
			if o.Result != "done" || o.ReceiptID == "" || o.Decision == "" {
				t.Fatalf("the restart passes policy, runs and leaves a receipt: %+v", o)
			}
		}
	}
	if restarts != 1 || rep.State.Restarted["fseventsd"].IsZero() {
		t.Fatalf("one restart, remembered in the state: %d %+v", restarts, rep.State.Restarted)
	}
	text := StatusText(rep.Sample, rep.Reading, rep.State, l, rep.Outcomes, clock)
	if !strings.Contains(text, "Service watch: fseventsd holds 37.0 GB") || !strings.Contains(text, "last restart") || !strings.Contains(text, "restarted service: fseventsd (pid 573)") {
		t.Fatalf("status must show the watch and the restart:\n%s", text)
	}
	clock = clock.Add(time.Minute)
	ex.pgrep = []string{"573\n"}
	rep, _ = svc.Contain(context.Background(), true, workID)
	if got := actionsOf(rep.Steps)[ActionServiceRestart]; len(got) != 0 {
		t.Fatalf("inside the cooldown no second restart is planned: %v", got)
	}
	clock = clock.Add(7 * time.Hour)
	rep, _ = svc.Contain(context.Background(), true, workID)
	var failed *Outcome
	for i, o := range rep.Outcomes {
		if o.Step.Action == ActionServiceRestart {
			failed = &rep.Outcomes[i]
		}
	}
	if failed == nil || failed.Result != "failed" || !strings.Contains(failed.Error, "did not come back") {
		t.Fatalf("after the cooldown it tries again, and a service that stays down is a failed step: %+v", failed)
	}
	clock = clock.Add(time.Minute)
	rep, _ = svc.Contain(context.Background(), true, workID)
	if got := actionsOf(rep.Steps)[ActionServiceRestart]; len(got) != 0 {
		t.Fatalf("a failed restart also waits out the cooldown instead of retrying every minute: %v", got)
	}
}

func TestServiceRestartRuleIsValidated(t *testing.T) {
	l := DefaultLimits()
	bad := serviceRule()
	bad.UrgentGB = 6
	l.ServiceRestarts = []ServiceRestart{bad}
	if err := l.Validate(); err == nil || !strings.Contains(err.Error(), "service_restarts") {
		t.Fatalf("urgent below the limit is refused: %v", err)
	}
	noCmd := serviceRule()
	noCmd.Command = nil
	l.ServiceRestarts = []ServiceRestart{noCmd}
	if err := l.Validate(); err == nil {
		t.Fatal("a rule without a command is refused")
	}
	l.ServiceRestarts = []ServiceRestart{serviceRule()}
	if err := l.Validate(); err != nil {
		t.Fatalf("a good rule passes: %v", err)
	}
}

func TestStandingTickLeavesADailySignOfLifeOnItsWork(t *testing.T) {
	h := initHome(t)
	store, err := work.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	w, err := store.Create(work.CreateInput{Owner: "automation:test", State: "ready", SuccessPredicate: "contain overload"}, t0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(w.ID, "automation:test", t0); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Advance(w.ID, work.AdvanceInput{To: "running", Actor: "automation:test"}, t0); err != nil {
		t.Fatal(err)
	}
	decision := func() string {
		got, err := work.Open(h)
		if err != nil {
			t.Fatal(err)
		}
		env, err := got.Get(w.ID)
		if err != nil || env.State != "running" {
			t.Fatalf("the standing work stays running: %+v %v", env.State, err)
		}
		return env.PolicyDecisionID
	}
	clock := t0
	svc := Service{Home: h, Limits: DefaultLimits(), Exec: &fakeExec{}, Now: func() time.Time { return clock },
		Sleep: func(d time.Duration) { clock = clock.Add(d) }, Probe: Probe{Runner: newRunner(), LocksDir: t.TempDir(), DataVolume: "/"}}
	svc.Probe.Now, svc.Probe.Sleep = svc.Now, svc.Sleep
	before := decision()
	if _, err := svc.Contain(context.Background(), true, w.ID); err != nil {
		t.Fatal(err)
	}
	first := decision()
	if first == before {
		t.Fatal("the first tick must record a lifecycle event, or the stale sweep fails the standing work")
	}
	clock = clock.Add(time.Hour)
	if _, err := svc.Contain(context.Background(), true, w.ID); err != nil {
		t.Fatal(err)
	}
	if decision() != first {
		t.Fatal("inside a day the tick adds no lifecycle event")
	}
	clock = clock.Add(25 * time.Hour)
	if _, err := svc.Contain(context.Background(), true, w.ID); err != nil {
		t.Fatal(err)
	}
	if decision() == first {
		t.Fatal("after a day the tick records its sign of life again")
	}
	if _, err := svc.Contain(context.Background(), false, w.ID); err != nil {
		t.Fatal(err)
	}
}
