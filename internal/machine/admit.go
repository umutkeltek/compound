package machine

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

type Decision struct {
	Target            string    `json:"target,omitempty"`
	Command           string    `json:"command,omitempty"`
	At                time.Time `json:"at"`
	Kind              string    `json:"kind"`
	Holder            string    `json:"holder"`
	Device            string    `json:"device,omitempty"`
	Admit             bool      `json:"admit"`
	Level             string    `json:"level"`
	Why               string    `json:"why"`
	Reasons           []string  `json:"reasons,omitempty"`
	RetryAfterSeconds int       `json:"retry_after_seconds,omitempty"`
}

func validKind(kind string) bool {
	for _, k := range Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

func Decide(kind, holder, device string, s Sample, r Reading, st State, l Limits, now time.Time) Decision {
	localKind := kind
	if kind == "go-test" {
		localKind = "build"
	}
	d := Decision{At: now, Kind: kind, Holder: holder, Device: device, Level: st.Level, Reasons: r.Reasons()}
	refuse := func(retry int, why string, args ...any) Decision {
		d.Why, d.RetryAfterSeconds = fmt.Sprintf(why, args...), retry
		return d
	}
	if !validKind(kind) {
		return refuse(0, "unknown kind %q; use one of %s", kind, strings.Join(Kinds, ", "))
	}
	if st.Level == LevelOverloaded && !(kind == "maintenance" && r.onlyDiskOverloaded()) {
		return refuse(120, "the machine is overloaded; wait until it recovers")
	}
	strained := st.Level == LevelBusy || st.Level == LevelRecovering
	memoryTight := r.Busy("memory") || st.Level == LevelRecovering
	if localKind == "build" || localKind == "simulator" {
		if free := gb(float64(s.DataFreeBytes)); s.DataFreeBytes > 0 && l.DiskHoldGB > 0 && free < l.DiskHoldGB {
			return refuse(600, "the internal disk has %.1f GB free; builds, Go tests on this Mac and test phones wait below %.0f GB so the disk keeps room before its floor (the disk guard frees space every 15 minutes)",
				free, l.DiskHoldGB)
		}
	}
	reuse := kind == "simulator" && device != "" && s.Booted(device)
	switch localKind {
	case "simulator":
		count, limit := len(s.Simulators), l.MaxSimulators
		if reuse {
			count--
		}
		if strained {
			limit = 1
		}
		if count >= limit {
			return refuse(60, "%d simulator(s) already running; the limit is %d while the machine is %s", count, limit, st.Level)
		}
	case "build":
		limit := l.MaxBuilds
		if strained {
			limit = 1
		}
		if s.Builds >= limit {
			return refuse(60, "%d build(s) already running; the limit is %d while the machine is %s", s.Builds, limit, st.Level)
		}
	case "agent", "browser", "model":
		if strained && memoryTight {
			return refuse(90, "memory or disk is tight (%s); a new %s would add to it", st.Level, kind)
		}
	case "maintenance":
		if strained && (r.Busy("cpu") || r.Busy("memory") || r.Busy("responsiveness") || st.Level == LevelRecovering) {
			return refuse(300, "maintenance waits while CPU or memory is strained (machine %s)", st.Level)
		}
	}
	if !reuse {
		if pace := time.Duration(l.pace(localKind, strained)) * time.Second; pace > 0 {
			if last, ok := st.LastAdmit[localKind]; ok && now.Sub(last) < pace {
				left := pace - now.Sub(last)
				return refuse(int(left.Seconds())+1, "another %s started %s ago; starts are spaced %s apart so the machine can show the new load first",
					kind, now.Sub(last).Round(time.Second), pace)
			}
		}
	}
	d.Admit = true
	d.Why = fmt.Sprintf("room for one more %s (machine %s)", kind, st.Level)
	if reuse {
		d.Why = "the device is already running, so this adds no new simulator"
	}
	return d
}

func recordDecision(home string, st *State, d Decision) error {
	key := d.Kind + "|" + d.Holder
	if !d.Admit {
		if st.Incident != nil {
			st.Incident.Refusals++
		}
		if last, ok := st.LastRefusalLog[key]; ok && d.At.Sub(last) < 5*time.Minute {
			return nil
		}
		st.LastRefusalLog[key] = d.At
	} else {
		kind := d.Kind
		if d.Command != "" {
			kind = "go-test@" + d.Target
		} else if kind == "go-test" {
			kind = "build"
		}
		st.LastAdmit[kind] = d.At
		delete(st.LastRefusalLog, key)
	}
	return appendJSONL(filepath.Join(Dir(home), "admissions.ndjson"), d)
}

func appendJSONL(path string, v any) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	data, err := json.Marshal(v)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	_, err = f.Write(append(data, '\n'))
	return err
}
