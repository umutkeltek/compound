package narrate

import (
	"sort"
	"time"
)

type Arrival struct {
	ID            string    `json:"id"`
	Source        string    `json:"source"`
	ArrivedAt     time.Time `json:"arrived_at"`
	Summary       string    `json:"summary"`
	Work          []Outcome `json:"work,omitempty"`
	Decisions     []Outcome `json:"decisions,omitempty"`
	Status        string    `json:"status"`
	Overdue       bool      `json:"overdue,omitempty"`
	Refs          []string  `json:"-"`
	Informational bool      `json:"-"`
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
	Items           []Arrival     `json:"items"`
	Skipped         []SourceIssue `json:"skipped_sources"`
	ArrivalsPartial bool          `json:"arrivals_partial,omitempty"`
}

const backlogWindow = 7 * 24 * time.Hour

func BuildChanges(since, now time.Time, items []Arrival, work, decisions map[string][]Outcome, incomplete bool, skipped []SourceIssue) *Changes {
	result := &Changes{Since: since, Items: []Arrival{}, Skipped: append([]SourceIssue{}, skipped...)}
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
		item.Overdue = !actionRecorded && !item.Informational && now.Sub(item.ArrivedAt) > 24*time.Hour
		if item.ArrivedAt.Before(since) && (!item.Overdue || item.ArrivedAt.Before(now.Add(-backlogWindow))) {
			continue
		}
		switch {
		case actionRecorded:
			item.Status = "action recorded"
		case incomplete:
			item.Status = "outcome unknown"
		default:
			item.Status = "nothing yet"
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
