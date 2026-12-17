package operatornotice

import (
	"bytes"
	"slices"
	"strings"
	"testing"
	"time"

	"compound/internal/work"
)

const releaseItem = "work_held_item"

func releaseWork(t *testing.T, f *deviceFixture, in work.AdvanceInput) (string, error) {
	t.Helper()
	store, err := work.Open(f.home)
	if err != nil {
		t.Fatal(err)
	}
	in.To, in.Actor = "ready", "lane:agent"
	released, err := store.Advance(releaseItem, in, f.now.Add(time.Minute))
	if err != nil {
		current, getErr := store.Get(releaseItem)
		if getErr != nil || current.State != "held" {
			t.Fatalf("a refused release must leave the item held: %+v %v", current, getErr)
		}
		return "", err
	}
	return strings.Join(released.EvidenceRefs, " "), nil
}

func TestSignedDeviceYesReleasesExactlyItsHeldItem(t *testing.T) {
	f := newDeviceFixtureFor(t, seedHeldHome(t, releaseItem), releaseItem, false)
	f.grant(t)
	if _, stderr, err := f.replySigned(t, f.fields("yes"), "41"); err != nil {
		t.Fatalf("device answer: %v %q", err, stderr)
	}
	if stdout, stderr, code := f.run("check", "--device-scope", f.scope, f.question.ID); code != 0 || !strings.Contains(stdout, `"result": "valid"`) || !strings.Contains(stdout, `"item_id": "`+releaseItem+`"`) {
		t.Fatalf("check = %d %s %s", code, stdout, stderr)
	}
	if _, err := releaseWork(t, f, work.AdvanceInput{PhoneAnswer: f.question.ID}); err == nil || !strings.Contains(err.Error(), "--device-scope") {
		t.Fatalf("a device answer without its scope must refuse: %v", err)
	}
	approved := f.queue(t)
	f.writeScope(t, "", fixtureDevice, spkiB64(t, &f.key.PublicKey), fixedNow.Add(48*time.Hour))
	if _, err := releaseWork(t, f, work.AdvanceInput{PhoneAnswer: f.question.ID, DeviceScope: f.scope}); err == nil || !strings.Contains(err.Error(), "no policy-allowed record") {
		t.Fatalf("a scope the grant never named must refuse even with the same key: %v", err)
	}
	f.writeScope(t, "", fixtureDevice, spkiB64(t, &f.key.PublicKey), fixedNow.Add(24*time.Hour))
	writeFixtureFile(t, ReturnQueuePath(f.home), bytes.Replace(approved, []byte(`"answer_signed_at":"`), []byte(`"answer_signed_at":"1`), 1))
	if _, err := releaseWork(t, f, work.AdvanceInput{PhoneAnswer: f.question.ID, DeviceScope: f.scope}); err == nil || !strings.Contains(err.Error(), "does not verify") {
		t.Fatalf("an edited answer must refuse: %v", err)
	}
	writeFixtureFile(t, ReturnQueuePath(f.home), approved)
	refs, err := releaseWork(t, f, work.AdvanceInput{PhoneAnswer: f.question.ID, DeviceScope: f.scope})
	if err != nil || !strings.Contains(refs, "phone_answer:"+f.question.ID) || !strings.Contains(refs, "phone_answer_route:device:"+fixtureDevice) {
		t.Fatalf("signed yes must release its item: %q %v", refs, err)
	}
}

func TestSignedDeviceNoAndForeignQuestionsKeepTheHold(t *testing.T) {
	f := newDeviceFixtureFor(t, seedHeldHome(t, releaseItem), releaseItem, false)
	f.grant(t)
	if _, stderr, err := f.replySigned(t, f.fields("no"), "41"); err != nil {
		t.Fatalf("device answer: %v %q", err, stderr)
	}
	if _, err := releaseWork(t, f, work.AdvanceInput{PhoneAnswer: f.question.ID, DeviceScope: f.scope}); err == nil || !strings.Contains(err.Error(), "only yes") {
		t.Fatalf("a no must keep the hold: %v", err)
	}
	if _, err := releaseWork(t, f, work.AdvanceInput{PhoneAnswer: ReturnQueueIDFor("device_item", "phone"), DeviceScope: f.scope}); err == nil || !strings.Contains(err.Error(), "no phone question") {
		t.Fatalf("an unknown question must refuse: %v", err)
	}
}

func TestRecordedReplyYesReleasesAndAHandWrittenAnswerDoesNot(t *testing.T) {
	f := newDeviceFixtureFor(t, seedHeldHome(t, releaseItem), releaseItem, true)
	issued := f.queue(t)
	writeFixtureFile(t, ReturnQueuePath(f.home), bytes.Replace(issued, []byte(`"issued_at":`), []byte(`"answer":"yes","answered_at":"`+f.now.UTC().Format(time.RFC3339)+`","message_id":"41","issued_at":`), 1))
	if stdout, _, code := f.run("check", f.question.ID); code == 0 || !strings.Contains(stdout, "no policy-allowed record") {
		t.Fatalf("a hand-written answer must not check: %d %s", code, stdout)
	}
	if _, err := releaseWork(t, f, work.AdvanceInput{PhoneAnswer: f.question.ID}); err == nil || !strings.Contains(err.Error(), "no policy-allowed record") {
		t.Fatalf("a hand-written answer must not release: %v", err)
	}
	writeFixtureFile(t, ReturnQueuePath(f.home), issued)
	writeFixturePolicy(t, f.home, "standing_grants:\n  - id: fixture_direct\n    capability: operator_notice.phone\n    mutation_class: local_reversible\n    reversibility_ceiling: easy\n    blast_radius: local\n")
	if _, err := phoneAnswer(f.home, f.question.ID, "yes", "41", f.question.Line, f.now); err != nil {
		t.Fatalf("reply: %v", err)
	}
	if _, err := releaseWork(t, f, work.AdvanceInput{PhoneAnswer: f.question.ID, DeviceScope: f.scope}); err == nil || !strings.Contains(err.Error(), "device scope") {
		t.Fatalf("a reply answer is not read with a device scope: %v", err)
	}
	refs, err := releaseWork(t, f, work.AdvanceInput{PhoneAnswer: f.question.ID})
	if err != nil || !slices.Contains(strings.Fields(refs), "phone_answer_route:"+phoneRoute) {
		t.Fatalf("a recorded reply yes must release its item: %q %v", refs, err)
	}
}
