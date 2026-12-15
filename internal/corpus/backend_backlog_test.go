package corpus

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const oneMoreFileThanAPassCaptures = 129

func backlogLane(t *testing.T) LaneConfig {
	t.Helper()
	lane := LaneConfig{Lane: "fixture", SourceFamily: "fixture", Privacy: "private",
		Embedder: EmbedderConfig{Provider: "ollama", Model: "synthetic", Dims: 3},
		Source:   &SourceConfig{Root: t.TempDir(), Format: "markdown"}}
	rewriteBacklogFixture(t, lane, 0)
	return lane
}

func rewriteBacklogFixture(t *testing.T, lane LaneConfig, round int) {
	t.Helper()
	for i := 0; i < oneMoreFileThanAPassCaptures; i++ {
		body := fmt.Sprintf("Note %d records that the cedar archive keeps recoverable history.%s", i, strings.Repeat(" Again.", round))
		if err := os.WriteFile(filepath.Join(lane.Source.Root, fmt.Sprintf("note-%03d.md", i)), []byte(body), 0600); err != nil {
			t.Fatal(err)
		}
	}
}

func backlogPass(t *testing.T, hp string, lane LaneConfig, at time.Time, during func()) Coverage {
	t.Helper()
	report := Refresh(context.Background(), hp, []LaneConfig{lane}, func(l LaneConfig) (Embedder, error) {
		if during != nil {
			during()
		}
		return &fakeEmbedder{identity: l.Embedder.Identity(), dim: 3}, nil
	}, at)
	if report.Failed() || len(report.Sources) != 1 {
		t.Fatalf("fixture pass failed: %+v", report)
	}
	return report.Sources[0]
}

func TestOnePassCarryOverIsNotDegraded(t *testing.T) {
	hp, lane, start := t.TempDir(), backlogLane(t), time.Now().UTC()
	lanes := []LaneConfig{lane}

	first := backlogPass(t, hp, lane, start, nil)
	if first.PendingFiles != 1 || first.Status != "backfilling" || first.BacklogSince != first.CheckedAt {
		t.Fatalf("first pass did not date its carry-over: pending=%d status=%s since=%q checked=%q", first.PendingFiles, first.Status, first.BacklogSince, first.CheckedAt)
	}
	overall, checks := indexingHealth(t.Context(), hp, lanes, start.Add(4*time.Minute))
	if overall != "ready" || checks[0].Problem != "" {
		t.Fatalf("a carry-over four minutes old read %s: %+v", overall, checks[0])
	}
	if checks[0].PendingFiles != 1 || checks[0].BacklogAgeSeconds == nil || *checks[0].BacklogAgeSeconds != 240 {
		t.Fatalf("the carry-over is not shown in the open: %+v", checks[0])
	}

	next := start.Add(5 * time.Minute)
	second := backlogPass(t, hp, lane, next, func() {
		overall, checks := indexingHealth(t.Context(), hp, lanes, next.Add(time.Second))
		if overall != "ready" || checks[0].Status != "refreshing" || checks[0].PendingFiles != 1 {
			t.Errorf("during the next pass: %s, %+v", overall, checks[0])
		}
	})
	if second.PendingFiles != 0 || second.Status != "ok" || second.BacklogSince != "" {
		t.Fatalf("second pass did not clear the carry-over: %+v", second)
	}
	overall, checks = indexingHealth(t.Context(), hp, lanes, next.Add(time.Second))
	if overall != "ready" || checks[0].BacklogSince != "" || checks[0].BacklogAgeSeconds != nil {
		t.Fatalf("after the backlog cleared: %s, %+v", overall, checks[0])
	}
}

func TestLastingBacklogStaysDegradedAndIsNamed(t *testing.T) {
	hp, lane, start := t.TempDir(), backlogLane(t), time.Now().UTC()
	lanes := []LaneConfig{lane}
	began := ""
	for round, offset := range []time.Duration{0, 50 * time.Minute, 100 * time.Minute, indexingBacklogGrace + time.Minute} {
		if round > 0 {
			rewriteBacklogFixture(t, lane, round)
		}
		at := start.Add(offset)
		pass := backlogPass(t, hp, lane, at, nil)
		if round == 0 {
			began = pass.BacklogSince
		}
		if pass.PendingFiles == 0 || pass.BacklogSince != began || began == "" {
			t.Fatalf("round %d lost the start of the backlog: pending=%d since=%q began=%q", round, pass.PendingFiles, pass.BacklogSince, began)
		}
		overall, checks := indexingHealth(t.Context(), hp, lanes, at.Add(time.Second))
		if offset <= indexingBacklogGrace {
			if overall != "ready" {
				t.Fatalf("round %d, backlog %s old, read %s: %+v", round, offset, overall, checks[0])
			}
			continue
		}
		want := fmt.Sprintf("backlog of %d files and 0 chunks not indexed for %d min (limit %d)", pass.PendingFiles, int(offset/time.Minute), int(indexingBacklogGrace/time.Minute))
		if overall != "degraded" || checks[0].Problem != want {
			t.Fatalf("lasting backlog read %s, problem %q, want %q", overall, checks[0].Problem, want)
		}
	}
}

func TestBacklogStartSurvivesFailedPassesOnly(t *testing.T) {
	at := time.Now().UTC()
	checked, earlier, later := at.Format(time.RFC3339Nano), at.Add(-time.Hour).Format(time.RFC3339Nano), at.Add(time.Hour).Format(time.RFC3339Nano)
	for _, tc := range []struct {
		name  string
		pass  Coverage
		prior string
		want  string
	}{
		{"first backlogged pass", Coverage{Status: "backfilling", PendingFiles: 1}, "", checked},
		{"backlog continues", Coverage{Status: "capture_incomplete", PendingFiles: 3}, earlier, earlier},
		{"unembedded chunks continue", Coverage{Status: "ok", IndexPendingChunks: 2}, earlier, earlier},
		{"backlog cleared", Coverage{Status: "ok"}, earlier, ""},
		{"limits without backlog", Coverage{Status: "capture_incomplete", MissingFiles: 9}, earlier, ""},
		{"failed pass counted nothing", Coverage{Status: "capture_failed"}, earlier, earlier},
		{"failed pass, no earlier backlog", Coverage{Status: "index_failed"}, "", ""},
		{"unreadable start", Coverage{Status: "backfilling", PendingFiles: 1}, "yesterday", checked},
		{"start after this pass", Coverage{Status: "backfilling", PendingFiles: 1}, later, checked},
	} {
		t.Run(tc.name, func(t *testing.T) {
			tc.pass.CheckedAt = checked
			if got := backlogStart(tc.pass, tc.prior); got != tc.want {
				t.Fatalf("backlogStart = %q, want %q", got, tc.want)
			}
		})
	}
}

func TestIndexingHealthExcusesOnlyADatedRecentBacklog(t *testing.T) {
	hp, now := t.TempDir(), time.Now().UTC()
	lane := LaneConfig{Lane: "fixture", SourceFamily: "fixture", Source: &SourceConfig{Root: t.TempDir(), Format: "markdown"}}
	if err := os.MkdirAll(filepath.Dir(refreshPath(hp, lane)), 0700); err != nil {
		t.Fatal(err)
	}
	stamp := func(age time.Duration) string { return now.Add(-age).Format(time.RFC3339Nano) }
	fresh, limit := stamp(time.Minute), indexingBacklogGrace
	for _, tc := range []struct {
		name, want, problem string
		report              map[string]any
	}{
		{"alarm of 12-05", "ready", "", map[string]any{"status": "capture_incomplete", "missing_files": 29112, "refused_symlinks": 5, "pending_files": 1, "settling_files": 5, "backlog_since": stamp(4 * time.Minute)}},
		{"backfill inside the limit", "ready", "", map[string]any{"status": "backfilling", "pending_files": 105, "backlog_since": stamp(74 * time.Minute)}},
		{"chunks inside the limit", "ready", "", map[string]any{"status": "ok", "index_pending_chunks": 4, "backlog_since": stamp(10 * time.Minute)}},
		{"at the limit", "ready", "", map[string]any{"status": "backfilling", "pending_files": 2, "backlog_since": stamp(limit)}},
		{"past the limit", "degraded", "backlog of 44 files and 0 chunks not indexed for 121 min (limit 120)", map[string]any{"status": "backfilling", "pending_files": 44, "backlog_since": stamp(limit + time.Minute)}},
		{"start not recorded", "degraded", "backlog of 1 files and 0 chunks not indexed since an unrecorded time", map[string]any{"status": "capture_incomplete", "missing_files": 3, "pending_files": 1}},
		{"start unreadable", "degraded", "backlog of 0 files and 6 chunks not indexed since an unrecorded time", map[string]any{"status": "ok", "index_pending_chunks": 6, "backlog_since": "yesterday"}},
		{"start in the future", "degraded", "backlog of 1 files and 0 chunks not indexed since an unrecorded time", map[string]any{"status": "backfilling", "pending_files": 1, "backlog_since": now.Add(time.Hour).Format(time.RFC3339Nano)}},
		{"backlog status without a count", "degraded", "the refresh reports a backlog and counts none", map[string]any{"status": "backfilling", "backlog_since": stamp(time.Minute)}},
		{"hard failure with a recent backlog", "degraded", `the last refresh ended "index_failed"`, map[string]any{"status": "index_failed", "index_pending_chunks": 3, "backlog_since": stamp(time.Minute)}},
		{"hard failure with a lasting backlog", "degraded", `the last refresh ended "capture_failed"; backlog of 2 files and 0 chunks not indexed for 180 min (limit 120)`, map[string]any{"status": "capture_failed", "pending_files": 2, "backlog_since": stamp(3 * time.Hour)}},
		{"unexplained limit with a recent backlog", "degraded", "capture is incomplete and the refresh names no limit", map[string]any{"status": "capture_incomplete", "pending_files": 1, "backlog_since": stamp(time.Minute)}},
		{"stale index with a recent backlog", "stale", "last successful index was 60 min ago (limit 15)", map[string]any{"status": "backfilling", "pending_files": 1, "backlog_since": stamp(time.Minute), "indexed_at": stamp(time.Hour)}},
		{"leftover start without a backlog", "ready", "", map[string]any{"status": "ok", "backlog_since": stamp(9 * time.Hour)}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			report := map[string]any{"checked_at": fresh, "indexed_at": fresh}
			for k, v := range tc.report {
				report[k] = v
			}
			body, _ := json.Marshal(report)
			if err := os.WriteFile(refreshPath(hp, lane), body, 0600); err != nil {
				t.Fatal(err)
			}
			overall, checks := indexingHealth(t.Context(), hp, []LaneConfig{lane}, now)
			if overall != tc.want || checks[0].Problem != tc.problem {
				t.Fatalf("indexing %s, problem %q; want %s, %q: %+v", overall, checks[0].Problem, tc.want, tc.problem, checks[0])
			}
			backlog := checks[0].PendingFiles > 0 || checks[0].PendingChunks > 0
			if !backlog && (checks[0].BacklogSince != "" || checks[0].BacklogAgeSeconds != nil) {
				t.Fatalf("a lane without a backlog shows a backlog start: %+v", checks[0])
			}
		})
	}
}

func TestBackendHealthNamesTheLaneThatIsNotReady(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/tags" {
			_, _ = w.Write([]byte(`{"models":[{"name":"fixture"}]}`))
			return
		}
		_, _ = w.Write([]byte(`{"data":[{"embedding":[1,2]}]}`))
	}))
	defer srv.Close()
	hp, now := t.TempDir(), time.Now().UTC()
	lanes := []LaneConfig{}
	write := func(name string, report map[string]any) {
		lane := LaneConfig{Lane: name, SourceFamily: name, Source: &SourceConfig{Root: t.TempDir(), Format: "markdown"},
			Embedder: EmbedderConfig{Provider: "ollama", Model: "fixture", Dims: 2, BaseURL: srv.URL}}
		lanes = append(lanes, lane)
		report["checked_at"], report["indexed_at"] = now.Format(time.RFC3339Nano), now.Format(time.RFC3339Nano)
		body, _ := json.Marshal(report)
		if err := os.MkdirAll(filepath.Dir(refreshPath(hp, lane)), 0700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(refreshPath(hp, lane), body, 0600); err != nil {
			t.Fatal(err)
		}
	}
	write("steady", map[string]any{"status": "ok"})
	write("catching-up", map[string]any{"status": "backfilling", "pending_files": 3, "backlog_since": now.Add(-10 * time.Minute).Format(time.RFC3339Nano)})
	report := CheckBackends(context.Background(), hp, lanes)
	if report.Status != "ready" || report.IndexingStatus != "ready" || report.IndexingIssues == nil || len(report.IndexingIssues) != 0 {
		t.Fatalf("a clearing backlog raised an issue: %s %s %q", report.Status, report.IndexingStatus, report.IndexingIssues)
	}
	write("behind", map[string]any{"status": "backfilling", "pending_files": 7, "backlog_since": now.Add(-5 * time.Hour).Format(time.RFC3339Nano)})
	write("broken", map[string]any{"status": "capture_failed"})
	report = CheckBackends(context.Background(), hp, lanes)
	want := []string{"behind: backlog of 7 files and 0 chunks not indexed for 300 min (limit 120)", `broken: the last refresh ended "capture_failed"`}
	if report.Status != "ready" || report.IndexingStatus != "degraded" || strings.Join(report.IndexingIssues, "|") != strings.Join(want, "|") {
		t.Fatalf("issues %q, want %q (%s %s)", report.IndexingIssues, want, report.Status, report.IndexingStatus)
	}
}

func TestBackendHealthRechecksOnlyAgeWithoutKnownBacklog(t *testing.T) {
	hp := t.TempDir()
	now := time.Now().UTC()
	old := now.Add(-21 * time.Minute).Format(time.RFC3339Nano)
	lane := LaneConfig{Lane: "notes", SourceFamily: "notes", Source: &SourceConfig{}, Embedder: EmbedderConfig{Provider: "remote"}}
	path := refreshPath(hp, lane)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name  string
		state Coverage
		want  bool
	}{
		{"idle", Coverage{Status: "ok", CheckedAt: old, IndexedAt: old}, true},
		{"empty", Coverage{Status: "empty", CheckedAt: old}, true},
		{"allowed limit", Coverage{Status: "capture_incomplete", MissingFiles: 3, CheckedAt: old, IndexedAt: old}, true},
		{"waiting files", Coverage{Status: "backfilling", PendingFiles: 2, BacklogSince: old, CheckedAt: old, IndexedAt: old}, false},
		{"waiting chunks", Coverage{Status: "ok", IndexPendingChunks: 1, BacklogSince: old, CheckedAt: old, IndexedAt: old}, false},
		{"failed", Coverage{Status: "index_failed", CheckedAt: old, IndexedAt: old}, false},
		{"missing check time", Coverage{Status: "ok", IndexedAt: old}, false},
		{"missing index time", Coverage{Status: "ok", CheckedAt: old}, false},
		{"current", Coverage{Status: "ok", CheckedAt: now.Format(time.RFC3339Nano), IndexedAt: now.Format(time.RFC3339Nano)}, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			data, err := json.Marshal(tc.state)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, data, 0600); err != nil {
				t.Fatal(err)
			}
			report := CheckBackends(context.Background(), hp, []LaneConfig{lane})
			data, err = json.Marshal(report)
			if err != nil {
				t.Fatal(err)
			}
			var wire struct {
				Recheck bool `json:"indexing_recheck"`
			}
			if err := json.Unmarshal(data, &wire); err != nil {
				t.Fatal(err)
			}
			if wire.Recheck != tc.want {
				t.Fatalf("recheck = %v, want %v (%v)", wire.Recheck, tc.want, report.IndexingIssues)
			}
		})
	}
}
