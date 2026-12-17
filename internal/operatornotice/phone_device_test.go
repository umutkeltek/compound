package operatornotice

import (
	"bytes"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	"compound/internal/work"
)

const (
	fixtureDevice   = "dev-fixture-1"
	fixtureQuestion = "Ship the fixture?"
	fixtureYes      = "Ship it."
	fixtureNo       = "Keep it."
)

type deviceFixture struct {
	home, scope string
	key         *ecdsa.PrivateKey
	question    PhoneView
	deadline    string
	now         time.Time
}

func newDeviceFixture(t *testing.T, issue bool) *deviceFixture {
	t.Helper()
	return newDeviceFixtureFor(t, seedHeldHome(t), "device_item", issue)
}

func newDeviceFixtureFor(t *testing.T, h, itemID string, issue bool) *deviceFixture {
	t.Helper()
	store, err := work.Open(h)
	if err != nil {
		t.Fatal(err)
	}
	parent, err := store.Create(work.CreateInput{Owner: "agent", State: "ready", SuccessPredicate: "Ask a fixture question"}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.Claim(parent.ID, "agent", fixedNow); err != nil {
		t.Fatal(err)
	}
	deadline := fixedNow.Add(2 * time.Hour).Format(time.RFC3339)
	staged, err := phoneStage(h, parent.ID, "agent", PhoneQuestion{
		ItemID: itemID, Question: fixtureQuestion, Yes: fixtureYes, No: fixtureNo,
		Reason: "cannot-undo", Phone: true, Deadline: deadline,
	}, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if issue {
		writeFixturePolicy(t, h, "standing_grants:\n  - id: fixture_direct\n    capability: operator_notice.phone\n    mutation_class: external_side_effect\n    reversibility_ceiling: irreversible\n    blast_radius: local\n    destination: operator-direct\n")
		issued, err := phoneTake(h, fixedNow)
		if err != nil || issued.Status != "issued" {
			t.Fatalf("issue fixture = %+v, %v", issued, err)
		}
		staged = issued
		writeFixturePolicy(t, h, "standing_grants: []\n")
	}
	f := &deviceFixture{home: h, scope: filepath.Join(t.TempDir(), "device-scope.json"), key: newP256(t), question: staged, deadline: deadline, now: fixedNow.Add(time.Minute)}
	f.writeScope(t, "", fixtureDevice, spkiB64(t, &f.key.PublicKey), fixedNow.Add(24*time.Hour))
	return f
}

func newP256(t *testing.T) *ecdsa.PrivateKey {
	t.Helper()
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	return key
}

func spkiB64(t *testing.T, public any) string {
	t.Helper()
	der, err := x509.MarshalPKIXPublicKey(public)
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(der)
}

func writeFixtureFile(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}

func writeFixturePolicy(t *testing.T, h, body string) {
	t.Helper()
	writeFixtureFile(t, filepath.Join(h, "config", "policy.yaml"), []byte(body))
}

func (f *deviceFixture) writeScope(t *testing.T, schema, device, key string, notAfter time.Time) {
	t.Helper()
	if schema == "" {
		schema = "compound.device_phone_scope.v0.2"
	}
	body, err := json.Marshal(map[string]string{"schema_version": schema, "device_id": device, "public_key_spki_b64": key, "not_after": notAfter.UTC().Format(time.RFC3339)})
	if err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, f.scope, body)
}

func (f *deviceFixture) grant(t *testing.T) {
	t.Helper()
	route, err := loadDevicePhoneRoute(f.scope)
	if err != nil {
		t.Fatal(err)
	}
	writeFixturePolicy(t, f.home, fmt.Sprintf("standing_grants:\n  - id: fixture_device\n    capability: %s\n    mutation_class: external_side_effect\n    reversibility: irreversible\n    blast_radius: local\n    destination: %q\n", devicePhoneCapability, route.destination))
}

type signedFields struct {
	device, id, question, yes, no, deadline, answer, signedAt string
	key                                                       *ecdsa.PrivateKey
}

func (f *deviceFixture) fields(answer string) signedFields {
	return signedFields{
		device: fixtureDevice, id: f.question.ID, question: fixtureQuestion, yes: fixtureYes, no: fixtureNo, deadline: f.deadline,
		answer: answer, signedAt: strconv.FormatInt(f.now.Unix(), 10), key: f.key,
	}
}

func sign(t *testing.T, s signedFields) string {
	t.Helper()
	fieldsDigest := sha256.Sum256([]byte(s.question + "\n" + s.yes + "\n" + s.no + "\n" + s.deadline))
	statement := "compound.device_answer.v1\n" + s.device + "\n" + s.id + "\n" + fmt.Sprintf("%x", fieldsDigest) + "\n" + s.answer + "\n" + s.signedAt
	digest := sha256.Sum256([]byte(statement))
	sig, err := ecdsa.SignASN1(rand.Reader, s.key, digest[:])
	if err != nil {
		t.Fatal(err)
	}
	return base64.StdEncoding.EncodeToString(sig)
}

func (f *deviceFixture) run(args ...string) (string, string, int) {
	var stdout, stderr bytes.Buffer
	code := runPhoneCLI(f.home, args, &stdout, &stderr, f.now)
	return stdout.String(), stderr.String(), code
}

func (f *deviceFixture) reply(answer, receipt, signedAt, signature string) (PhoneView, string, error) {
	stdout, stderr, code := f.run("reply", "--device-scope", f.scope, f.question.ID, answer, receipt, signedAt, signature)
	var view PhoneView
	if code != 0 {
		return view, stderr, fmt.Errorf("exit %d", code)
	}
	return view, "", json.Unmarshal([]byte(stdout), &view)
}

func (f *deviceFixture) replySigned(t *testing.T, s signedFields, receipt string) (PhoneView, string, error) {
	t.Helper()
	return f.reply(s.answer, receipt, s.signedAt, sign(t, s))
}

func (f *deviceFixture) queue(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(ReturnQueuePath(f.home))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDeviceReplyRecordsOnlyASignedAnswerUnderAnExactGrant(t *testing.T) {
	cases := []struct {
		name      string
		issue     bool
		setup     func(t *testing.T, f *deviceFixture)
		sign      func(f *deviceFixture, s *signedFields)
		answer    string
		receipt   string
		signature string
		refusal   string
	}{
		{name: "issued question with grant", issue: true},
		{name: "staged open question with grant"},
		{name: "signed nine minutes ahead", sign: func(f *deviceFixture, s *signedFields) {
			s.signedAt = strconv.FormatInt(f.now.Add(9*time.Minute).Unix(), 10)
		}},
		{name: "no grant", refusal: "refused", setup: func(t *testing.T, f *deviceFixture) { writeFixturePolicy(t, f.home, "standing_grants: []\n") }},
		{name: "signed by another key", refusal: "does not verify", sign: func(f *deviceFixture, s *signedFields) { s.key = newP256(t) }},
		{name: "signed over another answer", answer: "yes", refusal: "does not verify", sign: func(f *deviceFixture, s *signedFields) { s.answer = "no" }},
		{name: "signed over another question id", refusal: "does not verify", sign: func(f *deviceFixture, s *signedFields) { s.id = "rq_other" }},
		{name: "signed over other choice text", refusal: "does not verify", sign: func(f *deviceFixture, s *signedFields) { s.yes = "Ship it!" }},
		{name: "signed over another deadline", refusal: "does not verify", sign: func(f *deviceFixture, s *signedFields) {
			s.deadline = fixedNow.Add(3 * time.Hour).Format(time.RFC3339)
		}},
		{name: "signed for another device", refusal: "does not verify", sign: func(f *deviceFixture, s *signedFields) { s.device = "dev-fixture-2" }},
		{name: "signed too far ahead", refusal: "SIGNED_AT is before", sign: func(f *deviceFixture, s *signedFields) {
			s.signedAt = strconv.FormatInt(f.now.Add(11*time.Minute).Unix(), 10)
		}},
		{name: "signed before the question was created", refusal: "SIGNED_AT is before", sign: func(f *deviceFixture, s *signedFields) {
			s.signedAt = strconv.FormatInt(fixedNow.Add(-time.Second).Unix(), 10)
		}},
		{name: "signed_at not decimal", refusal: "decimal unix seconds", sign: func(f *deviceFixture, s *signedFields) {
			s.signedAt = "0" + s.signedAt
		}},
		{name: "scope past not_after", refusal: "scope ended", setup: func(t *testing.T, f *deviceFixture) {
			f.writeScope(t, "", fixtureDevice, spkiB64(t, &f.key.PublicKey), f.now)
			f.grant(t)
		}},
		{name: "scope with an RSA key", refusal: "P-256", setup: func(t *testing.T, f *deviceFixture) {
			rsaKey, err := rsa.GenerateKey(rand.Reader, 2048)
			if err != nil {
				t.Fatal(err)
			}
			f.writeScope(t, "", fixtureDevice, spkiB64(t, &rsaKey.PublicKey), fixedNow.Add(24*time.Hour))
		}},
		{name: "scope with a P-384 key", refusal: "P-256", setup: func(t *testing.T, f *deviceFixture) {
			p384, err := ecdsa.GenerateKey(elliptic.P384(), rand.Reader)
			if err != nil {
				t.Fatal(err)
			}
			f.writeScope(t, "", fixtureDevice, spkiB64(t, &p384.PublicKey), fixedNow.Add(24*time.Hour))
		}},
		{name: "scope key not base64", refusal: "not standard base64", setup: func(t *testing.T, f *deviceFixture) {
			f.writeScope(t, "", fixtureDevice, "not*base64", fixedNow.Add(24*time.Hour))
		}},
		{name: "scope with an unknown field", refusal: "unknown field", setup: func(t *testing.T, f *deviceFixture) {
			writeFixtureFile(t, f.scope, []byte(`{"schema_version":"compound.device_phone_scope.v0.2","device_id":"dev-fixture-1","public_key_spki_b64":"`+spkiB64(t, &f.key.PublicKey)+`","not_after":"2026-08-07T12:00:00Z","adapter_sha256":"00"}`))
		}},
		{name: "scope with the v0.1 schema", refusal: "v0.2 scope", setup: func(t *testing.T, f *deviceFixture) {
			f.writeScope(t, "compound.device_phone_scope.v0.1", fixtureDevice, spkiB64(t, &f.key.PublicKey), fixedNow.Add(24*time.Hour))
		}},
		{name: "scope names another device than the grant", refusal: "refused", setup: func(t *testing.T, f *deviceFixture) {
			f.writeScope(t, "", "dev-fixture-2", spkiB64(t, &f.key.PublicKey), fixedNow.Add(24*time.Hour))
		}, sign: func(f *deviceFixture, s *signedFields) { s.device = "dev-fixture-2" }},
		{name: "scope names another key than the grant", refusal: "refused", setup: func(t *testing.T, f *deviceFixture) {
			f.key = newP256(t)
			f.writeScope(t, "", fixtureDevice, spkiB64(t, &f.key.PublicKey), fixedNow.Add(24*time.Hour))
		}},
		{name: "signature not base64", signature: "%%%", refusal: "not standard base64"},
		{name: "receipt not numeric", receipt: "07", refusal: "numeric device receipt"},
		{name: "answer is not yes or no", answer: "maybe", refusal: "exact yes or no"},
		{name: "withdrawn", refusal: "not open", setup: func(t *testing.T, f *deviceFixture) {
			if _, err := phoneWithdraw(f.home, f.question.ID, "agent", f.now); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "past deadline", refusal: "not open", setup: func(t *testing.T, f *deviceFixture) { f.now = fixedNow.Add(3 * time.Hour) }},
		{name: "answered by Telegram", issue: true, refusal: "already answered", setup: func(t *testing.T, f *deviceFixture) {
			if _, err := phoneAnswer(f.home, f.question.ID, "yes", "41", f.question.Line, f.now); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDeviceFixture(t, tc.issue)
			f.grant(t)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			fields := f.fields("yes")
			if tc.sign != nil {
				tc.sign(f, &fields)
			}
			signature := sign(t, fields)
			answer, receipt := fields.answer, "41"
			if tc.answer != "" {
				answer = tc.answer
			}
			if tc.receipt != "" {
				receipt = tc.receipt
			}
			if tc.signature != "" {
				signature = tc.signature
			}
			before := f.queue(t)
			view, stderr, err := f.reply(answer, receipt, fields.signedAt, signature)
			if tc.refusal != "" {
				if err == nil || !strings.Contains(stderr, tc.refusal) {
					t.Fatalf("want refusal %q, got %+v %v %q", tc.refusal, view, err, stderr)
				}
				if tc.refusal == "refused" && !strings.Contains(stderr, "pol_") {
					t.Fatalf("refusal names no policy decision: %q", stderr)
				}
				if !bytes.Equal(before, f.queue(t)) {
					t.Fatal("a refused device answer changed the queue")
				}
				return
			}
			if err != nil || view.Status != "answered" || view.Answer != "yes" || view.Route != "device:"+fixtureDevice {
				t.Fatalf("device answer = %+v %v %q", view, err, stderr)
			}
			entries, err := readReturnQueue(f.home)
			if err != nil {
				t.Fatal(err)
			}
			stored := entries[0].Phone
			if stored.MessageID != "41" || stored.Route != "device:"+fixtureDevice || stored.Signature != signature || stored.SignedAt != fields.signedAt {
				t.Fatalf("stored answer = %+v", stored)
			}
			if stdout, stderr, code := f.run("verify", "--device-scope", f.scope, f.question.ID); code != 0 || !strings.Contains(stdout, `"result": "valid"`) {
				t.Fatalf("verify after answer = %d %s %s", code, stdout, stderr)
			}
		})
	}
}

func TestDeviceReplyRepeatIsIdempotentAndAChangeIsRefused(t *testing.T) {
	f := newDeviceFixture(t, false)
	f.grant(t)
	first := f.fields("yes")
	signature := sign(t, first)
	if _, stderr, err := f.reply("yes", "41", first.signedAt, signature); err != nil {
		t.Fatalf("first answer: %v %q", err, stderr)
	}
	answered := f.queue(t)
	f.now = f.now.Add(time.Minute)
	if view, stderr, err := f.reply("yes", "41", first.signedAt, signature); err != nil || view.Status != "answered" {
		t.Fatalf("same answer again: %+v %v %q", view, err, stderr)
	}
	if !bytes.Equal(answered, f.queue(t)) {
		t.Fatal("a repeated answer changed the queue")
	}
	later := f.fields("yes")
	no := f.fields("no")
	for name, change := range map[string][3]string{
		"other receipt":   {"yes", "42", signature},
		"other answer":    {"no", "41", sign(t, no)},
		"other signed_at": {"yes", "41", sign(t, later)},
		"other signature": {"yes", "41", sign(t, first)},
	} {
		signedAt := first.signedAt
		if name == "other signed_at" || name == "other answer" {
			signedAt = later.signedAt
		}
		if _, stderr, err := f.reply(change[0], change[1], signedAt, change[2]); err == nil || !strings.Contains(stderr, "already answered") {
			t.Fatalf("%s accepted: %v %q", name, err, stderr)
		}
	}
	if !bytes.Equal(answered, f.queue(t)) {
		t.Fatal("a refused change altered the queue")
	}
}

func TestLegacyReplyRetryMatchesOnlyALegacyAnswer(t *testing.T) {
	f := newDeviceFixture(t, true)
	f.grant(t)
	if _, stderr, err := f.replySigned(t, f.fields("yes"), "41"); err != nil {
		t.Fatalf("device answer: %v %q", err, stderr)
	}
	answered := f.queue(t)
	if _, err := phoneAnswer(f.home, f.question.ID, "yes", "41", f.question.Line, f.now); err == nil {
		t.Fatal("a Telegram-form retry succeeded against a device answer")
	}
	if !bytes.Equal(answered, f.queue(t)) {
		t.Fatal("a refused retry altered the queue")
	}

	legacy := newDeviceFixture(t, true)
	writeFixturePolicy(t, legacy.home, "standing_grants:\n  - id: fixture_direct\n    capability: operator_notice.phone\n    mutation_class: local_reversible\n    reversibility_ceiling: easy\n    blast_radius: local\n")
	if _, err := phoneAnswer(legacy.home, legacy.question.ID, "yes", "41", legacy.question.Line, legacy.now); err != nil {
		t.Fatalf("Telegram answer: %v", err)
	}
	recorded := legacy.queue(t)
	if view, err := phoneAnswer(legacy.home, legacy.question.ID, "yes", "41", legacy.question.Line, legacy.now.Add(time.Minute)); err != nil || view.Status != "answered" || view.Route != "" {
		t.Fatalf("Telegram retry of a Telegram answer = %+v %v", view, err)
	}
	if !bytes.Equal(recorded, legacy.queue(t)) {
		t.Fatal("a Telegram retry changed the queue")
	}
}

func TestDeviceVerifyRechecksTheStoredRecord(t *testing.T) {
	f := newDeviceFixture(t, false)
	f.grant(t)
	if stdout, _, code := f.run("verify", "--device-scope", f.scope, f.question.ID); code == 0 || !strings.Contains(stdout, `"result": "invalid"`) {
		t.Fatalf("verify before any answer = %d %s", code, stdout)
	}
	if _, stderr, err := f.replySigned(t, f.fields("yes"), "41"); err != nil {
		t.Fatalf("device answer: %v %q", err, stderr)
	}
	if stdout, stderr, code := f.run("verify", "--device-scope", f.scope, f.question.ID); code != 0 || !strings.Contains(stdout, `"result": "valid"`) {
		t.Fatalf("verify = %d %s %s", code, stdout, stderr)
	}
	tampered := bytes.Replace(f.queue(t), []byte(`"answer":"yes"`), []byte(`"answer":"no"`), 1)
	writeFixtureFile(t, ReturnQueuePath(f.home), tampered)
	if stdout, _, code := f.run("verify", "--device-scope", f.scope, f.question.ID); code == 0 || !strings.Contains(stdout, "does not verify") {
		t.Fatalf("verify of a changed answer = %d %s", code, stdout)
	}
	f.writeScope(t, "", fixtureDevice, spkiB64(t, &newP256(t).PublicKey), fixedNow.Add(24*time.Hour))
	if stdout, _, code := f.run("verify", "--device-scope", f.scope, f.question.ID); code == 0 || !strings.Contains(stdout, `"result": "invalid"`) {
		t.Fatalf("verify under another key = %d %s", code, stdout)
	}
}

func TestPhoneListCarriesTheStoredFields(t *testing.T) {
	f := newDeviceFixture(t, false)
	stdout, stderr, code := f.run("list")
	var views []map[string]any
	if code != 0 || json.Unmarshal([]byte(stdout), &views) != nil || len(views) != 1 {
		t.Fatalf("list = %d %s %s", code, stdout, stderr)
	}
	want := map[string]string{
		"question": fixtureQuestion, "yes": fixtureYes, "no": fixtureNo, "deadline": f.deadline,
		"created_at": fixedNow.Format(time.RFC3339), "line": f.question.Line,
	}
	for key, value := range want {
		if views[0][key] != value {
			t.Fatalf("list %s = %v, want %q", key, views[0][key], value)
		}
	}
	if _, ok := views[0]["answer_route"]; ok {
		t.Fatalf("an unanswered question lists an answer route: %s", stdout)
	}
}

func TestStageRefusesTheLineLabelsInsideAField(t *testing.T) {
	for name, q := range map[string]PhoneQuestion{
		"question with Yes label": {Question: "Pick Yes: now or later?", Yes: "Now.", No: "Later."},
		"yes with No label":       {Question: "Ship it?", Yes: "Ship. No: keep it.", No: "Keep."},
		"yes starting with label": {Question: "Ship it?", Yes: "No: keep it.", No: "Keep."},
		"no ending with label":    {Question: "Ship it?", Yes: "Ship.", No: "Keep it. No reply by"},
	} {
		t.Run(name, func(t *testing.T) {
			h := seedHeldHome(t)
			q.ItemID, q.Reason, q.Deadline = "label_item", "cannot-undo", fixedNow.Add(time.Hour).Format(time.RFC3339)
			if _, err := phoneStage(h, "work_fixture", "agent", q, fixedNow); err == nil || !strings.Contains(err.Error(), "line labels") {
				t.Fatalf("stage accepted a line label: %v", err)
			}
			if _, err := os.Stat(ReturnQueuePath(h)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("a refused stage wrote the queue: %v", err)
			}
		})
	}
}

func TestDeviceAnswerRouteIsAssignedByTheQueue(t *testing.T) {
	h := seedHeldHome(t)
	for _, q := range []PhoneQuestion{
		{Route: "device:" + fixtureDevice},
		{Signature: "c2ln"},
		{SignedAt: "42"},
	} {
		q.ItemID, q.Question, q.Yes, q.No, q.Reason = "route_set", "Ship it?", "Ship.", "Keep.", "cannot-undo"
		q.Deadline = fixedNow.Add(time.Hour).Format(time.RFC3339)
		if _, err := phoneStage(h, "work_fixture", "agent", q, fixedNow); err == nil || !strings.Contains(err.Error(), "assigned by the queue") {
			t.Fatalf("stage accepted a preset answer field %+v: %v", q, err)
		}
	}
}

func TestPhoneAnswersReadTheClockInsideTheQueueLock(t *testing.T) {
	f := newDeviceFixture(t, true)
	f.grant(t)
	lockHeld := func(t *testing.T) phoneClock {
		return func() time.Time {
			file, err := os.OpenFile(filepath.Join(filepath.Dir(ReturnQueuePath(f.home)), "return-queue.lock"), os.O_RDWR, 0)
			if err != nil {
				t.Fatalf("clock read before the lock file exists: %v", err)
			}
			defer file.Close()
			if err := syscall.Flock(int(file.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err == nil {
				syscall.Flock(int(file.Fd()), syscall.LOCK_UN)
				t.Fatal("clock read while the queue lock was free")
			}
			return f.now
		}
	}
	s := f.fields("yes")
	route, err := loadDevicePhoneRoute(f.scope)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := phoneDeviceAnswer(f.home, route, f.question.ID, "yes", "41", s.signedAt, sign(t, s), lockHeld(t)); err != nil {
		t.Fatalf("device answer: %v", err)
	}
	if _, err := phoneAnswerWith(f.home, f.question.ID, "yes", "41", f.question.Line, lockHeld(t)); err == nil {
		t.Fatal("a Telegram retry matched a device answer")
	}
}
