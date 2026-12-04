package operatornotice

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/work"
)

type deviceFixture struct {
	home, scope, adapter string
	question             PhoneView
	now                  time.Time
}

func newDeviceFixture(t *testing.T, issue bool) *deviceFixture {
	t.Helper()
	h := seedHeldHome(t)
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
	staged, err := phoneStage(h, parent.ID, "agent", PhoneQuestion{
		ItemID: "device_item", Question: "Ship the fixture?", Yes: "Ship it.", No: "Keep it.",
		Reason: "cannot-undo", Phone: true, Deadline: fixedNow.Add(2 * time.Hour).Format(time.RFC3339),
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
	files := t.TempDir()
	f := &deviceFixture{home: h, scope: filepath.Join(files, "device-scope.json"), adapter: filepath.Join(files, "adapter.py"), question: staged, now: fixedNow.Add(time.Minute)}
	writeFixtureFile(t, f.adapter, []byte("fixture adapter"))
	f.writeScope(t, devicePhoneScope{SchemaVersion: devicePhoneScopeSchema, DeviceID: "dev-fixture-1", AdapterDigest: fixtureDigest("fixture adapter"), NotAfter: fixedNow.Add(24 * time.Hour).Format(time.RFC3339)})
	return f
}

func fixtureDigest(s string) string { return fmt.Sprintf("%x", sha256.Sum256([]byte(s))) }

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

func (f *deviceFixture) writeScope(t *testing.T, scope devicePhoneScope) {
	t.Helper()
	body, err := json.Marshal(scope)
	if err != nil {
		t.Fatal(err)
	}
	writeFixtureFile(t, f.scope, body)
}

func (f *deviceFixture) grant(t *testing.T) {
	t.Helper()
	route, err := loadDevicePhoneRoute(f.scope, f.adapter, f.now)
	if err != nil {
		t.Fatal(err)
	}
	writeFixturePolicy(t, f.home, fmt.Sprintf("standing_grants:\n  - id: fixture_device\n    capability: %s\n    mutation_class: external_side_effect\n    reversibility: irreversible\n    blast_radius: local\n    destination: %q\n", devicePhoneCapability, route.destination))
}

func (f *deviceFixture) reply(answer, receipt, line string) (PhoneView, string, error) {
	var stdout, stderr bytes.Buffer
	code := runPhoneCLI(f.home, []string{"reply", "--device-scope", f.scope, f.adapter, f.question.ID, answer, receipt, line}, &stdout, &stderr, f.now)
	var view PhoneView
	if code == 0 {
		if err := json.Unmarshal(stdout.Bytes(), &view); err != nil {
			return view, "", err
		}
		return view, "", nil
	}
	return view, stderr.String(), fmt.Errorf("exit %d", code)
}

func (f *deviceFixture) queue(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(ReturnQueuePath(f.home))
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func TestDeviceReplyRecordsAnAnswerOnlyUnderAnExactGrant(t *testing.T) {
	cases := []struct {
		name    string
		issue   bool
		setup   func(t *testing.T, f *deviceFixture)
		answer  string
		receipt string
		line    func(f *deviceFixture) string
		refusal string
	}{
		{name: "issued question with grant", issue: true, setup: func(t *testing.T, f *deviceFixture) { f.grant(t) }},
		{name: "staged open question with grant", setup: func(t *testing.T, f *deviceFixture) { f.grant(t) }},
		{name: "no grant", refusal: "refused"},
		{name: "wrong adapter digest", refusal: "does not match the approved adapter", setup: func(t *testing.T, f *deviceFixture) {
			f.grant(t)
			writeFixtureFile(t, f.adapter, []byte("changed adapter"))
		}},
		{name: "expired scope", refusal: "scope ended", setup: func(t *testing.T, f *deviceFixture) {
			f.grant(t)
			f.writeScope(t, devicePhoneScope{SchemaVersion: devicePhoneScopeSchema, DeviceID: "dev-fixture-1", AdapterDigest: fixtureDigest("fixture adapter"), NotAfter: f.now.Format(time.RFC3339)})
		}},
		{name: "unknown schema", refusal: "scope for one paired device", setup: func(t *testing.T, f *deviceFixture) {
			f.grant(t)
			f.writeScope(t, devicePhoneScope{SchemaVersion: "compound.device_phone_scope.v0.2", DeviceID: "dev-fixture-1", AdapterDigest: fixtureDigest("fixture adapter"), NotAfter: fixedNow.Add(24 * time.Hour).Format(time.RFC3339)})
		}},
		{name: "unknown scope field", refusal: "unknown field", setup: func(t *testing.T, f *deviceFixture) {
			f.grant(t)
			writeFixtureFile(t, f.scope, []byte(`{"schema_version":"compound.device_phone_scope.v0.1","device_id":"dev-fixture-1","adapter_sha256":"`+fixtureDigest("fixture adapter")+`","not_after":"2026-08-07T12:00:00Z","item_ids":["device_item"]}`))
		}},
		{name: "scope names another device than the grant", refusal: "refused", setup: func(t *testing.T, f *deviceFixture) {
			f.grant(t)
			f.writeScope(t, devicePhoneScope{SchemaVersion: devicePhoneScopeSchema, DeviceID: "dev-fixture-2", AdapterDigest: fixtureDigest("fixture adapter"), NotAfter: fixedNow.Add(24 * time.Hour).Format(time.RFC3339)})
		}},
		{name: "bad receipt", receipt: "07", refusal: "numeric device receipt", setup: func(t *testing.T, f *deviceFixture) { f.grant(t) }},
		{name: "answer is not yes or no", answer: "maybe", refusal: "exact yes or no", setup: func(t *testing.T, f *deviceFixture) { f.grant(t) }},
		{name: "line mismatch", refusal: "does not match the question", setup: func(t *testing.T, f *deviceFixture) { f.grant(t) },
			line: func(f *deviceFixture) string { return f.question.Line + " changed" }},
		{name: "withdrawn", refusal: "not open", setup: func(t *testing.T, f *deviceFixture) {
			f.grant(t)
			if _, err := phoneWithdraw(f.home, f.question.ID, "agent", f.now); err != nil {
				t.Fatal(err)
			}
		}},
		{name: "past deadline", refusal: "not open", setup: func(t *testing.T, f *deviceFixture) {
			f.grant(t)
			f.now = fixedNow.Add(3 * time.Hour)
		}},
		{name: "answered by Telegram", issue: true, refusal: "already answered", setup: func(t *testing.T, f *deviceFixture) {
			f.grant(t)
			if _, err := phoneAnswer(f.home, f.question.ID, "yes", "41", f.question.Line, f.now); err != nil {
				t.Fatal(err)
			}
		}},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := newDeviceFixture(t, tc.issue)
			if tc.setup != nil {
				tc.setup(t, f)
			}
			answer, receipt, line := "yes", "41", f.question.Line
			if tc.answer != "" {
				answer = tc.answer
			}
			if tc.receipt != "" {
				receipt = tc.receipt
			}
			if tc.line != nil {
				line = tc.line(f)
			}
			before := f.queue(t)
			view, stderr, err := f.reply(answer, receipt, line)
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
			if err != nil || view.Status != "answered" || view.Answer != "yes" || view.Route != "device:dev-fixture-1" {
				t.Fatalf("device answer = %+v %v %q", view, err, stderr)
			}
			views, err := ReadPhoneQuestions(f.home, f.now)
			if err != nil || len(views) != 1 || views[0].Route != "device:dev-fixture-1" {
				t.Fatalf("list after device answer = %+v %v", views, err)
			}
			entries, err := readReturnQueue(f.home)
			if err != nil || entries[0].Phone.MessageID != "41" || entries[0].Phone.Route != "device:dev-fixture-1" {
				t.Fatalf("stored answer = %+v %v", entries[0].Phone, err)
			}
		})
	}
}

func TestDeviceReplyRepeatIsIdempotentAndAChangeIsRefused(t *testing.T) {
	f := newDeviceFixture(t, false)
	f.grant(t)
	if _, stderr, err := f.reply("yes", "41", f.question.Line); err != nil {
		t.Fatalf("first answer: %v %q", err, stderr)
	}
	answered := f.queue(t)
	f.now = f.now.Add(time.Minute)
	if view, stderr, err := f.reply("yes", "41", f.question.Line); err != nil || view.Status != "answered" {
		t.Fatalf("same answer again: %+v %v %q", view, err, stderr)
	}
	if !bytes.Equal(answered, f.queue(t)) {
		t.Fatal("a repeated answer changed the queue")
	}
	for _, change := range [][2]string{{"no", "41"}, {"yes", "42"}, {"no", "42"}} {
		if _, stderr, err := f.reply(change[0], change[1], f.question.Line); err == nil || !strings.Contains(stderr, "already answered") {
			t.Fatalf("changed answer %v accepted: %v %q", change, err, stderr)
		}
	}
	if _, err := phoneAnswer(f.home, f.question.ID, "no", "52", f.question.Line, f.now); err == nil {
		t.Fatal("a Telegram reply overwrote a device answer")
	}
	if !bytes.Equal(answered, f.queue(t)) {
		t.Fatal("a refused change altered the queue")
	}
}

func TestDeviceAnswerRouteIsAssignedByTheQueue(t *testing.T) {
	h := seedHeldHome(t)
	q := PhoneQuestion{ItemID: "route_set", Question: "Ship it?", Yes: "Ship.", No: "Keep.", Reason: "cannot-undo", Deadline: fixedNow.Add(time.Hour).Format(time.RFC3339), Route: "device:dev-fixture-1"}
	if _, err := phoneStage(h, "work_fixture", "agent", q, fixedNow); err == nil || !strings.Contains(err.Error(), "assigned by the queue") {
		t.Fatalf("stage accepted a preset answer route: %v", err)
	}
}
