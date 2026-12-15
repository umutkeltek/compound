package corpus

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"time"
)

type IndexingHealth struct {
	recheckAge          bool
	LastAttemptAt       string `json:"last_attempt_at,omitempty"`
	PreviousStatus      string `json:"previous_status,omitempty"`
	Lane                string `json:"lane"`
	Status              string `json:"status"`
	Freshness           string `json:"freshness"`
	CheckedAt           string `json:"checked_at,omitempty"`
	IndexedAt           string `json:"indexed_at,omitempty"`
	CheckedAgeSeconds   *int64 `json:"checked_age_seconds,omitempty"`
	IngestionLagSeconds *int64 `json:"ingestion_lag_seconds,omitempty"`
	IngestionLagBasis   string `json:"ingestion_lag_basis"`
	IngestionLagStatus  string `json:"ingestion_lag_status"`
	PendingFiles        int    `json:"pending_files"`
	PendingChunks       int    `json:"index_pending_chunks"`
	BacklogSince        string `json:"backlog_since,omitempty"`
	BacklogAgeSeconds   *int64 `json:"backlog_age_seconds,omitempty"`
	Problem             string `json:"problem,omitempty"`
	MissingFiles        int    `json:"missing_files"`
	RefusedSymlinks     int    `json:"refused_symlinks"`
	OversizedFiles      int    `json:"oversized_files"`
	DeferredFiles       int    `json:"deferred_files"`
	ReconcileDueFiles   int    `json:"reconcile_due_files"`
	SettlingFiles       int    `json:"settling_files"`
	CapturedFiles       int    `json:"captured_files"`
	UnchangedFiles      int    `json:"unchanged_files"`
	Items               int    `json:"items"`
	Chunks              int    `json:"chunks"`
	CostStatus          string `json:"cost_status"`
	RefreshMilliseconds *int64 `json:"refresh_milliseconds,omitempty"`
	BodyBytesRead       *int64 `json:"body_bytes_read,omitempty"`
	VectorBytesRead     *int64 `json:"vector_bytes_read,omitempty"`
	IndexBytesWritten   *int64 `json:"index_bytes_written,omitempty"`
	NewEmbeddedChunks   *int   `json:"new_embedded_chunks,omitempty"`
}

const indexingHealthStaleAfter = 15 * time.Minute

const indexingBacklogGrace = 2 * time.Hour

const indexingReadTimeout = 3 * time.Second

func readIndexingReceipt(path string) IndexingHealth {
	check := IndexingHealth{Status: "never_refreshed"}
	f, err := os.Open(path)
	if os.IsNotExist(err) {
		return check
	}
	if err != nil {
		return IndexingHealth{Status: "coverage_unavailable"}
	}
	raw, readErr := io.ReadAll(io.LimitReader(f, (1<<20)+1))
	closeErr := f.Close()
	if readErr != nil || closeErr != nil || len(raw) > 1<<20 || json.Unmarshal(raw, &check) != nil {
		return IndexingHealth{Status: "coverage_unavailable"}
	}
	return check
}

func indexingReceipts(ctx context.Context, homePath string, lanes []LaneConfig) map[int]IndexingHealth {
	type result struct {
		index int
		check IndexingHealth
	}
	results := make(chan result, len(lanes))
	pending := 0
	for i, lane := range lanes {
		if lane.Source == nil || ctx.Err() != nil {
			continue
		}
		pending++
		go func() {
			results <- result{i, readIndexingReceipt(refreshPath(homePath, lane))}
		}()
	}
	receipts := make(map[int]IndexingHealth, pending)
	for range pending {
		select {
		case r := <-results:
			receipts[r.index] = r.check
		case <-ctx.Done():
			return receipts
		}
	}
	return receipts
}

func indexingHealth(ctx context.Context, homePath string, lanes []LaneConfig, now time.Time) (string, []IndexingHealth) {
	ctx, cancel := context.WithTimeout(ctx, indexingReadTimeout)
	defer cancel()
	receipts := indexingReceipts(ctx, homePath, lanes)
	overall := "ready"
	checks := []IndexingHealth{}
	for i, lane := range lanes {
		if lane.Source == nil {
			continue
		}
		check, ok := receipts[i]
		if !ok {
			reason := "timed out"
			if ctx.Err() == context.Canceled {
				reason = "cancelled"
			}
			checks = append(checks, IndexingHealth{Lane: lane.Lane, Status: "coverage_unavailable", Freshness: "unknown",
				IngestionLagBasis: "time_since_last_successful_index", IngestionLagStatus: "unknown", CostStatus: "unknown",
				Problem: fmt.Sprintf("reading refresh.json in %s %s", filepath.Dir(refreshPath(homePath, lane)), reason)})
			overall = "degraded"
			continue
		}
		check.Lane = lane.Lane
		check.IngestionLagBasis = "time_since_last_successful_index"
		check.IngestionLagStatus = "unknown"
		check.IngestionLagSeconds = nil
		check.Freshness = "unknown"
		check.CheckedAgeSeconds = nil
		check.CostStatus = "unknown"
		if check.RefreshMilliseconds != nil {
			check.CostStatus = "reported"
		}
		if stamp, e := time.Parse(time.RFC3339Nano, check.CheckedAt); e == nil && !stamp.After(now.Add(time.Minute)) {
			age := int64(now.Sub(stamp) / time.Second)
			if age < 0 {
				age = 0
			}
			check.CheckedAgeSeconds = &age
			check.Freshness = "fresh"
			if now.Sub(stamp) > indexingHealthStaleAfter {
				check.Freshness = "stale"
			}
		}
		if stamp, e := time.Parse(time.RFC3339Nano, check.IndexedAt); e == nil && !stamp.After(now.Add(time.Minute)) {
			age := int64(now.Sub(stamp) / time.Second)
			if age < 0 {
				age = 0
			}
			check.IngestionLagSeconds = &age
			check.IngestionLagStatus = "known"
		}
		status := check.Status
		if status == "refreshing" {
			if refreshAttemptActive(check.LastAttemptAt, now) {
				status = check.PreviousStatus
			} else {
				check.Status, status = "interrupted", "interrupted"
			}
		}
		backlog := check.PendingFiles > 0 || check.PendingChunks > 0
		check.BacklogAgeSeconds, check.Problem = nil, ""
		if !backlog {
			check.BacklogSince = ""
		} else if stamp, e := time.Parse(time.RFC3339Nano, check.BacklogSince); e == nil && !stamp.After(now.Add(time.Minute)) {
			age := int64(now.Sub(stamp) / time.Second)
			if age < 0 {
				age = 0
			}
			check.BacklogAgeSeconds = &age
		}
		allowedLimit := status == "capture_incomplete" &&
			check.MissingFiles+check.RefusedSymlinks+check.OversizedFiles+check.DeferredFiles > 0
		catchingUp := status == "backfilling" && backlog
		if status == "ok" || status == "snapshot_only" || allowedLimit || catchingUp {
			if check.IngestionLagSeconds == nil {
				check.Freshness = "unknown"
			} else if *check.IngestionLagSeconds > int64(indexingHealthStaleAfter/time.Second) {
				check.Freshness = "stale"
			}
		}
		verdict := "ready"
		staleAfter := int64(indexingHealthStaleAfter / time.Second)
		switch {
		case status == "ok", status == "empty", status == "snapshot_only", allowedLimit, catchingUp:
			if check.Freshness == "fresh" {
				break
			}
			verdict = "stale"
			check.recheckAge = !backlog && check.CheckedAgeSeconds != nil && (status == "empty" || check.IngestionLagSeconds != nil)
			switch indexed := status != "empty"; {
			case indexed && check.IngestionLagSeconds == nil:
				check.Problem = "the time of the last successful index is unknown"
			case indexed && *check.IngestionLagSeconds > staleAfter:
				check.Problem = fmt.Sprintf("last successful index was %d min ago (limit %d)", *check.IngestionLagSeconds/60, staleAfter/60)
			case check.CheckedAgeSeconds == nil:
				check.Problem = "the time of the last refresh is unknown"
			default:
				check.Problem = fmt.Sprintf("last refresh was %d min ago (limit %d)", *check.CheckedAgeSeconds/60, staleAfter/60)
			}
		case status == "never_refreshed":
			verdict, check.Problem = "stale", "never refreshed"
		case status == "interrupted":
			verdict, check.Problem = "degraded", fmt.Sprintf("the last refresh did not finish within %d min", int64(RefreshTimeout/time.Minute))
		case status == "capture_incomplete":
			verdict, check.Problem = "degraded", "capture is incomplete and the refresh names no limit"
		case status == "backfilling":
			verdict, check.Problem = "degraded", "the refresh reports a backlog and counts none"
		case check.Status == "refreshing" && (status == "" || status == "refreshing"):
			verdict, check.Problem = "degraded", "a refresh is running and no finished result exists before it"
		case check.Status == "refreshing":
			verdict, check.Problem = "degraded", fmt.Sprintf("the refresh before the one now running ended %q", status)
		default:
			verdict, check.Problem = "degraded", fmt.Sprintf("the last refresh ended %q", status)
		}
		if limit := int64(indexingBacklogGrace / time.Second); backlog && (check.BacklogAgeSeconds == nil || *check.BacklogAgeSeconds > limit) {
			waited := "since an unrecorded time"
			if check.BacklogAgeSeconds != nil {
				waited = fmt.Sprintf("for %d min (limit %d)", *check.BacklogAgeSeconds/60, limit/60)
			}
			problem := fmt.Sprintf("backlog of %d files and %d chunks not indexed %s", check.PendingFiles, check.PendingChunks, waited)
			if verdict == "degraded" {
				problem = check.Problem + "; " + problem
			}
			verdict, check.Problem = "degraded", problem
		}
		if verdict == "degraded" || verdict == "stale" && overall == "ready" {
			overall = verdict
		}
		checks = append(checks, check)
	}
	return overall, checks
}
