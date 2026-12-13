package machine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/eventstore"
	"compound/internal/home"
	"compound/internal/policy"
	"compound/internal/work"
)

const (
	udidA = "AAAAAAAA-FACE-BEEF-CAFE-AAAAAAAAAAAA"
	udidB = "BBBBBBBB-FACE-BEEF-CAFE-BBBBBBBBBBBB"
	udidC = "CCCCCCCC-FACE-BEEF-CAFE-CCCCCCCCCCCC"
	udidX = "DDDDDDDD-FACE-BEEF-CAFE-DDDDDDDDDDDD"
)

var t0 = time.Date(2026, 3, 4, 10, 0, 0, 0, time.UTC)

func vmStatOut(wiredPages, swapouts int64) string {
	return fmt.Sprintf(`Mach Virtual Memory Statistics: (page size 16384 bytes)
Pages free:                               6546.
Pages active:                          1590838.
Pages wired down:                       %d.
"Translation faults":               154644239441.
Swapins:                                57768508.
Swapouts:                               %d.
`, wiredPages, swapouts)
}

const sysctlOut = `hw.ncpu: 16
hw.memsize: MEMSIZE
kern.memorystatus_vm_pressure_level: 1
kern.memorystatus_level: 79
vm.loadavg: { 198.02 292.39 431.13 }
vm.swapusage: total = 33792.00M  used = 32933.12M  free = 858.88M  (encrypted)
`

func sysctlText() string { return strings.Replace(sysctlOut, "MEMSIZE", fmt.Sprint(64*gib), 1) }

const dfOut = `Filesystem 1024-blocks      Used Available Capacity  Mounted on
/dev/disk3s5 971000000 852000000 57671680    94%    /System/Volumes/Data
`

func psStatsOut() string {
	return strings.Join([]string{
		"  101     1   501   0.5  20000     2-03:04:05 /usr/libexec/launchd_sim",
		"  102     1   501   0.4  20000        10:00 /usr/libexec/launchd_sim",
		"  103     1   501   0.1   9000     45:00 /opt/tool/bin/idb_companion",
		"  104   900   501  99.7  16000  7-23:07:42 /Applications/Example Browser.app/Contents/Frameworks/Helpers/Example Helper (Renderer).app/Contents/MacOS/Example Helper (Renderer)",
		"  105   900   501  12.0  80000     01:00 /Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild",
		"  106     1     0  99.0  20000  1-00:00:00 /System/Library/CoreServices/WindowServer",
		"  107   700   501   1.0  10000     05:00 /usr/bin/python3",
	}, "\n")
}

func psArgsOut() string {
	return strings.Join([]string{
		"  101 launchd_sim /srv/fixture/CoreSimulator/Devices/" + udidA + "/data/var/run/launchd_bootstrap.plist",
		"  102 launchd_sim /srv/fixture/CoreSimulator/Devices/" + udidB + "/data/var/run/launchd_bootstrap.plist",
		"  103 /opt/tool/bin/idb_companion --udid " + udidX + " --only simulator",
		"  104 /Applications/Example Browser.app/Contents/Frameworks/Helpers/Example Helper (Renderer).app/Contents/MacOS/Example Helper (Renderer) --type=renderer",
		"  105 /Applications/Xcode.app/Contents/Developer/usr/bin/xcodebuild test -destination platform=iOS Simulator,name=Lane Device B",
		"  106 /System/Library/CoreServices/WindowServer -daemon",
		"  107 /usr/bin/python3 with-lock sim:" + udidA + " lane-a -- run.sh",
	}, "\n")
}

func simctlOut(udids ...string) string {
	var devices []string
	names := map[string]string{udidA: "Lane Device A", udidB: "Lane Device B", udidC: "Lane Device C"}
	for _, u := range udids {
		devices = append(devices, fmt.Sprintf(`{"udid":%q,"name":%q,"state":"Booted"}`, u, names[u]))
	}
	return `{"devices":{"com.apple.CoreSimulator.SimRuntime.iOS-26-4":[` + strings.Join(devices, ",") + `]}}`
}

type fakeRunner struct {
	out   map[string]string
	slow  map[string]bool
	calls []string
	vm    []string
}

func (f *fakeRunner) Run(_ context.Context, _ time.Duration, name string, args ...string) (string, error) {
	key := name
	if name == "ps" {
		key = "ps " + args[1][:6]
	}
	f.calls = append(f.calls, name+" "+strings.Join(args, " "))
	if f.slow[key] {
		return "", ErrProbeTimeout
	}
	if name == "vm_stat" && len(f.vm) > 0 {
		out := f.vm[0]
		if len(f.vm) > 1 {
			f.vm = f.vm[1:]
		}
		return out, nil
	}
	out, ok := f.out[key]
	if !ok {
		return "", errors.New("no such command")
	}
	return out, nil
}

func newRunner(sims ...string) *fakeRunner {
	return &fakeRunner{out: map[string]string{
		"sysctl":    sysctlText(),
		"df":        dfOut,
		"ps pid=,p": psStatsOut(),
		"ps pid=,a": psArgsOut(),
		"xcrun":     simctlOut(sims...),
	}, slow: map[string]bool{}, vm: []string{vmStatOut(476438, 1000), vmStatOut(476438, 1000)}}
}

func testProbe(r *fakeRunner, locks string, clock *time.Time) Probe {
	return Probe{Runner: r, LocksDir: locks, DataVolume: "/", Now: func() time.Time { return *clock },
		Sleep: func(d time.Duration) { *clock = clock.Add(d) }}
}

func writeLock(t *testing.T, dir, name, label string, pid int, names ...string) {
	t.Helper()
	p := filepath.Join(dir, name+".lock")
	if err := os.MkdirAll(p, 0o700); err != nil {
		t.Fatal(err)
	}
	meta, _ := json.Marshal(map[string]any{"label": label, "pid": pid, "names": names})
	if err := os.WriteFile(filepath.Join(p, "meta.json"), meta, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestProbeReadsEverySignalFromRealShapedOutput(t *testing.T) {
	locks := t.TempDir()
	writeLock(t, locks, "sim-"+udidA, "lane-a", 107, "sim:"+udidA)
	clock := t0
	r := newRunner(udidA, udidB)
	r.vm = []string{vmStatOut(476438, 1000), vmStatOut(476438, 1000+4096)}
	s := testProbe(r, locks, &clock).Sample(context.Background())
	if s.CPUs != 16 || s.MemoryBytes != 64*gib || s.PressureLevel != 1 || s.FreePercent != 79 {
		t.Fatalf("sysctl fields: %+v", s)
	}
	if s.Load1 != 198.02 || s.Load5 != 292.39 {
		t.Fatalf("load: %v %v", s.Load1, s.Load5)
	}
	if got := gb(float64(s.SwapUsedBytes)); got < 32.1 || got > 32.2 {
		t.Fatalf("swap GB = %v", got)
	}
	if s.WiredBytes != 476438*16384 {
		t.Fatalf("wired = %d", s.WiredBytes)
	}
	if s.SwapOutBytesPerSecond < 4096*16384*0.99 || s.SwapOutBytesPerSecond > 4096*16384*1.01 {
		t.Fatalf("swap-out rate over the one-second gap = %v", s.SwapOutBytesPerSecond)
	}
	if s.DataFreeBytes != 57671680<<10 {
		t.Fatalf("disk free = %d", s.DataFreeBytes)
	}
	if s.Builds != 1 || len(s.Simulators) != 2 {
		t.Fatalf("builds %d sims %d", s.Builds, len(s.Simulators))
	}
	byUDID := map[string]Simulator{}
	for _, sim := range s.Simulators {
		byUDID[sim.UDID] = sim
	}
	a, b := byUDID[udidA], byUDID[udidB]
	if a.Holder != "lane-a" || a.BootedSeconds != 2*86400+3*3600+4*60+5 {
		t.Fatalf("device A should be held by its live lock and show its launchd_sim age: %+v", a)
	}
	if b.Held() || !b.Driven() || b.BootedSeconds != 600 {
		t.Fatalf("device B is driven by xcodebuild through its name, not held: %+v", b)
	}
	if len(s.Slow) != 0 || len(s.Missing) != 0 {
		t.Fatalf("no probe should be slow or missing: %v %v", s.Slow, s.Missing)
	}
}

func TestDeadLockHolderDoesNotHoldADevice(t *testing.T) {
	locks := t.TempDir()
	writeLock(t, locks, "sim-"+udidA, "gone-lane", 99999, "sim:"+udidA)
	clock := t0
	r := newRunner(udidA)
	r.out["ps pid=,a"] = strings.Replace(psArgsOut(), "with-lock sim:"+udidA, "idle", 1)
	s := testProbe(r, locks, &clock).Sample(context.Background())
	if s.Simulators[0].Held() || s.Simulators[0].Driven() {
		t.Fatalf("a lock whose pid is gone must not keep the device: %+v", s.Simulators[0])
	}
}

func TestSlowProbeIsOverloadEvidence(t *testing.T) {
	clock := t0
	r := newRunner(udidA)
	r.slow["xcrun"] = true
	s := testProbe(r, t.TempDir(), &clock).Sample(context.Background())
	got := Assess(s, DefaultLimits())
	if got.Raw != LevelOverloaded || !strings.Contains(strings.Join(got.Reasons(), " "), "simulator list") {
		t.Fatalf("a simulator service that does not answer must read as overloaded: %+v", got)
	}
}

func incidentSample() Sample {
	sims := make([]Simulator, 7)
	for i := range sims {
		sims[i] = Simulator{UDID: fmt.Sprintf("SIM-%c", rune('A'+i)), Name: fmt.Sprintf("dev-%d", i), BootedSeconds: int64(600 * (i + 1))}
	}
	return Sample{CPUs: 16, MemoryBytes: 64 * gib, PressureLevel: 2, FreePercent: 19, WiredBytes: 30 * gib,
		SwapUsedBytes: 85 * gib, Load1: 562.17, Load5: 680.63, Load15: 414.78, DataFreeBytes: gib * 26 / 10, Simulators: sims}
}

func TestIncidentSnapshotReadsOverloadedForTheRightReasons(t *testing.T) {
	r := Assess(incidentSample(), DefaultLimits())
	if r.Raw != LevelOverloaded {
		t.Fatalf("the 7-simulator, 85 GB swap, 2.6 GB disk snapshot must be overloaded, got %s", r.Raw)
	}
	reasons := strings.Join(r.Reasons(), "\n")
	for _, want := range []string{"internal disk", "swap is in use", "load is 562"} {
		if !strings.Contains(reasons, want) {
			t.Fatalf("missing reason %q in:\n%s", want, reasons)
		}
	}
}

func TestWiredMemoryOverloadsEvenWhenFreePercentLooksFine(t *testing.T) {
	s := Sample{CPUs: 16, MemoryBytes: 64 * gib, PressureLevel: 1, FreePercent: 79, WiredBytes: 53 * gib,
		Load1: 20, Load5: 20, DataFreeBytes: 100 * gib}
	if r := Assess(s, DefaultLimits()); r.Raw != LevelOverloaded {
		t.Fatalf("53 GB wired on 64 GB starves the screen even at 79%% free; got %s", r.Raw)
	}
}

func TestLeftoverSwapAloneDoesNotBlockWork(t *testing.T) {
	s := Sample{CPUs: 16, MemoryBytes: 64 * gib, PressureLevel: 1, FreePercent: 79, WiredBytes: 8 * gib,
		SwapUsedBytes: 34 * gib, Load1: 40, Load5: 60, DataFreeBytes: 55 * gib}
	if r := Assess(s, DefaultLimits()); r.Raw != LevelOK {
		t.Fatalf("swap left over after pressure passed must not hold the queue (2026-10-04 lesson); got %s %v", r.Raw, r.Reasons())
	}
}

func observed(level string, streak int) State {
	st := State{}
	st.init()
	st.Level, st.Streak, st.UpdatedAt = level, streak, t0
	return st
}

func TestOverloadedRefusesEveryKind(t *testing.T) {
	st := observed(LevelOverloaded, 1)
	for _, kind := range Kinds {
		if d := Decide(kind, "x", "", Sample{}, Reading{}, st, DefaultLimits(), t0); d.Admit {
			t.Fatalf("%s admitted while overloaded", kind)
		}
	}
}

func TestBusyMachineRunsOneSimulatorAtATime(t *testing.T) {
	l := DefaultLimits()
	cpuBusy := Reading{Signals: []Signal{{Name: "cpu_load", Dimension: "cpu", Level: LevelBusy, Words: "load"}}}
	st := observed(LevelBusy, 3)
	if d := Decide("simulator", "a", "", Sample{}, cpuBusy, st, l, t0); !d.Admit {
		t.Fatalf("with no simulator running, one must start even when busy: %s", d.Why)
	}
	one := Sample{Simulators: []Simulator{{UDID: udidA}}}
	if d := Decide("simulator", "b", "", one, cpuBusy, st, l, t0); d.Admit {
		t.Fatal("a second simulator must wait while the machine is busy")
	}
	if d := Decide("simulator", "a", udidA, one, cpuBusy, st, l, t0); !d.Admit {
		t.Fatalf("reusing the already-running device adds nothing and must start: %s", d.Why)
	}
	if d := Decide("agent", "c", "", one, cpuBusy, st, l, t0); !d.Admit {
		t.Fatalf("CPU-only load must not starve agent work: %s", d.Why)
	}
	memBusy := Reading{Signals: []Signal{{Name: "memory_free", Dimension: "memory", Level: LevelBusy, Words: "mem"}}}
	if d := Decide("agent", "c", "", one, memBusy, st, l, t0); d.Admit {
		t.Fatal("a new agent must wait while memory is tight")
	}
	if d := Decide("maintenance", "m", "", Sample{}, cpuBusy, st, l, t0); d.Admit {
		t.Fatal("maintenance scans wait while the CPU is busy")
	}
	if d := Decide("maintenance", "m", "", Sample{}, memBusy, st, l, t0); d.Admit {
		t.Fatal("maintenance waits while memory is tight: low disk from swap is a memory problem")
	}
	diskOnly := Reading{Signals: []Signal{{Name: "disk_free", Dimension: "disk", Level: LevelBusy, Words: "disk"}}}
	if d := Decide("maintenance", "m", "", Sample{}, diskOnly, st, l, t0); !d.Admit {
		t.Fatalf("disk-only pressure must let disk cleanup run: %s", d.Why)
	}
}

func TestOKMachineCapsCountsAndSpacesStarts(t *testing.T) {
	l := DefaultLimits()
	st := observed(LevelOK, 5)
	three := Sample{Simulators: []Simulator{{UDID: udidA}, {UDID: udidB}, {UDID: udidC}}}
	if d := Decide("simulator", "x", "", three, Reading{}, st, l, t0); d.Admit {
		t.Fatal("three running simulators is the default cap")
	}
	st.LastAdmit["simulator"] = t0.Add(-20 * time.Second)
	d := Decide("simulator", "x", "", Sample{}, Reading{}, st, l, t0)
	if d.Admit || d.RetryAfterSeconds < 39 || d.RetryAfterSeconds > 41 {
		t.Fatalf("a start 20 s after the last one must wait about 40 s: %+v", d)
	}
	if d := Decide("simulator", "x", "", Sample{}, Reading{}, st, l, t0.Add(41*time.Second)); !d.Admit {
		t.Fatalf("after the spacing passes it starts: %s", d.Why)
	}
}

func TestRecoveryLetsWorkBackOneAtATimeInsteadOfRelaunchingEverything(t *testing.T) {
	l := DefaultLimits()
	home := t.TempDir()
	over := incidentSample()
	ok := Sample{CPUs: 16, MemoryBytes: 64 * gib, PressureLevel: 1, FreePercent: 70, WiredBytes: 8 * gib, Load1: 30, Load5: 60, DataFreeBytes: 60 * gib}
	st, err := UpdateState(home, func(st *State) error { st.Observe(Assess(over, l), over, l, t0); return nil })
	if err != nil || st.Level != LevelOverloaded || st.Incident == nil {
		t.Fatalf("overload must open an incident: %+v %v", st, err)
	}
	at := t0.Add(2 * time.Minute)
	st, _ = UpdateState(home, func(st *State) error { st.Observe(Assess(ok, l), ok, l, at); return nil })
	if st.Level != LevelRecovering {
		t.Fatalf("right after overload the level must be recovering, got %s", st.Level)
	}
	admitted := 0
	for i := 0; i < 5; i++ {
		now := at.Add(time.Duration(i) * 15 * time.Second)
		var d Decision
		_, _ = UpdateState(home, func(st *State) error {
			d = Decide("simulator", fmt.Sprintf("waiter-%d", i), "", Sample{}, Reading{}, *st, l, now)
			return recordDecision(home, st, d)
		})
		if d.Admit {
			admitted++
		}
	}
	if admitted != 1 {
		t.Fatalf("five waiters polling during recovery: exactly one may start, got %d", admitted)
	}
	var agent Decision
	_, _ = UpdateState(home, func(st *State) error {
		agent = Decide("agent", "lane", "", ok, Assess(ok, l), *st, l, at)
		return nil
	})
	if agent.Admit {
		t.Fatal("agents wait during recovery too")
	}
	later := t0.Add(time.Duration(l.CooldownMinutes+1) * time.Minute)
	st, _ = UpdateState(home, func(st *State) error { st.Observe(Assess(ok, l), ok, l, later); return nil })
	if st.Level != LevelOK || st.Incident != nil || st.ClosedIncident == nil || st.ClosedIncident.MaxSims != 7 {
		t.Fatalf("after the cooldown the level is ok and the incident closes with its peak: %+v", st)
	}
}

func TestStreakCountsSpacedChecksNotPolls(t *testing.T) {
	l := DefaultLimits()
	st := State{}
	busy := Reading{Raw: LevelBusy}
	for i := 0; i < 10; i++ {
		st.Observe(busy, Sample{}, l, t0.Add(time.Duration(i)*5*time.Second))
	}
	if st.Streak != 2 {
		t.Fatalf("ten polls 5 s apart over 45 s are two spaced checks, got streak %d", st.Streak)
	}
}

func simState(level string, streak int, undriven map[string]time.Duration, now time.Time) State {
	st := observed(level, streak)
	for udid, d := range undriven {
		st.Undriven[udid] = now.Add(-d)
	}
	return st
}

func actionsOf(steps []Step) map[string][]string {
	out := map[string][]string{}
	for _, s := range steps {
		out[s.Action] = append(out[s.Action], s.Target)
	}
	return out
}

func TestIdleSimulatorIsShutDownOnlyAfterItsIdleWindow(t *testing.T) {
	l := DefaultLimits()
	idle := Sample{Simulators: []Simulator{{UDID: udidA, Name: "A", BootedSeconds: 7200}}}
	st := simState(LevelOK, 5, map[string]time.Duration{udidA: 10 * time.Minute}, t0)
	if steps := Plan(context.Background(), idle, Reading{}, st, l, nil, t0); len(steps) != 0 {
		t.Fatalf("10 idle minutes on an ok machine is not enough: %+v", steps)
	}
	st = simState(LevelOK, 5, map[string]time.Duration{udidA: 31 * time.Minute}, t0)
	steps := Plan(context.Background(), idle, Reading{}, st, l, nil, t0)
	if got := actionsOf(steps)[ActionSimulatorShutdown]; len(got) != 1 || got[0] != udidA || steps[0].Rollback != "xcrun simctl boot "+udidA {
		t.Fatalf("31 idle minutes: shut it down with a boot rollback: %+v", steps)
	}
	st = simState(LevelBusy, l.PressureTicks, map[string]time.Duration{udidA: 4 * time.Minute}, t0)
	if got := actionsOf(Plan(context.Background(), idle, Reading{}, st, l, nil, t0))[ActionSimulatorShutdown]; len(got) != 1 {
		t.Fatalf("under sustained pressure a 4-minute idle device goes: %+v", got)
	}
	st = simState(LevelBusy, 1, map[string]time.Duration{udidA: 4 * time.Minute}, t0)
	if got := actionsOf(Plan(context.Background(), idle, Reading{}, st, l, nil, t0))[ActionSimulatorShutdown]; len(got) != 0 {
		t.Fatalf("one busy check is not sustained pressure: %+v", got)
	}
}

func TestHeldSimulatorsSurviveEvenSustainedOverloadAndOldestKeepsGoing(t *testing.T) {
	l := DefaultLimits()
	s := Sample{Simulators: []Simulator{
		{UDID: udidA, Name: "old", BootedSeconds: 7200, Holder: "lane-a"},
		{UDID: udidB, Name: "new", BootedSeconds: 60, Holder: "lane-b"},
		{UDID: udidC, Name: "mid", BootedSeconds: 600, Drivers: []string{"xcodebuild(5)"}},
	}}
	if steps := Plan(context.Background(), s, Reading{}, observed(LevelBusy, 9), l, nil, t0); len(steps) != 0 {
		t.Fatalf("busy never stops held or driven devices: %+v", steps)
	}
	if steps := Plan(context.Background(), s, Reading{}, observed(LevelOverloaded, 1), l, nil, t0); len(steps) != 0 {
		t.Fatalf("one overloaded check is not sustained: %+v", steps)
	}
	swap := Reading{Signals: []Signal{{Name: "swap_used", Dimension: "memory", Level: LevelOverloaded, Words: "9.6 GB of swap is in use"}}}
	steps := Plan(context.Background(), s, swap, observed(LevelOverloaded, l.OverloadTicks), l, nil, t0)
	got := actionsOf(steps)[ActionSimulatorShutdown]
	if len(got) != 1 || got[0] != udidC {
		t.Fatalf("sustained memory overload stops the driven device and never the held one: %v", got)
	}
	if !strings.Contains(steps[0].Why, "in use by xcodebuild(5)") || !strings.Contains(steps[0].Why, "9.6 GB of swap") {
		t.Fatalf("a stopped driven device names its driver and the harm that outweighed it: %q", steps[0].Why)
	}
	kept := HeldBack(s, observed(LevelOverloaded, l.OverloadTicks), l)
	if len(kept) != 2 || !strings.Contains(kept[1], "held by lane-b") {
		t.Fatalf("containment records every held device it kept: %v", kept)
	}
}

func TestLaw_Contain_LoadAloneNeverStopsADeviceInUse(t *testing.T) {
	l := DefaultLimits()
	s := Sample{Simulators: []Simulator{
		{UDID: udidA, Name: "old", BootedSeconds: 7200},
		{UDID: udidB, Name: "held", BootedSeconds: 60, Holder: "release-qa"},
		{UDID: udidC, Name: "driven", BootedSeconds: 300, Drivers: []string{"xcodebuild(5)"}},
		{UDID: udidX, Name: "spare", BootedSeconds: 600},
	}}
	cpu := Reading{Signals: []Signal{{Name: "cpu_load", Dimension: "cpu", Level: LevelOverloaded, Words: "load is 450 on 16 cores"}}}
	for streak := l.OverloadTicks; streak <= l.OverloadTicks+5; streak++ {
		got := actionsOf(Plan(context.Background(), s, cpu, observed(LevelOverloaded, streak), l, nil, t0))[ActionSimulatorShutdown]
		if len(got) != 1 || got[0] != udidX {
			t.Fatalf("streak %d: CPU load alone stops only the device no job uses, never one a job holds or drives: %v", streak, got)
		}
	}
	for _, harm := range []Signal{
		{Name: "memory_pressure", Dimension: "memory", Level: LevelOverloaded, Words: "kernel memory pressure is critical"},
		{Name: "disk_free", Dimension: "disk", Level: LevelOverloaded, Words: "4.0 GB is free on the internal disk"},
		{Name: "slow_probe", Dimension: "responsiveness", Level: LevelOverloaded, Words: "the machine did not answer in time"},
	} {
		r := Reading{Signals: append([]Signal{harm}, cpu.Signals...)}
		got := actionsOf(Plan(context.Background(), s, r, observed(LevelOverloaded, l.OverloadTicks), l, nil, t0))[ActionSimulatorShutdown]
		if len(got) != 2 || got[0] != udidX || got[1] != udidC {
			t.Fatalf("%s overload stops the spare and driven devices, never the held one: %v", harm.Dimension, got)
		}
	}
}

func TestLaw_Contain_NeverStopsADeviceAJobHolds(t *testing.T) {
	locks := t.TempDir()
	writeLock(t, locks, "sim-"+udidB, "release-lane", 107, "sim:"+udidB)
	clock := t0
	s := testProbe(newRunner(udidA, udidB), locks, &clock).Sample(context.Background())
	l := DefaultLimits()
	harm := Reading{Signals: []Signal{
		{Name: "slow_probe", Dimension: "responsiveness", Level: LevelOverloaded, Words: "the machine did not answer in time: top fseventsd"},
		{Name: "memory_pressure", Dimension: "memory", Level: LevelOverloaded, Words: "kernel memory pressure is critical"},
		{Name: "disk_free", Dimension: "disk", Level: LevelOverloaded, Words: "4.0 GB is free on the internal disk"},
	}}
	for streak := l.OverloadTicks; streak <= l.OverloadTicks+5; streak++ {
		for _, step := range Plan(context.Background(), s, harm, observed(LevelOverloaded, streak), l, nil, t0) {
			if step.Action == ActionSimulatorShutdown && step.Target == udidB {
				t.Fatalf("streak %d: a device whose sim lock a live job holds must never be stopped: %+v", streak, step)
			}
		}
	}
}

func TestOrphanHelperIsStoppedOnlyWhenItsDeviceIsGone(t *testing.T) {
	l := DefaultLimits()
	helper := func(udid string, age int64) Process {
		return Process{PID: 77, PPID: 1, ElapsedSeconds: age, Path: "/opt/tool/bin/idb_companion", Args: "/opt/tool/bin/idb_companion --udid " + udid}
	}
	st := observed(LevelOK, 1)
	booted := Sample{Simulators: []Simulator{{UDID: udidA, Holder: "x"}}}
	cases := []struct {
		proc Process
		want int
	}{{helper(udidX, 1200), 1}, {helper(udidA, 1200), 0}, {helper(udidX, 120), 0}}
	for i, c := range cases {
		s := booted
		s.Processes = []Process{c.proc}
		if got := len(actionsOf(Plan(context.Background(), s, Reading{}, st, l, nil, t0))[ActionHelperTerminate]); got != c.want {
			t.Fatalf("case %d: want %d helper stops, got %d", i, c.want, got)
		}
	}
}

func hogSample(name, path string, uid int) Sample {
	return Sample{Processes: []Process{{PID: 104, UID: uid, CPU: 99.7, ElapsedSeconds: 86400, Path: path, Args: path}}}
}

func TestOnlyConfiguredCPUHogsAreDemotedAndOnlyUnderCPULoad(t *testing.T) {
	l := DefaultLimits()
	uid := os.Getuid()
	cpuBusy := Reading{Signals: []Signal{{Dimension: "cpu", Level: LevelBusy}}}
	run := func(s Sample, level string, r Reading) []string {
		st := observed(level, 3)
		base := s.Processes[0].ElapsedSeconds
		for i := 0; i <= l.HogTicks; i++ {
			s.Processes[0].ElapsedSeconds = base + int64(i*60)
			st.trackHogs(s, l, t0.Add(time.Duration(i)*time.Minute))
		}
		return actionsOf(Plan(context.Background(), s, r, st, l, nil, t0.Add(time.Duration(l.HogTicks)*time.Minute)))[ActionProcessBackground]
	}
	renderer := hogSample("r", "/Applications/Example.app/Helpers/Example Helper (Renderer)", uid)
	if got := run(renderer, LevelBusy, cpuBusy); len(got) != 1 {
		t.Fatalf("a renderer spinning for %d checks under CPU load is demoted: %v", l.HogTicks, got)
	}
	if got := run(renderer, LevelOK, Reading{}); len(got) != 0 {
		t.Fatalf("an ok machine demotes nothing: %v", got)
	}
	if got := run(hogSample("b", "/Applications/Xcode.app/usr/bin/xcodebuild", uid), LevelBusy, cpuBusy); len(got) != 0 {
		t.Fatalf("builds are work, not hogs: %v", got)
	}
	if got := run(hogSample("w", "/System/Library/CoreServices/WindowServer Renderer", uid), LevelBusy, cpuBusy); len(got) != 0 {
		t.Fatalf("protected processes are never demoted: %v", got)
	}
	if got := run(hogSample("o", "/Applications/Other.app/Renderer", uid+1), LevelBusy, cpuBusy); len(got) != 0 {
		t.Fatalf("another user's process is never demoted: %v", got)
	}
}

type fakeModels struct {
	loaded   []string
	unloaded []string
}

func (f *fakeModels) Loaded(context.Context, ModelServer) ([]string, error) { return f.loaded, nil }
func (f *fakeModels) Unload(_ context.Context, _ ModelServer, m string) error {
	f.unloaded = append(f.unloaded, m)
	return nil
}

func TestLoadedModelsAreUnloadedWhenWiredMemoryOverloads(t *testing.T) {
	l := DefaultLimits()
	l.ModelServers = []ModelServer{{Name: "local", BaseURL: "http://model.invalid", Unload: []string{"big-model"}}}
	models := &fakeModels{loaded: []string{"big-model", "small-embedder"}}
	wired := Reading{Signals: []Signal{{Name: "memory_wired", Dimension: "memory", Level: LevelOverloaded}}}
	got := actionsOf(Plan(context.Background(), Sample{}, wired, observed(LevelOverloaded, 1), l, models, t0))[ActionModelUnload]
	if len(got) != 1 || got[0] != "big-model" {
		t.Fatalf("wired overload unloads only the listed model at once, never the small embedder other callers reload: %v", got)
	}
	if got := actionsOf(Plan(context.Background(), Sample{}, Reading{}, observed(LevelBusy, 9), l, models, t0))[ActionModelUnload]; len(got) != 0 {
		t.Fatalf("busy leaves models to their own guard: %v", got)
	}
}

type fakeExec struct{ done []Step }

func (f *fakeExec) Do(_ context.Context, s Step) error {
	f.done = append(f.done, s)
	return nil
}

func initHome(t *testing.T) string {
	t.Helper()
	h := filepath.Join(t.TempDir(), "home")
	if err := home.Init(h, "test", t0); err != nil {
		t.Fatal(err)
	}
	return h
}

func openWork(t *testing.T, h string) string {
	t.Helper()
	store, err := work.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	w, err := store.Create(work.CreateInput{Owner: "automation:test", State: "ready", SuccessPredicate: "contain overload"}, t0)
	if err != nil {
		t.Fatal(err)
	}
	return w.ID
}

func TestApplyRecordsIntentDecisionAndReceiptForEveryStep(t *testing.T) {
	h := initHome(t)
	workID := openWork(t, h)
	ex := &fakeExec{}
	step := shutdownStep(Simulator{UDID: udidA, Name: "A"}, "idle")
	outs, err := Apply(context.Background(), h, workID, []Step{step}, ex, func() time.Time { return t0 })
	if err != nil || len(outs) != 1 || outs[0].Result != "done" || len(ex.done) != 1 {
		t.Fatalf("apply: %+v %v", outs, err)
	}
	if outs[0].Decision != "allow_with_obligations" {
		t.Fatalf("a local reversible step is allowed with obligations, got %s", outs[0].Decision)
	}
	store, err := eventstore.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{outs[0].ActionID, outs[0].DecisionID, outs[0].ReceiptID} {
		rec, err := store.Read(id)
		if err != nil || len(rec.Bytes) == 0 {
			t.Fatalf("%s not recorded: %v", id, err)
		}
	}
	rec, _ := store.Read(outs[0].ReceiptID)
	var receipt struct {
		Outcome string `json:"outcome"`
		IDs     struct {
			WorkID string `json:"work_id"`
		} `json:"ids"`
	}
	if err := json.Unmarshal(rec.Bytes, &receipt); err != nil || receipt.Outcome != "completed" || receipt.IDs.WorkID != workID {
		t.Fatalf("receipt must be completed and bound to the work item: %s", rec.Bytes)
	}
	if lines := tailJSONL[Outcome](filepath.Join(Dir(h), "actions.ndjson"), 5); len(lines) != 1 || lines[0].ReceiptID != outs[0].ReceiptID {
		t.Fatalf("the plain action log must name the receipt: %+v", lines)
	}
}

func TestAutonomyHaltStopsContainmentAndLeavesAReceipt(t *testing.T) {
	h := initHome(t)
	if err := policy.WriteAutonomyHalt(h, policy.AutonomyHalt{DisabledClasses: map[string]string{"local_reversible": "operator drill"}}); err != nil {
		t.Fatal(err)
	}
	ex := &fakeExec{}
	outs, err := Apply(context.Background(), h, openWork(t, h), []Step{shutdownStep(Simulator{UDID: udidA, Name: "A"}, "idle")}, ex, func() time.Time { return t0 })
	if err != nil || len(outs) != 1 || outs[0].Result != "refused_by_policy" || len(ex.done) != 0 || outs[0].ReceiptID == "" {
		t.Fatalf("a halted class must not act and must still leave a receipt: %+v %v", outs, err)
	}
}

func TestApplyNeedsAnOpenWorkItem(t *testing.T) {
	h := initHome(t)
	ex := &fakeExec{}
	steps := []Step{shutdownStep(Simulator{UDID: udidA, Name: "A"}, "idle")}
	for _, id := range []string{" ", "work_does_not_exist"} {
		if _, err := Apply(context.Background(), h, id, steps, ex, time.Now); err == nil {
			t.Fatalf("containment against %q must refuse", id)
		}
	}
	if len(ex.done) != 0 {
		t.Fatal("nothing may run without an open work item")
	}
}

func TestContainTickEndToEndClosesTheIncidentWithAFinding(t *testing.T) {
	h := initHome(t)
	workID := openWork(t, h)
	clock := t0
	r := newRunner(udidA)
	r.out["ps pid=,a"] = strings.Replace(psArgsOut(), "with-lock sim:"+udidA, "idle", 1)
	l := DefaultLimits()
	ex := &fakeExec{}
	svc := Service{Home: h, Limits: l, Exec: ex, Now: func() time.Time { return clock }, Sleep: func(d time.Duration) { clock = clock.Add(d) },
		Probe: Probe{Runner: r, LocksDir: t.TempDir(), DataVolume: "/"}}
	svc.Probe.Now = svc.Now
	svc.Probe.Sleep = svc.Sleep
	rep, err := svc.Contain(context.Background(), true, workID)
	if err != nil || len(rep.Steps) != 1 || rep.Steps[0].Action != ActionHelperTerminate || rep.Steps[0].Target != "103" {
		t.Fatalf("first tick stops only the orphan helper; the idle device is just noticed: %+v %v", rep.Steps, err)
	}
	ex.done = nil
	r.out["sysctl"] = strings.Replace(sysctlText(), "{ 198.02 292.39 431.13 }", "{ 600.0 700.0 400.0 }", 1)
	for i := 0; i < 4; i++ {
		clock = clock.Add(time.Minute)
		r.vm = []string{vmStatOut(476438, 1000)}
		if rep, err = svc.Contain(context.Background(), true, workID); err != nil {
			t.Fatal(err)
		}
	}
	if rep.State.Level != LevelOverloaded || rep.State.Incident == nil {
		t.Fatalf("load 600 on 16 cores is overloaded: %+v", rep.State)
	}
	if got := actionsOf(ex.done)[ActionSimulatorShutdown]; len(got) != 1 || got[0] != udidA {
		t.Fatalf("sustained overload shuts the idle device exactly once: %+v", ex.done)
	}
	r.out["sysctl"] = strings.Replace(sysctlText(), "{ 198.02 292.39 431.13 }", "{ 20.0 40.0 60.0 }", 1)
	r.out["xcrun"] = simctlOut()
	clock = clock.Add(time.Duration(l.CooldownMinutes+1) * time.Minute)
	rep, err = svc.Contain(context.Background(), true, workID)
	if err != nil || rep.Closed == nil {
		t.Fatalf("after the cooldown the incident closes: %+v %v", rep.State, err)
	}
	story := IncidentStory(*rep.Closed)
	if !strings.Contains(story, "shut down: simulator Lane Device A") || !strings.Contains(story, "load is 600") {
		t.Fatalf("the incident story must say what was wrong and what was done:\n%s", story)
	}
	entries, _ := filepath.Glob(filepath.Join(h, "observed", "findings", "*"))
	if len(entries) == 0 {
		t.Fatal("closing the incident must record one finding")
	}
	again, _ := svc.Contain(context.Background(), true, workID)
	if again.Closed != nil {
		t.Fatal("the same incident is reported once")
	}
}

func TestLimitsFileOverridesAndValidates(t *testing.T) {
	h := t.TempDir()
	if err := os.MkdirAll(filepath.Join(h, "config"), 0o700); err != nil {
		t.Fatal(err)
	}
	write := func(body string) {
		if err := os.WriteFile(LimitsPath(h), []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	write(`{"max_simulators": 2, "protected": ["RemoteDesk"], "pace_seconds": {"agent": 5}}`)
	l, err := LoadLimits(h)
	if err != nil || l.MaxSimulators != 2 || l.PaceSeconds["agent"] != 5 || l.PaceSeconds["simulator"] != 60 {
		t.Fatalf("override: %+v %v", l, err)
	}
	if !l.protected(Process{Path: "/Applications/RemoteDesk.app/RemoteDesk"}) || !l.protected(Process{Path: "/x/WindowServer"}) {
		t.Fatal("configured protected names add to the built-in ones")
	}
	write(`{"disk_busy_gb": 5, "disk_overloaded_gb": 10}`)
	if _, err := LoadLimits(h); err == nil {
		t.Fatal("an overloaded threshold looser than busy must be refused")
	}
}

func TestCLIExitCodes(t *testing.T) {
	var out, errOut strings.Builder
	if code := run([]string{"admit", "--holder", "x", "--home", t.TempDir()}, &out, &errOut); code != ExitUsage {
		t.Fatalf("admit without --kind is usage, got %d", code)
	}
	if code := run([]string{"contain", "--apply", "--home", t.TempDir()}, &out, &errOut); code != ExitUsage {
		t.Fatalf("contain --apply without --work is usage, got %d", code)
	}
	if code := run([]string{"admit", "--kind", "rocket", "--holder", "x", "--home", t.TempDir()}, &out, &errOut); code != ExitUsage {
		t.Fatalf("unknown kind is usage, got %d", code)
	}
}

func diskSample(freeGB int64) Sample {
	return Sample{PressureLevel: -1, FreePercent: -1, DataFreeBytes: freeGB * gib}
}

func TestDiskHoldStopsDiskHeavyWorkBeforeTheFloorAndNeverHoldsCleanup(t *testing.T) {
	l := DefaultLimits()
	if l.DiskHoldGB != 60 {
		t.Fatalf("default hold line = %v, want 60", l.DiskHoldGB)
	}
	st := observed(LevelOK, 5)
	low := diskSample(45)
	high := diskSample(61)
	for _, kind := range []string{"build", "go-test", "simulator"} {
		d := Decide(kind, "k2-test", "", low, Assess(low, l), st, l, t0)
		if d.Admit || !strings.Contains(d.Why, "45.0 GB free") || !strings.Contains(d.Why, "below 60 GB") || d.RetryAfterSeconds != 600 {
			t.Fatalf("%s at 45 GB free must wait and say why: %+v", kind, d)
		}
		if d := Decide(kind, "k2-test", "", high, Assess(high, l), st, l, t0); !d.Admit {
			t.Fatalf("%s at 61 GB free must start: %s", kind, d.Why)
		}
	}
	for _, kind := range []string{"agent", "browser", "model", "maintenance"} {
		if d := Decide(kind, "k2-test", "", low, Assess(low, l), st, l, t0); !d.Admit {
			t.Fatalf("%s must not wait for the disk hold: %s", kind, d.Why)
		}
	}
	unknown := Sample{DataFreeBytes: -1}
	if d := Decide("build", "k2-test", "", unknown, Assess(unknown, l), st, l, t0); !d.Admit {
		t.Fatalf("an unread disk must not hold builds: %s", d.Why)
	}
	off := l
	off.DiskHoldGB = 0
	if d := Decide("build", "k2-test", "", low, Assess(low, off), st, off, t0); !d.Admit {
		t.Fatalf("disk_hold_gb 0 turns the hold off: %s", d.Why)
	}
	bad := l
	bad.DiskHoldGB = 20
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "disk_hold_gb") {
		t.Fatalf("a hold line under disk_busy_gb must be refused: %v", err)
	}
}

func TestDiskBusyHoldsBuildsNotAgents(t *testing.T) {
	l := DefaultLimits()
	s := diskSample(25)
	r := Assess(s, l)
	st := observed(LevelBusy, 3)
	if d := Decide("agent", "worker", "", s, r, st, l, t0); !d.Admit {
		t.Fatalf("a worker that frees the disk must not wait because the disk is low: %s", d.Why)
	}
	if d := Decide("build", "b", "", s, r, st, l, t0); d.Admit {
		t.Fatal("a build must wait while the disk is under the hold line")
	}
}

func TestDiskOnlyOverloadStillLetsCleanupRun(t *testing.T) {
	l := DefaultLimits()
	s := diskSample(10)
	r := Assess(s, l)
	st := observed(LevelOverloaded, 2)
	if d := Decide("maintenance", "disk-cleanup", "", s, r, st, l, t0); !d.Admit {
		t.Fatalf("when only the disk is overloaded, cleanup must run: %s", d.Why)
	}
	for _, kind := range []string{"agent", "build", "simulator"} {
		if d := Decide(kind, "x", "", s, r, st, l, t0); d.Admit {
			t.Fatalf("%s admitted while overloaded", kind)
		}
	}
	both := Reading{Signals: append(r.Signals, Signal{Name: "memory_pressure", Dimension: "memory", Level: LevelOverloaded})}
	if d := Decide("maintenance", "disk-cleanup", "", s, both, st, l, t0); d.Admit {
		t.Fatal("maintenance must wait when memory is overloaded too")
	}
}
