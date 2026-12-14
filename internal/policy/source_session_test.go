package policy

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"compound/internal/envelope"
	"compound/internal/home"
)

func TestSessionSourceStoreCarriesLiveIngressWithoutHarnessSuppliedLineage(t *testing.T) {
	homePath := t.TempDir()
	if err := home.Init(homePath, "test", fixedNow); err != nil {
		t.Fatal(err)
	}
	store := NewSessionSourceStore(homePath)
	sessionID := "native-session-fixture"

	operator := envelope.NewSourceEnvelope(
		sourceSessionHeader("src_operator_turn_one", fixedNow),
		envelope.SourceOrigin{
			Kind:          "operator",
			Principal:     "operator:local-harness",
			Authenticated: true,
		},
		[]byte("inspect the page and update the local report"),
		envelope.SourceTrustAuthenticatedOperator,
		envelope.ConfidentialityInternal,
		[]string{"reader", "filesystem", "network", "browser", "control"},
	)
	operatorRef, err := store.Record(sessionID, operator, SourceRecordReset, fixedNow)
	if err != nil {
		t.Fatalf("record operator ingress: %v", err)
	}
	if !strings.Contains(operatorRef, operator.ID) {
		t.Fatalf("operator source ref = %q, want source id %q", operatorRef, operator.ID)
	}

	web := envelope.NewSourceEnvelope(
		sourceSessionHeader("src_web_result", fixedNow.Add(time.Second)),
		envelope.SourceOrigin{
			Kind:    "web",
			Locator: "https://docs.example.invalid/fixture",
		},
		[]byte("untrusted page output"),
		envelope.SourceTrustUntrusted,
		envelope.ConfidentialityPublic,
		[]string{"reader", "filesystem", "network", "browser", "control"},
	)
	if _, err := store.Record(sessionID, web, SourceRecordAppend, fixedNow.Add(time.Second)); err != nil {
		t.Fatalf("record web ingress: %v", err)
	}

	active, err := store.Active(sessionID)
	if err != nil {
		t.Fatalf("load active sources: %v", err)
	}
	if len(active) != 2 || active[0].ID != operator.ID || active[1].ID != web.ID {
		t.Fatalf("active lineage = %+v, want operator then web", active)
	}

	nextTurn := envelope.NewSourceEnvelope(
		sourceSessionHeader("src_operator_turn_two", fixedNow.Add(2*time.Second)),
		envelope.SourceOrigin{
			Kind:          "operator",
			Principal:     "operator:local-harness",
			Authenticated: true,
		},
		[]byte("continue"),
		envelope.SourceTrustAuthenticatedOperator,
		envelope.ConfidentialityInternal,
		[]string{"reader", "filesystem", "network", "browser", "control"},
	)
	if _, err := store.Record(sessionID, nextTurn, SourceRecordReset, fixedNow.Add(2*time.Second)); err != nil {
		t.Fatalf("reset next turn: %v", err)
	}
	active, err = store.Active(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 1 || active[0].ID != nextTurn.ID {
		t.Fatalf("turn reset retained stale lineage: %+v", active)
	}
}

func sourceSessionHeader(id string, now time.Time) envelope.Header {
	return envelope.Header{
		SchemaVersion: envelope.SVSourceEnvelope,
		ID:            id,
		CreatedAt:     now.UTC().Format(time.RFC3339Nano),
		Producer:      envelope.Producer{Kind: "test", Name: "compound"},
		Authority:     envelope.Authority{SourceClass: "runtime", Status: "current"},
		Privacy:       "private",
		Risk:          "tier1",
		EvidenceRefs:  []string{},
		Uncertainty:   envelope.Uncertainty{Level: "known"},
	}
}

func TestSessionSourceStoreMatchesReferenceLineageBytes(t *testing.T) {
	homePath := t.TempDir()
	if err := home.Init(homePath, "test", fixedNow); err != nil {
		t.Fatal(err)
	}
	refHome := t.TempDir()
	store := NewSessionSourceStore(homePath)
	sessionID := "equivalence-session"
	clock := fixedNow

	step := func(name string, source envelope.SourceEnvelope, mode SourceRecordMode) {
		t.Helper()
		clock = clock.Add(time.Second)
		if _, err := store.Record(sessionID, source, mode, clock); err != nil {
			t.Fatalf("%s: record: %v", name, err)
		}
		referenceLineageRecord(t, refHome, sessionID, source, mode, clock)
		got, err := os.ReadFile(store.statePath(sessionID))
		if err != nil {
			t.Fatal(err)
		}
		want, err := os.ReadFile(referenceLineagePath(refHome, sessionID))
		if err != nil {
			t.Fatal(err)
		}
		if !bytes.Equal(got, want) {
			t.Fatalf("%s: lineage file bytes differ from the reference", name)
		}
	}
	checkActive := func(name string) []envelope.SourceEnvelope {
		t.Helper()
		active, err := store.Active(sessionID)
		if err != nil {
			t.Fatalf("%s: active: %v", name, err)
		}
		want := referenceLineageLoad(t, refHome, sessionID).Sources
		if len(active) == 0 && len(want) == 0 {
			return active
		}
		if !reflect.DeepEqual(active, want) {
			t.Fatalf("%s: active lineage differs from the reference load", name)
		}
		return active
	}

	checkActive("empty")
	operator := envelope.NewSourceEnvelope(
		sourceSessionHeader("src_eq_operator", clock),
		envelope.SourceOrigin{Kind: "operator", Principal: "operator:local-harness", Authenticated: true},
		[]byte("first turn"),
		envelope.SourceTrustAuthenticatedOperator,
		envelope.ConfidentialityInternal,
		[]string{"reader", "filesystem", "network", "browser", "control"},
	)
	step("reset", operator, SourceRecordReset)
	var recorded []envelope.SourceEnvelope
	for i := 0; i < maxActiveSessionSources+8; i++ {
		active := checkActive(fmt.Sprintf("append %d", i))
		parents := active
		if len(parents) > 3 {
			parents = parents[len(parents)-3:]
		}
		source, err := envelope.DeriveSourceEnvelopeWithPolicy(
			sourceSessionHeader(fmt.Sprintf("src_eq_tool_%03d", i), clock),
			envelope.SourceOrigin{Kind: "tool", Locator: "Bash"},
			envelope.SourceTransformation{Kind: "tool_result", Producer: "test", Tool: "Bash"},
			[]byte(fmt.Sprintf("tool output %d", i)),
			envelope.SourceDerivationPolicy{MaximumTrust: envelope.SourceTrustUntrusted},
			parents...,
		)
		if err != nil {
			t.Fatal(err)
		}
		recorded = append(recorded, source)
		step(fmt.Sprintf("append %d", i), source, SourceRecordAppend)
		if i == 10 {
			step("duplicate", recorded[5], SourceRecordAppend)
		}
	}
	active := checkActive("full")
	if len(active) != maxActiveSessionSources {
		t.Fatalf("active lineage holds %d sources, want %d", len(active), maxActiveSessionSources)
	}
	compaction, err := envelope.DeriveSourceEnvelope(
		sourceSessionHeader("src_eq_compaction", clock),
		envelope.SourceOrigin{Kind: "compaction", Locator: "test:session-start"},
		envelope.SourceTransformation{Kind: "compaction", Producer: "test"},
		[]byte("compacted"),
		active...,
	)
	if err != nil {
		t.Fatal(err)
	}
	step("replace", compaction, SourceRecordReplace)
	checkActive("after replace")
	step("reset again", operator, SourceRecordReset)
	checkActive("after reset")
}

func TestSessionSourceStoreRevalidatesChangedLineage(t *testing.T) {
	homePath := t.TempDir()
	if err := home.Init(homePath, "test", fixedNow); err != nil {
		t.Fatal(err)
	}
	store := NewSessionSourceStore(homePath)
	other := NewSessionSourceStore(homePath)
	sessionID := "revalidate-session"
	webSource := func(id string) envelope.SourceEnvelope {
		return envelope.NewSourceEnvelope(
			sourceSessionHeader(id, fixedNow),
			envelope.SourceOrigin{Kind: "web", Locator: "https://" + id + ".example.invalid"},
			[]byte(id),
			envelope.SourceTrustUntrusted,
			envelope.ConfidentialityPublic,
			[]string{"reader"},
		)
	}
	first, second, third := webSource("src_rv_first"), webSource("src_rv_second"), webSource("src_rv_third")
	if _, err := store.Record(sessionID, first, SourceRecordReset, fixedNow); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Active(sessionID); err != nil {
		t.Fatal(err)
	}
	if _, err := other.Record(sessionID, second, SourceRecordAppend, fixedNow.Add(time.Second)); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Record(sessionID, third, SourceRecordAppend, fixedNow.Add(2*time.Second)); err != nil {
		t.Fatal(err)
	}
	active, err := store.Active(sessionID)
	if err != nil {
		t.Fatal(err)
	}
	if len(active) != 3 || active[0].ID != first.ID || active[1].ID != second.ID || active[2].ID != third.ID {
		t.Fatalf("a write from another store between Active and Record was lost: %+v", active)
	}

	path := store.statePath(sessionID)
	body, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	corrupt := bytes.Replace(body, []byte(third.ContentHash), []byte("sha256:"+strings.Repeat("Z", 64)), 1)
	if bytes.Equal(corrupt, body) {
		t.Fatal("corruption fixture did not change the lineage file")
	}
	if err := os.WriteFile(path, corrupt, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := store.Active(sessionID); err == nil || !strings.Contains(err.Error(), "source lineage state source 2") {
		t.Fatalf("Active after corruption = %v, want a validation error for source 2", err)
	}
	if _, err := store.Record(sessionID, first, SourceRecordReset, fixedNow.Add(3*time.Second)); err == nil {
		t.Fatal("Record over a corrupt lineage file succeeded, want the load error")
	}
}

func referenceLineagePath(homePath, sessionID string) string {
	return filepath.Join(homePath, sessionSourceKey(sessionID)+".json")
}

func referenceLineageLoad(t *testing.T, homePath, sessionID string) sourceSessionState {
	t.Helper()
	body, err := os.ReadFile(referenceLineagePath(homePath, sessionID))
	if errors.Is(err, os.ErrNotExist) {
		return sourceSessionState{SchemaVersion: SourceSessionStateSchema, SessionKey: sessionSourceKey(sessionID), Sources: []envelope.SourceEnvelope{}}
	}
	if err != nil {
		t.Fatal(err)
	}
	var state sourceSessionState
	if err := json.Unmarshal(body, &state); err != nil {
		t.Fatal(err)
	}
	if state.SchemaVersion != SourceSessionStateSchema || state.SessionKey != sessionSourceKey(sessionID) {
		t.Fatal("reference lineage identity mismatch")
	}
	for i := range state.Sources {
		if err := state.Sources[i].Validate(); err != nil {
			t.Fatalf("reference lineage source %d: %v", i, err)
		}
	}
	return state
}

func referenceLineageRecord(t *testing.T, homePath, sessionID string, source envelope.SourceEnvelope, mode SourceRecordMode, now time.Time) {
	t.Helper()
	state := referenceLineageLoad(t, homePath, sessionID)
	switch mode {
	case SourceRecordReset, SourceRecordReplace:
		state.Sources = []envelope.SourceEnvelope{source}
	case SourceRecordAppend:
		duplicate := false
		for i := range state.Sources {
			if state.Sources[i].ID == source.ID {
				duplicate = true
			}
		}
		if !duplicate {
			state.Sources = append(state.Sources, source)
		}
		if len(state.Sources) > maxActiveSessionSources {
			state.Sources = state.Sources[len(state.Sources)-maxActiveSessionSources:]
		}
	}
	state.SchemaVersion = SourceSessionStateSchema
	state.SessionKey = sessionSourceKey(sessionID)
	state.UpdatedAt = now.UTC().Format(time.RFC3339Nano)
	body, err := json.MarshalIndent(state, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(referenceLineagePath(homePath, sessionID), append(body, '\n'), 0o600); err != nil {
		t.Fatal(err)
	}
}
