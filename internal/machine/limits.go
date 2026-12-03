package machine

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

type ModelServer struct {
	Name    string   `json:"name"`
	BaseURL string   `json:"base_url"`
	KeyFile string   `json:"key_file,omitempty"`
	Unload  []string `json:"unload"`
}

type ServiceRestart struct {
	Name          string   `json:"name"`
	MaxGB         float64  `json:"max_gb"`
	UrgentGB      float64  `json:"urgent_gb"`
	QuietMinutes  int      `json:"quiet_minutes"`
	CooldownHours int      `json:"cooldown_hours"`
	Command       []string `json:"command"`
}

type Limits struct {
	MaxSimulators              int              `json:"max_simulators"`
	MaxBuilds                  int              `json:"max_builds"`
	FreePercentBusy            int              `json:"free_percent_busy"`
	FreePercentOverloaded      int              `json:"free_percent_overloaded"`
	WiredBusyFraction          float64          `json:"wired_busy_fraction"`
	WiredOverloadedFraction    float64          `json:"wired_overloaded_fraction"`
	SwapOutBusyMBps            float64          `json:"swap_out_busy_mb_per_second"`
	SwapOutOverloadedMBps      float64          `json:"swap_out_overloaded_mb_per_second"`
	SwapUsedBusyFraction       float64          `json:"swap_used_busy_fraction"`
	SwapUsedOverloadedFraction float64          `json:"swap_used_overloaded_fraction"`
	DiskBusyGB                 float64          `json:"disk_busy_gb"`
	DiskOverloadedGB           float64          `json:"disk_overloaded_gb"`
	DiskHoldGB                 float64          `json:"disk_hold_gb"`
	LoadBusyPerCPU             float64          `json:"load_busy_per_cpu"`
	LoadOverloadedPerCPU       float64          `json:"load_overloaded_per_cpu"`
	CooldownMinutes            int              `json:"cooldown_minutes"`
	PaceSeconds                map[string]int   `json:"pace_seconds"`
	BusyPaceSeconds            map[string]int   `json:"busy_pace_seconds"`
	IdleSimulatorMinutes       int              `json:"idle_simulator_minutes"`
	PressureSimulatorMinutes   int              `json:"pressure_simulator_minutes"`
	PressureTicks              int              `json:"pressure_ticks"`
	OverloadTicks              int              `json:"overload_ticks"`
	HelperOrphanMinutes        int              `json:"helper_orphan_minutes"`
	OrphanHelpers              []string         `json:"orphan_helpers"`
	HogCPUPercent              float64          `json:"hog_cpu_percent"`
	HogTicks                   int              `json:"hog_ticks"`
	HogNames                   []string         `json:"hog_names"`
	Protected                  []string         `json:"protected"`
	ModelServers               []ModelServer    `json:"model_servers"`
	ServiceRestarts            []ServiceRestart `json:"service_restarts"`
	LocksDir                   string           `json:"locks_dir"`
	DataVolume                 string           `json:"data_volume"`
}

var Kinds = []string{"simulator", "build", "go-test", "agent", "browser", "model", "maintenance"}

func DefaultLimits() Limits {
	return Limits{
		MaxSimulators:              3,
		MaxBuilds:                  2,
		FreePercentBusy:            25,
		FreePercentOverloaded:      12,
		WiredBusyFraction:          0.5,
		WiredOverloadedFraction:    0.7,
		SwapOutBusyMBps:            8,
		SwapOutOverloadedMBps:      64,
		SwapUsedBusyFraction:       0.75,
		SwapUsedOverloadedFraction: 1.25,
		DiskBusyGB:                 30,
		DiskOverloadedGB:           12,
		DiskHoldGB:                 60,
		LoadBusyPerCPU:             12,
		LoadOverloadedPerCPU:       30,
		CooldownMinutes:            10,
		PaceSeconds:                map[string]int{"simulator": 60, "build": 60, "agent": 20, "browser": 20, "model": 60, "maintenance": 300},
		BusyPaceSeconds:            map[string]int{"simulator": 180, "build": 180, "agent": 90, "browser": 90, "model": 300, "maintenance": 900},
		IdleSimulatorMinutes:       30,
		PressureSimulatorMinutes:   3,
		PressureTicks:              2,
		OverloadTicks:              2,
		HelperOrphanMinutes:        10,
		OrphanHelpers:              []string{"idb_companion"},
		HogCPUPercent:              90,
		HogTicks:                   10,
		HogNames:                   []string{"Renderer"},
		Protected:                  []string{"WindowServer", "loginwindow", "kernel_task", "launchd", "sshd", "screensharingd", "coreaudiod", "replayd", "Finder", "Dock", "SystemUIServer"},
	}
}

func LimitsPath(home string) string { return filepath.Join(home, "config", "machine.json") }

func LoadLimits(home string) (Limits, error) {
	limits := DefaultLimits()
	limits.LocksDir = filepath.Join(home, "locks")
	data, err := os.ReadFile(LimitsPath(home))
	if errors.Is(err, os.ErrNotExist) {
		return limits, nil
	}
	if err != nil {
		return limits, err
	}
	var override Limits
	if err := json.Unmarshal(data, &override); err != nil {
		return limits, fmt.Errorf("parse %s: %w", LimitsPath(home), err)
	}
	if err := json.Unmarshal(data, &limits); err != nil {
		return limits, fmt.Errorf("parse %s: %w", LimitsPath(home), err)
	}
	limits.PaceSeconds = mergeInts(DefaultLimits().PaceSeconds, override.PaceSeconds)
	limits.BusyPaceSeconds = mergeInts(DefaultLimits().BusyPaceSeconds, override.BusyPaceSeconds)
	limits.Protected = mergeStrings(DefaultLimits().Protected, override.Protected)
	if limits.LocksDir == "" {
		limits.LocksDir = filepath.Join(home, "locks")
	}
	return limits, limits.Validate()
}

func (l Limits) Validate() error {
	var problems []string
	if l.MaxSimulators < 1 || l.MaxBuilds < 1 {
		problems = append(problems, "max_simulators and max_builds must be at least 1")
	}
	if l.FreePercentOverloaded > l.FreePercentBusy {
		problems = append(problems, "free_percent_overloaded must not exceed free_percent_busy")
	}
	if l.DiskOverloadedGB > l.DiskBusyGB {
		problems = append(problems, "disk_overloaded_gb must not exceed disk_busy_gb")
	}
	if l.DiskHoldGB != 0 && l.DiskHoldGB < l.DiskBusyGB {
		problems = append(problems, "disk_hold_gb must be 0 (off) or at least disk_busy_gb")
	}
	if l.LoadOverloadedPerCPU < l.LoadBusyPerCPU || l.WiredOverloadedFraction < l.WiredBusyFraction ||
		l.SwapOutOverloadedMBps < l.SwapOutBusyMBps || l.SwapUsedOverloadedFraction < l.SwapUsedBusyFraction {
		problems = append(problems, "each overloaded threshold must be at or beyond its busy threshold")
	}
	if l.PressureTicks < 1 || l.OverloadTicks < 1 || l.HogTicks < 1 {
		problems = append(problems, "tick counts must be at least 1")
	}
	for _, r := range l.ServiceRestarts {
		if r.Name == "" || r.MaxGB <= 0 || len(r.Command) == 0 || r.CooldownHours < 1 || r.QuietMinutes < 0 ||
			(r.UrgentGB != 0 && r.UrgentGB < r.MaxGB) {
			problems = append(problems, fmt.Sprintf("service_restarts %q needs a name, max_gb > 0, a command, cooldown_hours >= 1 and urgent_gb of 0 or at least max_gb", r.Name))
		}
	}
	if len(problems) > 0 {
		return errors.New("machine limits: " + strings.Join(problems, "; "))
	}
	return nil
}

func (l Limits) serviceNames() []string {
	var names []string
	for _, r := range l.ServiceRestarts {
		names = append(names, r.Name)
	}
	return names
}

func (l Limits) pace(kind string, busy bool) int {
	if busy {
		return l.BusyPaceSeconds[kind]
	}
	return l.PaceSeconds[kind]
}

func (l Limits) protected(p Process) bool {
	for _, name := range l.Protected {
		if name != "" && strings.Contains(p.Path, name) {
			return true
		}
	}
	return false
}

func mergeInts(base, override map[string]int) map[string]int {
	out := map[string]int{}
	for k, v := range base {
		out[k] = v
	}
	for k, v := range override {
		out[k] = v
	}
	return out
}

func mergeStrings(base, extra []string) []string {
	seen := map[string]bool{}
	var out []string
	for _, s := range append(append([]string{}, base...), extra...) {
		if s != "" && !seen[s] {
			seen[s] = true
			out = append(out, s)
		}
	}
	return out
}
