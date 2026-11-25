package machine

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"
)

var ErrProbeTimeout = errors.New("probe timed out")

type Runner interface {
	Run(ctx context.Context, timeout time.Duration, name string, args ...string) (string, error)
}

type ExecRunner struct{}

func (ExecRunner) Run(ctx context.Context, timeout time.Duration, name string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	var out bytes.Buffer
	cmd.Stdout = &out
	err := cmd.Run()
	if ctx.Err() == context.DeadlineExceeded {
		return out.String(), ErrProbeTimeout
	}
	return out.String(), err
}

type Probe struct {
	Runner     Runner
	Now        func() time.Time
	Sleep      func(time.Duration)
	DataVolume string
	LocksDir   string
	Timeout    time.Duration
	SimTimeout time.Duration
}

func (p Probe) defaults() Probe {
	if p.Runner == nil {
		p.Runner = ExecRunner{}
	}
	if p.Now == nil {
		p.Now = time.Now
	}
	if p.Sleep == nil {
		p.Sleep = time.Sleep
	}
	if p.DataVolume == "" {
		p.DataVolume = "/System/Volumes/Data"
		if _, err := os.Stat(p.DataVolume); err != nil {
			p.DataVolume = "/"
		}
	}
	if p.Timeout <= 0 {
		p.Timeout = 15 * time.Second
	}
	if p.SimTimeout <= 0 {
		p.SimTimeout = 30 * time.Second
	}
	return p
}

func (p Probe) run(ctx context.Context, s *Sample, label string, timeout time.Duration, name string, args ...string) (string, bool) {
	out, err := p.Runner.Run(ctx, timeout, name, args...)
	if errors.Is(err, ErrProbeTimeout) {
		s.Slow = append(s.Slow, label)
		return "", false
	}
	if err != nil && strings.TrimSpace(out) == "" {
		s.Missing = append(s.Missing, label)
		return "", false
	}
	return out, true
}

func (p Probe) Sample(ctx context.Context) Sample {
	p = p.defaults()
	s := Sample{TakenAt: p.Now().UTC(), PressureLevel: -1, FreePercent: -1, DataFreeBytes: -1}
	first, firstOK := p.run(ctx, &s, "vm_stat", p.Timeout, "vm_stat")
	firstAt := p.Now()
	if out, ok := p.run(ctx, &s, "sysctl", p.Timeout, "sysctl", "hw.ncpu", "hw.memsize",
		"kern.memorystatus_vm_pressure_level", "kern.memorystatus_level", "vm.loadavg", "vm.swapusage"); ok {
		values := parseSysctl(out)
		s.CPUs, _ = strconv.Atoi(values["hw.ncpu"])
		s.MemoryBytes, _ = strconv.ParseInt(values["hw.memsize"], 10, 64)
		if v, err := strconv.Atoi(values["kern.memorystatus_vm_pressure_level"]); err == nil {
			s.PressureLevel = v
		}
		if v, err := strconv.Atoi(values["kern.memorystatus_level"]); err == nil {
			s.FreePercent = v
		}
		s.Load1, s.Load5, s.Load15, _ = parseLoad(values["vm.loadavg"])
		s.SwapUsedBytes, _ = parseSwapUsed(values["vm.swapusage"])
	}
	if out, ok := p.run(ctx, &s, "df", p.Timeout, "df", "-Pk", p.DataVolume); ok {
		if free, err := parseDFAvailable(out); err == nil {
			s.DataFreeBytes = free
		}
	}
	stats, statsOK := p.run(ctx, &s, "ps", p.Timeout, "ps", "-Ao", "pid=,ppid=,uid=,pcpu=,rss=,etime=,comm=")
	args, _ := p.run(ctx, &s, "ps args", p.Timeout, "ps", "-Ao", "pid=,args=")
	if statsOK {
		s.Processes = parseProcesses(stats, args)
	}
	if out, ok := p.run(ctx, &s, "simulator list", p.SimTimeout, "xcrun", "simctl", "list", "devices", "booted", "-j"); ok {
		if sims, err := parseBootedSimulators(out); err == nil {
			s.Simulators = sims
		} else {
			s.Missing = append(s.Missing, "simulator list")
		}
	}
	if wait := time.Second - p.Now().Sub(firstAt); firstOK && wait > 0 {
		p.Sleep(wait)
	}
	second, secondOK := p.run(ctx, &s, "vm_stat", p.Timeout, "vm_stat")
	secondAt := p.Now()
	if secondOK {
		if vm, err := parseVMStat(second); err == nil {
			s.WiredBytes = vm.Pages["wired down"] * vm.PageSize
			if firstOK {
				if before, err := parseVMStat(first); err == nil {
					if dt := secondAt.Sub(firstAt).Seconds(); dt > 0 {
						delta := vm.Pages["swapouts"] - before.Pages["swapouts"]
						if delta > 0 {
							s.SwapOutBytesPerSecond = float64(delta*vm.PageSize) / dt
						}
					}
				}
			}
		}
	}
	enrichSimulators(&s, readLocks(p.LocksDir))
	for _, proc := range s.Processes {
		if proc.Name() == "xcodebuild" {
			s.Builds++
		}
	}
	return s
}

type deviceLock struct {
	Label string
	PID   int
	Names []string
}

func readLocks(dir string) []deviceLock {
	if dir == "" {
		return nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil
	}
	var locks []deviceLock
	for _, e := range entries {
		if !e.IsDir() || !strings.HasSuffix(e.Name(), ".lock") {
			continue
		}
		path := filepath.Join(dir, e.Name())
		var meta struct {
			Label string   `json:"label"`
			PID   int      `json:"pid"`
			Names []string `json:"names"`
		}
		if data, err := os.ReadFile(filepath.Join(path, "meta.json")); err == nil {
			_ = json.Unmarshal(data, &meta)
		}
		if meta.PID == 0 {
			if data, err := os.ReadFile(filepath.Join(path, "pid")); err == nil {
				meta.PID, _ = strconv.Atoi(strings.TrimSpace(string(data)))
			}
		}
		name := strings.TrimSuffix(e.Name(), ".lock")
		if strings.HasPrefix(name, "sim-") {
			meta.Names = append(meta.Names, "sim:"+strings.TrimPrefix(name, "sim-"))
		}
		if meta.Label == "" {
			if data, err := os.ReadFile(filepath.Join(path, "owner")); err == nil {
				meta.Label = strings.Fields(string(data) + " ?")[0]
			}
		}
		locks = append(locks, deviceLock{Label: meta.Label, PID: meta.PID, Names: meta.Names})
	}
	return locks
}

func enrichSimulators(s *Sample, locks []deviceLock) {
	alive := map[int]bool{}
	for _, proc := range s.Processes {
		alive[proc.PID] = true
	}
	for i := range s.Simulators {
		sim := &s.Simulators[i]
		udid := strings.ToUpper(sim.UDID)
		for _, lock := range locks {
			if !alive[lock.PID] {
				continue
			}
			for _, n := range lock.Names {
				if strings.EqualFold(n, "sim:"+udid) {
					sim.Holder = lock.Label
					if sim.Holder == "" {
						sim.Holder = "pid " + strconv.Itoa(lock.PID)
					}
				}
			}
		}
		for _, proc := range s.Processes {
			upper := strings.ToUpper(proc.Args)
			if proc.Name() == "launchd_sim" && strings.Contains(upper, "/DEVICES/"+udid+"/") {
				sim.BootedSeconds = proc.ElapsedSeconds
				continue
			}
			if !drives(proc, udid, sim.Name) {
				continue
			}
			sim.Drivers = append(sim.Drivers, proc.Name()+"("+strconv.Itoa(proc.PID)+")")
		}
	}
}

func drives(proc Process, udid, name string) bool {
	upper := strings.ToUpper(proc.Args)
	if strings.Contains(upper, "/DEVICES/"+udid) || proc.Name() == "launchd_sim" {
		return false
	}
	if proc.Name() == "simctl" && strings.Contains(proc.Args, " list ") {
		return false
	}
	if proc.Name() == "idb_companion" && proc.PPID == 1 {
		return false
	}
	if strings.Contains(upper, udid) {
		return true
	}
	return name != "" && strings.Contains(proc.Args, "name="+name)
}
