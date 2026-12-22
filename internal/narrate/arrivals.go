package narrate

import (
	"sort"
	"time"
)

type Arrival struct {
	ID             string    `json:"id"`
	Source         string    `json:"source"`
	ArrivedAt      time.Time `json:"arrived_at"`
	Summary        string    `json:"summary"`
	Work           []Outcome `json:"work,omitempty"`
	Decisions      []Outcome `json:"decisions,omitempty"`
	Status         string    `json:"status"`
	Overdue        bool      `json:"overdue,omitempty"`
	Refs           []string  `json:"-"`
	Informational  bool      `json:"-"`
	Fold           bool      `json:"-"`
	quote          string
	outcomeUnknown bool
}

type Outcome struct {
	ID      string `json:"id"`
	Summary string `json:"summary"`
	State   string `json:"state,omitempty"`
}

type SourceIssue struct {
	Source string `json:"source"`
	Reason string `json:"reason"`
	Detail string `json:"detail,omitempty"`
}

type Changes struct {
	Since           time.Time     `json:"since"`
	BacklogSince    time.Time     `json:"backlog_since"`
	Counts          ArrivalCounts `json:"counts"`
	Items           []Arrival     `json:"items"`
	Skipped         []SourceIssue `json:"skipped_sources"`
	Partial         []SourceIssue `json:"partial_sources,omitempty"`
	ArrivalsPartial bool          `json:"arrivals_partial,omitempty"`
}

type ArrivalCounts struct {
	TotalArrived int `json:"total_arrived"`
	Backlog      int `json:"backlog"`
	WithAction   int `json:"with_action"`
	NothingYet   int `json:"nothing_yet"`
	Unknown      int `json:"outcome_unknown"`
	Folded       int `json:"folded"`
}

const (
	backlogWindow = 7 * 24 * time.Hour
	arrivalLimit  = 20
)

func arrivalSince(since, lastLook, now time.Time) time.Time {
	if !since.IsZero() {
		return since
	}
	if lastLook.IsZero() || lastLook.After(now) {
		return now.Add(-24 * time.Hour)
	}
	cutoff := now.Add(-backlogWindow)
	if lastLook.Before(cutoff) {
		return cutoff
	}
	return lastLook
}

func BuildChanges(since, now time.Time, items []Arrival, work, decisions map[string][]Outcome, incomplete bool, skipped []SourceIssue) *Changes {
	backlogSince := now.UTC().Add(-backlogWindow)
	result := &Changes{Since: since, BacklogSince: backlogSince, Items: []Arrival{}, Skipped: append([]SourceIssue{}, skipped...)}
	for _, item := range items {
		if item.ArrivedAt.IsZero() || item.ArrivedAt.After(now) {
			continue
		}
		refs := append([]string{item.ID}, item.Refs...)
		item.Work = appendOutcomes(item.Work, refs, work)
		item.Decisions = appendOutcomes(item.Decisions, refs, decisions)
		actionRecorded := len(item.Decisions) > 0
		for _, w := range item.Work {
			if w.State != "failed" && w.State != "cancelled" {
				actionRecorded = true
			}
		}
		item.Overdue = !actionRecorded && !item.Fold && !item.Informational && now.Sub(item.ArrivedAt) > 24*time.Hour
		if item.ArrivedAt.Before(since) {
			if !item.Overdue || item.ArrivedAt.Before(backlogSince) {
				continue
			}
			result.Counts.Backlog++
		} else {
			result.Counts.TotalArrived++
		}
		switch {
		case actionRecorded:
			item.Status = "action recorded"
			result.Counts.WithAction++
		case incomplete || item.outcomeUnknown:
			item.Status = "outcome unknown"
			result.Counts.Unknown++
		default:
			item.Status = "nothing yet"
			result.Counts.NothingYet++
		}
		if item.Fold {
			result.Counts.Folded++
			continue
		}
		result.Items = append(result.Items, item)
	}
	sort.SliceStable(result.Items, func(i, j int) bool {
		a, b := result.Items[i], result.Items[j]
		if a.Overdue != b.Overdue {
			return a.Overdue
		}
		if !a.ArrivedAt.Equal(b.ArrivedAt) {
			if a.Overdue {
				return a.ArrivedAt.Before(b.ArrivedAt)
			}
			return a.ArrivedAt.After(b.ArrivedAt)
		}
		return a.ID < b.ID
	})
	if len(result.Items) > arrivalLimit {
		result.Counts.Folded += len(result.Items) - arrivalLimit
		result.Items = result.Items[:arrivalLimit]
	}
	return result
}

func appendOutcomes(outcomes []Outcome, refs []string, index map[string][]Outcome) []Outcome {
	seen := make(map[string]bool)
	for _, entry := range outcomes {
		seen[entry.ID] = true
	}
	for _, ref := range refs {
		for _, entry := range index[narrateRef(ref)] {
			if !seen[entry.ID] {
				outcomes = append(outcomes, entry)
				seen[entry.ID] = true
			}
		}
	}
	return outcomes
}
