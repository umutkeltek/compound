package machine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"syscall"
	"time"

	"compound/internal/home"
	"compound/internal/runtimebinding"
)

const fleetTTL = 3 * time.Minute

var sshAlias = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._-]{0,63}$`)

type Capacity struct {
	Cores  int     `json:"cores"`
	Load   float64 `json:"load_1m"`
	Memory int64   `json:"available_memory_bytes"`
	Disk   int64   `json:"free_disk_bytes"`
}

type FleetHost struct {
	probe      runtimebinding.RuntimeProbe
	SSHFailure string    `json:"ssh_failure,omitempty"`
	ID         string    `json:"id"`
	SSH        string    `json:"ssh"`
	GoTest     string    `json:"go_test_command,omitempty"`
	OnDemand   bool      `json:"on_demand,omitempty"`
	Attempt    time.Time `json:"attempted_at"`
	Since      time.Time `json:"first_attempt_at"`
	Reading    time.Time `json:"reading_at,omitzero"`
	*Capacity
	Status string `json:"status"`
	Age    int64  `json:"age_seconds"`
}

type Fleet []FleetHost

func fleetPath(root string) string { return filepath.Join(Dir(root), "fleet.json") }

func readFleet(root string, now time.Time) Fleet {
	if root == "" {
		return Fleet{}
	}
	f, err := os.Open(fleetPath(root))
	if err != nil {
		return Fleet{}
	}
	defer f.Close()
	const limit = 1 << 20
	data, err := io.ReadAll(io.LimitReader(f, limit+1))
	var fleet Fleet
	if err != nil || len(data) > limit || json.Unmarshal(data, &fleet) != nil {
		return Fleet{}
	}
	for i := range fleet {
		fleet[i].describe(now)
	}
	return fleet
}

func (h *FleetHost) describe(now time.Time) {
	basis := h.Reading
	if basis.IsZero() {
		basis = h.Since
	}
	h.Age = int64(now.Sub(basis).Seconds())
	switch {
	case now.Before(h.Attempt) || now.Sub(h.Attempt) > fleetTTL:
		h.Status = "stale"
	case h.Capacity != nil && h.Attempt.Equal(h.Reading):
		h.Status = "reachable"
	case h.SSHFailure != "":
		h.Status = h.SSHFailure
	case h.OnDemand:
		h.Status = "no answer (off by design, wakes on request)"
	default:
		h.Status = "no answer"
	}
}

func (h FleetHost) hasRoom() bool {
	return h.Status == "reachable" && h.Capacity != nil && h.GoTest != "" && h.Load < float64(h.Cores) && h.Memory >= 2<<30 && h.Disk >= 6<<30
}

func (h FleetHost) words() string {
	if strings.HasPrefix(h.Status, "no answer") {
		return fmt.Sprintf("%s for %d min", h.Status, h.Age/60)
	}
	return fmt.Sprintf("%s (%ds old)", h.Status, h.Age)
}

func (f Fleet) Text() string {
	var b strings.Builder
	b.WriteString("Fleet\n")
	if len(f) == 0 {
		b.WriteString("  No readings yet\n")
	}
	for _, h := range f {
		fmt.Fprintf(&b, "  %s: %s", h.ID, h.words())
		if h.Capacity != nil {
			fmt.Fprintf(&b, ", load %.2f/%d cores, %.1f GiB memory available, %.1f GiB disk free", h.Load, h.Cores, float64(h.Memory)/(1<<30), float64(h.Disk)/(1<<30))
		}
		b.WriteByte('\n')
	}
	return b.String()
}

func FleetLine(root string, now time.Time) string {
	fleet := readFleet(root, now)
	if len(fleet) == 0 {
		return ""
	}
	target := "local build admission"
	var states []string
	for _, h := range fleet {
		state := h.Status
		if h.hasRoom() {
			target = h.ID
			state = "room"
		} else if state == "reachable" && h.GoTest != "" {
			state = "busy"
		}
		states = append(states, h.ID+" "+state)
	}
	return "Go tests: " + target + " (compound machine admit --kind go-test --holder NAME). Fleet: " + strings.Join(states, ", ")
}

func refreshFleet(ctx context.Context, root string, now time.Time) error {
	b, err := runtimebinding.Load(filepath.Join(root, "runtime", "lan-hosts.yaml"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		return err
	}
	previous := map[string]FleetHost{}
	for _, h := range readFleet(root, now) {
		previous[h.ID] = h
	}
	fleet := Fleet{}
	for _, p := range b.RuntimeProbes {
		if p.FleetSSH == "" {
			continue
		}
		if !sshAlias.MatchString(p.FleetSSH) || !sshAlias.MatchString(p.ID) {
			return fmt.Errorf("invalid fleet host %q", p.ID)
		}
		h := previous[p.ID]
		if h.SSH != p.FleetSSH {
			h = FleetHost{ID: p.ID, SSH: p.FleetSSH, Since: now}
		}
		h.probe = p
		h.Attempt = now
		h.GoTest = p.GoTest
		h.OnDemand = p.OnDemand
		fleet = append(fleet, h)
	}
	if len(fleet) == 0 && len(previous) == 0 {
		return nil
	}
	var wg sync.WaitGroup
	for i := range fleet {
		h := &fleet[i]
		wg.Go(func() {
			capacity, reason := probeFleetHost(ctx, h.probe)
			h.SSHFailure = reason
			if capacity != nil {
				h.Capacity = capacity
				h.Reading = now
			}
			h.describe(now)
		})
	}
	wg.Wait()
	data, err := json.Marshal(fleet)
	if err != nil {
		return err
	}
	return home.WriteFileAtomic(fleetPath(root), data, 0600)
}

const capacityScript = `set -eu
export LC_ALL=C
case $(uname -s) in
 Linux)
  cores=$(getconf _NPROCESSORS_ONLN)
  load=$(cut -d ' ' -f1 /proc/loadavg)
  memory=$(awk '/^MemAvailable:/ {print $2}' /proc/meminfo)
  ;;
 Darwin)
  cores=$(sysctl -n hw.logicalcpu)
  load=$(sysctl -n vm.loadavg | awk '{print $2}')
  memory=$(vm_stat | awk 'NR==1 {size=$(NF-1)} /^Pages (free|inactive|speculative):/ {pages+=$NF} END {printf "%.0f", pages*size/1024}')
  ;;
 *) exit 1 ;;
esac
disk=$(df -Pk . | awk 'END {print $4}')
printf '%s %s %s %s\n' "$cores" "$load" "$memory" "$disk"`

func probeFleetHost(parent context.Context, probe runtimebinding.RuntimeProbe) (*Capacity, string) {
	ctx, cancel := context.WithTimeout(parent, 3*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, "ssh", "-T", "-o", "BatchMode=yes", "-o", "StrictHostKeyChecking=yes", "-o", "ConnectTimeout=2", "--", probe.FleetSSH, "/bin/sh -s")
	cmd.WaitDelay = 150 * time.Millisecond
	cmd.Stdin = strings.NewReader(capacityScript)
	data, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) && exit.ExitCode() == 255 {
			line := strings.TrimSpace(string(exit.Stderr))
			if strings.Contains(line, "Permission denied (") {
				if strings.Contains(line, "password") && postBootPortsClosed(ctx, probe) {
					return nil, "likely waiting at disk unlock"
				}
				return nil, "SSH key refused"
			}
		}
		return nil, ""
	}
	var c Capacity
	if n, err := fmt.Sscan(string(data), &c.Cores, &c.Load, &c.Memory, &c.Disk); n != 4 || err != nil || c.Cores <= 0 || c.Load < 0 || math.IsNaN(c.Load) || math.IsInf(c.Load, 0) || c.Memory < 0 || c.Disk < 0 || c.Disk > math.MaxInt64/1024 || c.Memory > math.MaxInt64/1024 {
		return nil, ""
	}
	c.Disk *= 1024
	c.Memory *= 1024
	return &c, ""
}

func postBootPortsClosed(ctx context.Context, probe runtimebinding.RuntimeProbe) bool {
	host, _, err := net.SplitHostPort(probe.Target)
	if err != nil || len(probe.DiskUnlockPorts) == 0 {
		return false
	}
	var dialer net.Dialer
	for _, port := range probe.DiskUnlockPorts {
		if port < 1 || port > 65535 {
			return false
		}
		conn, err := dialer.DialContext(ctx, "tcp", net.JoinHostPort(host, strconv.Itoa(port)))
		if err == nil {
			conn.Close()
			return false
		}
		if !errors.Is(err, syscall.ECONNREFUSED) {
			return false
		}
	}
	return true
}

func placeGoTest(local Decision, fleet Fleet, last map[string]time.Time) Decision {
	for _, h := range fleet {
		if h.hasRoom() && (last["go-test@"+h.ID].IsZero() || last["go-test@"+h.ID].Before(h.Reading)) {
			local.Admit = true
			local.RetryAfterSeconds = 0
			local.Target = h.ID
			local.Command = h.GoTest
			local.Why = "worker has room for Go tests"
			return local
		}
	}
	local.Target = "local"
	return local
}
