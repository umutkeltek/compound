package lanebeliefs

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"syscall"
)

type laneBeliefFoldMutation struct {
	CursorBefore foldCursor          `json:"cursor_before"`
	CursorAfter  foldCursor          `json:"cursor_after"`
	Observations []observationRecord `json:"observations,omitempty"`
	Completions  []observationRecord `json:"completions,omitempty"`
	Report       FoldReport          `json:"report"`
}

func withLaneBeliefsLock(homePath string, fn func() error) error {
	if strings.TrimSpace(homePath) == "" {
		return fmt.Errorf("COMPOUND_HOME required")
	}
	dir := filepath.Join(homePath, "lock")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return err
	}
	f, err := os.OpenFile(filepath.Join(dir, "lane-beliefs.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return err
	}
	defer f.Close()
	if err := syscall.Flock(int(f.Fd()), syscall.LOCK_EX); err != nil {
		return err
	}
	return fn()
}

var writeFoldRunState = saveRunState

func commitLaneBeliefFold(homePath string, state foldRunState, before, after foldCursor, observations, completions []observationRecord, report FoldReport) (FoldReport, error) {
	reinforced := map[string]bool{}
	for _, row := range observations {
		reinforced[reinforcementKey(row.SubjectLaneNodeID, row.Kind, row.Domain)] = true
	}
	report.RunCount = state.RunCount + 1
	report.ReinforcedAggregateCount = len(reinforced)
	state.Pending = &laneBeliefFoldMutation{
		CursorBefore: before, CursorAfter: after, Observations: observations, Completions: completions, Report: report,
	}
	if err := writeFoldRunState(homePath, state); err != nil {
		return report, err
	}
	return settleLaneBeliefFold(homePath, state)
}

func resumeLaneBeliefFold(homePath string) (FoldReport, bool, error) {
	state, err := loadRunState(homePath)
	if err != nil || state.Pending == nil {
		return FoldReport{}, false, err
	}
	report, err := settleLaneBeliefFold(homePath, state)
	return report, true, err
}

func settleLaneBeliefFold(homePath string, state foldRunState) (FoldReport, error) {
	pending := state.Pending
	report := pending.Report
	if report.DryRun || report.RunCount < 1 ||
		(state.RunCount != report.RunCount-1 && state.RunCount != report.RunCount) ||
		report.CursorBefore != pending.CursorBefore.MaxEventSeq || report.CursorAfter != pending.CursorAfter.MaxEventSeq ||
		report.CursorAfter < report.CursorBefore {
		return report, fmt.Errorf("lane belief fold checkpoint does not bind the current run and cursor")
	}
	current, err := loadCursor(homePath)
	if err != nil {
		return report, err
	}
	if current != pending.CursorBefore && current != pending.CursorAfter {
		return report, fmt.Errorf("lane belief cursor changed during a pending fold")
	}

	if err := appendObservations(homePath, pending.Observations); err != nil {
		return report, err
	}
	if err := appendCompletionObservations(homePath, pending.Completions); err != nil {
		return report, err
	}
	if state.RunCount < report.RunCount {
		state.RunCount = report.RunCount
		state.UpdatedAt = report.GeneratedAt
		for _, row := range pending.Observations {
			state.LastReinforced[reinforcementKey(row.SubjectLaneNodeID, row.Kind, row.Domain)] = state.RunCount
		}
		if err := writeFoldRunState(homePath, state); err != nil {
			return report, err
		}
	} else {
		for _, row := range pending.Observations {
			key := reinforcementKey(row.SubjectLaneNodeID, row.Kind, row.Domain)
			if state.LastReinforced[key] != state.RunCount {
				return report, fmt.Errorf("lane belief reinforcement for %s conflicts with pending fold", key)
			}
		}
	}
	if current != pending.CursorAfter {
		if err := saveCursor(homePath, pending.CursorAfter); err != nil {
			return report, err
		}
	}
	state.Pending = nil
	return report, writeFoldRunState(homePath, state)
}
