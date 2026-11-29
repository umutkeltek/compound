package landlease

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"hash/fnv"
	"io/fs"
	"math/rand/v2"
	"os"
	"path/filepath"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"
)

type llawCase struct {
	t    *testing.T
	seed uint64
	rng  *rand.Rand
}

func llawStart(t *testing.T) *llawCase {
	t.Helper()
	h := fnv.New64a()
	_, _ = h.Write([]byte(t.Name()))
	seed := h.Sum64()
	if text := os.Getenv("COMPOUND_LAW_SEED"); text != "" {
		parsed, err := strconv.ParseUint(text, 10, 64)
		if err != nil {
			t.Fatalf("COMPOUND_LAW_SEED=%q is not an unsigned integer: %v", text, err)
		}
		seed = parsed
	}
	return &llawCase{t: t, seed: seed, rng: rand.New(rand.NewPCG(seed, seed^0x9e3779b97f4a7c15))}
}

func (c *llawCase) iterations(defaultN int) int {
	if text := os.Getenv("COMPOUND_LAW_N"); text != "" {
		if n, err := strconv.Atoi(text); err == nil && n > 0 {
			return n
		}
	}
	return defaultN
}

func (c *llawCase) fatalf(format string, args ...any) {
	c.t.Helper()
	c.t.Fatalf("[law seed=%d; rerun with COMPOUND_LAW_SEED=%d] "+format, append([]any{c.seed, c.seed}, args...)...)
}

func (c *llawCase) instant() time.Time {
	base := time.Date(2026, time.Month(1+c.rng.IntN(12)), 1+c.rng.IntN(28), c.rng.IntN(24), c.rng.IntN(60), c.rng.IntN(60), 0, time.UTC)
	switch c.rng.IntN(4) {
	case 0:
		return base
	case 1:
		return base.Add(time.Second - time.Nanosecond)
	case 2:
		return base.Add(time.Nanosecond)
	default:
		return base.Add(time.Duration(c.rng.IntN(int(time.Second))))
	}
}

func llawDigest(t testing.TB, root string) map[string]string {
	t.Helper()
	out := map[string]string{}
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		rel, relErr := filepath.Rel(root, path)
		if relErr != nil {
			return relErr
		}
		info, infoErr := d.Info()
		if infoErr != nil {
			return infoErr
		}
		if d.IsDir() {
			out[rel+"/"] = "dir " + info.Mode().String()
			return nil
		}
		data, readErr := os.ReadFile(path)
		if readErr != nil {
			return readErr
		}
		sum := sha256.Sum256(data)
		out[rel] = info.Mode().String() + " " + hex.EncodeToString(sum[:])
		return nil
	})
	if err != nil {
		t.Fatalf("digest tree %s: %v", root, err)
	}
	return out
}

func llawDigestDiff(before, after map[string]string) []string {
	var diff []string
	for path, sum := range before {
		if other, ok := after[path]; !ok {
			diff = append(diff, "removed "+path)
		} else if other != sum {
			diff = append(diff, "changed "+path)
		}
	}
	for path := range after {
		if _, ok := before[path]; !ok {
			diff = append(diff, "added "+path)
		}
	}
	sort.Strings(diff)
	return diff
}

func llawReadState(t testing.TB, home string) (*Lease, []byte) {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(home, stateRelPath))
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		t.Fatalf("read lease state: %v", err)
	}
	var lease Lease
	if err := json.Unmarshal(data, &lease); err != nil {
		t.Fatalf("decode lease state: %v", err)
	}
	return &lease, data
}

type llawOpKind uint8

const (
	llawAcquire llawOpKind = iota
	llawRefresh
	llawRelease
	llawSteal
	llawStealBlank
	llawStealExpected
	llawRearmFresh
	llawRearmObservedBefore
	llawRearmPreviousStep
	llawTerminate
)

type llawOp struct {
	kind  llawOpKind
	actor int
	other int
	move  time.Duration
}

const (
	llawTTL         = 10 * time.Second
	llawReason      = "law-steal-reason"
	llawRequester   = "law-requester"
	llawTermReason  = "law-termination-reason"
	llawNoActor     = -1
	llawDefaultDeep = 8
)

var llawHolderNames = []string{"lane-law-a", "lane-law-b", "lane-law-c"}

var llawMoves = []time.Duration{0, 3 * time.Second, llawTTL}

func (op llawOp) String() string {
	name := func(i int) string { return llawHolderNames[i][len("lane-law-"):] }
	var body string
	switch op.kind {
	case llawAcquire:
		body = "acquire(" + name(op.actor) + ")"
	case llawRefresh:
		body = "refresh(" + name(op.actor) + ")"
	case llawRelease:
		body = "release(" + name(op.actor) + ")"
	case llawSteal:
		body = "steal(" + name(op.actor) + ")"
	case llawStealBlank:
		body = "steal-blank-reason(" + name(op.actor) + ")"
	case llawStealExpected:
		body = "steal-expected(" + name(op.actor) + " from " + name(op.other) + ")"
	case llawRearmFresh:
		body = "rearm(status now)"
	case llawRearmObservedBefore:
		body = "rearm(status before tick)"
	case llawRearmPreviousStep:
		body = "rearm(status from previous step)"
	case llawTerminate:
		body = "request-termination(of " + name(op.other) + ")"
	}
	return "+" + op.move.String() + " " + body
}

func llawAlphabet(holders int) []llawOp {
	var ops []llawOp
	for _, move := range llawMoves {
		for h := 0; h < holders; h++ {
			ops = append(ops,
				llawOp{kind: llawAcquire, actor: h, move: move},
				llawOp{kind: llawRefresh, actor: h, move: move},
				llawOp{kind: llawRelease, actor: h, move: move},
				llawOp{kind: llawSteal, actor: h, move: move},
				llawOp{kind: llawTerminate, actor: llawNoActor, other: h, move: move},
			)
			for e := 0; e < holders; e++ {
				ops = append(ops, llawOp{kind: llawStealExpected, actor: h, other: e, move: move})
			}
		}
		ops = append(ops,
			llawOp{kind: llawStealBlank, actor: 0, move: move},
			llawOp{kind: llawRearmFresh, actor: llawNoActor, move: move},
			llawOp{kind: llawRearmPreviousStep, actor: llawNoActor, move: move},
		)
		if move > 0 {
			ops = append(ops, llawOp{kind: llawRearmObservedBefore, actor: llawNoActor, move: move})
		}
	}
	return ops
}

func llawExpiry(l *Lease) (time.Time, bool) {
	exp, err := time.Parse(time.RFC3339Nano, l.ExpiresAt)
	return exp, err == nil
}

func llawModelLive(l *Lease, now time.Time) bool {
	if l == nil {
		return false
	}
	exp, ok := llawExpiry(l)
	return ok && now.Before(exp)
}

func llawModelRemaining(l *Lease, now time.Time) int64 {
	exp, ok := llawExpiry(l)
	if !ok || !now.Before(exp) {
		return 0
	}
	return int64(exp.Sub(now) / time.Second)
}

func llawModelStatus(l *Lease, now time.Time) StatusResult {
	s := StatusResult{SchemaVersion: SchemaVersion}
	if l == nil {
		return s
	}
	s.Holder = l.Holder
	s.AcquiredAt = l.AcquiredAt
	s.ExpiresAt = l.ExpiresAt
	s.TTLSeconds = l.TTLSeconds
	s.PriorHolder = l.PriorHolder
	s.StealReason = l.StealReason
	s.StolenAt = l.StolenAt
	s.TerminationRequestedBy = l.TerminationRequestedBy
	s.TerminationRequestReason = l.TerminationRequestReason
	s.TerminationRequestedAt = l.TerminationRequestedAt
	s.Held = llawModelLive(l, now)
	s.IsExpired = !s.Held
	s.RemainingSeconds = llawModelRemaining(l, now)
	return s
}

func llawFresh(holder string, ttlSecs int64, now time.Time) *Lease {
	u := now.UTC()
	return &Lease{
		SchemaVersion: SchemaVersion,
		Holder:        holder,
		AcquiredAt:    u.Format(time.RFC3339Nano),
		TTLSeconds:    ttlSecs,
		ExpiresAt:     u.Add(time.Duration(ttlSecs) * time.Second).Format(time.RFC3339Nano),
	}
}

func llawCarryTermination(dst, src *Lease) {
	dst.TerminationRequestedBy = src.TerminationRequestedBy
	dst.TerminationRequestReason = src.TerminationRequestReason
	dst.TerminationRequestedAt = src.TerminationRequestedAt
}

func llawStolen(cur *Lease, newHolder string, now time.Time) *Lease {
	ttlSecs := int64(DefaultTTLSeconds)
	prior := ""
	if cur != nil {
		prior = cur.Holder
		if cur.TTLSeconds > 0 {
			ttlSecs = cur.TTLSeconds
		}
	}
	next := llawFresh(newHolder, ttlSecs, now)
	next.PriorHolder = prior
	next.StealReason = llawReason
	next.StolenAt = now.UTC().Format(time.RFC3339)
	return next
}

func llawStatusMatches(l *Lease, s StatusResult, now time.Time) bool {
	return l.SchemaVersion == s.SchemaVersion && l.Holder == s.Holder && l.AcquiredAt == s.AcquiredAt &&
		l.ExpiresAt == s.ExpiresAt && l.TTLSeconds == s.TTLSeconds && l.PriorHolder == s.PriorHolder &&
		l.StealReason == s.StealReason && l.StolenAt == s.StolenAt &&
		l.TerminationRequestedBy == s.TerminationRequestedBy &&
		l.TerminationRequestReason == s.TerminationRequestReason &&
		l.TerminationRequestedAt == s.TerminationRequestedAt &&
		llawModelLive(l, now) == s.Held && !llawModelLive(l, now) == s.IsExpired &&
		llawModelRemaining(l, now) == s.RemainingSeconds && s.ProofCoordination == nil
}

type llawPrediction struct {
	ok    bool
	next  *Lease
	rearm bool
}

func llawPredict(cur *Lease, prev *StatusResult, op llawOp, before, now time.Time) llawPrediction {
	holder := func(i int) string { return llawHolderNames[i] }
	live := llawModelLive(cur, now)
	refuse := llawPrediction{ok: false, next: cur}
	switch op.kind {
	case llawAcquire:
		if cur != nil && live && cur.Holder != holder(op.actor) {
			return refuse
		}
		next := llawFresh(holder(op.actor), int64(llawTTL/time.Second), now)
		if cur != nil && live && cur.Holder == holder(op.actor) {
			llawCarryTermination(next, cur)
		}
		return llawPrediction{ok: true, next: next}
	case llawRefresh:
		if cur == nil || cur.Holder != holder(op.actor) || !live {
			return refuse
		}
		next := llawFresh(holder(op.actor), int64(llawTTL/time.Second), now)
		llawCarryTermination(next, cur)
		return llawPrediction{ok: true, next: next}
	case llawRelease:
		if cur == nil {
			return llawPrediction{ok: true, next: nil}
		}
		if cur.Holder != holder(op.actor) {
			return refuse
		}
		return llawPrediction{ok: true, next: nil}
	case llawSteal:
		return llawPrediction{ok: true, next: llawStolen(cur, holder(op.actor), now)}
	case llawStealBlank:
		return refuse
	case llawStealExpected:
		if cur == nil || cur.Holder != holder(op.other) {
			return refuse
		}
		return llawPrediction{ok: true, next: llawStolen(cur, holder(op.actor), now)}
	case llawRearmFresh, llawRearmObservedBefore, llawRearmPreviousStep:
		observedAt := now
		if op.kind == llawRearmObservedBefore {
			observedAt = before
		}
		snap := llawModelStatus(cur, observedAt)
		if op.kind == llawRearmPreviousStep {
			if prev == nil {
				return refuse
			}
			snap = *prev
		}
		if snap.Held || !snap.IsExpired || strings.TrimSpace(snap.Holder) == "" {
			return refuse
		}
		if cur == nil || !llawStatusMatches(cur, snap, now) || live {
			return refuse
		}
		ttlSecs := cur.TTLSeconds
		if ttlSecs <= 0 {
			ttlSecs = DefaultTTLSeconds
		}
		next := *cur
		next.AcquiredAt = now.UTC().Format(time.RFC3339Nano)
		next.TTLSeconds = ttlSecs
		next.ExpiresAt = now.UTC().Add(time.Duration(ttlSecs) * time.Second).Format(time.RFC3339Nano)
		return llawPrediction{ok: true, next: &next, rearm: true}
	case llawTerminate:
		if cur == nil || cur.Holder != holder(op.other) {
			return refuse
		}
		next := *cur
		next.TerminationRequestedBy = llawRequester
		next.TerminationRequestReason = llawTermReason
		next.TerminationRequestedAt = now.UTC().Format(time.RFC3339Nano)
		return llawPrediction{ok: true, next: &next}
	}
	panic("unknown op")
}

func llawApply(home string, prev *StatusResult, op llawOp, before, now time.Time) error {
	holder := func(i int) string { return llawHolderNames[i] }
	switch op.kind {
	case llawAcquire:
		_, err := Acquire(home, holder(op.actor), llawTTL, now)
		return err
	case llawRefresh:
		_, err := Refresh(home, holder(op.actor), llawTTL, now)
		return err
	case llawRelease:
		_, err := Release(home, holder(op.actor), now)
		return err
	case llawSteal:
		_, err := Steal(home, holder(op.actor), llawReason, now)
		return err
	case llawStealBlank:
		_, err := Steal(home, holder(op.actor), "  \t", now)
		return err
	case llawStealExpected:
		_, err := StealExpected(home, holder(op.actor), holder(op.other), llawReason, now)
		return err
	case llawRearmFresh, llawRearmObservedBefore:
		observedAt := now
		if op.kind == llawRearmObservedBefore {
			observedAt = before
		}
		snap, err := Status(home, observedAt)
		if err != nil {
			return fmt.Errorf("status for rearm: %w", err)
		}
		_, err = RearmExpiredExact(home, snap, now)
		return err
	case llawRearmPreviousStep:
		if prev == nil {
			return errors.New("no previous step to observe")
		}
		_, err := RearmExpiredExact(home, *prev, now)
		return err
	case llawTerminate:
		_, err := RequestExecutionTermination(home, holder(op.other), llawRequester, llawTermReason, now)
		return err
	}
	panic("unknown op")
}

func llawRearmAccepts(predicted, real *Lease, now time.Time) bool {
	if predicted == nil || real == nil {
		return false
	}
	acq, err := time.Parse(time.RFC3339Nano, real.AcquiredAt)
	if err != nil {
		return false
	}
	exp, err := time.Parse(time.RFC3339Nano, real.ExpiresAt)
	if err != nil {
		return false
	}
	if !acq.Equal(now) && !acq.Equal(now.Truncate(time.Second)) {
		return false
	}
	if !exp.Equal(acq.Add(time.Duration(real.TTLSeconds) * time.Second)) {
		return false
	}
	want := *predicted
	want.AcquiredAt = real.AcquiredAt
	want.ExpiresAt = real.ExpiresAt
	return llawSameLease(&want, real)
}

func llawSameLease(a, b *Lease) bool {
	if a == nil || b == nil {
		return a == b
	}
	left, _ := json.Marshal(a)
	right, _ := json.Marshal(b)
	return bytes.Equal(left, right)
}

func llawLeaseText(l *Lease) string {
	if l == nil {
		return "<none>"
	}
	data, _ := json.Marshal(l)
	return string(data)
}

type llawNode struct {
	prev  *StatusResult
	lease *Lease
	data  []byte
	now   time.Time
	path  []llawOp
}

func (n *llawNode) pathText() string {
	if len(n.path) == 0 {
		return "<empty>"
	}
	parts := make([]string, len(n.path))
	for i, op := range n.path {
		parts[i] = op.String()
	}
	return strings.Join(parts, " ; ")
}

func llawKey(n *llawNode, stepsLeft int) string {
	frac := n.now.Nanosecond()
	if n.lease == nil {
		return "none|" + strconv.Itoa(frac) + "|" + llawPrevClass(n)
	}
	l := n.lease
	remaining := time.Duration(0)
	if exp, ok := llawExpiry(l); ok && n.now.Before(exp) {
		remaining = exp.Sub(n.now)
	}
	if horizon := time.Duration(stepsLeft)*llawMoves[len(llawMoves)-1] + time.Second; remaining > horizon {
		remaining = horizon
	}
	prior := "-"
	switch l.PriorHolder {
	case "":
	case l.Holder:
		prior = "same"
	default:
		prior = "other"
	}
	return fmt.Sprintf("held|%s|%t|%t|%d|%d|%d|%s", prior, l.StealReason != "", l.TerminationRequestedBy != "", l.TTLSeconds, remaining, frac, llawPrevClass(n))
}

func llawPrevClass(n *llawNode) string {
	if n.prev == nil || n.prev.Held || !n.prev.IsExpired || n.prev.Holder == "" {
		return "prev-unusable"
	}
	if n.lease == nil {
		return "prev-expired-now-free"
	}
	if llawSameDurable(n.lease, n.prev) {
		return "prev-expired-same-record"
	}
	return "prev-expired-other-record"
}

func llawSameDurable(l *Lease, s *StatusResult) bool {
	return l.Holder == s.Holder && l.AcquiredAt == s.AcquiredAt && l.ExpiresAt == s.ExpiresAt && l.TTLSeconds == s.TTLSeconds &&
		l.PriorHolder == s.PriorHolder && l.StealReason == s.StealReason && l.StolenAt == s.StolenAt &&
		l.TerminationRequestedBy == s.TerminationRequestedBy && l.TerminationRequestReason == s.TerminationRequestReason &&
		l.TerminationRequestedAt == s.TerminationRequestedAt
}

func llawRestore(t testing.TB, home string, n *llawNode) {
	t.Helper()
	stateDir := filepath.Join(home, filepath.Dir(stateRelPath))
	if err := os.MkdirAll(stateDir, 0o755); err != nil {
		t.Fatalf("restore: %v", err)
	}
	if n.data == nil {
		if err := os.Remove(filepath.Join(home, stateRelPath)); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("restore: %v", err)
		}
		return
	}
	if err := os.WriteFile(filepath.Join(home, stateRelPath), n.data, 0o600); err != nil {
		t.Fatalf("restore: %v", err)
	}
}

func llawAllowedPaths(after map[string]string, wantState bool) string {
	allowed := map[string]bool{".": true, "./": true, "lock/": true, "lock/land-lease.lock": true, "state/": true, "state/land-lease.json": true}
	for path := range after {
		if !allowed[path] {
			return "unexpected path " + path
		}
	}
	if _, ok := after["lock/land-lease.lock"]; !ok {
		return "lock file missing"
	}
	if _, ok := after["state/land-lease.json"]; ok != wantState {
		return fmt.Sprintf("state file present=%t, model says %t", ok, wantState)
	}
	return ""
}

type llawWalk struct {
	holders     int
	depth       int
	states      int
	transitions int
	refusals    int
}

func llawStep(t testing.TB, home string, n *llawNode, op llawOp) (*llawNode, string) {
	llawRestore(t, home, n)
	before := n.now
	now := before.Add(op.move)
	beforeStatus, err := Status(home, before)
	if err != nil {
		return nil, "status before step: " + err.Error()
	}
	if want := llawModelStatus(n.lease, before); beforeStatus != want {
		return nil, fmt.Sprintf("restored status %+v != model %+v", beforeStatus, want)
	}
	digestBefore := llawDigest(t, home)
	pred := llawPredict(n.lease, n.prev, op, before, now)
	applyErr := llawApply(home, n.prev, op, before, now)
	digestAfter := llawDigest(t, home)
	real, data := llawReadState(t, home)
	if (applyErr == nil) != pred.ok {
		return nil, fmt.Sprintf("result: real err=%v, model ok=%t; lease before %s", applyErr, pred.ok, llawLeaseText(n.lease))
	}
	if !pred.ok || pred.next == n.lease {
		if diff := llawDigestDiff(digestBefore, digestAfter); len(diff) != 0 {
			return nil, fmt.Sprintf("refused or no-op step changed stored bytes: %v (err=%v)", diff, applyErr)
		}
	}
	if problem := llawAllowedPaths(digestAfter, pred.next != nil); problem != "" {
		return nil, "tree after step: " + problem
	}
	next := pred.next
	if pred.rearm {
		if !llawRearmAccepts(pred.next, real, now) {
			return nil, fmt.Sprintf("rearm wrote %s, model %s", llawLeaseText(real), llawLeaseText(pred.next))
		}
		next = real
	} else if !llawSameLease(pred.next, real) {
		return nil, fmt.Sprintf("record: real %s, model %s", llawLeaseText(real), llawLeaseText(pred.next))
	}
	afterStatus, err := Status(home, now)
	if err != nil {
		return nil, "status after step: " + err.Error()
	}
	if afterStatus.Held != llawModelLive(next, now) {
		return nil, fmt.Sprintf("status held=%t, model live=%t", afterStatus.Held, llawModelLive(next, now))
	}
	if afterStatus.Held && afterStatus.Holder != next.Holder {
		return nil, fmt.Sprintf("status names holder %q, model %q", afterStatus.Holder, next.Holder)
	}
	if afterStatus.Held && afterStatus.IsExpired {
		return nil, "status is both held and expired"
	}
	if problem := llawNonHolderFrame(n.lease, real, op, before, now, applyErr); problem != "" {
		return nil, problem
	}
	observed := beforeStatus
	return &llawNode{prev: &observed, lease: next, data: data, now: now, path: append(append([]llawOp(nil), n.path...), op)}, ""
}

func llawNonHolderFrame(prev, real *Lease, op llawOp, before, now time.Time, applyErr error) string {
	if prev == nil || !llawModelLive(prev, now) {
		return ""
	}
	actor := ""
	if op.actor != llawNoActor {
		actor = llawHolderNames[op.actor]
	}
	if actor == prev.Holder {
		return ""
	}
	switch op.kind {
	case llawSteal, llawStealExpected:
		if applyErr != nil {
			if !llawSameLease(prev, real) {
				return "refused steal changed the live lease"
			}
			return ""
		}
		if real == nil || real.Holder != actor || real.PriorHolder != prev.Holder || real.StealReason != llawReason || real.StolenAt == "" {
			return fmt.Sprintf("steal of live lease of %q did not record prior holder and reason: %s", prev.Holder, llawLeaseText(real))
		}
		return ""
	case llawTerminate:
		if real == nil {
			return "termination request removed a live lease"
		}
		framed := *real
		framed.TerminationRequestedBy = prev.TerminationRequestedBy
		framed.TerminationRequestReason = prev.TerminationRequestReason
		framed.TerminationRequestedAt = prev.TerminationRequestedAt
		if !llawSameLease(&framed, prev) {
			return fmt.Sprintf("termination request by a non-holder changed more than the request fields: %s -> %s", llawLeaseText(prev), llawLeaseText(real))
		}
		return ""
	}
	if !llawSameLease(prev, real) {
		return fmt.Sprintf("%s by non-holder changed the live lease of %q: %s -> %s", op, prev.Holder, llawLeaseText(prev), llawLeaseText(real))
	}
	return ""
}

func llawWalkBounds() (holders, depth int) {
	text := strings.TrimSpace(os.Getenv("COMPOUND_LAW_N"))
	if text == "" {
		if runtime.GOOS == "darwin" {
			return 2, 3
		}
		return 2, 6
	}
	if n, err := strconv.Atoi(text); err == nil && n >= 1 && n <= 12 {
		return 3, n
	}
	return 3, llawDefaultDeep
}

func llawWalkExclusion(t *testing.T, holders, depth int) *llawWalk {
	home := t.TempDir()
	start := time.Date(2026, 3, 4, 5, 6, 7, 0, time.UTC).Add(250 * time.Millisecond)
	if _, err := Status(home, start); err != nil {
		t.Fatalf("seed lock: %v", err)
	}
	walk := &llawWalk{holders: holders, depth: depth}
	alphabet := llawAlphabet(holders)
	type entry struct {
		node  *llawNode
		depth int
	}
	root := &llawNode{now: start}
	seen := map[string]bool{llawKey(root, depth): true}
	queue := []entry{{node: root}}
	for len(queue) > 0 {
		cur := queue[0]
		queue = queue[1:]
		walk.states++
		if cur.depth >= depth {
			continue
		}
		for _, op := range alphabet {
			walk.transitions++
			child, problem := llawStep(t, home, cur.node, op)
			if problem != "" {
				t.Fatalf("exclusion law REFUTED at depth %d (holders=%d)\n  shortest: %s ; %s\n  observed: %s\n  walked %d states, %d transitions",
					cur.depth+1, holders, cur.node.pathText(), op, problem, walk.states, walk.transitions)
			}
			if child.lease == cur.node.lease {
				walk.refusals++
			}
			key := llawKey(child, depth-cur.depth-1)
			if !seen[key] {
				seen[key] = true
				queue = append(queue, entry{node: child, depth: cur.depth + 1})
			}
		}
	}
	return walk
}

func TestLaw_LandLease_ExclusionModelPredictsEveryStep(t *testing.T) {
	holders, depth := llawWalkBounds()
	walk := llawWalkExclusion(t, holders, depth)
	t.Logf("exclusion walk: holders=%d depth=%d ops/state=%d distinct states=%d transitions=%d refused-or-noop=%d",
		walk.holders, walk.depth, len(llawAlphabet(holders)), walk.states, walk.transitions, walk.refusals)
	if walk.states < 10 || walk.refusals == 0 || walk.refusals == walk.transitions {
		t.Fatalf("walk too small to mean anything: %+v", walk)
	}
}
