package work

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"time"

	"compound/internal/home"
	"compound/internal/policy"
	"compound/internal/runattempt"
)

const ClosePendingTakeoverSchemaVersion = "compound.work.close_pending_takeover.v0.1"

const (
	DefaultClosePendingTakeoverMinAge = 24 * time.Hour
	MinClosePendingTakeoverAge        = time.Hour
	ClosePendingTakeoverFinish        = "finish"
	ClosePendingTakeoverHandover      = "handover"
)

type ClosePendingTakeoverInput struct {
	Actor       string
	Reason      string
	MinAge      time.Duration
	FrameSHA256 string
	Mode        string
	Apply       bool
	Probe       SweepStaleProbe
}

type ClosePendingTakeover struct {
	SchemaVersion    string   `json:"schema_version"`
	WorkID           string   `json:"work_id"`
	FrameSHA256      string   `json:"frame_sha256"`
	FrozenActor      string   `json:"frozen_actor"`
	FrozenOutcome    string   `json:"frozen_outcome"`
	FrozenMoveType   string   `json:"frozen_move_type"`
	FrozenActionID   string   `json:"frozen_action_intent_id"`
	FrozenDecisionID string   `json:"frozen_policy_decision_id"`
	FrozenAt         string   `json:"frozen_at"`
	LeaseHolder      string   `json:"lease_holder,omitempty"`
	Age              string   `json:"age"`
	MinAge           string   `json:"min_age"`
	Mode             string   `json:"mode,omitempty"`
	ModeReason       string   `json:"mode_reason,omitempty"`
	Drifted          []string `json:"drifted,omitempty"`
	LogEvent         bool     `json:"log_event"`
	Actor            string   `json:"actor"`
	Reason           string   `json:"reason"`
	At               string   `json:"at,omitempty"`
	ActionIntentID   string   `json:"action_intent_id,omitempty"`
	PolicyDecisionID string   `json:"policy_decision_id,omitempty"`
	RecordPath       string   `json:"record_path,omitempty"`
	FrameArchivePath string   `json:"frame_archive_path,omitempty"`
	Applied          bool     `json:"applied"`
	FinalState       string   `json:"final_state,omitempty"`
	Error            string   `json:"error,omitempty"`
	Next             string   `json:"next,omitempty"`
}

func (s *Store) TakeOverClosePending(workID string, in ClosePendingTakeoverInput, now time.Time) (ClosePendingTakeover, error) {
	now = now.UTC()
	actor, reason := strings.TrimSpace(in.Actor), strings.TrimSpace(in.Reason)
	var out ClosePendingTakeover
	if !validProofWorkID(workID) || strings.ContainsAny(workID, "*?[]") || actor == "" || reason == "" {
		return out, errors.New("close takeover requires a valid work id, an actor and a reason")
	}
	minAge := in.MinAge
	if minAge == 0 {
		minAge = DefaultClosePendingTakeoverMinAge
	}
	if minAge < MinClosePendingTakeoverAge {
		return out, fmt.Errorf("close takeover min age %s is under the %s floor", minAge, MinClosePendingTakeoverAge)
	}
	if in.Probe == nil {
		return out, errors.New("close takeover requires a holder liveness probe")
	}
	if in.Apply && !validClosePendingSHA256(in.FrameSHA256) {
		return out, errors.New("close takeover apply requires the frame digest the dry run printed")
	}
	if in.Apply && in.Mode != ClosePendingTakeoverFinish && in.Mode != ClosePendingTakeoverHandover {
		return out, errors.New("close takeover apply requires the mode the dry run printed (finish or handover)")
	}
	run := func() error {
		plan, pending, err := s.planClosePendingTakeover(workID, actor, reason, minAge, in.Probe, now)
		out = plan
		if errors.Is(err, errNoFrozenClose) {
			open, listErr := s.unresolvedClosePendingTakeovers(workID)
			if listErr != nil {
				return listErr
			}
			if len(open) > 0 {
				return fmt.Errorf("%w; these takeover records have no result, so their outcome is unknown: %s", err, strings.Join(open, ", "))
			}
		}
		if err != nil || !in.Apply {
			return err
		}
		if plan.FrameSHA256 != in.FrameSHA256 {
			return fmt.Errorf("work %s frozen close is %s, not the reviewed %s", workID, plan.FrameSHA256, in.FrameSHA256)
		}
		if plan.Mode != in.Mode {
			return fmt.Errorf("work %s takeover mode is now %s, not the reviewed %s; run the dry run again", workID, plan.Mode, in.Mode)
		}
		return s.applyClosePendingTakeover(&out, pending, minAge, in.Probe, now)
	}
	if !in.Apply {
		return out, run()
	}
	return out, s.withLifecycleMutation(run)
}

var errNoFrozenClose = errors.New("no frozen close")

func (s *Store) planClosePendingTakeover(workID, actor, reason string, minAge time.Duration, probe SweepStaleProbe, now time.Time) (ClosePendingTakeover, closePending, error) {
	out := ClosePendingTakeover{SchemaVersion: ClosePendingTakeoverSchemaVersion, WorkID: workID, Actor: actor, Reason: reason, MinAge: minAge.String()}
	pending, present, err := s.loadClosePending(workID)
	if err != nil {
		return out, pending, err
	}
	if !present {
		return out, pending, fmt.Errorf("work %s has %w", workID, errNoFrozenClose)
	}
	frozenAt, err := time.Parse(time.RFC3339Nano, pending.CompletedAt)
	if err != nil {
		return out, pending, closeRecoveryRequired("work %s frozen close time: %v", workID, err)
	}
	age := now.Sub(frozenAt)
	out.FrameSHA256 = pending.FrameSHA256
	out.FrozenActor = pending.Authority.Actor
	out.FrozenOutcome = pending.Authority.Outcome
	out.FrozenMoveType = pending.Authority.MoveType
	out.FrozenActionID = pending.Action.ID
	out.FrozenDecisionID = pending.Decision.ID
	out.FrozenAt = pending.CompletedAt
	out.LeaseHolder = pending.LeaseHolder
	out.Age = age.Truncate(time.Second).String()
	if age < minAge {
		return out, pending, fmt.Errorf("work %s frozen close is %s old, under the %s limit; its holder %s may still finish it", workID, out.Age, minAge, pending.Authority.Actor)
	}
	if err := closePendingTakeoverProbe(workID, probe); err != nil {
		return out, pending, err
	}
	if err := s.closePendingTakeoverQuiet(workID, minAge, now); err != nil {
		return out, pending, err
	}
	mode, drift, _, err := s.decideClosePendingTakeover(pending)
	out.Mode, out.Drifted = mode, drift
	if err != nil {
		return out, pending, err
	}
	if mode == ClosePendingTakeoverFinish {
		out.ModeReason = "the frozen close still matches the work, its lease and its run attempts; finish it exactly as frozen"
		return out, pending, nil
	}
	out.ModeReason = "the frozen close no longer holds and wrote no close authority; archive it so a new close decides under current rules"
	next := fmt.Sprintf("compound work close %s --outcome <outcome> --move-type <type> --actor %s", workID, actor)
	if pending.Lease.Present && pending.LeaseHolder != actor {
		next += " --steal --reason <why>"
	}
	out.Next = next
	return out, pending, nil
}

func closePendingTakeoverProbe(workID string, probe SweepStaleProbe) error {
	for _, check := range []struct {
		name  string
		probe func(string) (bool, error)
	}{{"a live run attempt", probe.LiveRunAttempt}, {"a live delegate", probe.LiveDelegate}, {"a held land lease", probe.LeaseHeld}} {
		live, err := check.probe(workID)
		if err != nil {
			return fmt.Errorf("cannot prove the holder of work %s is gone (%s): %w", workID, check.name, err)
		}
		if live {
			return fmt.Errorf("the holder of work %s may be live: it has %s", workID, check.name)
		}
	}
	return nil
}

func (s *Store) closePendingTakeoverQuiet(workID string, minAge time.Duration, now time.Time) error {
	attempts, err := s.runAttempts().ForWork(workID)
	if err != nil {
		return fmt.Errorf("cannot prove the holder of work %s is gone (run attempts): %w", workID, err)
	}
	for _, ra := range attempts {
		if runattempt.IsTerminal(ra.Status) {
			continue
		}
		last := ra.CreatedAt
		if ra.LastHeartbeatAt != nil && ra.LastHeartbeatAt.After(last) {
			last = *ra.LastHeartbeatAt
		}
		if now.Sub(last) < minAge {
			return fmt.Errorf("the holder of work %s may be live: run attempt %s was active %s ago", workID, ra.ID, now.Sub(last).Truncate(time.Second))
		}
	}
	return nil
}

func (s *Store) decideClosePendingTakeover(pending closePending) (string, []string, bool, error) {
	current, err := s.Get(pending.WorkID)
	if err != nil {
		return "", nil, false, err
	}
	currentSHA, err := workEnvelopeSHA256(current)
	if err != nil {
		return "", nil, false, err
	}
	currentIsFinal := currentSHA == pending.FinalWorkSHA256
	if currentSHA != pending.SourceWorkSHA256 && !currentIsFinal {
		return "", nil, false, closeRecoveryRequired("work %s matches neither frozen source nor final WorkEnvelope", pending.WorkID)
	}
	if err := s.verifyClosePendingLease(pending, currentIsFinal); err != nil {
		return "", nil, currentIsFinal, fmt.Errorf("the lease of work %s changed after its close froze, so its holder may be active: %w", pending.WorkID, err)
	}
	drift, err := s.closePendingDrift(pending, currentIsFinal)
	if err != nil {
		return "", nil, currentIsFinal, err
	}
	if len(drift) == 0 {
		return ClosePendingTakeoverFinish, nil, currentIsFinal, nil
	}
	crossed, err := s.closePendingAuthorityCrossed(pending, false)
	if err != nil {
		return "", drift, currentIsFinal, err
	}
	if crossed {
		return "", drift, currentIsFinal, closeRecoveryRequired("work %s frozen close already wrote close authority and no longer holds (%s)", pending.WorkID, strings.Join(drift, "; "))
	}
	return ClosePendingTakeoverHandover, drift, currentIsFinal, nil
}

func (s *Store) closePendingDrift(pending closePending, currentIsFinal bool) ([]string, error) {
	if currentIsFinal {
		return nil, nil
	}
	var drift []string
	if pending.LeaseStolen {
		status := s.leaseHolderStatusFor(pending.WorkID, pending.Authority.Actor, pending.Authority.Steal, pending.Authority.StealReason, "close")
		if status.Err != nil || !status.Stolen || status.Holder != pending.LeaseHolder {
			drift = append(drift, "its lease steal no longer matches the frozen holder")
		}
	}
	if err := s.revalidateCloseNonSourceEvidence(pending); err != nil {
		drift = append(drift, "non-source delivery: "+err.Error())
	}
	if pending.Git.RepositoryPath != "" {
		if err := s.validateBoundGitDelivery(pending.SourceWork); err != nil {
			drift = append(drift, "Git delivery: "+err.Error())
		}
	}
	if pending.Transition.SecondOrder.ShouldHarden {
		harden, err := s.hardenOnClose(pending.SourceWork, pending.Authority.Outcome, pending.Receipt.ProofRefs, pending.Receipt.ProofRefs)
		if err != nil || !harden {
			drift = append(drift, fmt.Sprintf("its hardening comparison no longer resolves: %v", err))
		}
	}
	store := s.runAttempts()
	for _, id := range dedupeStrings(pending.FinalWork.RunAttemptIDs) {
		attempt, err := store.Get(id)
		if err != nil {
			drift = append(drift, fmt.Sprintf("run attempt %s cannot be read: %v", id, err))
			continue
		}
		if err := validateRunAttemptRecord(id, pending.FinalWork, attempt); err != nil {
			drift = append(drift, fmt.Sprintf("run attempt %s no longer fits the frozen close: %v", id, err))
		}
	}
	frozenAt, _ := time.Parse(time.RFC3339Nano, pending.CompletedAt)
	planned := map[string]closePendingRunAttempt{}
	for _, frozen := range pending.RunAttempts {
		planned[frozen.Attempt.ID] = frozen
	}
	events, err := s.eventsFor(pending.WorkID)
	if err != nil {
		return nil, err
	}
	target := runattempt.StatusForWorkCloseOutcome(pending.Authority.Outcome)
	for _, id := range dedupeStrings(pending.FinalWork.RunAttemptIDs) {
		attempt, err := store.Get(id)
		if err != nil {
			continue
		}
		authority, err := s.resolveRunAttemptAuthorityFromEvents(pending.SourceWork, attempt, events)
		if err != nil {
			drift = append(drift, fmt.Sprintf("run attempt %s authority no longer resolves: %v", id, err))
			continue
		}
		if frozen, ok := planned[id]; ok {
			if authority.ActionIntentID != frozen.Intent.AuthorityActionIntentID || authority.PolicyDecisionID != frozen.Intent.AuthorityPolicyDecisionID {
				drift = append(drift, fmt.Sprintf("run attempt %s authority is now %s/%s, frozen as %s/%s", id, authority.ActionIntentID, authority.PolicyDecisionID, frozen.Intent.AuthorityActionIntentID, frozen.Intent.AuthorityPolicyDecisionID))
			}
			continue
		}
		if attempt.TerminalizationIntent != nil ||
			(attempt.TerminalizationOwner == runattempt.TerminalizationOwnerWorkClose &&
				(attempt.TerminalizationReceiptID != pending.Receipt.ID || attempt.TerminalizationTransitionID != pending.Transition.ID)) {
			drift = append(drift, fmt.Sprintf("run attempt %s carries another close's terminalization", id))
			continue
		}
		if !runattempt.IsTerminal(attempt.Status) || attempt.CompletedAt.IsZero() || attempt.CompletedAt.After(frozenAt) {
			drift = append(drift, fmt.Sprintf("run attempt %s is %s and has no completion before the close froze", id, attempt.Status))
			continue
		}
		if attempt.Status != target && attempt.Status != runattempt.StatusSuperseded {
			drift = append(drift, fmt.Sprintf("run attempt %s is %s, which a %s close must judge again", id, attempt.Status, pending.Authority.Outcome))
		}
	}
	if ids, err := s.closeRunAttemptCensus(pending.FinalWork); err != nil {
		drift = append(drift, "run attempt census: "+err.Error())
	} else if !slices.Equal(ids, pending.FinalWork.RunAttemptIDs) {
		drift = append(drift, fmt.Sprintf("run attempt census is %v, frozen as %v", ids, pending.FinalWork.RunAttemptIDs))
	}
	for _, frozen := range pending.RunAttempts {
		current, err := store.Get(frozen.Attempt.ID)
		if err != nil {
			drift = append(drift, fmt.Sprintf("frozen run attempt %s cannot be read: %v", frozen.Attempt.ID, err))
			continue
		}
		intent := frozen.Intent
		switch {
		case reflect.DeepEqual(current, frozen.Attempt):
		case current.TerminalizationIntent != nil && reflect.DeepEqual(*current.TerminalizationIntent, intent):
		case current.Status == intent.TargetStatus && current.TerminalizationOwner == intent.Owner &&
			current.TerminalizationReceiptID == intent.ReceiptID && current.TerminalizationTransitionID == intent.TransitionID:
		default:
			drift = append(drift, fmt.Sprintf("run attempt %s is %s, frozen as %s to become %s", frozen.Attempt.ID, current.Status, frozen.Attempt.Status, intent.TargetStatus))
		}
	}
	return drift, nil
}

func (s *Store) applyClosePendingTakeover(out *ClosePendingTakeover, pending closePending, minAge time.Duration, probe SweepStaleProbe, now time.Time) error {
	frame, err := home.ReadRootedRegularFile(s.home, s.closePendingPath(pending.WorkID), "work close pending")
	if err != nil {
		return closeRecoveryRequired("read work %s frame for archive: %v", pending.WorkID, err)
	}
	current, err := s.Get(pending.WorkID)
	if err != nil {
		return err
	}
	ai := s.leaseGateActionIntent(current, out.Actor, "work.close_pending", "takeover_"+out.Mode, now)
	ai.Target.Path = s.closePendingPath(pending.WorkID)
	ai.Preview = fmt.Sprintf("%s frozen close %s/%s of work %s left by %s", out.Mode, pending.Action.ID, pending.Decision.ID, pending.WorkID, pending.Authority.Actor)
	ai.RollbackPlan = "the frame is archived whole in the takeover record; a handover is undone by restoring it before any new close"
	if err := ai.Validate(); err != nil {
		return err
	}
	cfg, _, err := policy.LoadConfig(s.home)
	if err != nil {
		return err
	}
	pd := policy.Evaluate(ai, cfg, now)
	if err := pd.Validate(); err != nil {
		return err
	}
	if !policy.Allowed(pd) {
		return fmt.Errorf("policy %s refuses the close takeover of work %s: %s", pd.Outcome, pending.WorkID, strings.Join(pd.Reasons, "; "))
	}
	if err := s.writeEventJSON(ai.ID, &ai); err != nil {
		return err
	}
	if err := s.writeEventJSON(pd.ID, &pd); err != nil {
		return err
	}
	out.At = now.Format(time.RFC3339Nano)
	out.ActionIntentID, out.PolicyDecisionID = ai.ID, pd.ID
	archivePath, err := s.archiveClosePendingFrame(*out, frame)
	if err != nil {
		return fmt.Errorf("archive frozen close of work %s: %w", pending.WorkID, err)
	}
	out.FrameArchivePath = archivePath
	recordPath, err := s.closePendingTakeoverPath(*out, ".json")
	if err != nil {
		return err
	}
	out.RecordPath = recordPath
	if _, err := s.writeClosePendingTakeoverRecord(*out, ""); err != nil {
		return fmt.Errorf("record close takeover of work %s: %w", pending.WorkID, err)
	}
	admitted := func() error {
		if err := s.closePendingTakeoverQuiet(pending.WorkID, minAge, now); err != nil {
			return err
		}
		if earlier, ok := probe.(*DefaultSweepStaleProbe); ok {
			probe = &DefaultSweepStaleProbe{Home: earlier.Home, Runner: earlier.Runner, Now: earlier.Now,
				AttemptLivenessThreshold: earlier.AttemptLivenessThreshold, ListAttempts: earlier.ListAttempts}
		}
		if err := closePendingTakeoverProbe(pending.WorkID, probe); err != nil {
			return err
		}
		mode, drift, currentIsFinal, err := s.decideClosePendingTakeover(pending)
		if err != nil {
			return err
		}
		if mode != out.Mode {
			return fmt.Errorf("work %s takeover mode changed from %s to %s (%s) before it was admitted", pending.WorkID, out.Mode, mode, strings.Join(drift, "; "))
		}
		if currentIsFinal {
			return nil
		}
		published, err := s.closePendingEventPublished(pending)
		if err != nil || published {
			return err
		}
		if err := s.appendEventControlled(Event{
			TS:       ts(now),
			WorkID:   pending.WorkID,
			From:     current.State,
			To:       current.State,
			By:       out.Actor,
			Note:     fmt.Sprintf("close takeover (%s) of frozen close %s/%s by %q, frozen %s (%s ago); record %s: %s", out.Mode, pending.Action.ID, pending.Decision.ID, pending.Authority.Actor, pending.CompletedAt, out.Age, recordPath, out.Reason),
			Attached: []string{ai.ID, pd.ID},
		}, nil, nil); err != nil {
			return err
		}
		out.LogEvent = true
		return nil
	}
	var applyErr error
	switch out.Mode {
	case ClosePendingTakeoverFinish:
		var res CloseResult
		frozenInput := CloseInput{Actor: pending.Authority.Actor, Steal: pending.Authority.Steal, StealReason: pending.Authority.StealReason}
		res, applyErr = s.resumeClosePendingAdmitted(pending, frozenInput, now, admitted)
		out.FinalState = res.Work.State
	case ClosePendingTakeoverHandover:
		applyErr = s.withCloseAdmissionLock(pending.WorkID, func() error {
			if err := admitted(); err != nil {
				return err
			}
			return s.moveClosePendingToArchive(*out, pending)
		})
		out.FinalState = current.State
	default:
		applyErr = fmt.Errorf("unknown close takeover mode %q", out.Mode)
	}
	if errors.Is(applyErr, errHandoverUnconfirmed) {
		return fmt.Errorf("%w; record %s stays without a result until the frame location is checked", applyErr, out.RecordPath)
	}
	out.Applied = applyErr == nil
	if applyErr != nil {
		out.Error = applyErr.Error()
	}
	if _, err := s.writeClosePendingTakeoverRecord(*out, "-result"); err != nil {
		return errors.Join(applyErr, fmt.Errorf("record close takeover result of work %s: %w", pending.WorkID, err))
	}
	return applyErr
}

func (s *Store) closePendingEventPublished(pending closePending) (bool, error) {
	events, err := s.eventsFor(pending.WorkID)
	if err != nil {
		return false, err
	}
	for _, event := range events {
		if sameCanonicalCloseJSON(event, pending.Event) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) unresolvedClosePendingTakeovers(workID string) ([]string, error) {
	dir := filepath.Join(s.home, "work", "close-pending-takeovers", workID)
	entries, err := home.ReadRootedDirectory(s.home, dir, "work close takeover")
	if err != nil {
		return nil, fmt.Errorf("list takeover records in %s: %w", dir, err)
	}
	var open []string
	for _, entry := range entries {
		name := entry.Name()
		if !entry.Type().IsRegular() || !strings.HasSuffix(name, ".json") || strings.HasSuffix(name, "-result.json") {
			continue
		}
		path := filepath.Join(dir, name)
		body, err := home.ReadRootedRegularFile(s.home, strings.TrimSuffix(path, ".json")+"-result.json", "work close takeover result")
		var result ClosePendingTakeover
		if err != nil || json.Unmarshal(body, &result) != nil || result.RecordPath != path {
			open = append(open, path)
		}
	}
	slices.Sort(open)
	return open, nil
}

func (s *Store) closePendingTakeoverPath(record ClosePendingTakeover, suffix string) (string, error) {
	base := filepath.Join(s.home, "work", "close-pending-takeovers")
	dir := filepath.Join(base, record.WorkID)
	if err := home.EnsureRootedDirectoryDurable(s.home, dir, "work close takeover", 0o700); err != nil {
		return "", err
	}
	for _, synced := range []string{filepath.Join(s.home, "work"), base, dir} {
		if err := syncDirectory(synced); err != nil {
			return "", err
		}
	}
	stamp := strings.NewReplacer(":", "", "-", "", ".", "").Replace(record.At)
	return filepath.Join(dir, strings.TrimPrefix(record.FrameSHA256, "sha256:")[:16]+"-"+stamp+suffix), nil
}

func (s *Store) archiveClosePendingFrame(record ClosePendingTakeover, frame []byte) (string, error) {
	path, err := s.closePendingTakeoverPath(record, ".close-pending")
	if err != nil {
		return "", err
	}
	if err := home.WriteRootedNewFileDurable(s.home, path, "work close takeover archive", frame, 0o600); err != nil {
		return "", err
	}
	archived, err := home.ReadRootedRegularFile(s.home, path, "work close takeover archive")
	if err != nil || closePendingSHA256(archived) != closePendingSHA256(frame) {
		return "", fmt.Errorf("archived frame %s does not read back exactly", path)
	}
	return path, nil
}

var errHandoverUnconfirmed = errors.New("handover moved the frame but could not confirm it on disk")

func (s *Store) moveClosePendingToArchive(record ClosePendingTakeover, pending closePending) error {
	expected, err := canonicalCloseJSON(&pending)
	if err != nil {
		return err
	}
	source := s.closePendingPath(pending.WorkID)
	target, err := s.closePendingTakeoverPath(record, ".handed-over")
	if err != nil {
		return err
	}
	if err := os.Link(source, target); err != nil {
		return fmt.Errorf("link work %s frame to %s: %w", pending.WorkID, target, err)
	}
	unlink := func(cause error) error {
		return errors.Join(cause, os.Remove(target))
	}
	linked, err := home.ReadRootedRegularFile(s.home, target, "work close takeover handover")
	if err != nil {
		return unlink(err)
	}
	sourceInfo, sourceErr := os.Lstat(source)
	targetInfo, targetErr := os.Lstat(target)
	if sourceErr != nil || targetErr != nil || !os.SameFile(sourceInfo, targetInfo) || !sourceInfo.Mode().IsRegular() || !bytes.Equal(linked, expected) {
		return unlink(closeRecoveryRequired("work %s frame changed before handover", pending.WorkID))
	}
	if err := os.Remove(source); err != nil {
		return fmt.Errorf("remove work %s frame after linking it to %s: %w", pending.WorkID, target, err)
	}
	if err := syncDirectory(filepath.Dir(target)); err != nil {
		return fmt.Errorf("%w: %s: %v", errHandoverUnconfirmed, target, err)
	}
	if err := syncDirectory(filepath.Dir(source)); err != nil {
		return fmt.Errorf("%w: %s: %v", errHandoverUnconfirmed, source, err)
	}
	return nil
}

func (s *Store) writeClosePendingTakeoverRecord(record ClosePendingTakeover, suffix string) (string, error) {
	path, err := s.closePendingTakeoverPath(record, suffix+".json")
	if err != nil {
		return "", err
	}
	body, err := json.MarshalIndent(&record, "", "  ")
	if err != nil {
		return "", err
	}
	if err := home.WriteRootedNewFileDurable(s.home, path, "work close takeover record", append(body, '\n'), 0o600); err != nil {
		return "", err
	}
	return path, nil
}
