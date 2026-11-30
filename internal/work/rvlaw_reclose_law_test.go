package work

import (
	"fmt"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

var rvlawItem = mcItemID(0)

var rvlawCloseActors = []string{"operator-a", "agent-b", "", "outsider-c"}

var rvlawPreEnd = []string{"claimed", "running", "verifying"}

var rvlawEndByClose = map[string][]string{"claimed": {"cancelled"}, "running": {"completed", "failed"}, "verifying": {"completed", "failed"}}

type rvlawEnd struct {
	State     string
	Receipted bool
	MoveType  string
	Attempts  string
	Swept     bool
}

type rvlawRecloseCase struct {
	Actor    string
	Outcome  string
	MoveType string
	Steal    bool
}

func (c rvlawRecloseCase) String() string {
	return fmt.Sprintf("close outcome=%s move=%s actor=%q steal=%v", c.Outcome, c.MoveType, c.Actor, c.Steal)
}

func rvlawEndWork(c *lawCase, s *Store, kind int, now time.Time) (rvlawEnd, []string, error) {
	var path []string
	if _, err := s.Create(CreateInput{WorkID: rvlawItem, Owner: "lane-rvlaw", SuccessPredicate: "rvlaw item", State: "ready"}, now); err != nil {
		return rvlawEnd{}, path, err
	}
	holder := mcActorNames[c.rng.IntN(len(mcActorNames))]
	now = now.Add(mcTick)
	if _, err := s.Claim(rvlawItem, holder, now); err != nil {
		return rvlawEnd{}, path, err
	}
	path = append(path, "claim by "+holder)
	target := rvlawPreEnd[c.rng.IntN(len(rvlawPreEnd))]
	for _, step := range map[string][]string{"claimed": nil, "running": {"running"}, "verifying": {"running", "verifying"}}[target] {
		now = now.Add(mcTick)
		if _, err := s.Advance(rvlawItem, AdvanceInput{To: step, Actor: holder}, now); err != nil {
			return rvlawEnd{}, path, err
		}
		path = append(path, "advance to "+step)
	}
	if kind == 2 {
		now = now.Add(mcTick)
		if _, err := s.runAttempts().SweepStale(mcSweepAfter, now); err != nil {
			return rvlawEnd{}, path, err
		}
		path = append(path, "sweep run attempts")
	}
	end := rvlawEnd{}
	now = now.Add(mcTick)
	if kind == 0 {
		outcomes := rvlawEndByClose[target]
		outcome := outcomes[c.rng.IntN(len(outcomes))]
		if _, err := s.Close(rvlawItem, CloseInput{Outcome: outcome, MoveType: "audit_only", Actor: holder}, now); err == nil {
			path = append(path, "close "+outcome+" by "+holder)
			end.MoveType = "audit_only"
		}
	}
	if end.MoveType == "" {
		now = now.Add(mcTick)
		if _, err := s.SweepStaleApply(mcSweepAfter, NewDefaultSweepStaleProbe(s.home), now); err != nil {
			return rvlawEnd{}, path, err
		}
		path = append(path, "sweep-stale")
		end.Swept = true
	}
	obs, err := mcObserve(s, 1)
	if err != nil {
		return rvlawEnd{}, path, err
	}
	it := obs.State.Items[0]
	end.State, end.Receipted, end.Attempts = it.State, it.Receipted, it.Attempts
	return end, path, nil
}

func (c *lawCase) rvlawReclose(end rvlawEnd, other bool) rvlawRecloseCase {
	outcome := end.State
	if c.rng.IntN(3) == 0 {
		outcome = c.pick(mcTerminalStates...)
	}
	for other && outcome == end.State {
		outcome = c.pick(mcTerminalStates...)
	}
	move := "audit_only"
	if c.rng.IntN(3) == 0 {
		move = "rule_delta"
	}
	return rvlawRecloseCase{Actor: rvlawCloseActors[c.rng.IntN(len(rvlawCloseActors))], Outcome: outcome, MoveType: move, Steal: c.coin()}
}

func rvlawApplyReclose(s *Store, rc rvlawRecloseCase, now time.Time) error {
	reason := ""
	if rc.Steal {
		reason = "rvlaw steal"
	}
	var refs []string
	if rc.MoveType == "rule_delta" {
		refs = []string{"check:rvlaw"}
	}
	_, err := s.Close(rvlawItem, CloseInput{Outcome: rc.Outcome, MoveType: rc.MoveType, ProofRefs: refs, Actor: rc.Actor, Steal: rc.Steal, StealReason: reason}, now)
	return err
}

func TestLaw_WorkReclose_AfterEndNeverMovesAndAddsAtMostOneRecord(t *testing.T) {
	c := lawStart(t)
	parent := mcScratchParent(t)
	seen := map[string]int{}
	for iter := 0; iter < c.iterations(4); iter++ {
		home := filepath.Join(parent, fmt.Sprintf("home-%d", iter))
		s := mcOpenStore(t, home)
		now := fixedNow
		kind := iter % 3
		if iter == 3 {
			kind = 1
		}
		end, path, err := rvlawEndWork(c, s, kind, now)
		if err != nil {
			c.fatalf("iteration %d: build history %v: %v", iter, path, err)
		}
		if !mcTerminal(end.State) {
			c.fatalf("iteration %d: history %v ended in %s, not a terminal state", iter, path, end.State)
		}
		startEvents, err := s.eventsFor(rvlawItem)
		if err != nil {
			c.fatalf("iteration %d: read events: %v", iter, err)
		}
		model := end
		steps := 1 + c.rng.IntN(4)
		for step := 0; step < steps; step++ {
			rc := c.rvlawReclose(model, iter == 3 && step == 0)
			trail := strings.Join(path, " -> ") + fmt.Sprintf(" [end %s receipted=%v attempts=%q] -> step %d: %s", end.State, end.Receipted, end.Attempts, step, rc)
			before, err := mcCapture(home)
			if err != nil {
				c.fatalf("capture: %v", err)
			}
			beforeEvents, err := s.eventsFor(rvlawItem)
			if err != nil {
				c.fatalf("read events: %v", err)
			}
			now = now.Add(time.Hour)
			applyErr := rvlawApplyReclose(mcOpenStore(t, home), rc, now)
			after, err := mcCapture(home)
			if err != nil {
				c.fatalf("capture: %v", err)
			}
			obs, err := mcObserve(s, 1)
			if err != nil {
				c.fatalf("observe after %s: %v", trail, err)
			}
			if got := obs.State.Items[0].State; got != end.State {
				c.fatalf("%s\nstate moved from %s to %s", trail, end.State, got)
			}
			changed := mcChangedPaths(before, after)
			added := len(obs.Events[0]) - len(beforeEvents)
			wantAccept, wantWrite := false, false
			switch {
			case rc.Outcome != end.State:
			case model.Receipted:
				wantAccept = rc.MoveType == model.MoveType
			default:
				wantAccept = mcCloseCompatible(end.State, model.Attempts)
				wantWrite = wantAccept
			}
			kind := "refused"
			if applyErr == nil {
				kind = "accepted"
			}
			seen[fmt.Sprintf("swept=%v receipted=%v same=%v %s", end.Swept, model.Receipted, rc.Outcome == end.State, kind)]++
			if wantAccept != (applyErr == nil) {
				c.fatalf("%s\naccepted=%v, the rule says accepted=%v (err=%v)", trail, applyErr == nil, wantAccept, applyErr)
			}
			if !wantWrite {
				if len(changed) > 0 {
					c.fatalf("%s\na close that adds no record changed stored bytes: %v (err=%v)", trail, changed, applyErr)
				}
				continue
			}
			if added != 1 {
				c.fatalf("%s\nthe first close after the stale sweep added %d event(s), want exactly 1", trail, added)
			}
			last := obs.Events[0][len(obs.Events[0])-1]
			if last.From != end.State || last.To != end.State || !mcLastTerminalEventReceipted(obs.Events[0], end.State) {
				c.fatalf("%s\nthe added event is %s -> %s attached %v, want %s -> %s with a receipt and a transition", trail, last.From, last.To, last.Attached, end.State, end.State)
			}
			model.Receipted, model.MoveType = true, rc.MoveType
		}
		final, err := s.eventsFor(rvlawItem)
		if err != nil {
			c.fatalf("read events: %v", err)
		}
		if extra := len(final) - len(startEvents); extra > 1 || (extra == 1 && end.Receipted) {
			c.fatalf("history %v: closes after the end added %d events (receipted at end=%v), want at most 1 and none after a receipted end", path, extra, end.Receipted)
		}
	}
	t.Logf("cases: %v", seen)
}
