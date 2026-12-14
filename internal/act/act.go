package act

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"compound/internal/envelope"
	"compound/internal/eventstore"
	"compound/internal/finding"
	"compound/internal/home"
	"compound/internal/policy"
)

type ArtifactStore = home.ArtifactStore

func NewArtifactStore(homePath string) (*ArtifactStore, error) {
	return home.NewArtifactStore(homePath)
}

func recordEnvelope(home, id string, v any) error {
	if strings.TrimSpace(home) == "" {
		return fmt.Errorf("cannot record %q without a home", id)
	}
	store, err := eventstore.Open(home)
	if err != nil {
		return err
	}
	return recordEnvelopeWithStore(store, id, v)
}

type envelopePersistenceStore interface {
	PutJSON(id string, value any, indent string) (eventstore.PutResult, error)
	Read(raw string) (eventstore.Record, error)
}

func recordEnvelopeWithStore(store envelopePersistenceStore, id string, value any) error {
	if _, err := store.PutJSON(id, value, " "); err != nil {
		return err
	}
	record, err := store.Read(id)
	if err != nil {
		return fmt.Errorf("prove event %s persistence through Store.Read: %w", id, err)
	}
	return checkActProofRecord(id, record, value)
}

var recordEnvelopeFn = recordEnvelope

func preflightEventStore(homePath string) error {
	if strings.TrimSpace(homePath) == "" {
		return fmt.Errorf("act: cannot preflight event store without a home")
	}
	store, err := eventstore.Open(homePath)
	if err != nil {
		return fmt.Errorf("act: event store not writable: %w", err)
	}
	if err := store.Preflight(); err != nil {
		return fmt.Errorf("act: event store not writable: %w", err)
	}
	return nil
}

func afterWriteFailure(store *ArtifactStore, adapter Adapter, ai envelope.ActionIntent, preRef, postRef string, pre []byte, cause error, now time.Time) error {
	if rbErr := restoreAdapterPreImage(adapter, ai.Target, pre); rbErr != nil {
		return recordRecoveryFinding(store.Home(), ai, preRef, postRef, cause, rbErr, now)
	}
	rolledBack := fmt.Errorf("act: %w — target rolled back to pre-image %s", cause, preRef)
	if verifiedLocalRollback(adapter, ai.Target, pre) {
		return &actNoEffectError{cause: rolledBack}
	}
	return rolledBack
}

type RecoveryRequiredError struct {
	ActionIntentID string
	PreImageRef    string
	PostImageRef   string
	FindingID      string
	Cause          error
	detail         string
}

func (e *RecoveryRequiredError) Error() string               { return e.detail }
func (e *RecoveryRequiredError) Unwrap() error               { return e.Cause }
func (*RecoveryRequiredError) MutationMayHaveOccurred() bool { return true }

func recordRecoveryFinding(homePath string, ai envelope.ActionIntent, preRef, postRef string, cause, rbErr error, now time.Time) error {
	body := fmt.Sprintf(
		"governed outbound write left UNRECEIPTED and rollback FAILED — manual recovery required.\n"+
			"action_intent: %s\ntarget_kind: %s\ntarget_id: %s\ntarget_path: %s\n"+
			"pre_image_ref: %s\npost_image_ref: %s\npersistence_error: %v\nrollback_error: %v\n",
		ai.ID, ai.Target.Kind, ai.Target.ID, ai.Target.Path, preRef, postRef, cause, rbErr)
	refs := []string{preRef}
	if postRef != "" && postRef != preRef {
		refs = append(refs, postRef)
	}
	recovery := &RecoveryRequiredError{ActionIntentID: ai.ID, PreImageRef: preRef, PostImageRef: postRef, Cause: cause}
	rec, ferr := finding.Record(homePath, finding.Finding{
		Topic:        "act-recovery/" + strings.TrimSpace(ai.Target.Kind),
		Body:         body,
		ProducedBy:   "internal/act",
		WorkID:       ai.IDs.WorkID,
		EvidenceRefs: refs,
	}, now)
	if ferr != nil {
		recovery.detail = fmt.Sprintf("act: write persistence FAILED (%v), rollback FAILED (%v), AND recovery finding could not be recorded (%v) — external effect unresolved; pre-image ref %s; post-image ref %s; MANUAL RECOVERY REQUIRED", cause, rbErr, ferr, preRef, postRef)
		return recovery
	}
	recovery.FindingID = rec.ID
	recovery.detail = fmt.Sprintf("act: write persistence FAILED (%v) and rollback FAILED (%v) — recorded recovery finding %s (pre-image ref %s; post-image ref %s); MANUAL RECOVERY REQUIRED", cause, rbErr, rec.ID, preRef, postRef)
	return recovery
}

type Result struct {
	Receipt      envelope.Receipt
	Transition   envelope.Transition
	PreImageRef  string
	PostImageRef string
	PreImage     []byte
	PostImage    []byte
}

func Execute(store *ArtifactStore, adapter Adapter, ai envelope.ActionIntent, pd envelope.PolicyDecision, newValue []byte, now time.Time) (Result, error) {
	if strings.HasPrefix(strings.TrimSpace(ai.Action), "revert:") {
		return Result{}, fmt.Errorf("act: revert intents require ExecuteRevert")
	}
	return execute(store, adapter, ai, pd, newValue, false, now)
}

func ExecuteRevert(store *ArtifactStore, adapter Adapter, ai envelope.ActionIntent, pd envelope.PolicyDecision, preImage []byte, now time.Time) (Result, error) {
	if !strings.HasPrefix(strings.TrimSpace(ai.Action), "revert:") {
		return Result{}, fmt.Errorf("act: ExecuteRevert requires a RevertIntent")
	}
	return execute(store, adapter, ai, pd, preImage, true, now)
}

func execute(store *ArtifactStore, adapter Adapter, ai envelope.ActionIntent, pd envelope.PolicyDecision, newValue []byte, restore bool, now time.Time) (out Result, resultErr error) {
	if store == nil {
		return Result{}, fmt.Errorf("act: artifact store required")
	}
	if adapter == nil {
		return Result{}, fmt.Errorf("act: adapter required")
	}
	if err := gate(ai, pd); err != nil {
		return Result{}, err
	}
	if bound, ok := adapter.(interface {
		validateIntent(string, envelope.ActionIntent, envelope.PolicyDecision, []byte) error
	}); ok {
		if err := bound.validateIntent(store.Home(), ai, pd, newValue); err != nil {
			return Result{}, fmt.Errorf("act: adapter intent binding: %w", err)
		}
	}

	journal, err := openActProofJournal(store.Home(), ai, newValue, restore)
	if err != nil {
		return Result{}, err
	}
	defer journal.close()
	retained, err := journal.read()
	if err == nil {
		if restore && retained.Phase == "completed" {
			return Result{}, fmt.Errorf("act: explicit revert %s already completed with receipt %s", ai.ID, retained.ReceiptID)
		}
		return journal.replay(store, ai, retained)
	}
	if !errors.Is(err, os.ErrNotExist) {
		return Result{}, err
	}
	if err := journal.requireNoOtherPendingRequest(); err != nil {
		return Result{}, &RecoveryRequiredError{ActionIntentID: ai.ID, Cause: err, detail: err.Error()}
	}

	if err := preflightEventStore(store.Home()); err != nil {
		return Result{}, &actNoEffectError{cause: err}
	}

	var localMutation localActMutation
	switch adapter.(type) {
	case ConfigKeyAdapter, *ConfigKeyAdapter:
		localMutation, err = openConfigKeyMutation(ai.Target)
		if err != nil {
			return Result{}, &actNoEffectError{cause: fmt.Errorf("act: open config key target: %w", err)}
		}
	case FileArtifactAdapter, *FileArtifactAdapter:
		localMutation = &fileArtifactMutation{}
	}
	if localMutation != nil {
		defer localMutation.close()
		adapter = localMutation
	}

	pre, err := adapter.ReadCurrent(ai.Target)
	if err != nil {
		return Result{}, &actNoEffectError{cause: fmt.Errorf("act: capture pre-image: %w", err)}
	}
	preRef, err := store.Put(pre)
	if err != nil {
		return Result{}, &actNoEffectError{cause: fmt.Errorf("act: store pre-image: %w", err)}
	}

	if restore && localMutation != nil {
		digest := sha256.Sum256(newValue)
		restoreRef := home.ArtifactRefPrefix + hex.EncodeToString(digest[:])
		if ai.Preview != revertImagePreview(restoreRef, preRef) {
			return Result{}, &actNoEffectError{cause: errors.New("local revert no longer matches the approved image pair")}
		}
	}

	proof := actProofPublication{Phase: "prepared", At: now.UTC().Format(time.RFC3339Nano), PreImageRef: preRef}
	if err := journal.write(proof); err != nil {
		return Result{}, &actNoEffectError{cause: fmt.Errorf("act: reserve exact proof outcome before write: %w", err)}
	}
	clearReservation := false
	defer func() {
		if clearReservation {
			if err := journal.clear(); err != nil {
				resultErr = errors.Join(resultErr, err)
			}
		}
	}()
	compensate := func(postRef string, cause error) error {
		if proof.Phase == "proof_pending" {
			proof.Phase = "rollback_pending"
			if err := journal.write(proof); err != nil {
				return actProofInterrupted(ai, proof, journal.path, errors.Join(cause, err))
			}
		}
		err := afterWriteFailure(store, adapter, ai, preRef, postRef, pre, cause, now)
		var unresolved *RecoveryRequiredError
		clearReservation = !errors.As(err, &unresolved)
		return err
	}

	var writeErr error
	if restore {
		writeErr = restoreAdapterPreImage(adapter, ai.Target, newValue)
	} else {
		writeErr = adapter.write(ai.Target, newValue)
	}
	if writeErr != nil {
		var uncertain interface{ MutationMayHaveOccurred() bool }
		if errors.As(writeErr, &uncertain) && uncertain.MutationMayHaveOccurred() {
			post, readErr := adapter.ReadCurrent(ai.Target)
			postRef := ""
			var putErr error
			if readErr == nil {
				postRef, putErr = store.Put(post)
			}
			return Result{}, compensate(postRef, errors.Join(writeErr, readErr, putErr))
		}
		if !mayHaveChangedOnWriteError(adapter) {
			clearReservation = true
			failure := fmt.Errorf("act: write: %w", writeErr)
			if localMutation != nil {
				return Result{}, &actNoEffectError{cause: failure}
			}
			return Result{}, failure
		}
		return Result{}, actProofInterrupted(ai, proof, journal.path, writeErr)
	}

	post, err := adapter.ReadCurrent(ai.Target)
	if err != nil {
		return Result{}, compensate("", fmt.Errorf("act: read-back post-image: %w", err))
	}
	postRef, err := store.Put(post)
	if err != nil {
		return Result{}, compensate("", fmt.Errorf("act: store post-image: %w", err))
	}

	receipt, transition := receiptAndTransition(ai, preRef, postRef, pre, post, now)
	if err := receipt.Validate(); err != nil {
		return Result{}, compensate(postRef, fmt.Errorf("act: emitted receipt invalid: %w", err))
	}
	if err := transition.Validate(); err != nil {
		return Result{}, compensate(postRef, fmt.Errorf("act: emitted transition invalid: %w", err))
	}
	proof.Phase = "proof_pending"
	proof.PostImageRef = postRef
	proof.ReceiptID = receipt.ID
	proof.TransitionID = transition.ID
	if err := journal.write(proof); err != nil {
		return Result{}, compensate(postRef, fmt.Errorf("act: retain proof outcome: %w", err))
	}
	result := Result{
		Receipt:      receipt,
		Transition:   transition,
		PreImageRef:  preRef,
		PostImageRef: postRef,
		PreImage:     pre,
		PostImage:    post,
	}
	receiptDefinitelyAbsent, publicationErr := publishActProof(store.Home(), result)
	if publicationErr != nil && receiptDefinitelyAbsent {
		return Result{}, compensate(postRef, publicationErr)
	}
	if localMutation != nil {
		if err := localMutation.commit(); err != nil {
			proof.Phase = "blocked"
			recordErr := journal.write(proof)
			return result, recordRecoveryFinding(store.Home(), ai, preRef, postRef,
				errors.Join(publicationErr, recordErr, fmt.Errorf("local file publication cleanup requires recovery: %w", err)),
				errors.New("automatic rollback after proof publication would invalidate the proof"), now)
		}
	}
	if publicationErr != nil {
		return observedActProof(store.Home(), result), actProofInterrupted(ai, proof, journal.path, publicationErr)
	}
	proof.Phase = "completed"
	if err := journal.write(proof); err != nil {
		return result, actProofInterrupted(ai, proof, journal.path, err)
	}
	return result, nil
}

func Gate(ai envelope.ActionIntent, pd envelope.PolicyDecision) error { return gate(ai, pd) }

func gate(ai envelope.ActionIntent, pd envelope.PolicyDecision) error {
	if err := ai.Validate(); err != nil {
		return fmt.Errorf("act: action intent invalid: %w", err)
	}
	if ai.MutationClass == "read" {
		return fmt.Errorf("act: %q is a read, not an outbound write", ai.ID)
	}
	if strings.TrimSpace(ai.RollbackPlan) == "" {
		return fmt.Errorf("act: action %q requires a rollback_plan (outbound writes must be revertible)", ai.ID)
	}
	if err := pd.Validate(); err != nil {
		return fmt.Errorf("act: no valid PolicyDecision for %q: %w", ai.ID, err)
	}
	if pd.ActionIntentID != ai.ID {
		return fmt.Errorf("act: PolicyDecision authorizes %q, not this intent %q — refusing to write", pd.ActionIntentID, ai.ID)
	}
	if err := policy.Gate(pd); err != nil {
		return fmt.Errorf("act: %w — refusing to write %q", err, ai.ID)
	}
	return nil
}

func receiptAndTransition(ai envelope.ActionIntent, preRef, postRef string, pre, post []byte, now time.Time) (envelope.Receipt, envelope.Transition) {
	proofRefs := []string{preRef, postRef}
	summary := fmt.Sprintf("outbound write %s %s: %q -> %q", ai.Target.Kind, ai.Target.ID, string(pre), string(post))

	receipt := envelope.Receipt{
		Header:   header(envelope.SVReceipt, idFor("rec_", ai.ID, preRef, postRef, ts(now)), ai, now),
		Outcome:  "completed",
		MoveType: "outward_delta",
		StateDelta: envelope.StateDelta{
			Changed:      true,
			Summary:      summary,
			FilesChanged: filesChanged(ai.Target.Path),
			Artifacts:    append([]string{}, proofRefs...),
			Verification: []string{},
		},
		Cost:      envelope.ReceiptCost{ModelCalls: []string{}},
		Skills:    envelope.ReceiptSkills{Used: []string{ai.Capability}, Missed: []string{}, Candidate: []string{}, UsedDeclared: true},
		Memory:    envelope.ReceiptMemory{Candidates: []string{}, Promoted: []string{}, Parked: []string{}},
		Next:      envelope.ReceiptNext{SuggestedWork: []string{}},
		ProofRefs: append([]string{}, proofRefs...),
	}
	receipt.EvidenceRefs = append([]string{}, proofRefs...)

	transition := envelope.Transition{
		Header:     header(envelope.SVTransition, idFor("tr_", ai.ID, preRef, postRef, ts(now)), ai, now),
		BeforeRefs: []string{preRef},
		ActionRefs: []string{ai.ID},
		AfterRefs:  []string{postRef},
		StateDelta: summary,
		Projections: envelope.Projections{
			Memory: []string{}, Skill: []string{ai.Capability}, Product: []string{}, Cost: []string{},
			Risk: []string{}, Taste: []string{}, Routing: []string{}, HumanAttention: []string{},
		},
		SecondOrder: envelope.SecondOrder{FutureBehaviorChanged: true},
	}
	transition.EvidenceRefs = append([]string{}, proofRefs...)

	if lane := strings.TrimSpace(ai.Producer.LaneID); lane != "" {
		receipt.Producer.LaneID = lane
		transition.Producer.LaneID = lane
	}
	return receipt, transition
}

func RevertIntent(orig envelope.ActionIntent, res Result, now time.Time) envelope.ActionIntent {
	ai := orig
	ai.ID = idFor("act_", "revert", orig.ID, res.PreImageRef, res.PostImageRef, ts(now))
	ai.CreatedAt = now.UTC().Format(time.RFC3339)
	ai.Action = "revert:" + strings.TrimSpace(orig.Action)
	ai.Preview = revertImagePreview(res.PreImageRef, res.PostImageRef)
	ai.RollbackPlan = "restore post-image artifact " + res.PostImageRef
	return ai
}

func revertImagePreview(preRef, postRef string) string {
	return "restore pre-image " + preRef + " over " + postRef
}

func header(sv, id string, ai envelope.ActionIntent, now time.Time) envelope.Header {
	return envelope.Header{
		SchemaVersion: sv,
		ID:            id,
		CreatedAt:     now.UTC().Format(time.RFC3339),
		Producer:      envelope.Producer{Kind: "cli", Name: "compound"},
		IDs:           envelope.IDs{WorkID: ai.IDs.WorkID, ContextPackID: ai.IDs.ContextPackID},
		Authority:     envelope.Authority{SourceClass: "runtime", Status: "current"},
		Privacy:       orDefault(ai.Privacy, "private"),
		Risk:          orDefault(ai.Risk, "tier1"),
		EvidenceRefs:  []string{},
		Uncertainty:   envelope.Uncertainty{Level: "known"},
	}
}

func filesChanged(path string) []string {
	if strings.TrimSpace(path) == "" {
		return []string{}
	}
	return []string{path}
}

func idFor(prefix string, parts ...string) string {
	h := sha256.Sum256([]byte(strings.Join(parts, "|")))
	return prefix + hex.EncodeToString(h[:])[:12]
}

func ts(now time.Time) string { return now.UTC().Format(time.RFC3339Nano) }

func orDefault(v, def string) string {
	if strings.TrimSpace(v) == "" {
		return def
	}
	return v
}
