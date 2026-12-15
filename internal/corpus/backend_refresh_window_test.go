package corpus

import (
	"context"
	"os"
	"path/filepath"
	"testing"
	"time"
)

func TestIndexingHealthDuringRefresh(t *testing.T) {
	now := time.Now().UTC()
	fresh := now.Add(-5 * time.Minute).Format(time.RFC3339Nano)
	old := now.Add(-time.Hour).Format(time.RFC3339Nano)
	for _, tc := range []struct {
		name  string
		prior Coverage
		want  string
	}{
		{"indexed", Coverage{Status: "ok", IndexedAt: fresh}, "ready"},
		{"limited", Coverage{Status: "capture_incomplete", IndexedAt: fresh, MissingFiles: 11}, "ready"},
		{"unexplained", Coverage{Status: "capture_incomplete", IndexedAt: fresh}, "degraded"},
		{"backlog", Coverage{Status: "ok", IndexedAt: fresh, IndexPendingChunks: 2}, "degraded"},
		{"failed", Coverage{Status: "index_failed", IndexedAt: fresh}, "degraded"},
		{"old", Coverage{Status: "ok", IndexedAt: old}, "stale"},
		{"first", Coverage{}, "degraded"},
		{"unfinished", Coverage{Status: "refreshing", IndexedAt: fresh}, "degraded"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			hp := t.TempDir()
			lane := fairRefreshLane(t, "fixture")
			lanes := []LaneConfig{lane}
			if tc.prior.Status != "" {
				path := refreshPath(hp, lane)
				if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
					t.Fatal(err)
				}
				tc.prior.CheckedAt = fresh
				if err := writeJSONFile(path, tc.prior); err != nil {
					t.Fatal(err)
				}
			}
			called := false
			report := Refresh(context.Background(), hp, lanes, func(l LaneConfig) (Embedder, error) {
				called = true
				overall, checks := indexingHealth(t.Context(), hp, lanes, now.Add(time.Second))
				got := checks[0]
				if overall != tc.want || got.Status != "refreshing" || got.IndexedAt != tc.prior.IndexedAt || got.MissingFiles != tc.prior.MissingFiles {
					t.Errorf("during refresh: overall=%s, want %s, lane=%+v", overall, tc.want, got)
				}
				overall, checks = indexingHealth(t.Context(), hp, lanes, now.Add(RefreshTimeout))
				if overall != "degraded" || checks[0].Status != "interrupted" {
					t.Errorf("expired: %s, %+v", overall, checks[0])
				}
				return &fakeEmbedder{identity: l.Embedder.Identity(), dim: 3}, nil
			}, now)
			if !called || report.Failed() {
				t.Fatalf("fixture did not complete: %+v", report)
			}
			overall, checks := indexingHealth(t.Context(), hp, lanes, now.Add(time.Second))
			if overall != "ready" || checks[0].Status != "ok" {
				t.Fatalf("after completion: %s, %+v", overall, checks[0])
			}
		})
	}
}

func TestLegacyRefreshMarkerRequiresPreviousResult(t *testing.T) {
	hp, now := t.TempDir(), time.Now().UTC()
	lane := fairRefreshLane(t, "fixture")
	path := refreshPath(hp, lane)
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		t.Fatal(err)
	}
	stamp := now.Format(time.RFC3339Nano)
	marker := Coverage{Status: "refreshing", LastAttemptAt: stamp, CheckedAt: stamp, IndexedAt: stamp}
	if err := writeJSONFile(path, marker); err != nil {
		t.Fatal(err)
	}
	overall, checks := indexingHealth(t.Context(), hp, []LaneConfig{lane}, now)
	if overall != "degraded" || checks[0].Status != "refreshing" {
		t.Fatalf("legacy marker certified previous result: %s, %+v", overall, checks[0])
	}
}
