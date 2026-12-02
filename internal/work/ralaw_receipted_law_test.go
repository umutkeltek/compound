package work

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
)

type ralawImage struct {
	Name  string
	Phase string
	Home  string
}

func (i ralawImage) String() string {
	return i.Phase + "/" + i.Name
}

type ralawWorld struct {
	t      *testing.T
	s      *Store
	work   envelope.WorkEnvelope
	in     ReceiptedActionInput
	at     time.Time
	images []ralawImage
}

func ralawCopyTree(t *testing.T, src, dst string) {
	t.Helper()
	err := filepath.WalkDir(src, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(src, path)
		if err != nil {
			return err
		}
		target := filepath.Join(dst, rel)
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			return os.MkdirAll(target, info.Mode().Perm())
		}
		if !info.Mode().IsRegular() {
			return fmt.Errorf("crash image cannot copy non-regular %s", rel)
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		return os.WriteFile(target, data, info.Mode().Perm())
	})
	if err != nil {
		t.Fatalf("crash image copy %s: %v", src, err)
	}
}

func ralawOpen(t *testing.T, home string) *Store {
	t.Helper()
	s, err := Open(home)
	if err != nil {
		t.Fatalf("open crash image %s: %v", home, err)
	}
	s.advanceClock = func(logical time.Time) time.Time { return logical }
	return s
}

func ralawInput(w envelope.WorkEnvelope, actionID string, at time.Time) ReceiptedActionInput {
	action, decision := governedActionApproval(w, "operator:test", at)
	action.ID = actionID
	decision.ID = "pol_" + strings.TrimPrefix(actionID, "act_")
	decision.ActionIntentID = action.ID
	return ReceiptedActionInput{
		Action: action, PreEvaluatedDecision: &decision, ExpectedWorkState: "running",
		Outcome: "completed", Changed: true, Summary: "bounded change finished", MoveType: "control_plane_repair",
		BeforeRefs: []string{"sha256:preimage-" + actionID}, AfterRefs: []string{"sha256:postimage-" + actionID},
	}
}

func ralawNewWorld(t *testing.T) *ralawWorld {
	t.Helper()
	s := newStore(t)
	w := governedActionRunningWork(t, s, "operator:test")
	return &ralawWorld{t: t, s: s, work: w, in: ralawInput(w, "act_ralaw_subject", fixedNow.Add(time.Minute)), at: fixedNow.Add(2 * time.Minute)}
}

func ralawCapture(t *testing.T, s *Store, run func()) []ralawImage {
	t.Helper()
	var images []ralawImage
	snap := func(phase, name string) {
		dir := filepath.Join(t.TempDir(), "image")
		ralawCopyTree(t, s.home, dir)
		images = append(images, ralawImage{Name: name, Phase: phase, Home: dir})
	}
	previousBefore, previousAfter := receiptedActionBeforePublish, receiptedActionAfterWrite
	receiptedActionBeforePublish = func(name string) error { snap("before", name); return nil }
	receiptedActionAfterWrite = func(name string) error { snap("after", name); return nil }
	defer func() { receiptedActionBeforePublish, receiptedActionAfterWrite = previousBefore, previousAfter }()
	run()
	return images
}

func ralawPaths(s *Store, workID, actionID string) (reservation, pending, completion string) {
	reservation = filepath.Join(s.home, "work", "receipted-action-reservations", workID+".json")
	pending = receiptedActionPendingTestPath(s, workID)
	completion = filepath.Join(s.home, "work", "receipted-action-completions", workID, actionID+".json")
	return reservation, pending, completion
}

func ralawExists(path string) bool {
	_, err := os.Stat(path)
	return err == nil
}

func ralawTempFiles(t *testing.T, root string) []string {
	t.Helper()
	var out []string
	for path := range lawTreeBytes(t, root) {
		if strings.Contains(filepath.Base(path), ".tmp-") {
			out = append(out, path)
		}
	}
	sort.Strings(out)
	return out
}

func ralawSameOutcome(got, want ReceiptedActionResult, exactTime bool) string {
	switch {
	case got.Action.ID != want.Action.ID:
		return fmt.Sprintf("action %s, want %s", got.Action.ID, want.Action.ID)
	case got.Decision.ID != want.Decision.ID:
		return fmt.Sprintf("decision %s, want %s", got.Decision.ID, want.Decision.ID)
	case got.Receipt.ID != want.Receipt.ID:
		return fmt.Sprintf("receipt %s, want %s", got.Receipt.ID, want.Receipt.ID)
	case got.Transition.ID != want.Transition.ID:
		return fmt.Sprintf("transition %s, want %s", got.Transition.ID, want.Transition.ID)
	case !reflect.DeepEqual(got.Work.ActionIntentIDs, want.Work.ActionIntentIDs):
		return fmt.Sprintf("work action ids %v, want %v", got.Work.ActionIntentIDs, want.Work.ActionIntentIDs)
	case got.Work.State != want.Work.State:
		return fmt.Sprintf("work state %s, want %s", got.Work.State, want.Work.State)
	case exactTime && got.Receipt.CreatedAt != want.Receipt.CreatedAt:
		return fmt.Sprintf("receipt created_at %s, want frozen %s", got.Receipt.CreatedAt, want.Receipt.CreatedAt)
	case exactTime && got.Transition.CreatedAt != want.Transition.CreatedAt:
		return fmt.Sprintf("transition created_at %s, want frozen %s", got.Transition.CreatedAt, want.Transition.CreatedAt)
	case got.Receipt.Outcome != want.Receipt.Outcome:
		return fmt.Sprintf("receipt outcome %s, want %s", got.Receipt.Outcome, want.Receipt.Outcome)
	case got.Receipt.MoveType != want.Receipt.MoveType:
		return fmt.Sprintf("receipt move_type %s, want %s", got.Receipt.MoveType, want.Receipt.MoveType)
	case got.Receipt.StateDelta.Summary != want.Receipt.StateDelta.Summary:
		return fmt.Sprintf("receipt summary %q, want %q", got.Receipt.StateDelta.Summary, want.Receipt.StateDelta.Summary)
	case got.Receipt.StateDelta.Changed != want.Receipt.StateDelta.Changed:
		return fmt.Sprintf("receipt changed %v, want %v", got.Receipt.StateDelta.Changed, want.Receipt.StateDelta.Changed)
	case !reflect.DeepEqual(got.Transition.BeforeRefs, want.Transition.BeforeRefs):
		return fmt.Sprintf("transition before %v, want %v", got.Transition.BeforeRefs, want.Transition.BeforeRefs)
	case !reflect.DeepEqual(got.Transition.AfterRefs, want.Transition.AfterRefs):
		return fmt.Sprintf("transition after %v, want %v", got.Transition.AfterRefs, want.Transition.AfterRefs)
	}
	return ""
}

func ralawReadResultTimes(s *Store, receiptID string) (string, bool) {
	var receipt envelope.Receipt
	if err := s.readEventJSON(receiptID, &receipt); err != nil {
		return "", false
	}
	return receipt.CreatedAt, true
}

func ralawCountCompletions(t *testing.T, s *Store, workID string) int {
	t.Helper()
	entries, err := os.ReadDir(filepath.Join(s.home, "work", "receipted-action-completions", workID))
	if errors.Is(err, os.ErrNotExist) {
		return 0
	}
	if err != nil {
		t.Fatal(err)
	}
	n := 0
	for _, entry := range entries {
		if strings.HasSuffix(entry.Name(), ".json") && !strings.HasPrefix(entry.Name(), ".") {
			n++
		}
	}
	return n
}

func ralawEventLines(t *testing.T, s *Store) int {
	t.Helper()
	events, err := s.eventsFor("")
	if err != nil {
		t.Fatalf("read lifecycle events: %v", err)
	}
	return len(events)
}

func ralawRecover(s *Store, workID string, in ReceiptedActionInput, at time.Time) (ReceiptedActionResult, error) {
	result, err := s.RecordReservedReceiptedAction(workID, in, at)
	if err == nil {
		return result, nil
	}
	reservation, _, completion := ralawPaths(s, workID, in.Action.ID)
	if ralawExists(reservation) || ralawExists(completion) {
		return result, err
	}
	if reserveErr := s.ReserveReceiptedAction(workID, in, at, func() error { return nil }); reserveErr != nil {
		return result, fmt.Errorf("record refused (%v) and re-reserve refused: %w", err, reserveErr)
	}
	return s.RecordReservedReceiptedAction(workID, in, at)
}

func TestLaw_ReceiptedAction_EveryCrashImageRecoversToTheSameSingleCompletion(t *testing.T) {
	c := lawStart(t)
	world := ralawNewWorld(t)
	baseline := filepath.Join(t.TempDir(), "baseline")
	ralawCopyTree(t, world.s.home, baseline)
	var want ReceiptedActionResult
	images := ralawCapture(t, world.s, func() {
		if err := world.s.ReserveReceiptedAction(world.work.ID, world.in, world.at, func() error { return nil }); err != nil {
			t.Fatalf("reference reserve: %v", err)
		}
		var err error
		want, err = world.s.RecordReservedReceiptedAction(world.work.ID, world.in, world.at)
		if err != nil {
			t.Fatalf("reference record: %v", err)
		}
	})
	images = append([]ralawImage{{Name: "nothing", Phase: "start", Home: baseline}}, images...)
	seen := map[string]bool{}
	for _, image := range images {
		seen[image.Name] = true
	}
	for _, name := range []string{"reservation", "pending", "action", "decision", "receipt", "transition", "work", "event", "pending_clear", "reservation_completion"} {
		if !seen[name] {
			c.fatalf("reference run never crossed write boundary %q; cut points seen: %v", name, images)
		}
	}
	wantEvents := ralawEventLines(t, world.s)
	wantCompletion, err := os.ReadFile(filepath.Join(world.s.home, "work", "receipted-action-completions", world.work.ID, world.in.Action.ID+".json"))
	if err != nil {
		t.Fatal(err)
	}
	nested := map[int]bool{}
	for len(nested) < min(c.iterations(pqlawSized(3, 0)), len(images)) {
		nested[c.rng.IntN(len(images))] = true
	}
	for i, image := range images {
		got, completion := ralawCheckImage(c, world, image, want, wantCompletion, wantEvents)
		if !nested[i] {
			continue
		}
		home := filepath.Join(t.TempDir(), "outer")
		ralawCopyTree(t, image.Home, home)
		outer := ralawOpen(t, home)
		inner := ralawCapture(t, outer, func() {
			if _, err := ralawRecover(outer, world.work.ID, world.in, world.at); err != nil {
				c.fatalf("cut %s: outer recovery failed: %v", image, err)
			}
		})
		for _, second := range inner {
			second.Name, second.Phase = image.String()+" then "+second.Phase+"/"+second.Name, "crash"
			ralawCheckImage(c, world, second, got, completion, wantEvents)
		}
	}
}

func ralawCheckImage(c *lawCase, world *ralawWorld, image ralawImage, want ReceiptedActionResult, wantCompletion []byte, wantEvents int) (ReceiptedActionResult, []byte) {
	t := c.t
	t.Helper()
	home := filepath.Join(t.TempDir(), "recover")
	ralawCopyTree(t, image.Home, home)
	s := ralawOpen(t, home)
	temps := ralawTempFiles(t, home)
	reservation, pending, completion := ralawPaths(s, world.work.ID, world.in.Action.ID)
	hadReservation, hadCompletion := ralawExists(reservation), ralawExists(completion)
	frozen := ralawExists(pending)
	if _, ok := ralawReadResultTimes(s, want.Receipt.ID); ok {
		frozen = true
	}
	if !hadReservation && !hadCompletion {
		before := lawTreeBytes(t, home)
		if _, err := s.RecordReservedReceiptedAction(world.work.ID, world.in, world.at); err == nil {
			c.fatalf("cut %s: a completion was recorded with no reservation on disk", image)
		}
		if diff := lawNonAppendChanges(before, lawTreeBytes(t, home), "\x00"); len(diff) != 0 {
			c.fatalf("cut %s: refused record without reservation still changed %v", image, diff)
		}
	}
	got, err := ralawRecover(s, world.work.ID, world.in, world.at)
	if err != nil {
		c.fatalf("cut %s: recovery failed: %v", image, err)
	}
	if why := ralawSameOutcome(got, want, frozen); why != "" {
		c.fatalf("cut %s: recovery finished a different action: %s", image, why)
	}
	if ralawExists(reservation) || ralawExists(pending) {
		c.fatalf("cut %s: recovery left reservation=%v pending=%v", image, ralawExists(reservation), ralawExists(pending))
	}
	if n := ralawCountCompletions(t, s, world.work.ID); n != 1 {
		c.fatalf("cut %s: %d completion records after recovery, want exactly 1", image, n)
	}
	if n := ralawEventLines(t, s); n != wantEvents {
		c.fatalf("cut %s: %d lifecycle events after recovery, want %d", image, n, wantEvents)
	}
	gotCompletion, err := os.ReadFile(completion)
	if err != nil {
		c.fatalf("cut %s: completion unreadable: %v", image, err)
	}
	if frozen && !bytes.Equal(wantCompletion, gotCompletion) {
		c.fatalf("cut %s: completion record differs from the one the uncrashed run wrote", image)
	}
	settled := lawTreeBytes(t, home)
	again, err := s.RecordReservedReceiptedAction(world.work.ID, world.in, world.at)
	if err != nil || !again.Replayed {
		c.fatalf("cut %s: second retry after recovery: replayed=%v err=%v", image, again.Replayed, err)
	}
	if why := ralawSameOutcome(again, got, true); why != "" {
		c.fatalf("cut %s: second retry changed the outcome: %s", image, why)
	}
	if diff := lawNonAppendChanges(settled, lawTreeBytes(t, home), "\x00"); len(diff) != 0 {
		c.fatalf("cut %s: second retry was not a no-op: %v", image, diff)
	}
	if leftovers := ralawTempFiles(t, home); !reflect.DeepEqual(leftovers, temps) {
		c.fatalf("cut %s: recovery left temporary files %v (image had %v)", image, leftovers, temps)
	}
	return got, gotCompletion
}

func ralawPublicationBegan(t *testing.T, s *Store, workID, actionID string) bool {
	t.Helper()
	_, pending, completion := ralawPaths(s, workID, actionID)
	exists, err := s.events.Exists(actionID)
	if err != nil {
		t.Fatalf("read action event: %v", err)
	}
	return exists || ralawExists(pending) || ralawExists(completion)
}

func TestLaw_ReceiptedAction_AbortOnlyBeforePublicationAndBlockerHoldsUntilSettled(t *testing.T) {
	c := lawStart(t)
	world := ralawNewWorld(t)
	baseline := filepath.Join(t.TempDir(), "baseline")
	ralawCopyTree(t, world.s.home, baseline)
	images := ralawCapture(t, world.s, func() {
		if err := world.s.ReserveReceiptedAction(world.work.ID, world.in, world.at, func() error { return nil }); err != nil {
			t.Fatalf("reference reserve: %v", err)
		}
		if _, err := world.s.RecordReservedReceiptedAction(world.work.ID, world.in, world.at); err != nil {
			t.Fatalf("reference record: %v", err)
		}
	})
	images = append([]ralawImage{{Name: "nothing", Phase: "start", Home: baseline}}, images...)
	aborted, refused := 0, 0
	for _, image := range images {
		home := filepath.Join(t.TempDir(), "abort")
		ralawCopyTree(t, image.Home, home)
		s := ralawOpen(t, home)
		reservation, pending, _ := ralawPaths(s, world.work.ID, world.in.Action.ID)
		blocked := ralawExists(reservation) || ralawExists(pending)
		began := ralawPublicationBegan(t, s, world.work.ID, world.in.Action.ID)
		if blocked {
			before := lawTreeBytes(t, home)
			if _, err := s.Advance(world.work.ID, AdvanceInput{To: "verifying", Actor: "operator:test"}, fixedNow.Add(5*time.Minute)); err == nil {
				c.fatalf("cut %s: work advanced past an unsettled receipted action", image)
			}
			if diff := lawNonAppendChanges(before, lawTreeBytes(t, home), "\x00"); len(diff) != 0 {
				c.fatalf("cut %s: refused advance changed %v", image, diff)
			}
		}
		before := lawTreeBytes(t, home)
		err := s.AbortReceiptedActionReservation(world.work.ID, world.in.Action.ID)
		after := lawTreeBytes(t, home)
		if began {
			refused++
			if err == nil {
				c.fatalf("cut %s: abort succeeded after publication began", image)
			}
			if diff := lawNonAppendChanges(before, after, "\x00"); len(diff) != 0 {
				c.fatalf("cut %s: refused abort changed %v", image, diff)
			}
			if _, err := s.RecordReservedReceiptedAction(world.work.ID, world.in, world.at); err != nil {
				c.fatalf("cut %s: refused abort lost the recovery path: %v", image, err)
			}
			continue
		}
		aborted++
		if err != nil {
			c.fatalf("cut %s: abort before publication refused: %v", image, err)
		}
		diff := lawNonAppendChanges(before, after, "\x00")
		rel, _ := filepath.Rel(home, reservation)
		wantDiff := []string(nil)
		if _, ok := before[rel]; ok {
			wantDiff = []string{"removed " + rel}
		}
		if !reflect.DeepEqual(diff, wantDiff) {
			c.fatalf("cut %s: abort changed %v, want exactly %v", image, diff, wantDiff)
		}
		if _, err := s.RecordReservedReceiptedAction(world.work.ID, world.in, world.at); err == nil {
			c.fatalf("cut %s: a completion was recorded after its reservation was aborted", image)
		}
		if diff := lawNonAppendChanges(after, lawTreeBytes(t, home), "\x00"); len(diff) != 0 {
			c.fatalf("cut %s: refused record after abort changed %v", image, diff)
		}
		if again := s.AbortReceiptedActionReservation(world.work.ID, world.in.Action.ID); again != nil {
			c.fatalf("cut %s: second abort is not a no-op: %v", image, again)
		}
		if advanced, err := s.Advance(world.work.ID, AdvanceInput{To: "verifying", Actor: "operator:test"}, fixedNow.Add(5*time.Minute)); err != nil || advanced.State != "verifying" {
			c.fatalf("cut %s: work stayed blocked after abort: state=%s err=%v", image, advanced.State, err)
		}
	}
	if aborted == 0 || refused == 0 {
		c.fatalf("crash images did not reach both sides of publication: aborted=%d refused=%d", aborted, refused)
	}
}

type ralawPrior struct {
	in     ReceiptedActionInput
	direct bool
}

func (w *ralawWorld) record(p ralawPrior) (ReceiptedActionResult, error) {
	if p.direct {
		return w.s.RecordReceiptedAction(w.work.ID, p.in, w.at)
	}
	return w.s.RecordReservedReceiptedAction(w.work.ID, p.in, w.at)
}

func ralawPriorActions(c *lawCase, w *ralawWorld) []ralawPrior {
	var priors []ralawPrior
	for i := range c.rng.IntN(3) {
		in := ralawInput(w.work, fmt.Sprintf("act_ralaw_prior_%d_%s", i, c.hex(6)), fixedNow.Add(time.Minute))
		in.Summary = "prior " + c.token(1, 24)
		in.Changed = c.coin()
		prior := ralawPrior{in: in, direct: c.coin()}
		if !prior.direct {
			if err := w.s.ReserveReceiptedAction(w.work.ID, in, w.at, func() error { return nil }); err != nil {
				c.fatalf("prior reserve %d: %v", i, err)
			}
		}
		if _, err := w.record(prior); err != nil {
			c.fatalf("prior record %d direct=%v: %v", i, prior.direct, err)
		}
		priors = append(priors, prior)
	}
	return priors
}

func ralawWorkFields(t *testing.T, s *Store, workID string) map[string]json.RawMessage {
	t.Helper()
	data, err := os.ReadFile(s.workPath(workID))
	if err != nil {
		t.Fatal(err)
	}
	out := map[string]json.RawMessage{}
	if err := json.Unmarshal(data, &out); err != nil {
		t.Fatal(err)
	}
	return out
}

func ralawChangedKeys(before, after map[string]json.RawMessage) []string {
	var keys []string
	for key, value := range before {
		if other, ok := after[key]; !ok || !bytes.Equal(other, value) {
			keys = append(keys, key)
		}
	}
	for key := range after {
		if _, ok := before[key]; !ok {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func ralawClassify(diff []string, workID, actionID string) []string {
	var unexpected []string
	for _, line := range diff {
		verb, path, _ := strings.Cut(line, " ")
		switch {
		case strings.HasSuffix(path, "/") && verb == "added":
		case verb == "added" && path == filepath.Join("work", "receipted-action-completions", workID, actionID+".json"):
		case verb == "removed" && path == filepath.Join("work", "receipted-action-reservations", workID+".json"):
		case verb == "changed" && path == filepath.Join("work", "work", workID+".json"):
		default:
			unexpected = append(unexpected, line)
		}
	}
	return unexpected
}

func TestLaw_ReceiptedAction_TransitionsChangeOnlyTheirNamedFields(t *testing.T) {
	c := lawStart(t)
	for iteration := 0; iteration < c.iterations(pqlawSized(3, 1)); iteration++ {
		world := ralawNewWorld(t)
		priors := ralawPriorActions(c, world)
		prior := len(priors)
		in := ralawInput(world.work, "act_ralaw_frame_"+c.hex(8), fixedNow.Add(time.Minute))
		in.Summary = c.token(1, 40)
		in.Changed = c.coin()
		home := world.s.home
		start := lawTreeBytes(t, home)
		startWork := ralawWorkFields(t, world.s, world.work.ID)
		if err := world.s.ReserveReceiptedAction(world.work.ID, in, world.at, func() error { return nil }); err != nil {
			c.fatalf("prior=%d reserve: %v", prior, err)
		}
		reserved := lawTreeBytes(t, home)
		reservationRel := filepath.Join("work", "receipted-action-reservations", world.work.ID+".json")
		for _, line := range lawNonAppendChanges(start, reserved, "\x00") {
			if line != "added "+reservationRel && !strings.HasSuffix(line, "/") {
				c.fatalf("prior=%d reserve changed %q; reserve may only add its reservation", prior, line)
			}
		}
		if _, ok := reserved[reservationRel]; !ok {
			c.fatalf("prior=%d reserve wrote no reservation", prior)
		}
		if err := world.s.ReserveReceiptedAction(world.work.ID, in, world.at, func() error { return nil }); err != nil {
			c.fatalf("prior=%d second identical reserve: %v", prior, err)
		}
		if diff := lawNonAppendChanges(reserved, lawTreeBytes(t, home), "\x00"); len(diff) != 0 {
			c.fatalf("prior=%d second identical reserve changed %v", prior, diff)
		}
		eventsBefore := ralawEventLines(t, world.s)
		result, err := world.s.RecordReservedReceiptedAction(world.work.ID, in, world.at)
		if err != nil {
			c.fatalf("prior=%d record: %v", prior, err)
		}
		recorded := lawTreeBytes(t, home)
		refs := []string{in.Action.ID, result.Decision.ID, result.Receipt.ID, result.Transition.ID}
		if unexpected := ralawClassify(lawNonAppendChanges(reserved, recorded, "events"+string(filepath.Separator)), world.work.ID, in.Action.ID); len(unexpected) != 0 {
			c.fatalf("prior=%d record changed paths it does not name: %v", prior, unexpected)
		}
		for _, ref := range refs {
			if exists, err := world.s.events.Exists(ref); err != nil || !exists {
				c.fatalf("prior=%d record did not publish %s: exists=%v err=%v", prior, ref, exists, err)
			}
		}
		if _, ok := recorded[reservationRel]; ok {
			c.fatalf("prior=%d record left its reservation", prior)
		}
		if n := ralawEventLines(t, world.s); n != eventsBefore+1 {
			c.fatalf("prior=%d record appended %d lifecycle events, want 1", prior, n-eventsBefore)
		}
		endWork := ralawWorkFields(t, world.s, world.work.ID)
		changed := ralawChangedKeys(startWork, endWork)
		for _, key := range changed {
			if key != "run_ids" && key != "policy_decision_id" {
				c.fatalf("prior=%d record changed work field %q; changed=%v", prior, key, changed)
			}
		}
		var beforeIDs, afterIDs []string
		_ = json.Unmarshal(startWork["run_ids"], &beforeIDs)
		_ = json.Unmarshal(endWork["run_ids"], &afterIDs)
		if want := append(append([]string(nil), beforeIDs...), in.Action.ID); !reflect.DeepEqual(afterIDs, want) {
			c.fatalf("prior=%d action ids %v, want %v", prior, afterIDs, want)
		}
		var decisionID string
		_ = json.Unmarshal(endWork["policy_decision_id"], &decisionID)
		if decisionID != result.Decision.ID {
			c.fatalf("prior=%d policy decision %q, want %q", prior, decisionID, result.Decision.ID)
		}
		if result.Work.State != "running" || string(endWork["state"]) != `"running"` {
			c.fatalf("prior=%d record moved the work to %s", prior, result.Work.State)
		}
		settled := lawTreeBytes(t, home)
		if prior > 0 {
			old := priors[c.rng.IntN(prior)]
			replayed, err := world.record(old)
			if err != nil || !replayed.Replayed || replayed.Work.PolicyDecisionID != result.Decision.ID {
				c.fatalf("prior=%d replay of older action %s direct=%v: replayed=%v decision=%q err=%v", prior, old.in.Action.ID, old.direct, replayed.Replayed, replayed.Work.PolicyDecisionID, err)
			}
			if diff := lawNonAppendChanges(settled, lawTreeBytes(t, home), "\x00"); len(diff) != 0 {
				c.fatalf("prior=%d replay of older action %s direct=%v changed %v", prior, old.in.Action.ID, old.direct, diff)
			}
		}
		abortIn := ralawInput(world.work, "act_ralaw_abort_"+c.hex(8), fixedNow.Add(time.Minute))
		if err := world.s.ReserveReceiptedAction(world.work.ID, abortIn, world.at, func() error { return nil }); err != nil {
			c.fatalf("prior=%d second reserve: %v", prior, err)
		}
		if err := world.s.AbortReceiptedActionReservation(world.work.ID, abortIn.Action.ID); err != nil {
			c.fatalf("prior=%d abort: %v", prior, err)
		}
		if diff := lawNonAppendChanges(settled, lawTreeBytes(t, home), "\x00"); len(diff) != 0 {
			c.fatalf("prior=%d reserve then abort is not a round trip: %v", prior, diff)
		}
	}
}
