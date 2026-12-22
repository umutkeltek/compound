package work

import (
	"bytes"
	"encoding/json"
	"fmt"
	"strings"
	"sync"

	"compound/internal/home"
)

const (
	workEventLogPieces       = 8
	workEventLogPieceMinimum = 256 << 10
)

type workEventLine struct {
	start, end int
	workID     string
}

type verifiedWorkEventLog struct {
	mu    sync.Mutex
	raw   []byte
	lines []workEventLine
	count int
}

type workEventLogPiece struct {
	lines  []workEventLine
	events []Event
	count  int
	err    error
	failed int
}

func (v *verifiedWorkEventLog) eventsFor(raw []byte, workID string) ([]Event, error) {
	if workID == "" {
		return decodeAdmissionEvents(raw, "")
	}
	return v.read(raw, func(id string) bool { return id == workID })
}

func (v *verifiedWorkEventLog) verify(raw []byte) error {
	_, err := v.read(raw, func(string) bool { return false })
	return err
}

func (v *verifiedWorkEventLog) read(raw []byte, wanted func(string) bool) ([]Event, error) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if !bytes.HasPrefix(raw, v.raw) {
		v.raw, v.lines, v.count = nil, nil, 0
	}
	lines, fresh, count, err := parseWorkEventLog(raw, len(v.raw), v.count, wanted)
	if err != nil {
		return nil, err
	}
	var out []Event
	for _, line := range v.lines {
		if !wanted(line.workID) {
			continue
		}
		var event Event
		if err := json.Unmarshal(raw[line.start:line.end], &event); err != nil {
			return nil, fmt.Errorf("work event log changed while it was read: %w", err)
		}
		out = append(out, event)
	}
	v.raw, v.lines, v.count = raw, append(v.lines, lines...), count
	return append(out, fresh...), nil
}

func parseWorkEventLog(raw []byte, from, linesBefore int, wanted func(string) bool) ([]workEventLine, []Event, int, error) {
	if len(raw) == 0 {
		return nil, nil, 0, nil
	}
	if raw[len(raw)-1] != '\n' {
		return nil, nil, 0, fmt.Errorf("work event log has an incomplete trailing record")
	}
	bounds := workEventLogBounds(raw, from)
	pieces := make([]workEventLogPiece, len(bounds)-1)
	home.ReadConcurrently(len(pieces), func(i int) {
		pieces[i] = parseWorkEventLogPiece(raw, bounds[i], bounds[i+1], wanted)
	})
	var lines []workEventLine
	var events []Event
	count := linesBefore
	for _, piece := range pieces {
		if piece.err != nil {
			return nil, nil, 0, fmt.Errorf("work event log malformed at line %d: %w", count+piece.failed, piece.err)
		}
		lines = append(lines, piece.lines...)
		events = append(events, piece.events...)
		count += piece.count
	}
	return lines, events, count, nil
}

func workEventLogBounds(raw []byte, from int) []int {
	size := max((len(raw)-from)/workEventLogPieces+1, workEventLogPieceMinimum)
	bounds := []int{from}
	for at := from; at < len(raw); {
		at = min(at+size, len(raw))
		if next := bytes.IndexByte(raw[at-1:], '\n'); next >= 0 {
			at += next
		}
		bounds = append(bounds, at)
	}
	return bounds
}

func parseWorkEventLogPiece(raw []byte, start, end int, wanted func(string) bool) workEventLogPiece {
	var piece workEventLogPiece
	seen := map[string]string{}
	for start < end {
		stop := start + bytes.IndexByte(raw[start:end], '\n')
		piece.count++
		if line := bytes.TrimSpace(raw[start:stop]); len(line) > 0 {
			var event Event
			err := json.Unmarshal(line, &event)
			if err == nil && strings.TrimSpace(event.WorkID) == "" {
				err = fmt.Errorf("work_id required")
			}
			if err != nil {
				piece.err, piece.failed = err, piece.count
				return piece
			}
			id, ok := seen[event.WorkID]
			if !ok {
				id = strings.Clone(event.WorkID)
				seen[id] = id
			}
			piece.lines = append(piece.lines, workEventLine{start: start, end: stop, workID: id})
			if wanted(id) {
				piece.events = append(piece.events, event)
			}
		}
		start = stop + 1
	}
	return piece
}
