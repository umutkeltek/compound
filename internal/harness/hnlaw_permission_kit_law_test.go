package harness

import (
	"bytes"
	"errors"
	"fmt"
	"reflect"
	"sort"
	"strings"
	"time"
)

var hnlawErrInjected = errors.New("hnlaw injected fault")

type hnlawLedger struct {
	state      map[string]string
	finalized  map[string]PermissionApplyOutcome
	violations []string
}

func hnlawOutcomeKey(outcome PermissionApplyOutcome) string {
	return outcome.Action.ID + "@" + outcome.AuthorizedAt
}

func (l *hnlawLedger) reserve(fault string) PermissionApplyReserve {
	return func(outcome PermissionApplyOutcome, authorize PermissionApplyAuthorization) error {
		if fault == "reserve" || fault == "abort+reserve" {
			return hnlawErrInjected
		}
		at, err := time.Parse(time.RFC3339Nano, outcome.AuthorizedAt)
		if err != nil {
			return err
		}
		if err := authorize(outcome.Action, outcome.Decision, at); err != nil {
			return err
		}
		key := hnlawOutcomeKey(outcome)
		if prior, ok := l.state[key]; ok {
			l.violations = append(l.violations, fmt.Sprintf("reserve of %s while already %s", key, prior))
		}
		l.state[key] = "reserved"
		return nil
	}
}

func (l *hnlawLedger) abort(fault string) PermissionApplyAbort {
	return func(outcome PermissionApplyOutcome) error {
		if strings.HasPrefix(fault, "abort+") {
			return hnlawErrInjected
		}
		key := hnlawOutcomeKey(outcome)
		if l.state[key] == "finalized" {
			l.violations = append(l.violations, "abort after finalize of "+key)
			return nil
		}
		l.state[key] = "aborted"
		return nil
	}
}

func (l *hnlawLedger) finalize(fault string) PermissionApplyFinalize {
	return func(outcome PermissionApplyOutcome) error {
		key := hnlawOutcomeKey(outcome)
		switch l.state[key] {
		case "reserved":
		case "finalized":
			if !reflect.DeepEqual(l.finalized[key], outcome) {
				l.violations = append(l.violations, "finalize replay of "+key+" with a different outcome")
			}
		default:
			l.violations = append(l.violations, fmt.Sprintf("finalize of %s in state %q", key, l.state[key]))
		}
		if fault == "finalize" {
			return hnlawErrInjected
		}
		l.state[key] = "finalized"
		l.finalized[key] = outcome
		return nil
	}
}

func (l *hnlawLedger) receiptedTargetChange(intended []byte) bool {
	for key, state := range l.state {
		outcome := l.finalized[key]
		if state == "finalized" && outcome.TargetChanged && bytes.Equal(outcome.Render.Content, intended) {
			return true
		}
	}
	return false
}

func (l *hnlawLedger) open() []string {
	var keys []string
	for key, state := range l.state {
		if state == "reserved" {
			keys = append(keys, key)
		}
	}
	sort.Strings(keys)
	return keys
}

func (l *hnlawLedger) changedFinalized(intended []byte) (int, []string) {
	n := 0
	var wrong []string
	for key, state := range l.state {
		if state != "finalized" {
			continue
		}
		outcome := l.finalized[key]
		if outcome.Changed {
			n++
		}
		if outcome.TargetChanged && !bytes.Equal(outcome.Render.Content, intended) {
			wrong = append(wrong, key)
		}
	}
	return n, wrong
}

func hnlawPermissionFixtureTarget(c *hnlawCase, targetPath string) {
	settings := map[string]any{}
	for i := c.rng.IntN(3); i > 0; i-- {
		settings["k_"+c.token(1, 6)] = c.token(0, 6)
	}
	if c.coin() {
		settings["permissions"] = map[string]any{"allow": c.subset([]string{"Read", "Glob", "Bash(ls:*)", "WebSearch"})}
	}
	writeTestJSON(c.t, targetPath, settings)
}

func (l *hnlawLedger) finalizedCount() int {
	n := 0
	for _, state := range l.state {
		if state == "finalized" {
			n++
		}
	}
	return n
}

func (l *hnlawLedger) checkReservation(outcome PermissionApplyOutcome) (bool, error) {
	state := l.state[hnlawOutcomeKey(outcome)]
	return state == "reserved" || state == "finalized", nil
}
