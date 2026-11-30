package runtimebinding

import (
	"context"
	"net"
	"net/http/httptest"
	"os"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestSleepingTCPHostIsExpectedOnlyWhenConfigured(t *testing.T) {
	server := httptest.NewServer(nil)
	address := server.Listener.Addr().String()
	server.Close()
	probe := RuntimeProbe{Kind: "tcp", Target: address, TimeoutMS: 500}
	if got := runProbe(context.Background(), probe, 0, time.Now()); got.Status != "fail" {
		t.Fatal(got)
	}
	probe.OnDemand = true
	if got := runProbe(context.Background(), probe, 0, time.Now()); got.Status != "ok" || !strings.Contains(got.Detail, "off by design") {
		t.Fatal(got)
	}
	probe.Target = "bad-address"
	if got := runProbe(context.Background(), probe, 0, time.Now()); got.Status != "fail" {
		t.Fatal(got)
	}
}

func TestSleepingHostErrors(t *testing.T) {
	for _, err := range []error{syscall.EHOSTDOWN, syscall.ETIMEDOUT, context.DeadlineExceeded, os.ErrDeadlineExceeded} {
		if !sleepingHostError(&net.OpError{Op: "dial", Net: "tcp", Err: err}) {
			t.Errorf("expected a sleeping host for %v", err)
		}
	}
	for _, err := range []error{nil, context.Canceled, &net.DNSError{IsTimeout: true}, syscall.EACCES} {
		if sleepingHostError(err) {
			t.Errorf("unexpected sleeping host for %v", err)
		}
	}
}
