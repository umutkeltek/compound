package machine

import (
	"fmt"
	"strings"
)

const (
	LevelOK         = "ok"
	LevelBusy       = "busy"
	LevelOverloaded = "overloaded"
	LevelRecovering = "recovering"
)

var levelRank = map[string]int{LevelOK: 0, LevelBusy: 1, LevelRecovering: 1, LevelOverloaded: 2}

type Signal struct {
	Name      string  `json:"name"`
	Dimension string  `json:"dimension"`
	Level     string  `json:"level"`
	Value     float64 `json:"value"`
	Words     string  `json:"words"`
}

type Reading struct {
	Raw        string   `json:"raw"`
	Signals    []Signal `json:"signals"`
	Simulators int      `json:"simulators"`
	Builds     int      `json:"builds"`
}

func (r Reading) Busy(dimension string) bool {
	for _, s := range r.Signals {
		if s.Dimension == dimension && s.Level != LevelOK {
			return true
		}
	}
	return false
}

func (r Reading) onlyDiskOverloaded() bool {
	disk := false
	for _, s := range r.Signals {
		if s.Level == LevelOverloaded {
			if s.Dimension != "disk" {
				return false
			}
			disk = true
		}
	}
	return disk
}

func (r Reading) Reasons() []string {
	var out []string
	for _, s := range r.Signals {
		if s.Level != LevelOK {
			out = append(out, s.Words)
		}
	}
	return out
}

func gb(b float64) float64 { return b / float64(gib) }

func Assess(s Sample, l Limits) Reading {
	r := Reading{Simulators: len(s.Simulators), Builds: s.Builds}
	add := func(name, dim string, value float64, level, words string) {
		r.Signals = append(r.Signals, Signal{Name: name, Dimension: dim, Value: value, Level: level, Words: words})
	}
	high := func(value, busy, over float64) string {
		switch {
		case over > 0 && value >= over:
			return LevelOverloaded
		case busy > 0 && value >= busy:
			return LevelBusy
		}
		return LevelOK
	}
	low := func(value, busy, over float64) string {
		switch {
		case value <= over:
			return LevelOverloaded
		case value <= busy:
			return LevelBusy
		}
		return LevelOK
	}
	if s.PressureLevel >= 0 {
		level := LevelOK
		switch {
		case s.PressureLevel >= 4:
			level = LevelOverloaded
		case s.PressureLevel >= 2:
			level = LevelBusy
		}
		add("memory_pressure", "memory", float64(s.PressureLevel), level,
			fmt.Sprintf("kernel memory pressure is %s", map[int]string{1: "normal", 2: "warning", 4: "critical"}[s.PressureLevel]))
	}
	if s.FreePercent >= 0 {
		add("memory_free", "memory", float64(s.FreePercent),
			low(float64(s.FreePercent), float64(l.FreePercentBusy), float64(l.FreePercentOverloaded)),
			fmt.Sprintf("%d%% of memory is free (busy at %d%%, overloaded at %d%%)", s.FreePercent, l.FreePercentBusy, l.FreePercentOverloaded))
	}
	if s.MemoryBytes > 0 && s.WiredBytes > 0 {
		ram := float64(s.MemoryBytes)
		add("memory_wired", "memory", gb(float64(s.WiredBytes)),
			high(float64(s.WiredBytes), l.WiredBusyFraction*ram, l.WiredOverloadedFraction*ram),
			fmt.Sprintf("%.1f GB of memory is wired and cannot be swapped (busy at %.0f GB, overloaded at %.0f GB)",
				gb(float64(s.WiredBytes)), gb(l.WiredBusyFraction*ram), gb(l.WiredOverloadedFraction*ram)))
		add("swap_used", "memory", gb(float64(s.SwapUsedBytes)),
			high(float64(s.SwapUsedBytes), l.SwapUsedBusyFraction*ram, l.SwapUsedOverloadedFraction*ram),
			fmt.Sprintf("%.1f GB of swap is in use and sits on the internal disk (busy at %.0f GB, overloaded at %.0f GB)",
				gb(float64(s.SwapUsedBytes)), gb(l.SwapUsedBusyFraction*ram), gb(l.SwapUsedOverloadedFraction*ram)))
	}
	mbps := s.SwapOutBytesPerSecond / float64(1<<20)
	add("swap_out", "memory", mbps, high(mbps, l.SwapOutBusyMBps, l.SwapOutOverloadedMBps),
		fmt.Sprintf("memory is being written to swap at %.1f MB/s (busy at %.0f, overloaded at %.0f)", mbps, l.SwapOutBusyMBps, l.SwapOutOverloadedMBps))
	if s.DataFreeBytes >= 0 {
		free := gb(float64(s.DataFreeBytes))
		add("disk_free", "disk", free, low(free, l.DiskBusyGB, l.DiskOverloadedGB),
			fmt.Sprintf("%.1f GB is free on the internal disk (busy at %.0f GB, overloaded at %.0f GB)", free, l.DiskBusyGB, l.DiskOverloadedGB))
	}
	if s.CPUs > 0 && s.Load1 > 0 {
		per := s.Load1 / float64(s.CPUs)
		level := high(per, l.LoadBusyPerCPU, 0)
		if per >= l.LoadOverloadedPerCPU && s.Load5/float64(s.CPUs) >= l.LoadBusyPerCPU {
			level = LevelOverloaded
		}
		add("cpu_load", "cpu", per, level,
			fmt.Sprintf("load is %.0f on %d cores, %.1f per core (busy at %.0f, overloaded at %.0f)", s.Load1, s.CPUs, per, l.LoadBusyPerCPU, l.LoadOverloadedPerCPU))
	}
	if len(s.Slow) > 0 {
		add("slow_probe", "responsiveness", float64(len(s.Slow)), LevelOverloaded,
			"the machine did not answer in time: "+strings.Join(s.Slow, ", "))
	}
	r.Raw = LevelOK
	for _, sig := range r.Signals {
		if levelRank[sig.Level] > levelRank[r.Raw] {
			r.Raw = sig.Level
		}
	}
	return r
}
