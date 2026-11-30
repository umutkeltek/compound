package routeevidence

import (
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"
)

type relawLedgerEntry struct {
	claimed     bool
	claimModel  string
	recorded    bool
	evModel     string
	evRecorder  string
	recordOrder int
}

type relawLedgerModel struct {
	entries map[string]*relawLedgerEntry
	rows    int
}

func relawLedgerEvidence(t *testing.T, requestID, model string) Evidence {
	t.Helper()
	latency := int64(120)
	if strings.HasSuffix(model, "b") {
		latency = 340
	}
	ev, err := Build(BuildInput{
		CreatedAt:     time.Date(2026, time.March, 14, 9, 0, 0, 0, time.UTC),
		RequestID:     requestID,
		WorkID:        "work_fixture_ledger",
		ClientProfile: "fixture-profile",
		Protocol:      "openai-chat",
		Provider:      "fixture-provider",
		Model:         model,
		LatencyMS:     latency,
		Status:        "completed",
		EvidenceRefs:  []string{"fixture-ref"},
	})
	if err != nil {
		t.Fatal(err)
	}
	return ev
}

func relawLedgerClaim(t *testing.T, requestID, model string) RequestClaim {
	t.Helper()
	claim, err := BuildRequestClaim(requestID, "work_fixture_ledger", "fixture-profile", "openai-chat", Target{Provider: "fixture-provider", Model: model, Protocol: "openai-chat"})
	if err != nil {
		t.Fatal(err)
	}
	return claim
}

func relawOnlyLockChanged(diff []string) bool {
	for _, change := range diff {
		if !strings.HasPrefix(change, "added lock") {
			return false
		}
	}
	return true
}

func TestLaw_RouteEvidenceLedger_ClaimRecordSequencesMatchModel(t *testing.T) {
	c := relawStart(t)
	requests := []string{"req-alpha", "req-beta", "REQ-ALPHA"}
	models := []string{"fixture-model-a", "fixture-model-b"}
	for seq := 0; seq < c.iterations(3); seq++ {
		home := relawHome(t)
		model := relawLedgerModel{entries: map[string]*relawLedgerEntry{}}
		for _, request := range requests {
			model.entries[request] = &relawLedgerEntry{}
		}
		var trace []string
		for step := 0; step < 22; step++ {
			request := requests[c.rng.IntN(len(requests))]
			evModel := models[c.rng.IntN(len(models))]
			claimModel := models[c.rng.IntN(len(models))]
			if c.chance(3) {
				claimModel = evModel
			}
			entry := model.entries[request]
			op := c.pick("claim", "claim", "record", "record-panel", "record-claimed")
			if entry.claimed {
				op = c.pick("record-claimed", "record-claimed", "record-claimed", "record", "claim")
			}
			if op == "record-claimed" && entry.claimed && !c.chance(4) {
				claimModel, evModel = entry.claimModel, entry.claimModel
				if c.chance(3) {
					evModel = models[0]
					if claimModel == models[0] {
						evModel = models[1]
					}
				}
			}
			trace = append(trace, op+" "+request+" ev="+evModel+" claim="+claimModel)
			before := relawTreeDigest(t, home)
			var err error
			wantOK := false
			replay := false
			ev := relawLedgerEvidence(t, " "+request+" ", evModel)
			switch op {
			case "claim":
				err = ClaimRequestID(home, relawLedgerClaim(t, request, claimModel))
				wantOK = !entry.claimed && !entry.recorded
				if wantOK {
					entry.claimed, entry.claimModel = true, claimModel
				}
			case "record", "record-panel":
				recorder := RecorderGeneric
				if op == "record-panel" {
					recorder = RecorderTrustedPanelRuntime
					_, err = RecordPanelRuntimeJoined(home, ev)
				} else {
					_, err = RecordJoined(home, ev)
				}
				switch {
				case entry.claimed:
				case entry.recorded:
					wantOK = entry.evModel == evModel && entry.evRecorder == recorder
					replay = wantOK
				default:
					wantOK = true
					entry.recorded, entry.evModel, entry.evRecorder, entry.recordOrder = true, evModel, recorder, model.rows
					model.rows++
				}
			case "record-claimed":
				if entry.claimed && entry.claimModel == claimModel && evModel == claimModel {
					wrongWork := ev
					wrongWork.WorkID = "work_fixture_other"
					if _, err := RecordClaimedJoined(home, wrongWork, relawLedgerClaim(t, request, claimModel)); err == nil {
						c.fatalf("seq %d step %d: another work ID consumed claim for %s", seq, step, request)
					}
					if diff := relawTreeDiff(before, relawTreeDigest(t, home)); !relawOnlyLockChanged(diff) {
						c.fatalf("seq %d step %d: another work ID changed the ledger or claim: %v", seq, step, diff)
					}
				}
				_, err = RecordClaimedJoined(home, ev, relawLedgerClaim(t, request, claimModel))
				wantOK = entry.claimed && entry.claimModel == claimModel && evModel == claimModel
				if wantOK {
					entry.claimed = false
					entry.recorded, entry.evModel, entry.evRecorder, entry.recordOrder = true, evModel, RecorderGeneric, model.rows
					model.rows++
				}
			}
			if (err == nil) != wantOK {
				c.fatalf("seq %d step %d: %s gave err=%v, model says ok=%t\n trace %s", seq, step, op, err, wantOK, strings.Join(trace, " | "))
			}
			diff := relawTreeDiff(before, relawTreeDigest(t, home))
			if (!wantOK || replay) && !relawOnlyLockChanged(diff) {
				c.fatalf("seq %d step %d: %s (ok=%t replay=%t) changed the home: %v\n trace %s", seq, step, op, wantOK, replay, diff, strings.Join(trace, " | "))
			}
			relawCheckLedger(c, t, home, model, requests, seq, step, trace)
		}
	}
}

func relawCheckLedger(c *relawCase, t *testing.T, home string, model relawLedgerModel, requests []string, seq, step int, trace []string) {
	t.Helper()
	data, err := os.ReadFile(home + "/ledger/" + executionRouteEvidenceLedger)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSuffix(string(data), "\n"), "\n")
	if len(data) == 0 {
		lines = nil
	}
	if len(lines) != model.rows {
		c.fatalf("seq %d step %d: ledger has %d rows, model %d\n trace %s", seq, step, len(lines), model.rows, strings.Join(trace, " | "))
	}
	for _, request := range requests {
		entry := model.entries[request]
		got, found, err := LookupRequestID(home, request)
		if err != nil {
			c.fatalf("seq %d step %d: lookup %s: %v", seq, step, request, err)
		}
		if found != entry.recorded {
			c.fatalf("seq %d step %d: lookup %s found=%t, model recorded=%t\n trace %s", seq, step, request, found, entry.recorded, strings.Join(trace, " | "))
		}
		if found {
			want := relawLedgerEvidence(t, request, entry.evModel)
			want.RecordedVia = entry.evRecorder
			want, _, _ = JoinTransition(want)
			gotJSON, _ := json.Marshal(got)
			wantJSON, _ := json.Marshal(want)
			if string(gotJSON) != string(wantJSON) {
				c.fatalf("seq %d step %d: %s holds %s, model %s\n trace %s", seq, step, request, gotJSON, wantJSON, strings.Join(trace, " | "))
			}
			if lines[entry.recordOrder] != string(gotJSON) {
				c.fatalf("seq %d step %d: row %d is %s, want %s", seq, step, entry.recordOrder, lines[entry.recordOrder], gotJSON)
			}
		}
		_, statErr := os.Stat(requestClaimPath(home, request))
		if (statErr == nil) != entry.claimed {
			c.fatalf("seq %d step %d: claim file for %s present=%t, model claimed=%t\n trace %s", seq, step, request, statErr == nil, entry.claimed, strings.Join(trace, " | "))
		}
	}
}
