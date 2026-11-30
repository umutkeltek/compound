package machine

import (
	"compound/internal/runtimebinding"
	"context"
	"fmt"
	"net"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestFleetDeadAndHungHostsHaveBoundedAge(t *testing.T) {
	root := t.TempDir()
	if err := os.Mkdir(filepath.Join(root, "runtime"), 0700); err != nil {
		t.Fatal(err)
	}
	config := "runtime_probes:\n  - {id: fast, fleet_ssh: fast, go_test_command: run-suite}\n  - {id: down, fleet_ssh: down}\n  - {id: slow, fleet_ssh: slow}\n"
	if err := os.WriteFile(filepath.Join(root, "runtime", "lan-hosts.yaml"), []byte(config), 0600); err != nil {
		t.Fatal(err)
	}
	bin := t.TempDir()
	fake := fmt.Sprintf("#!/bin/sh\ncase \" $* \" in *' slow '*) exec sleep 30;; *' down '*) exit 1;; *) echo '8 0.3 %d %d';; esac\n", 4<<20, 8<<20)
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte(fake), 0700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	start := time.Now()
	if err := refreshFleet(context.Background(), root, start); err != nil {
		t.Fatal(err)
	}
	if elapsed := time.Since(start); elapsed > 6*time.Second {
		t.Fatalf("hung host blocked collection for %s", elapsed)
	}
	f := readFleet(root, start)
	if len(f) != 3 || !f[0].hasRoom() || f[1].Status != "no answer" || f[2].Status != "no answer" {
		t.Fatalf("fleet %+v", f)
	}
	if !strings.Contains(FleetLine(root, start), "Go tests: fast") {
		t.Fatal(FleetLine(root, start))
	}
	later := start.Add(5 * time.Minute)
	if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\nexit 1\n"), 0700); err != nil {
		t.Fatal(err)
	}
	if err := refreshFleet(context.Background(), root, later); err != nil {
		t.Fatal(err)
	}
	f = readFleet(root, later)
	if f[0].hasRoom() || f[0].Capacity == nil || !strings.Contains(f.Text(), "no answer for 5 min") {
		t.Fatal(f.Text())
	}
	f = readFleet(root, later.Add(fleetTTL+time.Second))
	if f[0].Status != "stale" || f[0].hasRoom() {
		t.Fatal(f.Text())
	}
}

func TestGoPlacementRespectsBothMachines(t *testing.T) {
	worker := FleetHost{ID: "worker", Status: "reachable", GoTest: "run-suite", Capacity: &Capacity{Cores: 8, Load: 1, Memory: 4 << 30, Disk: 10 << 30}}
	local := Decide("go-test", "lane", "", Sample{Builds: 1}, Reading{}, observed(LevelBusy, 3), DefaultLimits(), t0)
	if d := placeGoTest(local, Fleet{worker}, nil); !d.Admit || d.Command != "run-suite" || d.Target != "worker" {
		t.Fatal(d)
	}
	if d := placeGoTest(local, Fleet{worker}, map[string]time.Time{"go-test@worker": t0}); d.Admit {
		t.Fatalf("same reading granted twice: %+v", d)
	}
	worker.Load = 8
	if d := placeGoTest(local, Fleet{worker}, nil); d.Admit || d.RetryAfterSeconds == 0 {
		t.Fatal(d)
	}
	worker.Load = 0
	worker.Status = "no answer"
	local = Decide("go-test", "lane", "", Sample{}, Reading{}, observed(LevelOK, 3), DefaultLimits(), t0)
	if d := placeGoTest(local, Fleet{worker}, nil); !d.Admit || d.Target != "local" || d.Command != "" {
		t.Fatal(d)
	}
}

func TestDiskUnlockRequiresRejectedKeyAndClosedServices(t *testing.T) {
	server := httptest.NewServer(nil)
	defer server.Close()
	addr := server.Listener.Addr().(*net.TCPAddr)
	probe := runtimebinding.RuntimeProbe{FleetSSH: "test-host", Target: addr.String(), DiskUnlockPorts: []int{addr.Port}}
	bin := t.TempDir()
	t.Setenv("PATH", bin+":"+os.Getenv("PATH"))
	writeSSH := func(message string) {
		t.Helper()
		if err := os.WriteFile(filepath.Join(bin, "ssh"), []byte("#!/bin/sh\necho '"+message+"' >&2\nexit 255\n"), 0700); err != nil {
			t.Fatal(err)
		}
	}
	check := func(want string) {
		t.Helper()
		c, got := probeFleetHost(context.Background(), probe)
		if c != nil || got != want {
			t.Fatalf("got %v/%q, want %q", c, got, want)
		}
	}
	writeSSH("test-host: Permission denied (publickey,password,keyboard-interactive).")
	check("SSH key refused")
	server.Close()
	check("likely waiting at disk unlock")
	writeSSH("test-host: Permission denied (publickey).")
	check("SSH key refused")
	writeSSH("Host key verification failed.")
	check("")
}
