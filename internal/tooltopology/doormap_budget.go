package tooltopology

import (
	"fmt"
	"strings"
	"time"
)

// SessionDoorMap is the door map as one session start reads it: nothing, a
// short notice (unreadable, untimed or stale snapshot), or a fresh map that can
// be rendered whole or shortened to a byte budget.
type SessionDoorMap struct {
	notice   string
	fresh    bool
	m        DoorMap
	now      time.Time
	observed time.Time
}

// DoorMapShortenedLine replaces what a shortened door map leaves out.
const DoorMapShortenedLine = "Door map shortened to fit: passing door detail, job options, MCP servers, model routes and recent changes may be left out; `compound doors show` prints them in full, `compound harness map` the wiring."

// DoorMapMoreLinePrefix opens the line that counts failing or human-only
// doors a very small budget could not hold.
const DoorMapMoreLinePrefix = "+%d more failing or human-only doors: compound doors show"

// Full is the block ServeDoorMap serves, at most MaxServedBytes.
func (d SessionDoorMap) Full() string {
	if !d.fresh {
		return d.notice
	}
	return RenderDoorMap(d.m, d.now, d.observed)
}

// Floor is the bytes a shortened map needs to keep its header, every failing
// and human-only door at its base cap, and the line that names the rest.
func (d SessionDoorMap) Floor() int {
	if !d.fresh {
		return len(d.notice)
	}
	n := len(fleetHeader(d.m, d.now, d.observed)) + 1 + len(DoorMapShortenedLine)
	for _, door := range d.m.Doors {
		if isDoorNotice(door) {
			n += len(compactDoorLine(door, firstNonEmpty(door.Detail, doorUse(door)), badLineBytes)) + 1
		}
	}
	if full := len(d.Full()); full < n {
		return full
	}
	return n
}

// Least is the bytes of the smallest map Within serves with any content: the
// header, one line counting the failing and human-only doors, and the line
// that names the command printing the rest.
func (d SessionDoorMap) Least() int {
	if !d.fresh {
		return len(d.notice)
	}
	n := len(fleetHeader(d.m, d.now, d.observed)) + 1 + len(DoorMapShortenedLine)
	bad := 0
	for _, door := range d.m.Doors {
		if isDoorNotice(door) {
			bad++
		}
	}
	if bad > 0 {
		n += len(fmt.Sprintf(DoorMapMoreLinePrefix, bad)) + 1
	}
	if full := len(d.Full()); full < n {
		return full
	}
	return n
}

// Within renders the map in at most budget bytes. The full block is served
// when it fits. Otherwise failing and human-only doors keep their lines first,
// as wide as the budget allows; passing doors shrink to short recipes or their
// names; the MCP, model and change lines give way to one line naming the
// command that prints them. complete is false only when some failing or
// human-only door had to be counted instead of shown.
func (d SessionDoorMap) Within(budget int) (text string, complete bool) {
	full := d.Full()
	if len(full) <= budget {
		return full, true
	}
	if budget <= 0 {
		return "", false
	}
	if !d.fresh {
		return truncBytes(full, budget), false
	}
	return renderDoorMapShort(d.m, d.now, d.observed, budget)
}

func fleetHeader(m DoorMap, now, observed time.Time) string {
	header := doorMapHeaderLine(now, observed)
	if m.fleet != "" {
		return header + "\n" + m.fleet
	}
	return header
}

func doorMapHeaderLine(now, observed time.Time) string {
	return truncBytes(fmt.Sprintf("## Door map (cached, not live; doors checked %s ago at %s). Full: compound doors show",
		humanAge(now.Sub(observed)), observed.UTC().Format("2006-01-02T15:04Z")), budgetHeader)
}

// shortBadCaps are the widths tried for failing and human-only lines, widest
// first; the first width at which every such line fits is served.
var shortBadCaps = []int{maxFieldBytes + 60, 200, 160, 128, badLineBytes}

func renderDoorMapShort(m DoorMap, now, observed time.Time, budget int) (string, bool) {
	header := fleetHeader(m, now, observed)
	room := budget - len(header) - 1 - len(DoorMapShortenedLine)
	if room < 0 {
		return truncBytes(header, budget), false
	}
	var bad, good []Door
	for _, door := range m.Doors {
		if !isDoorNotice(door) {
			good = append(good, door)
		} else {
			bad = append(bad, door)
		}
	}
	complete := true
	badLines := fitBadLines(bad, room-passNamesReserve(good))
	if badLines == nil {
		badLines = fitBadLines(bad, room)
	}
	if badLines == nil && len(bad) > 0 {
		complete = false
		for i, door := range bad {
			line := compactDoorLine(door, firstNonEmpty(door.Detail, doorUse(door)), badLineBytes)
			more := fmt.Sprintf(DoorMapMoreLinePrefix, len(bad)-i)
			if linesBytes(badLines)+len(line)+1+len(more)+1 > room {
				badLines = append(badLines, more)
				break
			}
			badLines = append(badLines, line)
		}
		if linesBytes(badLines) > room {
			badLines = []string{fmt.Sprintf(DoorMapMoreLinePrefix, len(bad))}
		}
	}
	room -= linesBytes(badLines)
	lines := append([]string{header}, badLines...)
	var jobs []string
	if room >= 240 {
		jobs = renderDoorJobs(m.Doors, min(room/3, 240))
	}
	lines = append(lines, shortPassLines(good, room-linesBytes(jobs))...)
	lines = append(lines, jobs...)
	lines = append(lines, DoorMapShortenedLine)
	return truncBytes(strings.Join(lines, "\n"), budget), complete
}

// fitBadLines serves every failing and human-only door at the widest cap that
// fits room, or nil when none does.
func fitBadLines(bad []Door, room int) []string {
	for _, width := range shortBadCaps {
		lines := make([]string, 0, len(bad))
		for _, door := range bad {
			lines = append(lines, compactDoorLine(door, firstNonEmpty(door.Detail, doorUse(door)), width))
		}
		if linesBytes(lines) <= room {
			return lines
		}
	}
	return nil
}

// passNamesReserve keeps room for the line of passing door names, so failing
// lines widen only into bytes the names do not need.
func passNamesReserve(good []Door) int {
	if len(good) == 0 {
		return 0
	}
	n := len("PASS:") + 1
	for _, door := range good {
		n += len(door.Name) + 1
	}
	if n > 400 {
		n = 400
	}
	return n
}

func compactDoorLine(d Door, recipe string, width int) string {
	status := strings.ToUpper(d.Status) + " "
	if len(status)+len(doorLabel(d)) > width {
		return status + truncBytes(d.Name, width-len(status))
	}
	return doorLineAtWidth(d, recipe, width)
}

// shortPassLines fits passing doors into room bytes: whole recipes when they
// all fit, recipes cut to an equal share when that share is useful, else one
// line of names.
func shortPassLines(good []Door, room int) []string {
	if len(good) == 0 || room <= 0 {
		return nil
	}
	whole := make([]string, 0, len(good))
	names := make([]string, 0, len(good))
	for _, door := range good {
		whole = append(whole, strings.ToUpper(door.Status)+" "+doorLabel(door)+": "+doorUse(door))
		name := door.Name
		if door.Status == StatusListed {
			name += " (listed)"
		}
		names = append(names, name)
	}
	if linesBytes(whole) <= room {
		return whole
	}
	if per := room/len(good) - 1; per >= 48 {
		if per > maxRecipeBytes {
			per = maxRecipeBytes
		}
		cut := make([]string, 0, len(good))
		for _, door := range good {
			cut = append(cut, compactDoorLine(door, doorUse(door), per))
		}
		if linesBytes(cut) <= room {
			return cut
		}
	}
	if room-1 < 40 {
		return nil
	}
	return []string{truncBytes(doorOptionsHeading(good)+strings.Join(names, " "), room-1)}
}

// linesBytes is the bytes lines take, one newline after each.
func linesBytes(lines []string) int {
	n := 0
	for _, line := range lines {
		n += len(line) + 1
	}
	return n
}
