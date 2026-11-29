package mem

import (
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"
)

type mlawLedgerDamage struct {
	name     string
	tornTail bool
	midFile  bool
}

func mlawLedgerRows(c *mlawCase) []Claim {
	rows := make([]Claim, c.rng.IntN(6))
	for i := range rows {
		rows[i] = Claim{ID: "claim_" + c.hex(12), Seq: int64(i + 1), Entity: c.text(), Predicate: c.text(), Object: c.text(), ValidFrom: c.pick("", "2026-01-02"), Confidence: c.pickFloat(), Derivation: c.pick(Derivations...), ProvenanceLane: c.text(), EvidenceRefs: c.textTokens(1, 6)}
	}
	return rows
}

func mlawLedgerBytes(lines []string) string {
	if len(lines) == 0 {
		return ""
	}
	return strings.Join(lines, "\n") + "\n"
}

func mlawDamageLedger(c *mlawCase, rows []Claim) ([]byte, mlawLedgerDamage) {
	c.t.Helper()
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = mlawJSON(c.t, row)
	}
	damage := mlawLedgerDamage{name: c.pick("none", "blank", "torn-unterminated", "torn-terminated", "torn-after-blank")}
	if len(rows) > 0 {
		damage.name = c.pick(damage.name, damage.name, "mid-file", "mid-file-torn")
	}
	last := mlawJSON(c.t, Claim{ID: "claim_" + c.hex(12), Entity: c.text(), Object: c.text()})
	if len(rows) > 0 {
		last = lines[len(rows)-1]
	}
	fragment := last[:1+c.rng.IntN(len(last)-1)]
	prefix := lines
	if len(rows) > 0 {
		prefix = lines[:len(rows)-1]
	}
	switch damage.name {
	case "none":
	case "blank":
		at := c.rng.IntN(len(lines) + 1)
		lines = slices.Concat(lines[:at], []string{c.pick("", " ", "\t", "  ")}, lines[at:])
	case "torn-unterminated":
		damage.tornTail = true
		return []byte(mlawLedgerBytes(prefix) + fragment), damage
	case "torn-terminated":
		damage.tornTail = true
		return []byte(mlawLedgerBytes(prefix) + fragment + "\n"), damage
	case "torn-after-blank":
		damage.tornTail = true
		return []byte(mlawLedgerBytes(prefix) + "\n" + fragment), damage
	case "mid-file":
		damage.midFile = true
		at := c.rng.IntN(len(lines))
		lines = slices.Concat(lines[:at], []string{c.pick(`{"id":"claim_x"`, `not json`, `{"id":`)}, lines[at:])
	default:
		damage.midFile, damage.tornTail = true, true
		at := c.rng.IntN(len(rows))
		return []byte(mlawLedgerBytes(slices.Concat(lines[:at], []string{c.pick(`{"id":"claim_x"`, `not json`, `{"id":`)}, lines[at:len(rows)-1])) + fragment), damage
	}
	return []byte(mlawLedgerBytes(lines)), damage
}

func TestLaw_Mem_Ledger_DamagedRowIsNeverFoldedAndRefusalChangesNothing(t *testing.T) {
	c := mlawStart(t)
	for i := 0; i < c.iterations(60); i++ {
		mlawCheckLedgerCut(c)
		if i%3 == 0 {
			mlawCheckEvidenceFold(c)
		}
		if i%5 == 0 {
			mlawCheckConfirmationEvidenceNeverLegacy(c)
		}
	}
}

func mlawCheckLedgerCut(c *mlawCase) {
	t := c.t
	home := t.TempDir()
	s := &Store{home: home}
	path := filepath.Join(home, "ledger", "claims.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatalf("mkdir ledger: %v", err)
	}
	rows := mlawLedgerRows(c)
	damaged, damage := mlawDamageLedger(c, rows)
	if err := os.WriteFile(path, damaged, 0o644); err != nil {
		t.Fatalf("write damaged ledger: %v", err)
	}
	whole := rows
	if damage.tornTail && len(rows) > 0 {
		whole = rows[:len(rows)-1]
	}
	folded, foldErr := s.loadClaimsRaw()
	next := Claim{ID: "claim_" + c.hex(12), Seq: int64(len(rows) + 1), Entity: c.token(1, 6), Predicate: c.token(1, 6), Object: c.text(), Confidence: 0.5, Derivation: "extracted"}
	switch {
	case damage.midFile && foldErr == nil:
		c.fatalf("a ledger with mid-file damage (%s) folded %d rows without an error; mid-file corruption must fail loud", mlawLedgerDescribe(damage, rows), len(folded))
	case !damage.midFile && (foldErr != nil || !mlawSameRows(c, folded, whole)):
		c.fatalf("a ledger with damage %s folded %s (err=%v); the %d whole rows before the cut are the exact fold", mlawLedgerDescribe(damage, rows), mlawJSON(t, folded), foldErr, len(whole))
	}
	appendErr := appendJSONL(path, &next)
	if damage.midFile {
		data := string(mlawReadFileBytes(t, path))
		if damage.tornTail && appendErr == nil {
			c.fatalf("an append onto a ledger with mid-file damage and a torn tail %s was repaired instead of refused", mlawLedgerDescribe(damage, rows))
		}
		if appendErr != nil {
			if data != string(damaged) {
				c.fatalf("a refused append onto mid-file damaged ledger %s changed stored bytes", mlawLedgerDescribe(damage, rows))
			}
			return
		}
		if !strings.HasPrefix(data, string(damaged)) || !strings.HasSuffix(data, mlawJSON(t, next)+"\n") {
			c.fatalf("an append onto mid-file damaged ledger %s rewrote earlier bytes instead of adding one whole row at the end", mlawLedgerDescribe(damage, rows))
		}
		if _, err := s.loadClaimsRaw(); err == nil {
			c.fatalf("an append onto mid-file damaged ledger %s hid the damage: the ledger folds without an error", mlawLedgerDescribe(damage, rows))
		}
		return
	}
	if appendErr != nil {
		c.fatalf("append after damage %s: %v", mlawLedgerDescribe(damage, rows), appendErr)
	}
	after, err := s.loadClaimsRaw()
	if err != nil || !mlawSameRows(c, after, append(slices.Clone(whole), next)) {
		c.fatalf("append after damage %s left a ledger that folds %s (err=%v); want the %d whole rows and then only the new row", mlawLedgerDescribe(damage, rows), mlawJSON(t, after), err, len(whole))
	}
	data := string(mlawReadFileBytes(t, path))
	if !strings.HasSuffix(data, mlawJSON(t, next)+"\n") {
		c.fatalf("append after damage %s did not land the new row as one terminated final line", mlawLedgerDescribe(damage, rows))
	}
	for i, line := range strings.Split(strings.TrimRight(data, "\n"), "\n") {
		if strings.TrimSpace(line) != "" && !json.Valid([]byte(line)) {
			c.fatalf("append after damage %s left line %d a partial row: %q", mlawLedgerDescribe(damage, rows), i+1, line)
		}
	}
	if !strings.Contains(damage.name, "blank") && data != mlawLedgerBytes(append(mlawLines(c, whole), mlawJSON(t, next))) {
		c.fatalf("append after damage %s left bytes %q; the torn fragment must be dropped, never glued or kept", mlawLedgerDescribe(damage, rows), data)
	}
	if again, err := s.loadClaimsRaw(); err != nil || !mlawSameRows(c, again, after) {
		c.fatalf("folding the same ledger twice gave different rows (err=%v)", err)
	}
}

func mlawSameRows[Row any](c *mlawCase, a, b []Row) bool {
	return slices.EqualFunc(a, b, func(x, y Row) bool {
		return mlawJSON(c.t, x) == mlawJSON(c.t, y)
	})
}

func mlawLines[Row any](c *mlawCase, rows []Row) []string {
	lines := make([]string, len(rows))
	for i, row := range rows {
		lines[i] = mlawJSON(c.t, row)
	}
	return lines
}

func mlawLedgerDescribe(damage mlawLedgerDamage, rows []Claim) string {
	return damage.name + " over " + string(rune('0'+len(rows))) + " rows"
}

func mlawEvidenceClock(c *mlawCase) time.Time {
	switch c.rng.IntN(5) {
	case 0:
		return time.Time{}
	case 1:
		return time.Date(2026, 8, 2, 23, 59, 59, 0, time.UTC)
	case 2:
		return time.Date(2026, 8, 3, 0, 0, 0, 0, time.UTC)
	default:
		return time.Date(2026, 11, 1, 0, 0, 0, 0, time.UTC)
	}
}

func mlawCanonicalEvidenceID(id string) bool {
	if len(id) != 15 || !strings.HasPrefix(id, "ev_") {
		return false
	}
	_, err := hex.DecodeString(id[3:])
	return err == nil && strings.ToLower(id[3:]) == id[3:]
}

type mlawEvidenceInput struct {
	item EvidenceItem
	at   time.Time
}

func mlawGenerateEvidenceSequence(c *mlawCase) []mlawEvidenceInput {
	inputs := make([]mlawEvidenceInput, 1+c.rng.IntN(5))
	for i := range inputs {
		item := EvidenceItem{SourceKind: "src-" + c.token(1, 6), SourceID: "obs_" + c.hex(8), QuoteText: c.text(), Actor: c.pick("", "user", "assistant", "tool", "agent"), Visibility: c.pick("", "operational", "private", "ambient"), SessionID: c.text(), EventTime: c.text()}
		if c.coin() {
			item.SourceID, item.QuoteText = "", c.token(1, 8)
		}
		inputs[i] = mlawEvidenceInput{item: item, at: mlawEvidenceClock(c)}
	}
	return inputs
}

func mlawRecordEvidenceSequence(c *mlawCase, home string, inputs []mlawEvidenceInput) []EvidenceItem {
	c.t.Helper()
	if err := os.MkdirAll(filepath.Join(home, "ledger"), 0o755); err != nil {
		c.fatalf("mkdir ledger: %v", err)
	}
	s := &Store{home: home}
	want := make([]EvidenceItem, 0, len(inputs))
	for _, input := range inputs {
		stored, err := s.RecordEvidence(input.item, input.at)
		if err != nil {
			c.fatalf("record generated evidence: %v\n item=%s", err, mlawJSON(c.t, input.item))
		}
		want = append(want, stored)
	}
	return want
}

func mlawRewriteEvidenceLine(c *mlawCase, home, id string, mutate func(map[string]any)) {
	c.t.Helper()
	path := filepath.Join(home, "ledger", "evidence.jsonl")
	lines := strings.Split(strings.TrimRight(string(mlawReadFileBytes(c.t, path)), "\n"), "\n")
	for i, line := range lines {
		var fields map[string]any
		if err := json.Unmarshal([]byte(line), &fields); err != nil {
			c.fatalf("decode stored evidence line %d: %v", i+1, err)
		}
		if fields["id"] == id {
			mutate(fields)
			lines[i] = mlawJSON(c.t, fields)
		}
	}
	if err := os.WriteFile(path, []byte(strings.Join(lines, "\n")+"\n"), 0o644); err != nil {
		c.fatalf("rewrite evidence ledger: %v", err)
	}
}

func mlawCheckEvidenceFold(c *mlawCase) {
	t := c.t
	home := t.TempDir()
	if _, err := Open(home); err != nil {
		t.Fatalf("open: %v", err)
	}
	inputs := mlawGenerateEvidenceSequence(c)
	want := mlawRecordEvidenceSequence(c, home, inputs)
	twinHome := t.TempDir()
	mlawRecordEvidenceSequence(c, twinHome, inputs)
	if string(mlawReadFileBytes(t, filepath.Join(home, "ledger", "evidence.jsonl"))) != string(mlawReadFileBytes(t, filepath.Join(twinHome, "ledger", "evidence.jsonl"))) {
		t.Fatalf("the same evidence recorded in two homes produced different ledger bytes")
	}
	s, err := Open(home)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	mlawAssertEvidenceFold(c, s, want)
	for i := len(want) - 1; i >= 0; i-- {
		before := mlawTreeDigest(t, home)
		again, err := s.RecordEvidence(want[i], mlawEvidenceClock(c))
		if err != nil || mlawJSON(t, again) != mlawJSON(t, want[i]) {
			c.fatalf("recording stored evidence again returned %s (err=%v); recording is content-addressed and idempotent", mlawJSON(t, again), err)
		}
		if diff := mlawTreeDiff(before, mlawTreeDigest(t, home)); len(diff) > 0 {
			c.fatalf("recording already-stored evidence changed stored bytes: %v", diff)
		}
	}
	legacy := []EvidenceItem{
		{ID: "ev_" + c.hex(12), SourceKind: "legacy-note", ContentHash: c.hex(64), ObservedAt: "2026-07-01T00:00:00Z"},
		{ID: "ev_" + c.hex(32), SourceKind: "legacy-transcript", ContentHash: "stale", ObservedAt: "2026-06-01T00:00:00Z"},
		{ID: "ev_" + c.hex(8) + "-" + c.hex(4) + "-" + c.hex(12), SourceKind: "legacy-session", ObservedAt: ""},
	}
	if err := appendJSONL(s.evidenceLog(), &legacy[0]); err != nil {
		c.fatalf("append legacy evidence: %v", err)
	}
	if err := appendJSONL(s.evidenceLog(), &legacy[1]); err != nil {
		c.fatalf("append legacy evidence: %v", err)
	}
	if err := appendJSONL(s.evidenceLog(), &legacy[2]); err != nil {
		c.fatalf("append legacy evidence: %v", err)
	}
	mlawAssertEvidenceFold(c, s, append(slices.Clone(want), legacy...))
	target := c.rng.IntN(len(want))
	legacyTarget := want[target].SourceKind != OperatorConfirmationSourceKind && !(mlawCanonicalEvidenceID(want[target].ID) && want[target].ObservedAt >= "2026-08-03")
	mlawRewriteEvidenceLine(c, home, want[target].ID, func(fields map[string]any) {
		fields["quote_text"] = "tampered " + c.token(1, 6)
	})
	tampered := mlawTreeDigest(t, home)
	folded, foldErr := s.Evidence()
	_, found, getErr := s.GetEvidence(want[0].ID)
	if diff := mlawTreeDiff(tampered, mlawTreeDigest(t, home)); len(diff) > 0 {
		c.fatalf("reading a ledger with a tampered evidence row changed stored bytes: %v", diff)
	}
	if legacyTarget {
		if foldErr != nil || getErr != nil {
			c.fatalf("a structurally sound pre-ratchet evidence row (observed %s) with a drifted content address was refused: %v / %v", want[target].ObservedAt, foldErr, getErr)
		}
	} else if foldErr == nil || getErr == nil || found {
		c.fatalf("evidence %q (observed %s, source_kind %q) with a tampered quote was folded (%d rows, err=%v, get err=%v, found=%v); a row after the address ratchet must fail loud", want[target].ID, want[target].ObservedAt, want[target].SourceKind, len(folded), foldErr, getErr, found)
	}
	for _, damage := range []struct {
		id     string
		mutate func(map[string]any)
	}{
		{legacy[0].ID, func(fields map[string]any) { fields["source_kind"] = "Not A Slug" }},
		{legacy[1].ID, func(fields map[string]any) { fields["id"] = "note_" + c.hex(12) }},
	} {
		mlawRewriteEvidenceLine(c, home, damage.id, damage.mutate)
		damaged := mlawTreeDigest(t, home)
		if _, err := s.Evidence(); err == nil {
			c.fatalf("a malformed pre-ratchet evidence row %q was folded; legacy data is tolerated only when structurally sound", damage.id)
		}
		if _, _, err := s.GetEvidence(want[0].ID); err == nil {
			c.fatalf("a point read over a malformed pre-ratchet evidence row %q reported no error", damage.id)
		}
		if diff := mlawTreeDiff(damaged, mlawTreeDigest(t, home)); len(diff) > 0 {
			c.fatalf("a refused evidence read changed stored bytes: %v", diff)
		}
	}
}

func mlawCheckConfirmationEvidenceNeverLegacy(c *mlawCase) {
	home := c.t.TempDir()
	s, err := Open(home)
	if err != nil {
		c.t.Fatalf("open: %v", err)
	}
	created, err := s.Capture([]Candidate{{Entity: c.token(1, 8), Predicate: c.token(1, 8), Object: c.token(4, 12), Derivation: "extracted", Confidence: 0.9, SnippetHash: c.hex(12), SourceTraceRef: "trace_" + c.hex(6)}}, time.Date(2026, 7, 1, 0, 0, 0, 0, time.UTC))
	if err != nil || len(created) != 1 {
		c.fatalf("capture a candidate to confirm: created=%d err=%v", len(created), err)
	}
	confirmation, err := s.RecordOperatorConfirmation(created[0].ID, "confirmed by the operator", "operator", time.Date(2026, 7, 2, 0, 0, 0, 0, time.UTC))
	if err != nil {
		c.fatalf("record operator confirmation on candidate in state %q: %v", created[0].State, err)
	}
	mlawAssertEvidenceFold(c, s, []EvidenceItem{confirmation})
	mlawRewriteEvidenceLine(c, home, confirmation.ID, func(fields map[string]any) {
		fields["quote_text"] = "tampered " + c.token(1, 6)
	})
	if _, err := s.Evidence(); err == nil {
		c.fatalf("an operator-confirmation evidence row observed %s with a tampered quote was folded; a confirmation is never legacy", confirmation.ObservedAt)
	}
}

func mlawAssertEvidenceFold(c *mlawCase, s *Store, want []EvidenceItem) {
	c.t.Helper()
	folded, err := s.Evidence()
	if err != nil || mlawJSON(c.t, folded) != mlawJSON(c.t, want) {
		c.fatalf("the evidence fold returned %s (err=%v); want exactly %s", mlawJSON(c.t, folded), err, mlawJSON(c.t, want))
	}
	for _, item := range want {
		got, ok, err := s.GetEvidence(item.ID)
		if err != nil || !ok || mlawJSON(c.t, got) != mlawJSON(c.t, item) {
			c.fatalf("point read of evidence %q returned %s (ok=%v, err=%v); want the folded row", item.ID, mlawJSON(c.t, got), ok, err)
		}
	}
}
