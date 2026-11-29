package mem

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"compound/internal/candidates"
)

type mlawInboxRow struct {
	id       string
	path     string
	exists   bool
	decodes  bool
	open     bool
	acted    bool
	reserved bool
	stale    bool
}

func mlawCandidatePath(s *Store, id string) string {
	return filepath.Join(s.candDir(), id+".json")
}

func mlawIsOpen(state string) bool {
	return strings.TrimSpace(state) == "proposed"
}

func mlawDispositionRules(cand Candidate) bool {
	basis := strings.TrimSpace(cand.PromotionBasis)
	return !(candidates.ValidBasis(basis) && basis != candidates.BasisExplicitConfirmation)
}

func mlawReadRow(c *mlawCase, s *Store, row mlawInboxRow) mlawInboxRow {
	c.t.Helper()
	row.path = mlawCandidatePath(s, row.id)
	_, err := os.Stat(row.path)
	row.exists = err == nil
	if row.decodes && row.exists {
		stored, err := s.getCandidate(row.id)
		if err != nil {
			c.fatalf("read inbox row %s: %v", row.id, err)
		}
		row.open = mlawIsOpen(stored.State)
		row.acted = mlawDispositionRules(stored)
	}
	return row
}

func mlawRowBytes(c *mlawCase, row mlawInboxRow) []byte {
	if !row.exists {
		return nil
	}
	return mlawReadFileBytes(c.t, row.path)
}

func mlawAssertRowUnchanged(c *mlawCase, before mlawInboxRow, context string) {
	c.t.Helper()
	_, err := os.Stat(before.path)
	switch {
	case !before.exists && err == nil:
		c.fatalf("%s created the candidate file %s that did not exist before", context, before.id)
	case before.exists && err != nil:
		c.fatalf("%s removed the candidate file %s", context, before.id)
	case before.exists && string(mlawReadFileBytes(c.t, before.path)) != string(mlawRowBytes(c, before)):
		c.fatalf("%s rewrote candidate %s, which this pass had no business touching", context, before.id)
	}
}

func mlawGenerateInbox(c *mlawCase, s *Store, at time.Time) []mlawInboxRow {
	c.t.Helper()
	var rows []mlawInboxRow
	var pointers []mlawInboxRow
	capture := func(cand Candidate) mlawInboxRow {
		created, err := s.Capture([]Candidate{cand}, at)
		if err != nil {
			c.fatalf("capture refused a generated candidate: %v\n candidate=%s", err, mlawJSON(c.t, cand))
		}
		if len(created) != 1 {
			c.fatalf("capture of a fresh candidate created %d rows, want 1\n candidate=%s", len(created), mlawJSON(c.t, cand))
		}
		row := mlawReadRow(c, s, mlawInboxRow{id: created[0].ID, decodes: true})
		rows = append(rows, row)
		return row
	}
	for i := 1 + c.rng.IntN(6); i > 0; i-- {
		cand := Candidate{Entity: c.token(1, 8), Predicate: c.token(1, 8), Object: c.token(4, 12), Confidence: 0.9, Derivation: "extracted", SnippetHash: c.hex(12), SourceTraceRef: "trace_" + c.hex(6)}
		switch c.rng.IntN(4) {
		case 0, 1:
			cand.PromotionBasis = candidates.BasisExplicitConfirmation
		case 2:
			cand.PromotionBasis = c.pick(candidates.PromotionBases()...)
			cand.Visibility = "private"
		}
		capture(cand)
	}
	for i := c.rng.IntN(4); i > 0; i-- {
		cand := Candidate{Entity: c.token(1, 8), Predicate: c.token(1, 8), Object: c.token(4, 12), Confidence: 0.9, Derivation: "extracted", SnippetHash: c.hex(12), SourceTraceRef: "trace_" + c.hex(6)}
		switch c.rng.IntN(3) {
		case 0:
			cand.Qualifiers = map[string]string{"source": c.pick("knowledge_import", "knowledge_extraction")}
		case 1:
			cand.Object = "sha256:" + c.hex(64)
			cand.Visibility = "operational"
			cand.Derivation = DerivationObserved
			pointers = append(pointers, capture(cand))
			continue
		case 2:
			cand.Object = "sha256:" + c.hex(64)
			cand.ProvenanceLane = c.pick("cheap-lane", "cheap_lane", " Cheap-LANE ")
		}
		capture(cand)
	}
	for i := c.rng.IntN(5); i > 0; i-- {
		id := "cand_" + c.hex(12)
		cand := Candidate{ID: id, Entity: c.token(1, 8), Predicate: c.token(1, 8), Object: c.token(4, 12), Confidence: 0.9, Derivation: "extracted", SnippetHash: c.hex(12), SourceTraceRef: "trace_" + c.hex(6), Visibility: "operational", State: c.pick("", " ", "\t", "parked", "no_promote", "rejected", "promoted"), CreatedAt: "2026-01-02T03:04:05Z"}
		if cand.State != "" && c.coin() {
			cand.AdjudicatedBy = "operator"
			cand.AdjudicatedAt = "2026-01-02T03:04:05Z"
			cand.AdjudicationProvenance = "operator"
		}
		if err := candidates.WriteCandidate(s.home, candidates.Memory, id, &cand); err != nil {
			c.fatalf("write closed inbox row in state %q: %v", cand.State, err)
		}
		rows = append(rows, mlawReadRow(c, s, mlawInboxRow{id: id, decodes: true}))
	}
	for i := c.rng.IntN(3); i > 0; i-- {
		id := "src_cand_" + c.hex(12)
		path := mlawCandidatePath(s, id)
		body := fmt.Sprintf(`{"schema_version":"compound.source_candidate.v0.1","id":%q,"kind":"memory","promote_allowed":false,"verdict":%q}`, id, c.pick("no_promote", "park", "reject"))
		if err := os.WriteFile(path, []byte(body), 0o644); err != nil {
			c.fatalf("write stateless record: %v", err)
		}
		rows = append(rows, mlawInboxRow{id: id, path: path, exists: true})
	}
	if c.rng.IntN(3) == 0 {
		id := "cand_zz" + c.hex(12)
		path := mlawCandidatePath(s, id)
		if err := os.WriteFile(path, []byte(`{"id":"`+id+`","state":"prop`), 0o644); err != nil {
			c.fatalf("write damaged record: %v", err)
		}
		rows = append(rows, mlawInboxRow{id: id, path: path, exists: true})
	}
	usedEmptyBody := false
	for i := c.rng.IntN(4); i > 0; i-- {
		tool := c.pick("bash", "read", "cheap-lane", "cheap_lane", " Cheap-LANE ", "edit")
		body := c.pick("x", strings.Repeat("b", 600), "out ") + tool + c.hex(8)
		if c.coin() && !usedEmptyBody {
			body, usedEmptyBody = "", true
		}
		cid, _, err := s.CaptureToolOutput(tool, "", body, at)
		if err != nil {
			c.fatalf("capture tool output (tool %q, %d bytes): %v", tool, len(body), err)
		}
		row := mlawInboxRow{id: idFor("cand_", "tool-output", cid), path: mlawCandidatePath(s, idFor("cand_", "tool-output", cid))}
		cheapLane := strings.EqualFold(strings.TrimSpace(tool), "cheap-lane") || strings.EqualFold(strings.TrimSpace(tool), "cheap_lane")
		if _, err := os.Stat(row.path); (err == nil) != cheapLane {
			c.fatalf("a tool-output pointer from tool %q %s a memory candidate; only a cheap-lane pointer may", tool, map[bool]string{true: "wrote", false: "did not write"}[err == nil])
		}
		row.decodes = true
		row = mlawReadRow(c, s, row)
		if row.open {
			c.fatalf("a tool-output pointer from tool %q was admitted %q; a pointer is never an open memory candidate", tool, mlawRowState(c, s, row))
		}
		rows = append(rows, row)
	}
	for _, row := range pointers {
		stored, err := s.getCandidate(row.id)
		if err != nil {
			c.fatalf("read pointer candidate %s: %v", row.id, err)
		}
		if stored.State != "no_promote" || strings.TrimSpace(stored.ExpiresAt) != "" {
			c.fatalf("a bare content-hash pointer was admitted state %q with expires_at %q; a pointer is filed terminal at admission, never parked with a clock (stored=%s)", stored.State, stored.ExpiresAt, mlawJSON(c.t, stored))
		}
	}
	reserved := 0
	for i := range rows {
		if rows[i].open && reserved < 2 && c.rng.IntN(4) == 0 {
			rows[i].reserved = true
			reserved++
		}
	}
	slices.SortFunc(rows, func(a, b mlawInboxRow) int {
		return strings.Compare(a.id, b.id)
	})
	return rows
}

func mlawRowState(c *mlawCase, s *Store, row mlawInboxRow) string {
	stored, err := s.getCandidate(row.id)
	if err != nil {
		return "unreadable: " + err.Error()
	}
	return stored.State
}

func mlawPlanPending(rows []mlawInboxRow, fixed string, limit int) (changed []string, deferred int, deferredByBasis int, stopped bool) {
	for _, row := range rows {
		if !row.open || row.reserved {
			continue
		}
		if fixed == "" && !row.acted {
			deferred++
			deferredByBasis++
			continue
		}
		if limit > 0 && len(changed) >= limit {
			return changed, deferred + 1, deferredByBasis, true
		}
		changed = append(changed, row.id)
	}
	return changed, deferred, deferredByBasis, false
}

func mlawRunPendingPass(c *mlawCase, s *Store, rows []mlawInboxRow, opts AdjudicatePendingOptions, at time.Time, wholeTree bool) AdjudicatePendingReport {
	c.t.Helper()
	before := make([]mlawInboxRow, len(rows))
	copy(before, rows)
	for i := range before {
		before[i] = mlawReadRow(c, s, before[i])
	}
	var tree map[string]string
	if wholeTree {
		tree = mlawTreeDigest(c.t, s.home)
	}
	wantChanged, wantDeferred, wantBasisDeferred, wantStopped := mlawPlanPending(before, opts.Verdict, opts.Limit)
	report := s.AdjudicatePending(opts, at)
	context := fmt.Sprintf("pending pass %+v", opts)
	verdictTotal := 0
	for _, count := range report.VerdictCounts {
		verdictTotal += count
	}
	if report.Failed != 0 || len(report.Errors) != report.Corrupt {
		c.fatalf("%s reported failed=%d errors=%v with a healthy inbox", context, report.Failed, report.Errors)
	}
	if opts.DryRun {
		if report.Adjudicated != 0 || len(report.ChangedIDs) != 0 || len(report.Actions) != len(wantChanged) {
			c.fatalf("dry-run %s planned %d actions (%d adjudicated, %d changed); the reference plan rules %d candidates", context, len(report.Actions), report.Adjudicated, len(report.ChangedIDs), len(wantChanged))
		}
	} else {
		if !slices.Equal(report.ChangedIDs, wantChanged) || report.Adjudicated != len(wantChanged) || len(report.Actions) != len(wantChanged) || verdictTotal != len(wantChanged) {
			c.fatalf("%s adjudicated %d (changed %v); the reference plan rules exactly %v", context, report.Adjudicated, report.ChangedIDs, wantChanged)
		}
	}
	if report.Deferred != wantDeferred || report.BasisDeferred != wantBasisDeferred {
		c.fatalf("%s reported deferred=%d basis_deferred=%d; the reference plan defers %d (%d by basis)", context, report.Deferred, report.BasisDeferred, wantDeferred, wantBasisDeferred)
	}
	if report.Limit != opts.Limit || report.LimitReached != wantStopped {
		c.fatalf("%s reported limit=%d limit_reached=%v", context, report.Limit, report.LimitReached)
	}
	for i := range before {
		if !opts.DryRun && slices.Contains(report.ChangedIDs, before[i].id) {
			continue
		}
		if !before[i].stale {
			mlawAssertRowUnchanged(c, before[i], context)
		}
	}
	for i := range rows {
		rows[i] = mlawReadRow(c, s, rows[i])
		if !opts.DryRun && slices.Contains(report.ChangedIDs, rows[i].id) {
			stored, err := s.getCandidate(rows[i].id)
			if err != nil {
				c.fatalf("read adjudicated candidate %s: %v", rows[i].id, err)
			}
			if want := mlawExpectedClosedState(stored, opts.Verdict); stored.State != want {
				c.fatalf("%s left candidate %s in state %q, want %q", context, rows[i].id, stored.State, want)
			}
		}
	}
	if wholeTree {
		if diff := mlawTreeDiff(tree, mlawTreeDigest(c.t, s.home)); len(diff) > 0 {
			c.fatalf("%s changed stored bytes although nothing was left to adjudicate: %v", context, diff)
		}
	}
	return report
}

func mlawDigestSummary(tree map[string]string) string {
	parts := make([]string, 0, len(tree))
	for path, sum := range tree {
		parts = append(parts, path+"="+sum)
	}
	slices.Sort(parts)
	return strings.Join(parts, "\n")
}

func mlawExpectedClosedState(cand Candidate, fixed string) string {
	if state := map[string]string{"park": "parked", "no_promote": "no_promote", "reject": "rejected"}[fixed]; state != "" {
		return state
	}
	switch strings.TrimSpace(cand.Qualifiers["source"]) {
	case "knowledge_import", "knowledge_extraction":
		return "no_promote"
	default:
		return "parked"
	}
}

func mlawLimitFor(c *mlawCase, adjudicable int) int {
	if adjudicable == 0 {
		return c.pickInt(0, 1, -1, 2)
	}
	return c.pickInt(0, -1, 1, adjudicable-1, adjudicable, adjudicable+1)
}

func TestLaw_Mem_AdjudicatePending_ClosedStaysClosedAndLimitBoundsWrites(t *testing.T) {
	c := mlawStart(t)
	for i := 0; i < c.iterations(20); i++ {
		mlawCheckPendingPasses(c)
		mlawCheckPendingConcurrentClose(c)
	}
}

func mlawCheckPendingPasses(c *mlawCase) {
	t := c.t
	home := t.TempDir()
	s, err := Open(home)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	at := mlawLawClock()
	rows := mlawGenerateInbox(c, s, at)
	reserved := map[string]bool{}
	adjudicable := 0
	for _, row := range rows {
		if row.reserved {
			reserved[row.id] = true
		}
		if row.open && row.acted && !row.reserved {
			adjudicable++
		}
	}
	limit := mlawLimitFor(c, adjudicable)
	mlawRunPendingPass(c, s, rows, AdjudicatePendingOptions{Limit: limit, ReservedIDs: reserved, DryRun: true}, at, true)
	total := []string{}
	passes := 0
	for {
		report := mlawRunPendingPass(c, s, rows, AdjudicatePendingOptions{Limit: limit, ReservedIDs: reserved}, at.Add(time.Duration(passes)*time.Minute), false)
		total = append(total, report.ChangedIDs...)
		passes++
		if report.Adjudicated == 0 || passes > 14 {
			break
		}
	}
	if len(total) != adjudicable || len(slices.Compact(slices.Sorted(slices.Values(total)))) != len(total) {
		c.fatalf("draining with limit %d adjudicated %d decisions for %d adjudicable candidates (%v); every candidate must be closed exactly once", limit, len(total), adjudicable, total)
	}
	later := at.Add(time.Duration(passes+1) * time.Minute)
	mlawRunPendingPass(c, s, rows, AdjudicatePendingOptions{ReservedIDs: reserved}, later, true)
	mlawRunPendingPass(c, s, rows, AdjudicatePendingOptions{ReservedIDs: reserved, Limit: c.pickInt(0, 1, 2, 5)}, later, true)
	fixed := c.pick("park", "no_promote")
	mlawRunPendingPass(c, s, rows, AdjudicatePendingOptions{ReservedIDs: reserved, Verdict: fixed}, later, false)
	mlawRunPendingPass(c, s, rows, AdjudicatePendingOptions{ReservedIDs: reserved, Verdict: fixed}, later, true)
	mlawRunPendingPass(c, s, rows, AdjudicatePendingOptions{ReservedIDs: reserved, Verdict: c.pickOther(fixed, "park", "no_promote")}, later, true)
	mlawAssertRefusedPass(c, s, rows, AdjudicatePendingOptions{ReservedIDs: reserved, Verdict: "promote"}, later)
	for _, row := range rows {
		if !row.decodes || !row.exists {
			continue
		}
		mlawAssertClosedStaysClosed(c, s, row, later)
	}
}

func mlawAssertRefusedPass(c *mlawCase, s *Store, rows []mlawInboxRow, opts AdjudicatePendingOptions, at time.Time) {
	c.t.Helper()
	before := make([]mlawInboxRow, len(rows))
	copy(before, rows)
	ruled := 0
	for _, row := range before {
		if row.open && !row.reserved && (opts.Verdict != "" || row.acted) {
			ruled++
		}
	}
	report := s.AdjudicatePending(opts, at)
	if report.Adjudicated != 0 || len(report.ChangedIDs) != 0 || len(report.Actions) != 0 || (report.Failed > 0) != (ruled > 0) {
		c.fatalf("a pending pass with verdict %q adjudicated %d (changed %v, failed %d); a batch may never promote", opts.Verdict, report.Adjudicated, report.ChangedIDs, report.Failed)
	}
	for i := range before {
		mlawAssertRowUnchanged(c, before[i], fmt.Sprintf("refused pending pass %+v", opts))
	}
}

func mlawAssertClosedStaysClosed(c *mlawCase, s *Store, row mlawInboxRow, at time.Time) {
	c.t.Helper()
	stored, err := s.getCandidate(row.id)
	if err != nil {
		c.fatalf("read candidate %s: %v", row.id, err)
	}
	if row.open {
		if !row.reserved {
			c.fatalf("candidate %s is still open after the drain although nothing reserved it", row.id)
		}
		return
	}
	before := mlawRowBytes(c, row)
	for _, verdict := range []string{c.pick("park", "no_promote", "reject"), "no_promote"} {
		actor := "operator"
		if verdict == "no_promote" && c.coin() {
			actor = "agent:lane-" + c.token(1, 6)
		}
		_, err := s.AdjudicateStamped(row.id, verdict, "", actor, "law reason", at)
		after, readErr := s.getCandidate(row.id)
		if readErr != nil {
			c.fatalf("re-read candidate %s: %v", row.id, readErr)
		}
		if stored.State == "promoted" || err != nil {
			if err == nil {
				c.fatalf("verdict %q by %q was accepted on candidate %s in state %q", verdict, actor, row.id, stored.State)
			}
			if string(before) != string(mlawRowBytes(c, row)) {
				c.fatalf("refused verdict %q on candidate %s in state %q changed its stored bytes", verdict, row.id, stored.State)
			}
			continue
		}
		if mlawIsOpen(after.State) || after.State == "" {
			c.fatalf("verdict %q by %q reopened the closed candidate %s: state %q became %q", verdict, actor, row.id, stored.State, after.State)
		}
		stored = after
		before = mlawRowBytes(c, row)
	}
	snapshot := mlawReadRow(c, s, row)
	if _, err := s.AdjudicateStamped(row.id, "reject", "", "agent:lane-"+c.token(1, 6), "", at); err == nil {
		c.fatalf("an actor without operator provenance rejected candidate %s", row.id)
	}
	mlawAssertRowUnchanged(c, snapshot, "a refused agent reject")
}

func mlawCheckPendingConcurrentClose(c *mlawCase) {
	t := c.t
	home := t.TempDir()
	s, err := Open(home)
	if err != nil {
		t.Fatalf("open: %v", err)
	}
	at := mlawLawClock()
	var rows []mlawInboxRow
	for i := 1 + c.rng.IntN(4); i > 0; i-- {
		id := "cand_live" + c.hex(10)
		cand := Candidate{ID: id, Entity: c.token(1, 8), Predicate: c.token(1, 8), Object: c.token(4, 12), Confidence: 0.9, Derivation: "extracted", SnippetHash: c.hex(12), SourceTraceRef: "trace_" + c.hex(6), Visibility: "operational", State: "proposed", CreatedAt: "2026-01-02T03:04:05Z"}
		if err := candidates.WriteCandidate(s.home, candidates.Memory, id, &cand); err != nil {
			c.fatalf("write open candidate: %v", err)
		}
		rows = append(rows, mlawReadRow(c, s, mlawInboxRow{id: id, decodes: true}))
	}
	slices.SortFunc(rows, func(a, b mlawInboxRow) int {
		return strings.Compare(a.id, b.id)
	})
	victimIndex := c.rng.IntN(len(rows))
	victim := rows[victimIndex]
	rows[victimIndex].stale = true
	rows[victimIndex].reserved = true
	fired := false
	var rivalBytes []byte
	s.beforeLockObserver = func() {
		if fired {
			return
		}
		fired = true

		rival, err := s.getCandidate(victim.id)
		if err != nil {
			c.fatalf("rival read %s: %v", victim.id, err)
		}
		rival.State = "rejected"
		rival.AdjudicatedBy = "operator"
		rival.AdjudicatedAt = "2026-01-02T03:04:05Z"
		if err := candidates.WriteCandidate(s.home, candidates.Memory, victim.id, &rival); err != nil {
			c.fatalf("rival write %s: %v", victim.id, err)
		}
		rivalBytes = mlawReadFileBytes(t, mlawCandidatePath(s, victim.id))
	}
	defer func() { s.beforeLockObserver = nil }()
	report := s.AdjudicatePending(AdjudicatePendingOptions{}, at.Add(time.Minute))
	if !fired {
		c.t.Fatalf("the pending pass never reached the memory lock")
	}
	final, err := s.getCandidate(victim.id)
	if err != nil {
		c.fatalf("read rival verdict on %s: %v", victim.id, err)
	}
	if string(rivalBytes) != string(mlawReadFileBytes(t, mlawCandidatePath(s, victim.id))) {
		c.fatalf("the pending pass rewrote the rival verdict on %s after it closed first", victim.id)
	}
	if final.State != "rejected" || final.AdjudicatedBy != "operator" || slices.Contains(report.ChangedIDs, victim.id) {
		c.fatalf("the pending pass overwrote a rival verdict that closed %s first: state %q by %q, changed=%v", victim.id, final.State, final.AdjudicatedBy, report.ChangedIDs)
	}
	if report.Adjudicated != len(rows)-1 || report.Failed != 0 || len(report.ChangedIDs) != len(rows)-1 {
		c.fatalf("a pending pass that found one of %d candidates already closed adjudicated %d and failed %d", len(rows), report.Adjudicated, report.Failed)
	}
	for _, row := range rows {
		if row.id == victim.id {
			continue
		}
		stored, err := s.getCandidate(row.id)
		if err != nil {
			c.fatalf("read candidate %s after the pass: %v", row.id, err)
		}
		if stored.State != mlawExpectedClosedState(stored, "") {
			c.fatalf("candidate %s was still open after an uncapped pass: state %q", row.id, stored.State)
		}
	}
}
