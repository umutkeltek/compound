package work

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"sort"
	"time"

	"compound/internal/envelope"
)

func workbenchEnvelopeItem(w envelope.WorkEnvelope) WorkbenchItem {
	item := WorkbenchItem{
		WorkID:             w.ID,
		State:              w.State,
		Owner:              w.Owner,
		ExpectedBaseSHA:    w.ExpectedBaseSHA,
		SuccessPredicate:   w.SuccessPredicate,
		DesiredOutcome:     w.DesiredOutcome,
		CanonicalSurface:   w.CanonicalSurface,
		ContextPackID:      w.IDs.ContextPackID,
		Scope:              recordedScope(w.Scope),
		PolicyDecisionID:   w.PolicyDecisionID,
		TransitionID:       w.IDs.TransitionID,
		NextAction:         nextWorkAction(w.State),
		OpenReason:         openReason(w.State),
		EvidenceRefs:       append([]string{}, w.EvidenceRefs...),
		ArtifactIDs:        append([]string{}, w.ArtifactIDs...),
		VerificationIDs:    append([]string{}, w.VerificationIDs...),
		MemoryCandidateIDs: append([]string{}, w.MemoryCandidateIDs...),
		recentAt:           w.CreatedAt,
	}
	if n := len(w.ActionIntentIDs); n > 0 {
		item.sourceActionIntentID = w.ActionIntentIDs[n-1]
	}
	if w.Origin != nil {
		item.AccountableOwner = w.Origin.AccountableOwner
		item.CreatorHarness = w.Origin.Harness
		item.CreatorRequestedModel = w.Origin.RequestedModel
		item.CreatorLaneID = w.Origin.LaneID
	}
	return item
}

func (s *Store) AttentionWorkbench(ctx context.Context, now time.Time, works []envelope.WorkEnvelope) (WorkbenchReport, error) {
	report := WorkbenchReport{GeneratedAt: now.UTC().Format(time.RFC3339)}
	events, err := s.attentionWorkEvents(ctx, works)
	if err != nil {
		return report, err
	}
	report.eventsByWork = events
	leases, err := s.ListLeases()
	if err != nil {
		return report, err
	}
	byWork := make(map[string]Lease, len(leases))
	for _, lease := range leases {
		byWork[lease.WorkID] = lease
	}
	signals := s.ascProductSignalState()
	for _, w := range works {
		if err := ctx.Err(); err != nil {
			return report, err
		}
		if envelope.IsTerminalWorkState(w.State) {
			continue
		}
		item := workbenchEnvelopeItem(w)
		item.ClaimedBy, item.ClaimedAt = byWork[w.ID].By, byWork[w.ID].ClaimAt
		action, warnings := s.actionContextFromCreatePlan(w, events[w.ID])
		item.ActionContext = action
		report.Integrity = append(report.Integrity, warnings...)
		artifacts, warnings := s.workbenchRunArtifacts(w.ID)
		report.Integrity = append(report.Integrity, warnings...)
		memoryCandidates, warnings := s.workbenchMemoryCandidates(artifacts)
		report.Integrity = append(report.Integrity, warnings...)
		item.ReviewCards = s.workbenchReviewCards(w.ID, artifacts, memoryCandidates)
		item.ReviewCards = append(item.ReviewCards, s.workbenchOperatorGateCardsWithCache(w, item, &signals)...)
		if len(item.ReviewCards) > 0 && (w.State == "held" || w.State == "blocked") {
			item.NextAction = firstNonEmpty(item.ReviewCards[0].NextAction, item.ReviewCards[0].Title)
		}
		report.Open = append(report.Open, item)
	}
	markReplacedHolds(report.Open, works, events)
	report.Counts.Open = len(report.Open)
	sort.Slice(report.Open, func(i, j int) bool {
		a, b := report.Open[i], report.Open[j]
		if a.State != b.State && statePriority(a.State) != statePriority(b.State) {
			return statePriority(a.State) < statePriority(b.State)
		}
		return a.WorkID < b.WorkID
	})
	return report, nil
}

func (s *Store) attentionWorkEvents(ctx context.Context, works []envelope.WorkEnvelope) (map[string][]Event, error) {
	open := make(map[string]bool)
	for _, item := range works {
		if !envelope.IsTerminalWorkState(item.State) {
			open[item.ID] = true
		}
	}
	byWork := make(map[string][]Event)
	if len(open) == 0 {
		return byWork, nil
	}
	err := s.events.WithWorkLogReadLock(func() error {
		file, err := s.events.OpenWorkLog()
		if os.IsNotExist(err) {
			return nil
		}
		if err != nil {
			return err
		}
		defer file.Close()
		scanner := bufio.NewScanner(file)
		scanner.Buffer(make([]byte, 64*1024), 4<<20)
		for scanner.Scan() {
			if err := ctx.Err(); err != nil {
				return err
			}
			line := scanner.Bytes()
			if !bytes.Contains(line, []byte(`"held"`)) && !bytes.Contains(line, []byte("create_plan:")) &&
				!bytes.Contains(line, []byte(workActionContextSnapshotRefPrefix)) && !bytes.Contains(line, []byte(`"wde_`)) {
				if len(bytes.TrimSpace(line)) > 0 && !json.Valid(line) {
					return fmt.Errorf("attention work event is not valid JSON")
				}
				continue
			}
			var event Event
			if err := json.Unmarshal(line, &event); err != nil {
				return fmt.Errorf("read attention work event: %w", err)
			}
			if open[event.WorkID] {
				byWork[event.WorkID] = append(byWork[event.WorkID], event)
			}
		}
		return scanner.Err()
	})
	return byWork, err
}
