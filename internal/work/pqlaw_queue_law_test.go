package work

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"runtime"
	"sort"
	"strings"
	"testing"
	"time"
	"unsafe"

	"compound/internal/landlease"
)

type pqlawAgent struct {
	name  string
	repo  string
	class landlease.ProofCapacityClass
}

var pqlawAgents = []pqlawAgent{
	{"a1", "a", landlease.ProofCapacitySystemFull},
	{"b1", "b", landlease.ProofCapacitySystemFull},
	{"c1", "c", landlease.ProofCapacitySystemFull},
	{"a2", "a", landlease.ProofCapacitySystemFull},
	{"d1", "d", landlease.ProofCapacityNativeConsumer},
	{"b2", "b", landlease.ProofCapacityNativeConsumer},
	{"e1", "e", landlease.ProofCapacitySystemFull},
}

var pqlawCapacity = map[landlease.ProofCapacityClass]int{landlease.ProofCapacitySystemFull: 2, landlease.ProofCapacityNativeConsumer: 1}

type pqlawRecord struct {
	agent int
	id    string
	dead  bool
}

type pqlawHold struct {
	agent  int
	repo   string
	holder string
	alive  bool
	reason string
	prior  string
}

type pqlawReal struct {
	admission *landlease.ProofAdmission
	resource  *landlease.Resource
	barrier   *landlease.ExecutionBarrier
	holder    string
}

type pqlawWorld struct {
	c         *lawCase
	s         *Store
	queueDir  string
	records   []pqlawRecord
	slots     map[landlease.ProofCapacityClass][]*pqlawHold
	tickets   map[int]*pqlawReal
	holds     map[int]*pqlawReal
	cancelled []*landlease.ProofAdmission
	released  []*pqlawReal
	deadline  time.Time
	serial    int
	trace     []string
	kinds     map[string]int
}

func pqlawNewWorld(c *lawCase) *pqlawWorld {
	s := coordinatedStoreFixture(c.t)
	layout, err := landlease.LayoutStatus(s.home)
	if err != nil {
		c.t.Fatal(err)
	}
	generation, err := landlease.ProofCoordinationGeneration(s.home)
	if err != nil {
		c.t.Fatal(err)
	}
	w := &pqlawWorld{
		c: c, s: s,
		queueDir: filepath.Join(layout.BackingRoot, "landlease", "proof", generation, "admission"),
		slots:    map[landlease.ProofCapacityClass][]*pqlawHold{},
		tickets:  map[int]*pqlawReal{},
		holds:    map[int]*pqlawReal{},
		kinds:    map[string]int{},
		deadline: time.Now().Add(time.Hour).UTC(),
	}
	for class, n := range pqlawCapacity {
		w.slots[class] = make([]*pqlawHold, n)
	}
	c.t.Cleanup(w.close)
	return w
}

func (w *pqlawWorld) close() {
	for _, real := range w.holds {
		_ = real.barrier.Close()
	}
	for _, real := range w.tickets {
		_ = real.admission.Cancel()
	}
}

func (w *pqlawWorld) fatalf(format string, args ...any) {
	w.c.t.Helper()
	w.c.fatalf("after steps %s: "+format, append([]any{strings.Join(w.trace, "; ")}, args...)...)
}

func pqlawField(v reflect.Value, name string) reflect.Value {
	field := v.Elem().FieldByName(name)
	return reflect.NewAt(field.Type(), unsafe.Pointer(field.UnsafeAddr())).Elem()
}

func pqlawTicketID(admission *landlease.ProofAdmission) string {
	ticket := pqlawField(reflect.ValueOf(admission), "ticket").Interface().(*landlease.ProofTicket)
	return ticket.ID()
}

func pqlawKillTicketDescriptor(admission *landlease.ProofAdmission) error {
	ticket := pqlawField(reflect.ValueOf(admission), "ticket")
	file := pqlawField(ticket, "file").Interface().(*os.File)
	return file.Close()
}

func (w *pqlawWorld) identity(agent int) landlease.ProofCoordinationIdentity {
	a := pqlawAgents[agent]
	identity, err := landlease.ProofCoordinationFor(w.s.home, a.class, strings.Repeat(a.repo, 64))
	if err != nil || identity == nil {
		w.fatalf("identity %s: %v", a.name, err)
	}
	return *identity
}

func (w *pqlawWorld) occupied(repo string) bool {
	for _, slots := range w.slots {
		for _, hold := range slots {
			if hold != nil && hold.repo == repo {
				return true
			}
		}
	}
	return false
}

func (w *pqlawWorld) prune() {
	kept := w.records[:0]
	for _, record := range w.records {
		if !record.dead {
			kept = append(kept, record)
		}
	}
	w.records = kept
}

func (w *pqlawWorld) position(agent int) int {
	for i, record := range w.records {
		if record.agent == agent && !record.dead {
			return i
		}
	}
	return -1
}

type pqlawPrediction struct {
	kind   string
	slot   int
	steals *pqlawHold
}

func (w *pqlawWorld) predict(agent int, steal bool, prefer string) pqlawPrediction {
	me := pqlawAgents[agent]
	at := w.position(agent)
	for _, earlier := range w.records[:at] {
		them := pqlawAgents[earlier.agent]
		if them.repo == me.repo || (them.class == me.class && !w.occupied(them.repo)) {
			return pqlawPrediction{kind: "queue"}
		}
	}
	for class, slots := range w.slots {
		if class == me.class {
			continue
		}
		for _, hold := range slots {
			if hold != nil && hold.repo == me.repo {
				return pqlawPrediction{kind: "capacity"}
			}
		}
	}
	own := w.slots[me.class]
	chosen := -1
	for slot, hold := range own {
		if hold != nil && hold.repo == me.repo {
			if !steal {
				return pqlawPrediction{kind: "capacity"}
			}
			chosen = slot
		}
	}
	if chosen < 0 && steal && prefer != "" {
		for slot, hold := range own {
			if hold != nil && hold.holder == prefer {
				chosen = slot
				break
			}
		}
	}
	if chosen < 0 {
		for slot, hold := range own {
			if hold == nil {
				chosen = slot
				break
			}
		}
	}
	if chosen < 0 {
		if !steal {
			return pqlawPrediction{kind: "capacity"}
		}
		chosen = 0
	}
	target := own[chosen]
	if target == nil {
		return pqlawPrediction{kind: "admit", slot: chosen}
	}
	if target.alive {
		return pqlawPrediction{kind: "pending"}
	}
	return pqlawPrediction{kind: "admit", slot: chosen, steals: target}
}

func pqlawErrorKind(err error) string {
	var queue *landlease.ProofQueueBusyError
	var capacity *landlease.ProofAdmissionBusyError
	var pending *landlease.ExecutionPendingError
	switch {
	case err == nil:
		return "admit"
	case errors.As(err, &queue):
		return "queue"
	case errors.As(err, &capacity):
		return "capacity"
	case errors.As(err, &pending):
		return "pending"
	}
	return "error: " + err.Error()
}

func (w *pqlawWorld) enqueue(agent int) {
	w.prune()
	admission, err := landlease.BeginProofAdmission(w.s.home, w.identity(agent), w.deadline)
	if err != nil {
		w.fatalf("enqueue %s: %v", pqlawAgents[agent].name, err)
	}
	w.tickets[agent] = &pqlawReal{admission: admission}
	w.records = append(w.records, pqlawRecord{agent: agent, id: pqlawTicketID(admission)})
}

func (w *pqlawWorld) turn(agent int, steal bool, prefer string, dieBeforeCancel bool) {
	w.prune()
	want := w.predict(agent, steal, prefer)
	real := w.tickets[agent]
	w.serial++
	holder := fmt.Sprintf("pqlaw-%s-%d", pqlawAgents[agent].name, w.serial)
	var preferFn func(string) bool
	if prefer != "" {
		preferFn = func(h string) bool { return h == prefer }
	}
	var gotSlot int
	var gotPrior, gotReason string
	err := real.admission.WithTurnFor(context.Background(), steal, preferFn, func(r *landlease.Resource) error {
		status, err := r.AdmissionStatus(time.Now())
		if err != nil {
			return err
		}
		var barrier *landlease.ExecutionBarrier
		if status.Holder == "" || !steal {
			_, barrier, err = r.AcquireWithExecutionBarrierPrepared(holder, time.Hour, time.Now(), func(landlease.AcquireOutcome) error { return nil })
		} else {
			gotPrior, gotReason = status.Holder, "pqlaw takeover of "+status.Holder
			_, barrier, err = r.StealExpectedWithExecutionBarrierPrepared(holder, status.Holder, gotReason, time.Now(), func(landlease.Lease) error { return nil })
		}
		if err != nil {
			return err
		}
		gotSlot = r.ProofIdentity().Slot
		real.resource, real.barrier, real.holder = r, barrier, holder
		return nil
	})
	got := pqlawErrorKind(err)
	if want.steals != nil {
		w.kinds["steal-"+got]++
	} else {
		w.kinds[got]++
	}
	if got != want.kind {
		w.fatalf("turn by %s (steal=%v prefer=%q): real %s, model %s", pqlawAgents[agent].name, steal, prefer, got, want.kind)
	}
	if got != "admit" {
		return
	}
	if gotSlot != want.slot {
		w.fatalf("turn by %s admitted into slot %d, model slot %d", pqlawAgents[agent].name, gotSlot, want.slot)
	}
	if (want.steals == nil) != (gotPrior == "") || (want.steals != nil && want.steals.holder != gotPrior) {
		w.fatalf("turn by %s took over %q, model takes over %+v", pqlawAgents[agent].name, gotPrior, want.steals)
	}
	class := pqlawAgents[agent].class
	w.slots[class][want.slot] = &pqlawHold{agent: agent, repo: pqlawAgents[agent].repo, holder: holder, alive: !dieBeforeCancel, prior: gotPrior, reason: gotReason}
	delete(w.tickets, agent)
	if dieBeforeCancel {
		_ = real.barrier.Close()
		if err := pqlawKillTicketDescriptor(real.admission); err != nil {
			w.fatalf("kill %s: %v", pqlawAgents[agent].name, err)
		}
		w.records[w.position(agent)].dead = true
		return
	}
	if err := real.admission.Cancel(); err != nil {
		w.fatalf("cancel after admission %s: %v", pqlawAgents[agent].name, err)
	}
	w.records = append(w.records[:w.position(agent)], w.records[w.position(agent)+1:]...)
	w.holds[agent] = real
}

func (w *pqlawWorld) cancel(agent int) {
	real := w.tickets[agent]
	if err := real.admission.Cancel(); err != nil {
		w.fatalf("cancel %s: %v", pqlawAgents[agent].name, err)
	}
	at := w.position(agent)
	w.records = append(w.records[:at], w.records[at+1:]...)
	delete(w.tickets, agent)
	w.cancelled = append(w.cancelled, real.admission)
}

func (w *pqlawWorld) dieWaiting(agent int) {
	if err := pqlawKillTicketDescriptor(w.tickets[agent].admission); err != nil {
		w.fatalf("kill %s: %v", pqlawAgents[agent].name, err)
	}
	w.records[w.position(agent)].dead = true
	delete(w.tickets, agent)
}

func (w *pqlawWorld) holdOf(agent int) (landlease.ProofCapacityClass, int) {
	for class, slots := range w.slots {
		for slot, hold := range slots {
			if hold != nil && hold.alive && hold.agent == agent {
				return class, slot
			}
		}
	}
	w.fatalf("model has no live hold for %s", pqlawAgents[agent].name)
	return "", 0
}

func pqlawSetQueueNow(admission *landlease.ProofAdmission, at time.Time) {
	ticket := pqlawField(reflect.ValueOf(admission), "ticket")
	queue := pqlawField(ticket, "queue")
	pqlawField(queue, "now").Set(reflect.ValueOf(func() time.Time { return at }))
}

func (w *pqlawWorld) release(agent int) {
	real := w.holds[agent]
	class, slot := w.holdOf(agent)
	if err := real.barrier.Close(); err != nil {
		w.fatalf("close barrier %s: %v", pqlawAgents[agent].name, err)
	}
	if _, err := real.resource.Release(real.holder+"-other", time.Now()); err == nil {
		w.fatalf("non-holder released %s", real.holder)
	}
	if _, err := real.resource.Release(real.holder, time.Now()); err != nil {
		w.fatalf("release %s: %v", pqlawAgents[agent].name, err)
	}
	w.slots[class][slot] = nil
	delete(w.holds, agent)
	w.released = append(w.released, real)
}

func (w *pqlawWorld) dieHolding(agent int) {
	real := w.holds[agent]
	class, slot := w.holdOf(agent)
	if err := real.barrier.Close(); err != nil {
		w.fatalf("close barrier %s: %v", pqlawAgents[agent].name, err)
	}
	w.slots[class][slot].alive = false
	delete(w.holds, agent)
}

func (w *pqlawWorld) crashOrphanTicket() {
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		w.fatalf("random: %v", err)
	}
	dir := filepath.Join(w.queueDir, "ticket-liveness")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		w.fatalf("mkdir: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "pqt_"+hex.EncodeToString(raw[:])+".lock"), nil, 0o600); err != nil {
		w.fatalf("orphan: %v", err)
	}
}

func (w *pqlawWorld) crashTornQueueTemp() {
	dir := filepath.Join(w.queueDir, "state")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		w.fatalf("mkdir: %v", err)
	}
	file, err := os.CreateTemp(dir, ".proof-queue-")
	if err != nil {
		w.fatalf("temp: %v", err)
	}
	_, _ = file.WriteString(`{"schema_version":"compound.proof_qu`)
	_ = file.Close()
}

func (w *pqlawWorld) queueIDs() []string {
	body, err := os.ReadFile(filepath.Join(w.queueDir, "state", "proof-queue.json"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		w.fatalf("read queue: %v", err)
	}
	var state struct {
		Records []struct {
			ID string `json:"id"`
		} `json:"records"`
	}
	if err := json.Unmarshal(body, &state); err != nil {
		w.fatalf("decode queue: %v", err)
	}
	var ids []string
	for _, record := range state.Records {
		ids = append(ids, record.ID)
	}
	return ids
}

func (w *pqlawWorld) livenessIDs() []string {
	entries, err := os.ReadDir(filepath.Join(w.queueDir, "ticket-liveness"))
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	if err != nil {
		w.fatalf("read liveness: %v", err)
	}
	var ids []string
	for _, entry := range entries {
		ids = append(ids, strings.TrimSuffix(entry.Name(), ".lock"))
	}
	sort.Strings(ids)
	return ids
}

func (w *pqlawWorld) checkQueue(reclaimed bool) {
	var want []string
	for _, record := range w.records {
		want = append(want, record.id)
	}
	if got := w.queueIDs(); !reflect.DeepEqual(got, want) {
		w.fatalf("queue records %v, model %v", got, want)
	}
	if !reclaimed {
		return
	}
	sorted := append([]string(nil), want...)
	sort.Strings(sorted)
	if got := w.livenessIDs(); !reflect.DeepEqual(got, sorted) {
		w.fatalf("liveness files %v after a pruning step, want exactly the queued tickets %v", got, sorted)
	}
}

func (w *pqlawWorld) checkSlots() {
	rows, err := landlease.ProofResourceStatuses(w.s.home, time.Now())
	if err != nil {
		w.fatalf("statuses: %v", err)
	}
	seen := map[string]bool{}
	repos := map[string]string{}
	perClass := map[landlease.ProofCapacityClass]int{}
	for _, row := range rows {
		if row.Status.Holder == "" {
			continue
		}
		perClass[row.Class]++
		if row.Slot >= pqlawCapacity[row.Class] {
			w.fatalf("holder %s sits in slot %d beyond class %s capacity", row.Status.Holder, row.Slot, row.Class)
		}
		if row.Status.ProofCoordination == nil {
			w.fatalf("holder %s has no coordination identity", row.Status.Holder)
		}
		fingerprint := row.Status.ProofCoordination.RepositoryFingerprint
		if other, ok := repos[fingerprint]; ok {
			w.fatalf("one repository holds two slots: %s and %s", other, row.Status.Holder)
		}
		repos[fingerprint] = row.Status.Holder
		hold := w.slots[row.Class][row.Slot]
		if hold == nil || hold.holder != row.Status.Holder || !row.Status.Held {
			w.fatalf("slot %s/%d holds %q held=%v, model %+v", row.Class, row.Slot, row.Status.Holder, row.Status.Held, hold)
		}
		if fingerprint != strings.Repeat(hold.repo, 64) {
			w.fatalf("slot %s/%d holder %s is bound to the wrong repository", row.Class, row.Slot, hold.holder)
		}
		if row.Status.PriorHolder != hold.prior || row.Status.StealReason != hold.reason {
			w.fatalf("slot %s/%d prior=%q reason=%q, model prior=%q reason=%q", row.Class, row.Slot, row.Status.PriorHolder, row.Status.StealReason, hold.prior, hold.reason)
		}
		seen[row.Status.Holder] = true
	}
	for class, slots := range w.slots {
		if perClass[class] > pqlawCapacity[class] {
			w.fatalf("class %s has %d holders over capacity %d", class, perClass[class], pqlawCapacity[class])
		}
		for slot, hold := range slots {
			if hold != nil && !seen[hold.holder] {
				w.fatalf("admitted holder %s in %s/%d was lost", hold.holder, class, slot)
			}
		}
	}
}

type pqlawOps struct {
	steal   bool
	deaths  bool
	crashes bool
	repeats bool
}

func (w *pqlawWorld) orphanHolder(class landlease.ProofCapacityClass) string {
	var names []string
	for _, hold := range w.slots[class] {
		if hold != nil {
			names = append(names, hold.holder)
		}
	}
	if len(names) == 0 {
		return ""
	}
	return names[w.c.rng.IntN(len(names))]
}

func (w *pqlawWorld) step(ops pqlawOps) {
	type move struct {
		name   string
		run    func()
		prunes bool
	}
	var moves []move
	for agent := range pqlawAgents {
		agent := agent
		name := pqlawAgents[agent].name
		_, waiting := w.tickets[agent]
		_, holding := w.holds[agent]
		if !waiting && !holding {
			moves = append(moves, move{"enqueue " + name, func() { w.enqueue(agent) }, true})
		}
		if waiting {
			moves = append(moves, move{"turn " + name, func() { w.turn(agent, false, "", false) }, true})
			moves = append(moves, move{"turn " + name, func() { w.turn(agent, false, "", false) }, true})
			moves = append(moves, move{"cancel " + name, func() { w.cancel(agent) }, false})
			if ops.deaths {
				moves = append(moves, move{"die waiting " + name, func() { w.dieWaiting(agent) }, false})
				moves = append(moves, move{"turn then die before cancel " + name, func() { w.turn(agent, false, "", true) }, true})
			}
			if ops.steal {
				prefer := w.orphanHolder(pqlawAgents[agent].class)
				moves = append(moves, move{fmt.Sprintf("steal %s prefer %q", name, prefer), func() { w.turn(agent, true, prefer, false) }, true})
			}
		}
		if holding {
			moves = append(moves, move{"release " + name, func() { w.release(agent) }, false})
			if ops.deaths {
				moves = append(moves, move{"die holding " + name, func() { w.dieHolding(agent) }, false})
			}
		}
	}
	if ops.crashes {
		moves = append(moves, move{"crash leaves orphan liveness", w.crashOrphanTicket, false})
		moves = append(moves, move{"crash leaves torn queue temp", w.crashTornQueueTemp, false})
	}
	if ops.repeats && len(w.cancelled) > 0 {
		moves = append(moves, move{"repeat a cancel", w.repeatCancel, false})
	}
	if ops.repeats && len(w.released) > 0 {
		moves = append(moves, move{"repeat a release", w.repeatRelease, false})
	}
	chosen := moves[w.c.rng.IntN(len(moves))]
	w.trace = append(w.trace, chosen.name)
	chosen.run()
	w.checkQueue(chosen.prunes)
	w.checkSlots()
}

func (w *pqlawWorld) admissionTree() map[string][]byte {
	return lawTreeBytes(w.c.t, filepath.Dir(filepath.Dir(w.queueDir)))
}

func (w *pqlawWorld) repeatCancel() {
	admission := w.cancelled[w.c.rng.IntN(len(w.cancelled))]
	before := w.admissionTree()
	if err := admission.Cancel(); err != nil {
		w.fatalf("second cancel is not a no-op: %v", err)
	}
	if err := admission.WithTurn(context.Background(), false, func(*landlease.Resource) error {
		w.fatalf("a cancelled ticket was admitted")
		return nil
	}); err == nil {
		w.fatalf("a cancelled ticket took a turn")
	}
	if diff := lawNonAppendChanges(before, w.admissionTree(), "\x00"); len(diff) != 0 {
		w.fatalf("repeating a cancel changed %v", diff)
	}
}

func (w *pqlawWorld) repeatRelease() {
	real := w.released[w.c.rng.IntN(len(w.released))]
	before := w.admissionTree()
	_, _ = real.resource.Release(real.holder, time.Now())
	if diff := lawNonAppendChanges(before, w.admissionTree(), "\x00"); len(diff) != 0 {
		w.fatalf("repeating release of %s changed %v", real.holder, diff)
	}
}

func pqlawSized(linux, darwin int) int {
	if runtime.GOOS == "darwin" {
		return darwin
	}
	return linux
}

func pqlawWalk(t *testing.T, ops pqlawOps, steps int, reach ...string) {
	c := lawStart(t)
	kinds := map[string]int{}
	for i := 0; i < c.iterations(pqlawSized(3, 1)); i++ {
		w := pqlawNewWorld(c)
		for j := 0; j < steps; j++ {
			w.step(ops)
		}
		w.close()
		for kind, n := range w.kinds {
			kinds[kind] += n
		}
	}
	for _, kind := range append([]string{"admit", "queue", "capacity"}, reach...) {
		if kinds[kind] == 0 {
			c.fatalf("walks never reached a %q turn; outcomes %v", kind, kinds)
		}
	}
}

func TestLaw_ProofQueue_AdmitsInArrivalOrderAndNeverWedges(t *testing.T) {
	pqlawWalk(t, pqlawOps{}, 40)
}

func TestLaw_ProofQueue_NoTwoHoldersShareASlotOrARepository(t *testing.T) {
	pqlawWalk(t, pqlawOps{steal: true, deaths: true}, 60, "steal-admit", "pending")
}

func pqlawExactDeadline(t *testing.T) {
	c := lawStart(t)
	w := pqlawNewWorld(c)
	at := time.Now().Add(time.Hour).UTC()
	w.deadline = at
	w.enqueue(pqlawA1)
	pqlawSetQueueNow(w.tickets[pqlawA1].admission, at.Add(-time.Nanosecond))
	w.turn(pqlawA1, false, "", false)
	w.release(pqlawA1)
	w.deadline = at
	w.enqueue(pqlawB1)
	w.trace = append(w.trace, "exact deadline")
	pqlawSetQueueNow(w.tickets[pqlawB1].admission, at)
	err := w.tickets[pqlawB1].admission.WithTurn(context.Background(), false, func(*landlease.Resource) error {
		w.fatalf("callback ran at the exact deadline")
		return nil
	})
	if !errors.Is(err, context.DeadlineExceeded) {
		w.fatalf("exact deadline returned %v, want deadline exceeded", err)
	}
	w.close()
}

func TestLaw_ProofQueue_CancelledReleasedOrDeadNeverComeBack(t *testing.T) {
	pqlawExactDeadline(t)
	pqlawWalk(t, pqlawOps{deaths: true, repeats: true}, 40)
}

func TestLaw_ProofQueue_EveryCrashCutRecoversToALegalQueue(t *testing.T) {
	pqlawWalk(t, pqlawOps{deaths: true, crashes: true, steal: true}, 40, "steal-admit")
}

const (
	pqlawA1 = iota
	pqlawB1
	pqlawC1
	pqlawA2
	pqlawD1
	pqlawB2
	pqlawE1
)

type pqlawWaitEnd struct {
	name    string
	err     error
	entered bool
}

func pqlawWaitEnds() []pqlawWaitEnd {
	return []pqlawWaitEnd{
		{"success", nil, true},
		{"plain error after entry", errors.New("pqlaw callback failed"), true},
		{"queue busy type after entry", &landlease.ProofQueueBusyError{EarlierTicket: "pqt_x"}, true},
		{"non-contention busy after entry", &landlease.ProofAdmissionBusyError{Holder: "h", Reason: "integrity"}, true},
		{"pending after entry", &landlease.ExecutionPendingError{Holder: "h"}, true},
		{"same repository runs in the other class", nil, false},
	}
}

func pqlawClassLockBusy(c *lawCase) error {
	busy := landlease.NewProofClassLockBusyError()
	switch c.rng.IntN(3) {
	case 0:
		return busy
	case 1:
		return fmt.Errorf("pqlaw wrapped: %w", busy)
	}
	return errors.Join(errors.New("pqlaw joined"), busy)
}

var pqlawWaitTries = map[string]bool{"queue": true, "capacity": true, "class lock": true, "other": true, "end": true}

func pqlawWaitPlan(c *lawCase, end pqlawWaitEnd) []string {
	var plan []string
	for range c.rng.IntN(3) {
		plan = append(plan, "queue")
	}
	if !end.entered {
		return append(plan, "occupy other class", "other")
	}
	plan = append(plan, "drop earlier")
	for range c.rng.IntN(3) {
		plan = append(plan, "capacity")
	}
	plan = append(plan, "free a slot")
	for range c.rng.IntN(3) {
		plan = append(plan, "class lock")
	}
	return append(plan, "end")
}

func TestLaw_ProofWait_KeepsItsPlaceOnLiveContentionAndStopsOnEverythingElse(t *testing.T) {
	c := lawStart(t)
	var cases []func() (bool, pqlawWaitEnd)
	waits := []bool{true, false}
	for range c.iterations(1) {
		for _, end := range pqlawWaitEnds() {
			for _, wait := range waits {
				cases = append(cases, func() (bool, pqlawWaitEnd) { return wait, end })
			}
		}
	}
	for _, next := range cases {
		wait, end := next()
		w := pqlawNewWorld(c)
		plan := pqlawWaitPlan(c, end)
		w.trace = append(w.trace, fmt.Sprintf("wait=%v plan=%v end=%s", wait, plan, end.name))
		for _, holder := range []int{pqlawA1, pqlawC1} {
			w.enqueue(holder)
			w.turn(holder, false, "", false)
		}
		earlier := pqlawE1
		if !end.entered {
			earlier = pqlawB2
		}
		w.enqueue(earlier)
		w.enqueue(pqlawB1)
		mine := w.tickets[pqlawB1].admission
		myID := pqlawTicketID(mine)
		final := ""
		for _, step := range plan {
			if pqlawWaitTries[step] {
				final = step
				if !wait {
					break
				}
			}
		}
		next := 0
		var tried []string
		check := func(context.Context) error {
			for next < len(plan) {
				step := plan[next]
				next++
				switch step {
				case "drop earlier":
					w.cancel(pqlawE1)
					continue
				case "free a slot":
					w.release(pqlawA1)
					continue
				case "occupy other class":
					w.turn(pqlawB2, false, "", false)
					continue
				}
				if ids := w.queueIDs(); len(ids) == 0 || ids[len(ids)-1] != myID {
					w.fatalf("waiter lost its queue place before try %q: queue %v", step, ids)
				}
				tried = append(tried, step)
				return nil
			}
			w.fatalf("wait loop tried again after its plan ended: tried %v", tried)
			return nil
		}
		ticks := make(chan time.Time, len(plan)+1)
		for range cap(ticks) {
			ticks <- time.Time{}
		}
		err := waitPresubmitAdmission(context.Background(), mine, wait, ticks, check, func(*landlease.Resource) error {
			switch tried[len(tried)-1] {
			case "class lock":
				return pqlawClassLockBusy(c)
			case "end":
				return end.err
			}
			w.fatalf("callback entered on try %q, which must refuse before entry", tried[len(tried)-1])
			return nil
		})
		if len(tried) == 0 || tried[len(tried)-1] != final {
			w.fatalf("loop stopped after tries %v, want it to stop at %q", tried, final)
		}
		var busy *landlease.ProofAdmissionBusyError
		switch final {
		case "queue":
			if pqlawErrorKind(err) != "queue" {
				w.fatalf("no-wait refusal %v, want queue busy", err)
			}
		case "capacity":
			if !errors.As(err, &busy) || !busy.CanWait() {
				w.fatalf("no-wait refusal %v, want capacity contention", err)
			}
		case "other":
			if !errors.As(err, &busy) || busy.CanWait() {
				w.fatalf("refusal %v, want the final same-repository refusal", err)
			}
		case "class lock":
			if !errors.As(err, &busy) || !busy.ClassLockBusy() {
				w.fatalf("no-wait refusal %v, want the class lock refusal", err)
			}
		case "end":
			if (end.err == nil) != (err == nil) || (end.err != nil && !errors.Is(err, end.err)) {
				w.fatalf("loop returned %v, want %v", err, end.err)
			}
		}
		if ids := w.queueIDs(); len(ids) == 0 || ids[len(ids)-1] != myID {
			w.fatalf("waiter ticket gone before its owner cancelled: queue %v", ids)
		}
		if err := withPresubmitAdmission(mine, func() error { return nil }); err != nil {
			w.fatalf("owner cancel: %v", err)
		}
		delete(w.tickets, pqlawB1)
		w.records = w.records[:len(w.records)-1]
		w.checkQueue(false)
		w.close()
	}
}
