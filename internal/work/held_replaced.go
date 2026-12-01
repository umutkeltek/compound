package work

import (
	"regexp"
	"strings"

	"compound/internal/envelope"
	"compound/internal/policy"
)

var heldNoteWorkID = regexp.MustCompile(`work_[A-Za-z0-9_]+`)

func markReplacedHolds(open []WorkbenchItem, works []envelope.WorkEnvelope, eventsByWork map[string][]Event) {
	completed := map[string]bool{}
	children := map[string][]string{}
	for _, w := range works {
		if w.State == "completed" {
			completed[w.ID] = true
		}
		if parent := strings.TrimSpace(w.ReworkOfWorkID); parent != "" {
			children[parent] = append(children[parent], w.ID)
		}
	}
	for i := range open {
		item := &open[i]
		if item.State != "held" {
			continue
		}
		placedBy, latestNote, ok := heldPlacement(eventsByWork[item.WorkID])
		if !ok || placedBy == "" || policy.HasOperatorProvenance(placedBy) {
			continue
		}
		if id := completedRework(item.WorkID, children, completed); id != "" {
			item.ReplacedBy = id
			continue
		}
		for _, id := range heldNoteWorkID.FindAllString(latestNote, -1) {
			if id != item.WorkID && completed[id] {
				item.ReplacedBy = id
				break
			}
		}
	}
}

func heldPlacement(events []Event) (placedBy, latestNote string, ok bool) {
	for i := len(events) - 1; i >= 0; i-- {
		e := events[i]
		if e.To != "held" {
			break
		}
		if latestNote == "" {
			latestNote = e.Note
		}
		if e.From != "held" {
			return strings.TrimSpace(e.By), latestNote, true
		}
	}
	return "", "", false
}

func completedRework(id string, children map[string][]string, completed map[string]bool) string {
	seen := map[string]bool{id: true}
	queue := append([]string{}, children[id]...)
	for len(queue) > 0 {
		next := queue[0]
		queue = queue[1:]
		if seen[next] {
			continue
		}
		seen[next] = true
		if completed[next] {
			return next
		}
		queue = append(queue, children[next]...)
	}
	return ""
}
