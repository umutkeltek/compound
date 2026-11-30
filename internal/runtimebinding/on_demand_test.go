package runtimebinding

import (
	"context"
	"net/http/httptest"
	"strings"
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
