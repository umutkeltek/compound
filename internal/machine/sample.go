package machine

import (
	"encoding/json"
	"errors"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"time"
)

type Simulator struct {
	UDID          string   `json:"udid"`
	Name          string   `json:"name"`
	BootedSeconds int64    `json:"booted_seconds"`
	Holder        string   `json:"holder,omitempty"`
	Drivers       []string `json:"drivers,omitempty"`
}

func (s Simulator) Held() bool   { return s.Holder != "" }
func (s Simulator) Driven() bool { return len(s.Drivers) > 0 }

type Process struct {
	PID            int     `json:"pid"`
	PPID           int     `json:"ppid"`
	UID            int     `json:"uid"`
	CPU            float64 `json:"cpu"`
	RSSKB          int64   `json:"rss_kb"`
	ElapsedSeconds int64   `json:"elapsed_seconds"`
	Path           string  `json:"path"`
	Args           string  `json:"args"`
}

func (p Process) Name() string { return filepath.Base(p.Path) }

func (p Process) StartUnix(now time.Time) int64 {
	return now.Add(-time.Duration(p.ElapsedSeconds) * time.Second).Unix()
}

func sameStart(a, b int64) bool { return a-b <= 90 && b-a <= 90 }

type Sample struct {
	TakenAt               time.Time        `json:"taken_at"`
	CPUs                  int              `json:"cpus"`
	MemoryBytes           int64            `json:"memory_bytes"`
	PressureLevel         int              `json:"pressure_level"`
	FreePercent           int              `json:"free_percent"`
	WiredBytes            int64            `json:"wired_bytes"`
	SwapUsedBytes         int64            `json:"swap_used_bytes"`
	SwapOutBytesPerSecond float64          `json:"swap_out_bytes_per_second"`
	Load1                 float64          `json:"load1"`
	Load5                 float64          `json:"load5"`
	Load15                float64          `json:"load15"`
	DataFreeBytes         int64            `json:"data_free_bytes"`
	Simulators            []Simulator      `json:"simulators"`
	Builds                int              `json:"builds"`
	Processes             []Process        `json:"-"`
	Footprints            map[string]int64 `json:"footprints,omitempty"`
	InputIdleSeconds      int64            `json:"input_idle_seconds"`
	Missing               []string         `json:"missing,omitempty"`
	Slow                  []string         `json:"slow,omitempty"`
}

const gib = int64(1) << 30

func clock(t time.Time, layout string) string { return t.In(time.Now().Location()).Format(layout) }

func (s Sample) process(name string) (Process, bool) {
	for _, p := range s.Processes {
		if p.Name() == name {
			return p, true
		}
	}
	return Process{}, false
}

func (s Sample) Booted(udid string) bool {
	for _, sim := range s.Simulators {
		if strings.EqualFold(sim.UDID, udid) {
			return true
		}
	}
	return false
}

type vmStat struct {
	PageSize int64
	Pages    map[string]int64
}

var pageSizeRE = regexp.MustCompile(`page size of (\d+) bytes|page size (\d+) bytes`)

func parseVMStat(out string) (vmStat, error) {
	stat := vmStat{Pages: map[string]int64{}}
	for i, line := range strings.Split(out, "\n") {
		if i == 0 {
			if m := pageSizeRE.FindStringSubmatch(line); m != nil {
				raw := m[1]
				if raw == "" {
					raw = m[2]
				}
				stat.PageSize, _ = strconv.ParseInt(raw, 10, 64)
			}
			continue
		}
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		value = strings.TrimSuffix(strings.TrimSpace(value), ".")
		n, err := strconv.ParseInt(value, 10, 64)
		if err != nil {
			continue
		}
		key = strings.ToLower(strings.Trim(strings.TrimSpace(key), `"`))
		key = strings.TrimPrefix(key, "pages ")
		stat.Pages[key] = n
	}
	if stat.PageSize <= 0 {
		return stat, errors.New("vm_stat: no page size")
	}
	if _, ok := stat.Pages["wired down"]; !ok {
		return stat, errors.New("vm_stat: no wired pages")
	}
	return stat, nil
}

func parseSysctl(out string) map[string]string {
	values := map[string]string{}
	for _, line := range strings.Split(out, "\n") {
		key, value, ok := strings.Cut(line, ":")
		if !ok {
			continue
		}
		values[strings.TrimSpace(key)] = strings.TrimSpace(value)
	}
	return values
}

func parseLoad(value string) (float64, float64, float64, error) {
	fields := strings.Fields(strings.NewReplacer("{", " ", "}", " ").Replace(value))
	if len(fields) < 3 {
		return 0, 0, 0, errors.New("loadavg: want three numbers")
	}
	var out [3]float64
	for i := 0; i < 3; i++ {
		f, err := strconv.ParseFloat(fields[i], 64)
		if err != nil {
			return 0, 0, 0, err
		}
		out[i] = f
	}
	return out[0], out[1], out[2], nil
}

var swapUsedRE = regexp.MustCompile(`used\s*=\s*([0-9.]+)([KMGT])`)

func parseSwapUsed(value string) (int64, error) {
	m := swapUsedRE.FindStringSubmatch(value)
	if m == nil {
		return 0, errors.New("swapusage: no used field")
	}
	f, err := strconv.ParseFloat(m[1], 64)
	if err != nil {
		return 0, err
	}
	scale := map[string]float64{"K": 1 << 10, "M": 1 << 20, "G": 1 << 30, "T": 1 << 40}[m[2]]
	return int64(f * scale), nil
}

func parseDFAvailable(out string) (int64, error) {
	lines := strings.Split(strings.TrimSpace(out), "\n")
	if len(lines) < 2 {
		return 0, errors.New("df: no data line")
	}
	fields := strings.Fields(lines[len(lines)-1])
	if len(fields) < 4 {
		return 0, errors.New("df: short data line")
	}
	kb, err := strconv.ParseInt(fields[3], 10, 64)
	if err != nil {
		return 0, err
	}
	return kb << 10, nil
}

func parseElapsed(value string) int64 {
	value = strings.TrimSpace(value)
	var days int64
	if d, rest, ok := strings.Cut(value, "-"); ok {
		days, _ = strconv.ParseInt(d, 10, 64)
		value = rest
	}
	parts := strings.Split(value, ":")
	var total int64
	for _, part := range parts {
		n, err := strconv.ParseInt(part, 10, 64)
		if err != nil {
			return -1
		}
		total = total*60 + n
	}
	return days*86400 + total
}

func parseProcesses(stats, args string) []Process {
	byPID := map[int]*Process{}
	var order []int
	for _, line := range strings.Split(stats, "\n") {
		fields := strings.Fields(line)
		if len(fields) < 7 {
			continue
		}
		pid, err := strconv.Atoi(fields[0])
		if err != nil {
			continue
		}
		ppid, _ := strconv.Atoi(fields[1])
		uid, _ := strconv.Atoi(fields[2])
		cpu, _ := strconv.ParseFloat(fields[3], 64)
		rss, _ := strconv.ParseInt(fields[4], 10, 64)
		p := &Process{PID: pid, PPID: ppid, UID: uid, CPU: cpu, RSSKB: rss, ElapsedSeconds: parseElapsed(fields[5]),
			Path: strings.Join(fields[6:], " ")}
		byPID[pid] = p
		order = append(order, pid)
	}
	for _, line := range strings.Split(args, "\n") {
		line = strings.TrimLeft(line, " ")
		pidText, rest, ok := strings.Cut(line, " ")
		if !ok {
			continue
		}
		pid, err := strconv.Atoi(pidText)
		if err != nil {
			continue
		}
		if p := byPID[pid]; p != nil {
			p.Args = strings.TrimSpace(rest)
		}
	}
	out := make([]Process, 0, len(order))
	for _, pid := range order {
		p := byPID[pid]
		if p.Args == "" {
			p.Args = p.Path
		}
		out = append(out, *p)
	}
	return out
}

type simctlDevice struct {
	UDID  string `json:"udid"`
	Name  string `json:"name"`
	State string `json:"state"`
}

func parseBootedSimulators(out string) ([]Simulator, error) {
	var doc struct {
		Devices map[string][]simctlDevice `json:"devices"`
	}
	if err := json.Unmarshal([]byte(out), &doc); err != nil {
		return nil, err
	}
	var sims []Simulator
	for _, devices := range doc.Devices {
		for _, d := range devices {
			if d.State == "Booted" && d.UDID != "" {
				sims = append(sims, Simulator{UDID: d.UDID, Name: d.Name, BootedSeconds: -1})
			}
		}
	}
	sort.Slice(sims, func(i, j int) bool { return sims[i].UDID < sims[j].UDID })
	return sims, nil
}
