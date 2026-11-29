package work

import (
	"bytes"
	"fmt"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"compound/internal/runattempt"
)

type mcKind uint8

const (
	mcClaim mcKind = iota
	mcAdvance
	mcClose
	mcRepairLease
	mcSweepWork
	mcSweepAttempts
)

const (
	mcNone       int8 = -1
	mcStranger   int8 = 9
	mcMaxItems        = 2
	mcSweepAfter      = 30 * time.Second
	mcTick            = time.Minute
)

var mcActorNames = []string{"operator-a", "agent-b"}

var mcNonTerminalStates = []string{"proposed", "admitted", "ready", "claimed", "running", "verifying", "blocked", "held"}

var mcTerminalStates = []string{"completed", "failed", "cancelled"}

var mcModelEdges = map[string][]string{
	"proposed":  {"admitted", "ready", "held", "cancelled"},
	"admitted":  {"ready", "held", "cancelled"},
	"ready":     {"claimed", "held", "cancelled"},
	"claimed":   {"running", "ready", "held", "cancelled"},
	"running":   {"verifying", "blocked", "held", "failed", "completed"},
	"verifying": {"completed", "running", "failed"},
	"blocked":   {"running", "cancelled", "failed"},
	"held":      {"ready", "cancelled"},
}

var mcCloseAttemptStatus = map[string]byte{"completed": 's', "failed": 'f', "cancelled": 'a'}

var mcSweepTarget = map[string]string{"claimed": "cancelled", "running": "failed", "verifying": "failed"}

type mcAction struct {
	Kind   mcKind
	Actor  int8
	Item   int8
	To     string
	Steal  bool
	Holder int8
}

func (a mcAction) String() string {
	item := "item" + strconv.Itoa(int(a.Item))
	actor := ""
	if a.Actor >= 0 && int(a.Actor) < len(mcActorNames) {
		actor = mcActorNames[a.Actor]
	}
	steal := ""
	if a.Steal {
		steal = " --steal"
	}
	switch a.Kind {
	case mcClaim:
		return fmt.Sprintf("claim %s by %s", item, actor)
	case mcAdvance:
		return fmt.Sprintf("advance %s to %s by %s%s", item, a.To, actor, steal)
	case mcClose:
		return fmt.Sprintf("close %s %s by %s%s", item, a.To, actor, steal)
	case mcRepairLease:
		return fmt.Sprintf("repair-lease %s to %s by %s", item, mcActorNames[a.Holder], actor)
	case mcSweepWork:
		return "sweep-stale work"
	case mcSweepAttempts:
		return "sweep run attempts"
	}
	return "unknown"
}

type mcItem struct {
	State     string
	Owner     int8
	Lease     int8
	Attempts  string
	Receipted bool
}

type mcState struct {
	N     int8
	Items [mcMaxItems]mcItem
}

func (st mcState) String() string {
	parts := make([]string, 0, st.N)
	for i := 0; i < int(st.N); i++ {
		it := st.Items[i]
		receipt := ""
		if it.Receipted {
			receipt = " receipted"
		}
		parts = append(parts, fmt.Sprintf("{%s owner=%s lease=%s attempts=%q%s}", it.State, mcWho(it.Owner), mcWho(it.Lease), it.Attempts, receipt))
	}
	return strings.Join(parts, " ")
}

func mcWho(i int8) string {
	switch {
	case i == mcNone:
		return "-"
	case i >= 0 && int(i) < len(mcActorNames):
		return mcActorNames[i]
	}
	return "stranger"
}

func mcTerminal(state string) bool {
	for _, s := range mcTerminalStates {
		if s == state {
			return true
		}
	}
	return false
}

func mcEdge(from, to string) bool {
	for _, s := range mcModelEdges[from] {
		if s == to {
			return true
		}
	}
	return false
}

func mcIsOperator(actor int8) bool { return actor == 0 }

func mcSettle(attempts string, status byte) string {
	out := []byte(attempts)
	for i, c := range out {
		if c == 'p' || c == 'r' {
			out[i] = status
		}
	}
	return string(out)
}

const (
	mcGuardNone         = ""
	mcGuardTerminal     = "terminal"
	mcGuardClaimOnly    = "claimed-only-by-claim"
	mcGuardNoEdge       = "no-edge"
	mcGuardHeldOperator = "held-release-needs-operator"
	mcGuardLease        = "lease-holder"
	mcGuardClaimHeld    = "already-claimed"
	mcGuardRepairCAS    = "repair-expected-holder"
	mcGuardRepairOwner  = "repair-claimed-owner"
	mcGuardAuthority    = "claim-authority-inconsistent"
	mcGuardAttempt      = "attempt-contradicts-outcome"
)

func mcCloseCompatible(outcome string, attempts string) bool {
	for i := 0; i < len(attempts); i++ {
		switch c := attempts[i]; c {
		case 'p', 'r', 'x':
		case 'w':
			if outcome == "failed" {
				return false
			}
		default:
			if c != mcCloseAttemptStatus[outcome] {
				return false
			}
		}
	}
	return true
}

func mcNext(st mcState, a mcAction) (mcState, bool) {
	next, guard := mcNextGuard(st, a)
	return next, guard != mcGuardNone
}

func mcNextGuard(st mcState, a mcAction) (mcState, string) {
	switch a.Kind {
	case mcSweepWork:
		for i := 0; i < int(st.N); i++ {
			if target, ok := mcSweepTarget[st.Items[i].State]; ok {
				st.Items[i].State = target
				st.Items[i].Lease = mcNone
			}
		}
		return st, mcGuardNone
	case mcSweepAttempts:
		for i := 0; i < int(st.N); i++ {
			st.Items[i].Attempts = mcSettle(st.Items[i].Attempts, 'w')
		}
		return st, mcGuardNone
	}
	next, guard := mcNextItem(st.Items[a.Item], a)
	if guard != mcGuardNone {
		return st, guard
	}
	st.Items[a.Item] = next
	return st, mcGuardNone
}

func mcNextItem(it mcItem, a mcAction) (mcItem, string) {
	if a.Kind != mcRepairLease && it.State == "claimed" && it.Owner != it.Lease {
		return it, mcGuardAuthority
	}
	switch a.Kind {
	case mcClaim:
		if it.State == "claimed" {
			if it.Owner != a.Actor || it.Lease != a.Actor {
				return it, mcGuardClaimHeld
			}
			return it, mcGuardNone
		}
		if !mcEdge(it.State, "claimed") {
			return it, mcGuardNoEdge
		}
		it.State, it.Owner, it.Lease = "claimed", a.Actor, a.Actor
		it.Attempts += "p"
		return it, mcGuardNone
	case mcAdvance:
		if mcTerminal(it.State) {
			return it, mcGuardTerminal
		}
		if a.To == "claimed" && it.State != "claimed" {
			return it, mcGuardClaimOnly
		}
		if a.To != it.State && !mcEdge(it.State, a.To) {
			return it, mcGuardNoEdge
		}
		if it.State == "held" && a.To != "held" && !mcIsOperator(a.Actor) {
			return it, mcGuardHeldOperator
		}
		if it.Lease != mcNone && it.Lease != a.Actor {
			if !a.Steal {
				return it, mcGuardLease
			}
			if a.To != it.State {
				it.Lease = a.Actor
			}
		}
		if it.State == "claimed" && a.To == "ready" {
			it.Attempts = mcSettle(it.Attempts, 'a')
		}
		it.State = a.To
		return it, mcGuardNone
	case mcClose:
		if it.State == a.To && it.Receipted {
			return it, mcGuardNone
		}
		if it.State == a.To {
			if !mcCloseCompatible(a.To, it.Attempts) {
				return it, mcGuardAttempt
			}
			it.Lease, it.Receipted = mcNone, true
			it.Attempts = mcSettle(it.Attempts, mcCloseAttemptStatus[a.To])
			return it, mcGuardNone
		}
		if mcTerminal(it.State) {
			return it, mcGuardTerminal
		}
		if !mcEdge(it.State, a.To) {
			return it, mcGuardNoEdge
		}
		if it.State == "held" && !mcIsOperator(a.Actor) {
			return it, mcGuardHeldOperator
		}
		if it.Lease != mcNone && it.Lease != a.Actor && !a.Steal {
			return it, mcGuardLease
		}
		if !mcCloseCompatible(a.To, it.Attempts) {
			return it, mcGuardAttempt
		}
		it.State, it.Lease, it.Receipted = a.To, mcNone, true
		it.Attempts = mcSettle(it.Attempts, mcCloseAttemptStatus[a.To])
		return it, mcGuardNone
	case mcRepairLease:
		if it.Lease == mcNone || it.Lease != 1-a.Holder {
			return it, mcGuardRepairCAS
		}
		if it.State == "claimed" && it.Owner != mcNone && it.Owner != a.Holder {
			return it, mcGuardRepairOwner
		}
		it.Lease = a.Holder
		return it, mcGuardNone
	}
	return it, mcGuardNoEdge
}

func mcStructuralGuard(guard string) bool {
	return guard == mcGuardTerminal || guard == mcGuardNoEdge || guard == mcGuardClaimOnly
}

func mcFocused(st mcState, a mcAction, sampleEvery uint64) bool {
	_, guard := mcNextGuard(st, a)
	if !mcStructuralGuard(guard) || sampleEvery <= 1 {
		return true
	}
	h := uint64(14695981039346656037)
	for _, c := range st.String() + "|" + a.String() {
		h = (h ^ uint64(c)) * 1099511628211
	}
	return h%sampleEvery == 0
}

func mcAlphabet(items int) []mcAction {
	var out []mcAction
	for item := int8(0); item < int8(items); item++ {
		for actor := int8(0); actor < int8(len(mcActorNames)); actor++ {
			out = append(out, mcAction{Kind: mcClaim, Actor: actor, Item: item})
			for _, to := range mcNonTerminalStates {
				out = append(out, mcAction{Kind: mcAdvance, Actor: actor, Item: item, To: to})
				out = append(out, mcAction{Kind: mcAdvance, Actor: actor, Item: item, To: to, Steal: true})
			}
			for _, outcome := range mcTerminalStates {
				out = append(out, mcAction{Kind: mcClose, Actor: actor, Item: item, To: outcome})
				out = append(out, mcAction{Kind: mcClose, Actor: actor, Item: item, To: outcome, Steal: true})
			}
			for holder := int8(0); holder < int8(len(mcActorNames)); holder++ {
				out = append(out, mcAction{Kind: mcRepairLease, Actor: actor, Item: item, Holder: holder})
			}
		}
	}
	out = append(out, mcAction{Kind: mcSweepWork}, mcAction{Kind: mcSweepAttempts})
	return out
}

func mcItemID(i int8) string { return "work_mc_item_" + strconv.Itoa(int(i)) }

func mcOpenStore(t testing.TB, home string) *Store {
	t.Helper()
	s, err := Open(home)
	if err != nil {
		t.Fatalf("open model-check home: %v", err)
	}
	s.advanceClock = func(logical time.Time) time.Time { return logical }
	return s
}

func mcApply(s *Store, a mcAction, now time.Time) error {
	id := mcItemID(a.Item)
	actor := ""
	if a.Actor >= 0 && int(a.Actor) < len(mcActorNames) {
		actor = mcActorNames[a.Actor]
	}
	reason := ""
	if a.Steal {
		reason = "model check steal"
	}
	var err error
	switch a.Kind {
	case mcClaim:
		_, err = s.Claim(id, actor, now)
	case mcAdvance:
		_, err = s.Advance(id, AdvanceInput{To: a.To, Actor: actor, Steal: a.Steal, StealReason: reason}, now)
	case mcClose:
		_, err = s.Close(id, CloseInput{Outcome: a.To, MoveType: "audit_only", Actor: actor, Steal: a.Steal, StealReason: reason}, now)
	case mcRepairLease:
		_, err = s.RepairLease(id, LeaseRepairInput{Actor: actor, ExpectedHolder: mcActorNames[a.Holder], ExpectedCurrentHolder: mcActorNames[1-a.Holder], Reason: "model check repair"}, now)
	case mcSweepWork:
		_, err = s.SweepStaleApply(mcSweepAfter, NewDefaultSweepStaleProbe(s.home), now)
	case mcSweepAttempts:
		_, err = s.runAttempts().SweepStale(mcSweepAfter, now)
	}
	return err
}

func mcActorIndex(name string) int8 {
	name = strings.TrimSpace(name)
	if name == "" {
		return mcNone
	}
	for i, n := range mcActorNames {
		if n == name {
			return int8(i)
		}
	}
	return mcStranger
}

func mcAttemptCode(status, classification string) byte {
	if status == runattempt.StatusAbandoned && classification == runattempt.SweepClassificationSideEffectFree {
		return 'w'
	}
	switch status {
	case runattempt.StatusPending:
		return 'p'
	case runattempt.StatusRunning:
		return 'r'
	case runattempt.StatusSucceeded:
		return 's'
	case runattempt.StatusFailed:
		return 'f'
	case runattempt.StatusAbandoned:
		return 'a'
	case runattempt.StatusSuperseded:
		return 'x'
	}
	return '?'
}

type mcAttemptRecord struct {
	ID          string
	Status      string
	CompletedAt time.Time
	Reason      string
}

type mcObservation struct {
	State    mcState
	Attempts []mcAttemptRecord
	Events   [mcMaxItems][]Event
}

func mcObserve(s *Store, items int) (mcObservation, error) {
	obs := mcObservation{State: mcState{N: int8(items)}}
	ras := s.runAttempts()
	for i := int8(0); i < int8(items); i++ {
		id := mcItemID(i)
		w, err := s.Get(id)
		if err != nil {
			return obs, err
		}
		it := mcItem{State: w.State, Owner: mcActorIndex(w.Authority.Owner), Lease: mcNone}
		lease, held, err := s.ReadLease(id)
		if err != nil {
			return obs, err
		}
		if held {
			it.Lease = mcActorIndex(lease.By)
		}
		for _, rid := range w.RunAttemptIDs {
			ra, err := ras.Get(rid)
			if err != nil {
				return obs, err
			}
			it.Attempts += string(mcAttemptCode(ra.Status, ra.SweepClassification))
			obs.Attempts = append(obs.Attempts, mcAttemptRecord{ID: ra.ID, Status: ra.Status, CompletedAt: ra.CompletedAt, Reason: ra.SweepReason})
		}
		events, err := s.eventsFor(id)
		if err != nil {
			return obs, err
		}
		obs.Events[i] = events
		it.Receipted = mcTerminal(it.State) && mcLastTerminalEventReceipted(events, it.State)
		obs.State.Items[i] = it
	}
	return obs, nil
}

type mcFile struct {
	Data []byte
	Mode fs.FileMode
}

func mcLastTerminalEventReceipted(events []Event, state string) bool {
	for i := len(events) - 1; i >= 0; i-- {
		if events[i].To != state {
			continue
		}
		var receipt, transition bool
		for _, id := range events[i].Attached {
			receipt = receipt || strings.HasPrefix(id, "rec_")
			transition = transition || strings.HasPrefix(id, "tr_")
		}
		return receipt && transition
	}
	return false
}

type mcSnapshot struct {
	Dirs  map[string]fs.FileMode
	Files map[string]mcFile
}

func mcEmptySnapshot() mcSnapshot {
	return mcSnapshot{Dirs: map[string]fs.FileMode{}, Files: map[string]mcFile{}}
}

func mcCapture(root string) (mcSnapshot, error) {
	snap := mcEmptySnapshot()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, path)
		if err != nil {
			return err
		}
		if rel == "." {
			return nil
		}
		info, err := d.Info()
		if err != nil {
			return err
		}
		if d.IsDir() {
			snap.Dirs[rel] = info.Mode().Perm()
			return nil
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return err
		}
		snap.Files[rel] = mcFile{Data: data, Mode: info.Mode().Perm()}
		return nil
	})
	return snap, err
}

type mcDisk struct {
	Root    string
	Current mcSnapshot
}

func mcScratchParent(t testing.TB) string {
	t.Helper()
	if info, err := os.Stat("/dev/shm"); err == nil && info.IsDir() {
		if dir, err := os.MkdirTemp("/dev/shm", "compound-mc-"); err == nil {
			t.Cleanup(func() { _ = os.RemoveAll(dir) })
			return dir
		}
	}
	return t.TempDir()
}

func mcNewDisk(t testing.TB) *mcDisk {
	t.Helper()
	root := filepath.Join(mcScratchParent(t), "home")
	if err := os.MkdirAll(root, 0o755); err != nil {
		t.Fatal(err)
	}
	return &mcDisk{Root: root, Current: mcEmptySnapshot()}
}

func (d *mcDisk) restore(target mcSnapshot) error {
	var gone []string
	for rel := range d.Current.Files {
		if _, keep := target.Files[rel]; !keep {
			gone = append(gone, rel)
		}
	}
	for rel := range d.Current.Dirs {
		if _, keep := target.Dirs[rel]; !keep {
			gone = append(gone, rel)
		}
	}
	sort.Sort(sort.Reverse(sort.StringSlice(gone)))
	for _, rel := range gone {
		if err := os.RemoveAll(filepath.Join(d.Root, rel)); err != nil {
			return err
		}
	}
	dirs := make([]string, 0, len(target.Dirs))
	for rel := range target.Dirs {
		dirs = append(dirs, rel)
	}
	sort.Strings(dirs)
	for _, rel := range dirs {
		mode := target.Dirs[rel]
		path := filepath.Join(d.Root, rel)
		if prev, ok := d.Current.Dirs[rel]; ok && prev == mode {
			continue
		}
		if err := os.MkdirAll(path, mode); err != nil {
			return err
		}
		if err := os.Chmod(path, mode); err != nil {
			return err
		}
	}
	for rel, file := range target.Files {
		if prev, ok := d.Current.Files[rel]; ok && prev.Mode == file.Mode && bytes.Equal(prev.Data, file.Data) {
			continue
		}
		path := filepath.Join(d.Root, rel)
		if err := os.WriteFile(path, file.Data, file.Mode); err != nil {
			return err
		}
		if err := os.Chmod(path, file.Mode); err != nil {
			return err
		}
	}
	d.Current = target
	return nil
}

func (d *mcDisk) capture() (mcSnapshot, error) {
	snap, err := mcCapture(d.Root)
	if err == nil {
		d.Current = snap
	}
	return snap, err
}

func mcChangedPaths(before, after mcSnapshot) []string {
	var out []string
	for rel, file := range after.Files {
		if prev, ok := before.Files[rel]; !ok || !bytes.Equal(prev.Data, file.Data) || prev.Mode != file.Mode {
			out = append(out, rel)
		}
	}
	for rel := range before.Files {
		if _, ok := after.Files[rel]; !ok {
			out = append(out, rel)
		}
	}
	sort.Strings(out)
	return out
}

var mcAttemptIDPattern = regexp.MustCompile(`ratt_[0-9A-Za-z]+_[0-9a-f]{8}`)

var mcDigestPattern = regexp.MustCompile(`[0-9a-f]{64}`)

var mcDerivedIDPattern = regexp.MustCompile(`\b(act|pol|rec|tr)_[0-9a-f]{8,}`)

func mcNormalized(snap mcSnapshot) map[string]string {
	paths := make([]string, 0, len(snap.Files))
	for rel := range snap.Files {
		paths = append(paths, rel)
	}
	sort.Strings(paths)
	names := map[string]string{}
	rename := func(s string) string {
		return mcAttemptIDPattern.ReplaceAllStringFunc(s, func(id string) string {
			if n, ok := names[id]; ok {
				return n
			}
			n := "ratt_" + strconv.Itoa(len(names))
			names[id] = n
			return n
		})
	}
	for _, rel := range paths {
		rename(string(snap.Files[rel].Data))
	}
	out := map[string]string{}
	for _, rel := range paths {
		body := rename(string(snap.Files[rel].Data))
		body = mcDigestPattern.ReplaceAllString(body, "<digest>")
		body = mcDerivedIDPattern.ReplaceAllString(body, "${1}_<derived>")
		key := mcDerivedIDPattern.ReplaceAllString(rename(rel), "${1}_<derived>")
		if prev, dup := out[key]; dup {
			body = prev + "\n" + body
		}
		out[key] = body
	}
	return out
}

func mcNormalizedEqual(a, b mcSnapshot) (bool, string) {
	na, nb := mcNormalized(a), mcNormalized(b)
	for k, v := range na {
		if nb[k] != v {
			return false, k
		}
	}
	for k := range nb {
		if _, ok := na[k]; !ok {
			return false, k
		}
	}
	return true, ""
}

type mcPath []mcAction

func (p mcPath) String(initial string) string {
	parts := []string{"create items in " + initial}
	for _, a := range p {
		parts = append(parts, a.String())
	}
	return strings.Join(parts, " -> ")
}

type mcNode struct {
	State   mcState
	Obs     mcObservation
	Snap    mcSnapshot
	Depth   int
	Path    mcPath
	Initial string
}

type mcStep struct {
	From       *mcNode
	Action     mcAction
	Err        error
	To         mcObservation
	Snap       mcSnapshot
	Predicted  mcState
	PredRefuse bool
}

type mcViolation struct {
	Law     string
	Depth   int
	Path    string
	Details string
}

type mcConfig struct {
	Depth            int
	Items            int
	Initials         []string
	DeterminismEvery int
	RevisitChecks    int
	SampleStructural uint64
}

type mcReport struct {
	Config        mcConfig
	States        int
	Transitions   int
	Refusals      int
	Revisits      int
	Elapsed       time.Duration
	Edges         map[[2]string]int
	EdgeBy        map[[2]string]map[mcKind]bool
	RefusalWrites map[string]int
	MaxOpen       int
	Violations    map[string]mcViolation
	Counts        map[string]int
	Examples      map[string][]string
	Observed      map[mcState]map[mcAction]mcOutcome
	ApplyTime     time.Duration
	Skipped       int
	Witnesses     int
}

type mcOutcome struct {
	Next    mcState
	Refused bool
}

func (r *mcReport) violate(law string, step *mcStep, format string, args ...any) {
	if r.Counts == nil {
		r.Counts = map[string]int{}
		r.Examples = map[string][]string{}
	}
	r.Counts[law]++
	details := fmt.Sprintf(format, args...)
	if len(r.Examples[law]) < 6 {
		r.Examples[law] = append(r.Examples[law], step.Action.String()+": "+details)
	}
	if _, seen := r.Violations[law]; seen {
		return
	}
	path := append(append(mcPath{}, step.From.Path...), step.Action)
	r.Violations[law] = mcViolation{
		Law:     law,
		Depth:   len(path),
		Path:    path.String(step.From.Initial),
		Details: details,
	}
}

func mcLawBound(defaultDepth, largeDepth int) int {
	if v := strings.TrimSpace(os.Getenv("COMPOUND_LAW_N")); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 {
			return max(largeDepth, n)
		}
		return largeDepth
	}
	return defaultDepth
}

func mcLarge() bool { return strings.TrimSpace(os.Getenv("COMPOUND_LAW_N")) != "" }

func mcRoot(t testing.TB, disk *mcDisk, items int, initial string) mcNode {
	t.Helper()
	if err := disk.restore(mcEmptySnapshot()); err != nil {
		t.Fatal(err)
	}
	s := mcOpenStore(t, disk.Root)
	for i := int8(0); i < int8(items); i++ {
		if _, err := s.Create(CreateInput{WorkID: mcItemID(i), Owner: "lane-mc", SuccessPredicate: "model check item " + strconv.Itoa(int(i)), State: initial}, fixedNow); err != nil {
			t.Fatalf("create %s in %s: %v", mcItemID(i), initial, err)
		}
	}
	obs, err := mcObserve(s, items)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := disk.capture()
	if err != nil {
		t.Fatal(err)
	}
	return mcNode{State: obs.State, Obs: obs, Snap: snap, Initial: initial}
}

func mcRun(t testing.TB, disk *mcDisk, node *mcNode, a mcAction, items int) (mcStep, time.Duration) {
	t.Helper()
	if err := disk.restore(node.Snap); err != nil {
		t.Fatal(err)
	}
	s := mcOpenStore(t, disk.Root)
	now := fixedNow.Add(time.Duration(node.Depth+1) * mcTick)
	began := time.Now()
	applyErr := mcApply(s, a, now)
	spent := time.Since(began)
	obs, err := mcObserve(s, items)
	if err != nil {
		t.Fatalf("observe after %s: %v", a, err)
	}
	snap, err := disk.capture()
	if err != nil {
		t.Fatal(err)
	}
	predicted, refuse := mcNext(node.State, a)
	return mcStep{From: node, Action: a, Err: applyErr, To: obs, Snap: snap, Predicted: predicted, PredRefuse: refuse}, spent
}

func (r *mcReport) run(t testing.TB, disk *mcDisk, node *mcNode, a mcAction) mcStep {
	step, spent := mcRun(t, disk, node, a, r.Config.Items)
	r.Transitions++
	r.ApplyTime += spent
	return step
}

func mcChild(node *mcNode, step *mcStep) *mcNode {
	return &mcNode{State: step.To.State, Obs: step.To, Snap: step.Snap, Depth: node.Depth + 1, Path: append(append(mcPath{}, node.Path...), step.Action), Initial: node.Initial}
}

func mcExplore(t testing.TB, cfg mcConfig) *mcReport {
	t.Helper()
	start := time.Now()
	disk := mcNewDisk(t)
	report := mcNewReport(cfg)
	alphabet := mcAlphabet(cfg.Items)
	seen := map[mcState]bool{}
	revisits := map[mcState]int{}
	var queue, later []*mcNode
	for _, initial := range cfg.Initials {
		root := mcRoot(t, disk, cfg.Items, initial)
		if !seen[root.State] {
			seen[root.State] = true
			report.States++
			mcCheckNode(report, &root)
			queue = append(queue, &root)
		}
	}
	for len(queue) > 0 {
		node := queue[0]
		queue = queue[1:]
		if node.Depth >= cfg.Depth {
			continue
		}
		for _, a := range alphabet {
			if !mcFocused(node.State, a, cfg.SampleStructural) {
				report.Skipped++
				continue
			}
			step := report.run(t, disk, node, a)
			mcCheckStep(report, &step)
			if cfg.DeterminismEvery > 0 && report.Transitions%cfg.DeterminismEvery == 0 {
				again := report.run(t, disk, node, a)
				mcCheckDeterminism(report, &step, &again)
			}
			next := step.To.State
			if seen[next] {
				if revisits[next] < cfg.RevisitChecks && step.Err == nil && next != node.State {
					revisits[next]++
					later = append(later, mcChild(node, &step))
				}
				continue
			}
			seen[next] = true
			report.States++
			child := mcChild(node, &step)
			mcCheckNode(report, child)
			queue = append(queue, child)
		}
	}
	for _, child := range later {
		report.Revisits++
		for _, b := range alphabet {
			if !mcFocused(child.State, b, cfg.SampleStructural) {
				continue
			}
			probe := report.run(t, disk, child, b)
			mcCheckStep(report, &probe)
		}
	}
	report.Elapsed = time.Since(start)
	return report
}

type mcWitness struct {
	Initial string
	Path    mcPath
}

func mcRel(holder, actor int8) string {
	switch holder {
	case mcNone:
		return "none"
	case actor:
		return "self"
	}
	return "other"
}

func mcClassOf(st mcState, a mcAction) string {
	_, guard := mcNextGuard(st, a)
	if a.Kind == mcSweepWork || a.Kind == mcSweepAttempts {
		states := make([]string, 0, st.N)
		for i := 0; i < int(st.N); i++ {
			states = append(states, st.Items[i].State+":"+st.Items[i].Attempts)
		}
		if !mcLarge() {
			return mcKindName(a.Kind) + "|" + st.Items[0].State
		}
		return mcKindName(a.Kind) + "|" + strings.Join(states, ",")
	}
	it := st.Items[a.Item]
	if mcLarge() {
		return fmt.Sprintf("%s|%s|%s|%s|steal=%v|lease=%s|owner=%s|rec=%v|op=%v|attempts=%s",
			it.State, mcKindName(a.Kind), a.To, guard, a.Steal, mcRel(it.Lease, a.Actor), mcRel(it.Owner, a.Actor), it.Receipted, mcIsOperator(a.Actor), it.Attempts)
	}
	return fmt.Sprintf("%s|%s|%s|%s|rec=%v", it.State, mcKindName(a.Kind), a.To, guard, it.Receipted)
}

type mcModelReach struct {
	States    map[mcState]mcWitness
	Witnesses map[string]mcWitness
	Edges     map[[2]string]bool
}

func mcModelExplore(depth, items int, initials []string) mcModelReach {
	reach := mcModelReach{States: map[mcState]mcWitness{}, Witnesses: map[string]mcWitness{}, Edges: map[[2]string]bool{}}
	alphabet := mcAlphabet(items)
	type entry struct {
		State mcState
		W     mcWitness
	}
	var queue []entry
	for _, initial := range initials {
		st := mcState{N: int8(items)}
		for i := 0; i < items; i++ {
			st.Items[i] = mcItem{State: initial, Owner: mcNone, Lease: mcNone}
		}
		if _, ok := reach.States[st]; !ok {
			w := mcWitness{Initial: initial}
			reach.States[st] = w
			queue = append(queue, entry{st, w})
		}
	}
	for len(queue) > 0 {
		e := queue[0]
		queue = queue[1:]
		if len(e.W.Path) >= depth {
			continue
		}
		for _, a := range alphabet {
			path := append(append(mcPath{}, e.W.Path...), a)
			w := mcWitness{Initial: e.W.Initial, Path: path}
			class := mcClassOf(e.State, a)
			if _, ok := reach.Witnesses[class]; !ok {
				reach.Witnesses[class] = w
			}
			next, refused := mcNext(e.State, a)
			if refused {
				continue
			}
			for i := 0; i < items; i++ {
				if b, n := e.State.Items[i].State, next.Items[i].State; b != n {
					reach.Edges[[2]string{b, n}] = true
				}
			}
			if _, ok := reach.States[next]; !ok {
				reach.States[next] = w
				queue = append(queue, entry{next, w})
			}
		}
	}
	return reach
}

type mcReplayer struct {
	T      testing.TB
	Disk   *mcDisk
	Report *mcReport
	Nodes  map[string]*mcNode
}

func (rp *mcReplayer) node(initial string, path mcPath) *mcNode {
	key := initial
	for _, a := range path {
		key += "|" + a.String()
	}
	if n, ok := rp.Nodes[key]; ok {
		return n
	}
	var n *mcNode
	if len(path) == 0 {
		root := mcRoot(rp.T, rp.Disk, rp.Report.Config.Items, initial)
		rp.Report.States++
		mcCheckNode(rp.Report, &root)
		n = &root
	} else {
		parent := rp.node(initial, path[:len(path)-1])
		step := rp.Report.run(rp.T, rp.Disk, parent, path[len(path)-1])
		mcCheckStep(rp.Report, &step)
		n = mcChild(parent, &step)
		rp.Report.States++
		mcCheckNode(rp.Report, n)
	}
	rp.Nodes[key] = n
	return n
}

func mcNewReport(cfg mcConfig) *mcReport {
	return &mcReport{
		Config:        cfg,
		Edges:         map[[2]string]int{},
		EdgeBy:        map[[2]string]map[mcKind]bool{},
		RefusalWrites: map[string]int{},
		Violations:    map[string]mcViolation{},
		Counts:        map[string]int{},
		Examples:      map[string][]string{},
		Observed:      map[mcState]map[mcAction]mcOutcome{},
	}
}

func mcReplayWitnesses(t testing.TB, cfg mcConfig) *mcReport {
	t.Helper()
	start := time.Now()
	report := mcNewReport(cfg)
	reach := mcModelExplore(cfg.Depth, cfg.Items, cfg.Initials)
	keys := make([]string, 0, len(reach.Witnesses))
	for k := range reach.Witnesses {
		keys = append(keys, k)
	}
	sort.Slice(keys, func(i, j int) bool {
		li, lj := len(reach.Witnesses[keys[i]].Path), len(reach.Witnesses[keys[j]].Path)
		if li != lj {
			return li < lj
		}
		return keys[i] < keys[j]
	})
	rp := &mcReplayer{T: t, Disk: mcNewDisk(t), Report: report, Nodes: map[string]*mcNode{}}
	for _, k := range keys {
		w := reach.Witnesses[k]
		rp.node(w.Initial, w.Path)
	}
	report.Witnesses = len(keys)
	report.Elapsed = time.Since(start)
	return report
}

const (
	mcLawModel        = "H1 model predicts every observation"
	mcLawFunctional   = "H1 abstract state determines the outcome"
	mcLawTerminal     = "I1 terminal state, owner and lease never change"
	mcLawTerminalByte = "I1-bytes terminal envelope never changes and no second receipt is minted"
	mcLawSingleHolder = "I2a at most one live lease holder"
	mcLawOwnerHolder  = "I2b owner of claimed work holds the lease"
	mcLawRunningOwner = "I2b-running owner of running work holds the lease"
	mcLawTerminalFree = "I2c terminal work holds no lease"
	mcLawClaimOnly    = "I3 claimed is reached only through claim"
	mcLawRefusalFrame = "I4 refusal leaves work, lease and attempts unchanged"
	mcLawRefusalBytes = "I4-strict refusal leaves every stored byte unchanged"
	mcLawEdge         = "I5 every real transition is a model edge"
	mcLawLockout      = "I6 a non-holder without steal cannot advance or close the item"
	mcLawClaimResidue = "I6-claim a claim ignores a lease left on a ready item"
	mcLawAttemptOnce  = "I7 run attempt terminal disposition never changes"
	mcLawSweepFrame   = "I7 run-attempt sweep never changes work state"
	mcLawCloseSettles = "I7 close leaves no bound attempt open"
	mcLawDeterminism  = "I9 same step, same bytes"
	mcLawHistory      = "I10 recorded event sequence is a model path"
)

func mcCheckNode(r *mcReport, node *mcNode) {
	for i := 0; i < int(node.State.N); i++ {
		it := node.State.Items[i]
		open := strings.Count(it.Attempts, "p") + strings.Count(it.Attempts, "r")
		r.MaxOpen = max(r.MaxOpen, open)
		if msg := mcHistoryProblem(node.Obs.Events[i]); msg != "" {
			if _, seen := r.Violations[mcLawHistory]; !seen {
				r.Violations[mcLawHistory] = mcViolation{Law: mcLawHistory, Depth: len(node.Path), Path: node.Path.String(node.Initial), Details: fmt.Sprintf("item%d: %s", i, msg)}
			}
		}
	}
}

func mcHistoryProblem(events []Event) string {
	current := ""
	for i, e := range events {
		if i == 0 {
			if e.To == "" {
				return "first event has no target state"
			}
			current = e.To
			continue
		}
		if e.From != current {
			return fmt.Sprintf("event %d starts at %q but the item was %q", i, e.From, current)
		}
		if e.To != e.From {
			if !mcEdge(e.From, e.To) {
				return fmt.Sprintf("event %d moves %s -> %s, not a model edge", i, e.From, e.To)
			}
			if e.To == "claimed" && !strings.HasPrefix(e.Note, "claimed (policy ") {
				return fmt.Sprintf("event %d enters claimed without a claim note: %q", i, e.Note)
			}
		}
		current = e.To
	}
	return ""
}

func mcCheckStep(r *mcReport, step *mcStep) {
	pre, post := step.From.State, step.To.State
	refused := step.Err != nil
	if refused {
		r.Refusals++
	}
	byState := r.Observed[pre]
	if byState == nil {
		byState = map[mcAction]mcOutcome{}
		r.Observed[pre] = byState
	}
	outcome := mcOutcome{Next: post, Refused: refused}
	if prev, ok := byState[step.Action]; ok && prev != outcome {
		r.violate(mcLawFunctional, step, "same abstract state and action gave %s (refused=%v) before and %s (refused=%v) now", prev.Next, prev.Refused, post, refused)
	} else if !ok {
		byState[step.Action] = outcome
	}
	if refused != step.PredRefuse || post != step.Predicted {
		r.violate(mcLawModel, step, "from %s: model says %s refused=%v; code gives %s refused=%v err=%v", pre, step.Predicted, step.PredRefuse, post, refused, step.Err)
	}
	if refused && post != pre {
		r.violate(mcLawModel, step, "refused action changed the observation: %s -> %s (err=%v)", pre, post, step.Err)
	}
	changed := mcChangedPaths(step.From.Snap, step.Snap)
	if refused && len(changed) > 0 {
		r.violate(mcLawRefusalBytes, step, "refused (%v) yet wrote %s", step.Err, strings.Join(changed, ", "))
		for _, p := range changed {
			r.RefusalWrites[mcPathClass(p)]++
			if mcProtectedPath(p) {
				r.violate(mcLawRefusalFrame, step, "refused (%v) yet changed %s", step.Err, p)
			}
		}
	}
	for i := int8(0); i < pre.N; i++ {
		b, a := pre.Items[i], post.Items[i]
		if mcTerminal(b.State) {
			if a.State != b.State || a.Owner != b.Owner || a.Lease != b.Lease {
				r.violate(mcLawTerminal, step, "item%d left terminal %s: %+v -> %+v", i, b.State, b, a)
			}
			work := filepath.Join("work", "work", mcItemID(i)+".json")
			if !bytes.Equal(step.From.Snap.Files[work].Data, step.Snap.Files[work].Data) {
				r.violate(mcLawTerminalByte, step, "item%d is %s and its envelope bytes changed (err=%v)", i, b.State, step.Err)
			}
			for _, e := range step.To.Events[i][len(step.From.Obs.Events[i]):] {
				if e.From == b.State && e.To == b.State && mcLastTerminalEventReceipted([]Event{e}, b.State) {
					r.violate(mcLawTerminalByte, step, "item%d is %s and the step appended a second receipted terminal event %s -> %s (%q)", i, b.State, e.From, e.To, e.Note)
				}
			}
		}
		if a.Lease == mcStranger || a.Owner == mcStranger {
			r.violate(mcLawSingleHolder, step, "item%d names an actor outside the run: %+v", i, a)
		}
		if a.State == "claimed" && a.Owner != a.Lease {
			r.violate(mcLawOwnerHolder, step, "item%d is claimed with owner %s but lease holder %s", i, mcWho(a.Owner), mcWho(a.Lease))
		}
		if a.State == "running" && a.Owner != a.Lease {
			r.violate(mcLawRunningOwner, step, "item%d is running with owner %s but lease holder %s", i, mcWho(a.Owner), mcWho(a.Lease))
		}
		if mcTerminal(a.State) && a.Lease != mcNone {
			r.violate(mcLawTerminalFree, step, "item%d is %s and still leased to %s", i, a.State, mcWho(a.Lease))
		}
		if a.State == "claimed" && b.State != "claimed" && step.Action.Kind != mcClaim {
			r.violate(mcLawClaimOnly, step, "item%d entered claimed from %s", i, b.State)
		}
		if a.State != b.State {
			key := [2]string{b.State, a.State}
			r.Edges[key]++
			if r.EdgeBy[key] == nil {
				r.EdgeBy[key] = map[mcKind]bool{}
			}
			r.EdgeBy[key][step.Action.Kind] = true
			if !mcEdge(b.State, a.State) {
				r.violate(mcLawEdge, step, "item%d moved %s -> %s", i, b.State, a.State)
			}
		}
		act := step.Action
		if act.Item == i && (act.Kind == mcAdvance || act.Kind == mcClose) && !act.Steal &&
			b.Lease != mcNone && b.Lease != act.Actor && !refused && a != b {
			r.violate(mcLawLockout, step, "item%d leased to %s; %s by %s was accepted: %+v -> %+v", i, mcWho(b.Lease), mcKindName(act.Kind), mcWho(act.Actor), b, a)
		}
		if act.Item == i && act.Kind == mcClaim && b.Lease != mcNone && b.Lease != act.Actor && !refused && a != b {
			r.violate(mcLawClaimResidue, step, "item%d %s with lease left to %s; claim by %s accepted", i, b.State, mcWho(b.Lease), mcWho(act.Actor))
		}
		if act.Kind == mcSweepAttempts && (a.State != b.State || a.Owner != b.Owner || a.Lease != b.Lease) {
			r.violate(mcLawSweepFrame, step, "item%d work changed under the run-attempt sweep: %+v -> %+v", i, b, a)
		}
		if act.Kind == mcClose && act.Item == i && !refused && mcTerminal(a.State) && (strings.Contains(a.Attempts, "p") || strings.Contains(a.Attempts, "r")) {
			r.violate(mcLawCloseSettles, step, "item%d closed %s with open attempts %q", i, a.State, a.Attempts)
		}
	}
	if act := step.Action; act.Kind == mcSweepAttempts {
		for i := int8(0); i < pre.N; i++ {
			work := filepath.Join("work", "work", mcItemID(i)+".json")
			if !bytes.Equal(step.From.Snap.Files[work].Data, step.Snap.Files[work].Data) {
				r.violate(mcLawSweepFrame, step, "item%d envelope bytes changed under the run-attempt sweep", i)
			}
		}
	}
	before := map[string]mcAttemptRecord{}
	for _, ra := range step.From.Obs.Attempts {
		before[ra.ID] = ra
	}
	for _, ra := range step.To.Attempts {
		prev, ok := before[ra.ID]
		if ok && runattempt.IsTerminal(prev.Status) && prev != ra {
			r.violate(mcLawAttemptOnce, step, "attempt %s changed after terminal: %+v -> %+v", ra.ID, prev, ra)
		}
	}
}

func mcKindName(k mcKind) string {
	return [...]string{"claim", "advance", "close", "repair-lease", "sweep-stale", "sweep-attempts"}[k]
}

func mcProtectedPath(rel string) bool {
	rel = filepath.ToSlash(rel)
	return strings.HasPrefix(rel, "work/work/") || strings.HasPrefix(rel, "work/leases/") || strings.HasPrefix(rel, "run_attempts/") && strings.HasSuffix(rel, ".json")
}

func mcPathClass(rel string) string {
	rel = filepath.ToSlash(rel)
	dir, base := filepath.Split(rel)
	if i := strings.IndexByte(base, '_'); i > 0 {
		base = base[:i+1] + "*"
	}
	return dir + base
}

func mcCheckDeterminism(r *mcReport, first, second *mcStep) {
	if (first.Err == nil) != (second.Err == nil) || first.To.State != second.To.State {
		r.violate(mcLawDeterminism, first, "repeat gave %s (err=%v), first gave %s (err=%v)", second.To.State, second.Err, first.To.State, first.Err)
		return
	}
	if ok, key := mcNormalizedEqual(first.Snap, second.Snap); !ok {
		r.violate(mcLawDeterminism, first, "repeat wrote different bytes at %s", key)
	}
}

func (r *mcReport) summary() string {
	mode := "exhaustive"
	if r.Witnesses > 0 {
		mode = fmt.Sprintf("witness replay of %d model classes", r.Witnesses)
	}
	return fmt.Sprintf("%s, bound D=%d A=%d W=%d initials=%v: real states=%d transitions=%d refusals=%d revisit-probes=%d max-open-attempts=%d apply=%s elapsed=%s",
		mode, r.Config.Depth, len(mcActorNames), r.Config.Items, r.Config.Initials, r.States, r.Transitions, r.Refusals, r.Revisits, r.MaxOpen, r.ApplyTime.Round(time.Millisecond), r.Elapsed.Round(time.Millisecond))
}

var (
	mcLifecycleOnce   sync.Once
	mcLifecycleReport *mcReport
)

func mcLifecycleConfig() mcConfig {
	cfg := mcConfig{Depth: mcLawBound(6, 6), Items: 1, Initials: []string{"ready", "proposed"}, SampleStructural: 1}
	if mcLarge() {
		cfg.DeterminismEvery = 5
		cfg.RevisitChecks = 1
		cfg.SampleStructural = 1
	}
	return cfg
}

func mcLifecycle(t *testing.T) *mcReport {
	t.Helper()
	mcLifecycleOnce.Do(func() {
		cfg := mcLifecycleConfig()
		if mcLarge() {
			mcLifecycleReport = mcExplore(t, cfg)
			return
		}
		mcLifecycleReport = mcReplayWitnesses(t, cfg)
	})
	if mcLifecycleReport == nil {
		t.Fatal("lifecycle exploration did not finish")
	}
	t.Log(mcLifecycleReport.summary())
	return mcLifecycleReport
}

func mcRequire(t *testing.T, r *mcReport, laws ...string) {
	t.Helper()
	for _, law := range laws {
		if v, ok := r.Violations[law]; ok {
			t.Errorf("%s REFUTED at depth %d (%d violating steps)\n  shortest: %s\n  observed: %s\n  more: %s\n  %s", law, v.Depth, r.Counts[law], v.Path, v.Details, strings.Join(r.Examples[law], "\n        "), r.summary())
		}
	}
}

func TestLaw_WorkLifecycle_ModelPredictsEveryObservation(t *testing.T) {
	r := mcLifecycle(t)
	mcRequire(t, r, mcLawModel, mcLawFunctional)
}

func TestLaw_WorkLifecycle_TerminalStatesAbsorb(t *testing.T) {
	r := mcLifecycle(t)
	mcRequire(t, r, mcLawTerminal, mcLawTerminalFree)
	mcReportOnly(t, r, mcLawTerminalByte)
}

func mcReportOnly(t *testing.T, r *mcReport, laws ...string) {
	t.Helper()
	for _, law := range laws {
		if v, ok := r.Violations[law]; ok {
			t.Logf("%s refuted at depth %d (%d steps): %s; %s", law, v.Depth, r.Counts[law], v.Path, v.Details)
		}
	}
}

func TestLaw_WorkLifecycle_ClaimedOnlyThroughClaim(t *testing.T) {
	r := mcLifecycle(t)
	mcRequire(t, r, mcLawClaimOnly, mcLawSingleHolder)
}

func TestLaw_WorkLifecycle_RefusalPreservesWorkLeaseAndAttempts(t *testing.T) {
	r := mcLifecycle(t)
	mcRequire(t, r, mcLawRefusalFrame)
	if v, ok := r.Violations[mcLawRefusalBytes]; ok {
		classes := make([]string, 0, len(r.RefusalWrites))
		for c, n := range r.RefusalWrites {
			classes = append(classes, fmt.Sprintf("%s x%d", c, n))
		}
		sort.Strings(classes)
		t.Logf("strict byte form does not hold by design (refusals are recorded): first at depth %d: %s; refusal writes: %s", v.Depth, v.Path, strings.Join(classes, ", "))
	}
}

func TestLaw_WorkLifecycle_EveryEdgeIsModelAndReachable(t *testing.T) {
	r := mcLifecycle(t)
	mcRequire(t, r, mcLawEdge)
	for from, tos := range mcModelEdges {
		for _, to := range tos {
			if r.Edges[[2]string{from, to}] == 0 {
				t.Errorf("model edge %s -> %s never performed by the real code within %s", from, to, r.summary())
			}
		}
	}
}

func TestLaw_WorkLifecycle_NonHolderCannotAdvanceOrClose(t *testing.T) {
	r := mcLifecycle(t)
	mcRequire(t, r, mcLawLockout)
	mcReportOnly(t, r, mcLawClaimResidue, mcLawRunningOwner)
}

func TestLaw_WorkLifecycle_RunAttemptTerminalOnce(t *testing.T) {
	r := mcLifecycle(t)
	mcRequire(t, r, mcLawAttemptOnce, mcLawSweepFrame, mcLawCloseSettles)
}

func TestLaw_WorkLifecycle_EventLogIsModelPath(t *testing.T) {
	r := mcLifecycle(t)
	mcRequire(t, r, mcLawHistory)
}

func TestLaw_WorkLifecycle_StepIsDeterministic(t *testing.T) {
	disk := mcNewDisk(t)
	rng := rand.New(rand.NewPCG(20261129, uint64(mcLawBound(1, 4))))
	walks, length := mcLawBound(3, 40), mcLawBound(5, 8)
	alphabet := mcAlphabet(1)
	r := &mcReport{Config: mcConfig{Items: 1}, Violations: map[string]mcViolation{}}
	for w := 0; w < walks; w++ {
		node := mcRoot(t, disk, 1, "ready")
		for d := 0; d < length; d++ {
			var a mcAction
			for {
				a = alphabet[rng.IntN(len(alphabet))]
				if _, refused := mcNext(node.State, a); !refused || rng.IntN(4) == 0 {
					break
				}
			}
			first := r.run(t, disk, &node, a)
			second := r.run(t, disk, &node, a)
			mcCheckDeterminism(r, &first, &second)
			node = *mcChild(&node, &first)
		}
	}
	t.Logf("determinism: %d walks of %d steps, %d real steps, seed 20261129", walks, length, r.Transitions)
	mcRequire(t, r, mcLawDeterminism)
}

type mcPairKey struct {
	First, Second string
}

func mcVerb(a mcAction) string {
	v := mcKindName(a.Kind)
	if a.Steal {
		v += " --steal"
	}
	return v
}

func mcCommutes(st mcState, a, b mcAction) bool {
	ab, _ := mcNext(st, a)
	ab, _ = mcNext(ab, b)
	ba, _ := mcNext(st, b)
	ba, _ = mcNext(ba, a)
	return ab == ba
}

func mcSameItemConflicts(depth int) map[mcPairKey]int {
	reach := mcModelExplore(depth, 1, []string{"ready", "proposed"})
	alphabet := mcAlphabet(1)
	conflicts := map[mcPairKey]int{}
	for st := range reach.States {
		for _, a := range alphabet {
			for _, b := range alphabet {
				if a.Kind == mcSweepWork || a.Kind == mcSweepAttempts || b.Kind == mcSweepWork || b.Kind == mcSweepAttempts || a.Actor == b.Actor {
					continue
				}
				if !mcCommutes(st, a, b) {
					x, y := mcVerb(a), mcVerb(b)
					if y < x {
						x, y = y, x
					}
					conflicts[mcPairKey{x, y}]++
				}
			}
		}
	}
	return conflicts
}

func TestLaw_WorkLifecycle_DifferentItemsCommute(t *testing.T) {
	samples, pairs := mcLawBound(3, 40), mcLawBound(3, 12)
	reach := mcModelExplore(3, 2, []string{"ready"})
	states := make([]mcState, 0, len(reach.States))
	for st := range reach.States {
		states = append(states, st)
	}
	sort.Slice(states, func(i, j int) bool { return states[i].String() < states[j].String() })
	rng := rand.New(rand.NewPCG(20261129, 8))
	cfg := mcConfig{Items: 2, Depth: 3, Initials: []string{"ready"}}
	report := mcNewReport(cfg)
	rp := &mcReplayer{T: t, Disk: mcNewDisk(t), Report: report, Nodes: map[string]*mcNode{}}
	var item0, item1 []mcAction
	for _, a := range mcAlphabet(2) {
		switch {
		case a.Kind == mcSweepWork || a.Kind == mcSweepAttempts:
		case a.Item == 0:
			item0 = append(item0, a)
		default:
			item1 = append(item1, a)
		}
	}
	checked := 0
	for k := 0; k < samples; k++ {
		st := states[rng.IntN(len(states))]
		w := reach.States[st]
		base := rp.node(w.Initial, w.Path)
		for p := 0; p < pairs; p++ {
			a := item0[rng.IntN(len(item0))]
			b := item1[rng.IntN(len(item1))]
			if a.Actor == b.Actor {
				b.Actor = 1 - a.Actor
			}
			ab := rp.node(w.Initial, append(append(append(mcPath{}, w.Path...), a), b))
			ba := rp.node(w.Initial, append(append(append(mcPath{}, w.Path...), b), a))
			checked++
			if ab.State != ba.State {
				t.Errorf("I8 REFUTED: from %s, %s then %s gives %s but the other order gives %s\n  witness: %s", base.State, a, b, ab.State, ba.State, w.Path.String(w.Initial))
			}
			if !mcCommutes(st, a, b) {
				t.Errorf("model says %s and %s on different items do not commute from %s", a, b, st)
			}
		}
	}
	mcRequire(t, report, mcLawModel, mcLawTerminal, mcLawLockout, mcLawEdge, mcLawClaimOnly)
	conflicts := mcSameItemConflicts(mcLawBound(4, 6))
	keys := make([]string, 0, len(conflicts))
	for k, n := range conflicts {
		keys = append(keys, fmt.Sprintf("%s x %s (%d)", k.First, k.Second, n))
	}
	sort.Strings(keys)
	t.Logf("cross-item pairs checked on the real code: %d over %d sampled two-item states (seed 20261129); %s", checked, samples, report.summary())
	t.Logf("same-item verb pairs (different actors) that do not commute in the model: %s", strings.Join(keys, "; "))
}

func mcWedged(st mcState) bool {
	it := st.Items[0]
	if mcTerminal(it.State) {
		return false
	}
	for _, a := range mcAlphabet(1) {
		if a.Kind != mcAdvance && a.Kind != mcClose {
			continue
		}
		if next, refused := mcNext(st, a); !refused && next.Items[0].State != it.State {
			return false
		}
	}
	return true
}

func mcShortestWedge(depth int) (mcWitness, mcState, bool) {
	reach := mcModelExplore(depth, 1, []string{"ready", "proposed"})
	var best mcWitness
	var bestState mcState
	found := false
	for st, w := range reach.States {
		if !mcWedged(st) {
			continue
		}
		if !found || len(w.Path) < len(best.Path) || (len(w.Path) == len(best.Path) && w.Path.String(w.Initial) < best.Path.String(best.Initial)) {
			best, bestState, found = w, st, true
		}
	}
	return best, bestState, found
}
