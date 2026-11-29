package activity

import (
	"os"
	"strings"
	"testing"
	"time"
)

func TestDrainRetriesPublicationWithoutAppendingTwice(t *testing.T) {
	homePath := newTestHome(t)
	now := time.Now().UTC()
	cfg := enableSensor(t, homePath, now)
	day := now.Format("2006-01-02")
	spool := writeSpool(t, []Event{
		evAt(1, now.Format(time.RFC3339), KindAppActivated, "example.app", "Example"),
	})
	blocked := SpanPath(homePath, day)
	if err := os.MkdirAll(blocked, 0o700); err != nil {
		t.Fatal(err)
	}
	if _, err := Drain(homePath, spool, cfg, "work_retry_example", now); err == nil {
		t.Fatal("expected span publication failure")
	}
	if _, err := Sweep(homePath, now); err == nil {
		t.Fatal("sweep accepted a pending drain")
	}
	if err := os.Remove(blocked); err != nil {
		t.Fatal(err)
	}
	report, err := Drain(homePath, spool, cfg, "work_retry_example", now)
	if err != nil || report.SegmentLinesAdded != 0 || len(report.DaysWritten) != 1 {
		t.Fatalf("drain retry failed: report=%+v err=%v", report, err)
	}
	body, err := os.ReadFile(SegmentPath(homePath, day))
	if err != nil || strings.Count(string(body), "\n") != 1 {
		t.Fatalf("retry duplicated the segment: %q, %v", body, err)
	}
	if _, err := os.Stat(drainJournalPath(homePath)); !os.IsNotExist(err) {
		t.Fatalf("completed journal remains: %v", err)
	}
}

func TestDrainSerializesConcurrentConsumers(t *testing.T) {
	homePath := newTestHome(t)
	now := time.Now().UTC()
	cfg := enableSensor(t, homePath, now)
	spool := writeSpool(t, []Event{
		evAt(1, now.Format(time.RFC3339), KindAppActivated, "example.app", "Example"),
	})
	type run struct {
		report DrainReport
		err    error
	}
	results := make(chan run, 2)
	start := make(chan struct{})
	for range 2 {
		go func() {
			<-start
			report, err := Drain(homePath, spool, cfg, "work_concurrent_example", now)
			results <- run{report, err}
		}()
	}
	close(start)
	var added int
	for range 2 {
		run := <-results
		if run.err != nil {
			t.Fatal(run.err)
		}
		added += run.report.SegmentLinesAdded
	}
	body, err := os.ReadFile(SegmentPath(homePath, now.Format("2006-01-02")))
	if err != nil || added != 1 || strings.Count(string(body), "\n") != 1 {
		t.Fatalf("concurrent drain changed one event into %d appended entries: %q, %v", added, body, err)
	}
}
