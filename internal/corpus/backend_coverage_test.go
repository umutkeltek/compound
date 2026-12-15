package corpus

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"testing"
	"time"
)

func TestIndexingHealthReportsCoverageCostAgeAndUnknownsWithoutIndexReads(t *testing.T) {
	hp := t.TempDir()
	now := time.Now().UTC()
	lane := LaneConfig{Lane: "fixture", SourceFamily: "fixture", Source: &SourceConfig{Root: t.TempDir(), Format: "markdown"}}
	dir := filepath.Dir(refreshPath(hp, lane))
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, status, checked, indexed, want string
		pending                              int
		cost                                 bool
	}{
		{"healthy", "ok", now.Add(-time.Minute).Format(time.RFC3339Nano), now.Add(-2 * time.Minute).Format(time.RFC3339Nano), "ready", 0, true},
		{"stale", "ok", now.Add(-time.Hour).Format(time.RFC3339Nano), now.Add(-time.Hour).Format(time.RFC3339Nano), "stale", 0, true},
		{"stale_index", "ok", now.Format(time.RFC3339Nano), now.Add(-time.Hour).Format(time.RFC3339Nano), "stale", 0, true},
		{"no_index_stamp", "ok", now.Format(time.RFC3339Nano), "", "stale", 0, false},
		{"failed", "index_failed", now.Format(time.RFC3339Nano), "", "degraded", 0, false},
		{"pending", "backfilling", now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano), "degraded", 7, true},
		{"unknown_clock", "ok", "invalid", "", "stale", 0, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			raw := map[string]any{"lane": "untrusted-identity", "status": tc.status, "checked_at": tc.checked, "indexed_at": tc.indexed, "pending_files": tc.pending}
			if tc.cost {
				raw["refresh_milliseconds"] = 42
				raw["body_bytes_read"] = 100
			}
			body, _ := json.Marshal(raw)
			if err := os.WriteFile(refreshPath(hp, lane), body, 0600); err != nil {
				t.Fatal(err)
			}
			_ = os.WriteFile(filepath.Join(dir, "vectors.json"), []byte("not vectors"), 0600)
			_ = os.WriteFile(filepath.Join(dir, "manifest.json"), []byte("not a manifest"), 0600)
			status, checks := indexingHealth(t.Context(), hp, []LaneConfig{lane}, now)
			if status != tc.want || len(checks) != 1 || checks[0].Lane != lane.Lane || checks[0].Status != tc.status {
				t.Fatalf("%s %+v", status, checks)
			}
			got := checks[0]
			if (got.RefreshMilliseconds != nil) != tc.cost || (got.CostStatus == "reported") != tc.cost {
				t.Fatalf("cost %+v", got)
			}
			if tc.indexed == "" && (got.IngestionLagSeconds != nil || got.IngestionLagStatus != "unknown") {
				t.Fatalf("invented age %+v", got)
			}
			if tc.name == "healthy" && (got.IngestionLagSeconds == nil || *got.IngestionLagSeconds != 120) {
				t.Fatalf("age %+v", got)
			}
		})
	}
	_ = os.Remove(refreshPath(hp, lane))
	if status, checks := indexingHealth(t.Context(), hp, []LaneConfig{lane}, now); status != "stale" || checks[0].Status != "never_refreshed" {
		t.Fatalf("%s %+v", status, checks)
	}
	_ = os.WriteFile(refreshPath(hp, lane), []byte("{broken"), 0600)
	if status, checks := indexingHealth(t.Context(), hp, []LaneConfig{lane}, now); status != "degraded" || checks[0].Status != "coverage_unavailable" {
		t.Fatalf("%s %+v", status, checks)
	}
}

func TestIndexingFailureNeverMakesHealthyBackendRecoverable(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			_, _ = w.Write([]byte("{\"models\":[{\"name\":\"fixture\"}]}"))
			return
		}
		_, _ = w.Write([]byte("{\"data\":[{\"embedding\":[1,2]}]}"))
	}))
	defer srv.Close()
	hp := t.TempDir()
	lane := LaneConfig{Lane: "fixture", SourceFamily: "fixture", Source: &SourceConfig{Root: t.TempDir(), Format: "markdown"},
		Embedder: EmbedderConfig{Provider: "ollama", Model: "fixture", Dims: 2, BaseURL: srv.URL}}
	_ = os.MkdirAll(filepath.Dir(refreshPath(hp, lane)), 0700)
	_ = os.WriteFile(refreshPath(hp, lane), []byte("{\"status\":\"index_failed\"}"), 0600)
	report := CheckBackends(context.Background(), hp, []LaneConfig{lane})
	if report.Status != "ready" || report.IndexingStatus != "degraded" || report.Backends[0].Status != "ready" {
		t.Fatalf("%+v", report)
	}
}

func TestIndexingHealthCarriesAllowedCaptureLimitsAndKeepsHardFailures(t *testing.T) {
	hp := t.TempDir()
	now := time.Now().UTC()
	fresh := now.Add(-time.Minute).Format(time.RFC3339Nano)
	old := now.Add(-time.Hour).Format(time.RFC3339Nano)
	lane := LaneConfig{Lane: "fixture", SourceFamily: "fixture", Source: &SourceConfig{Root: t.TempDir(), Format: "markdown"}}
	if err := os.MkdirAll(filepath.Dir(refreshPath(hp, lane)), 0700); err != nil {
		t.Fatal(err)
	}
	type tc struct {
		name, want string
		report     map[string]any
	}
	cases := []tc{
		{"deleted_sources", "ready", map[string]any{"status": "capture_incomplete", "missing_files": 28964, "refused_symlinks": 5}},
		{"oversized_and_deferred", "ready", map[string]any{"status": "capture_incomplete", "oversized_files": 1, "deferred_files": 2}},
		{"recheck_due_and_settling", "ready", map[string]any{"status": "ok", "reconcile_due_files": 1717, "settling_files": 22}},
		{"deleted_sources_stale_check", "stale", map[string]any{"status": "capture_incomplete", "missing_files": 3, "checked_at": old, "indexed_at": old}},
		{"deleted_sources_stale_index", "stale", map[string]any{"status": "capture_incomplete", "missing_files": 3, "indexed_at": old}},
		{"deleted_sources_with_backlog", "degraded", map[string]any{"status": "capture_incomplete", "missing_files": 3, "pending_files": 4}},
		{"deleted_sources_with_unembedded_chunks", "degraded", map[string]any{"status": "capture_incomplete", "missing_files": 3, "index_pending_chunks": 4}},
		{"unexplained_incomplete", "degraded", map[string]any{"status": "capture_incomplete"}},
		{"backfilling", "degraded", map[string]any{"status": "backfilling", "pending_files": 252, "reconcile_due_files": 4714}},
		{"unknown_status", "degraded", map[string]any{"status": "not_a_known_status", "missing_files": 3}},
	}
	for status := range hardRefreshStatuses {
		cases = append(cases, tc{"hard_" + status, "degraded", map[string]any{"status": status, "missing_files": 3}})
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			report := map[string]any{"checked_at": fresh, "indexed_at": fresh}
			for k, v := range c.report {
				report[k] = v
			}
			body, _ := json.Marshal(report)
			if err := os.WriteFile(refreshPath(hp, lane), body, 0600); err != nil {
				t.Fatal(err)
			}
			status, checks := indexingHealth(t.Context(), hp, []LaneConfig{lane}, now)
			if status != c.want || len(checks) != 1 || checks[0].Status != c.report["status"] {
				t.Fatalf("indexing %s, want %s: %+v", status, c.want, checks)
			}
			out, _ := json.Marshal(checks[0])
			var seen map[string]any
			if err := json.Unmarshal(out, &seen); err != nil {
				t.Fatal(err)
			}
			for _, key := range []string{"missing_files", "refused_symlinks", "oversized_files", "deferred_files", "reconcile_due_files", "settling_files", "pending_files"} {
				want, _ := c.report[key].(int)
				if got, ok := seen[key].(float64); !ok || int(got) != want {
					t.Fatalf("lane limit %s not carried in the open: %v want %d", key, seen[key], want)
				}
			}
		})
	}
}

func TestBackendHealthBoundsBlockedIndexReads(t *testing.T) {
	hp := t.TempDir()
	var lanes []LaneConfig
	for _, name := range []string{"blocked-open", "fresh", "blocked-read"} {
		lane := LaneConfig{Lane: name, Source: &SourceConfig{}, Embedder: EmbedderConfig{Provider: "fixture"}}
		lanes = append(lanes, lane)
		path := refreshPath(hp, lane)
		if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
			t.Fatal(err)
		}
		if name == "fresh" {
			body := `{"status":"empty","checked_at":"` + time.Now().UTC().Format(time.RFC3339Nano) + `"}`
			if err := os.WriteFile(path, []byte(body), 0600); err != nil {
				t.Fatal(err)
			}
			continue
		}
		if err := syscall.Mkfifo(path, 0600); err != nil {
			t.Fatal(err)
		}
		if name == "blocked-open" {
			t.Cleanup(func() {
				f, err := os.OpenFile(path, os.O_RDWR, 0)
				if err != nil {
					t.Fatal(err)
				}
				f.Close()
			})
		} else {
			writer, err := os.OpenFile(path, os.O_RDWR, 0)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { writer.Close() })
		}
	}

	ctx, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
	defer cancel()
	done := make(chan BackendHealth, 1)
	go func() { done <- CheckBackends(ctx, hp, lanes) }()
	select {
	case report := <-done:
		if report.Status != "ready" || report.IndexingStatus != "degraded" || report.IndexingRecheck ||
			len(report.IndexingIssues) != 2 || len(report.Indexing) != 3 || report.Indexing[1].Freshness != "fresh" {
			t.Fatalf("%+v", report)
		}
		for i, pos := range []int{0, 2} {
			check := report.Indexing[pos]
			if check.Status != "coverage_unavailable" || !strings.Contains(check.Problem, filepath.Dir(refreshPath(hp, lanes[pos]))) ||
				!strings.Contains(check.Problem, "timed out") || report.IndexingIssues[i] != lanes[pos].Lane+": "+check.Problem {
				t.Fatalf("%+v", report)
			}
		}
	case <-time.After(2 * time.Second):
		t.Fatal("backend health blocked past the caller deadline")
	}
}
