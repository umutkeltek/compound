package tooltopology

import (
	"compound/internal/machine"
	"errors"
	"fmt"
	"os"
	"sort"
	"strings"
	"time"
)

// ServeDoorMap returns the block a harness receives at session start. It never
// fails and never blocks on anything but one bounded file read. A missing
// snapshot serves nothing: a fresh install has no door report to build one from,
// so a request for one would be the first, unusable thing the agent reads. A
// corrupt or stale snapshot becomes a short visible notice, because a stale
// table would assert statuses nobody re-checked.
func ServeDoorMap(home string, now time.Time, ttl time.Duration) string {
	return LoadSessionDoorMap(home, now, ttl).Full()
}

// LoadSessionDoorMap reads the snapshot once and decides what a session start
// may serve from it: nothing, a short notice, or a fresh map.
func LoadSessionDoorMap(home string, now time.Time, ttl time.Duration) SessionDoorMap {
	if ttl <= 0 {
		ttl = DefaultDoorMapTTL
	}
	m, err := LoadDoorMap(home)
	if errors.Is(err, os.ErrNotExist) {
		return SessionDoorMap{}
	}
	if err != nil {
		return SessionDoorMap{notice: fitBlock("## Door map: snapshot unreadable (" + cleanField(err.Error(), 90) + "). Rebuild: `" + servedRefreshHint + "`.")}
	}
	age, basis, ok := observedAge(m, now)
	if !ok {
		return SessionDoorMap{notice: fitBlock("## Door map: snapshot has no usable timestamp; treat as unverified. Rebuild: `" + servedRefreshHint + "`.")}
	}
	if age > ttl {
		return SessionDoorMap{notice: fitBlock(fmt.Sprintf("## Door map STALE: %s old (door TTL %s). Statuses withheld because they may have flipped since (logins expire, devices unplug). Refresh: `%s --doctor-json <door-report>`; last full snapshot: `compound doors show`.",
			humanAge(age), humanAge(ttl), servedRefreshHint))}
	}
	m.fleet = machine.FleetLine(home, now)
	return SessionDoorMap{fresh: true, m: m, now: now, observed: basis}
}

// observedAge is how old the DOOR statuses are, falling back to the
// snapshot time when the doors section carries none.
func observedAge(m DoorMap, now time.Time) (time.Duration, time.Time, bool) {
	for _, ts := range []string{m.DoorsObservedAt, m.GeneratedAt} {
		if ts == "" {
			continue
		}
		if t, err := time.Parse(time.RFC3339, ts); err == nil {
			age := now.Sub(t)
			if age < 0 {
				age = 0
			}
			return age, t, true
		}
	}
	return 0, time.Time{}, false
}

func humanAge(d time.Duration) string {
	switch {
	case d < time.Minute:
		return "<1m"
	case d < time.Hour:
		return fmt.Sprintf("%dm", int(d.Minutes()))
	case d < 48*time.Hour:
		return fmt.Sprintf("%dh", int(d.Hours()))
	}
	return fmt.Sprintf("%dd", int(d.Hours()/24))
}

// Section byte budgets. They stay under MaxServedBytes; RenderDoorMap hands the
// rest to doors and models, and the final fitBlock cap is the backstop that
// makes the limit unconditional. Harness versions are not served: they are
// for `compound doors show`, not for acting on the machine.
// WiringHint is the one line that points a harness at how every harness is
// wired, so it asks instead of rediscovering it. It rides inside the block,
// so MaxServedBytes still caps the whole block.
const WiringHint = "Harness wiring: compound harness map; prove it live: compound harness check"

const (
	budgetHeader  = 110
	budgetDoors   = 2140
	budgetMCP     = 290
	budgetModels  = 150
	budgetChanged = 110
	// maxRecipeBytes caps one PASS line when the recipes do not all fit.
	maxRecipeBytes = 150
)

// RenderDoorMap renders the served block for a FRESH snapshot within MaxServedBytes.
// Pass one uses the base section budgets; whatever the cap has left over is then
// handed to the sections that lose the most information to truncation (door
// recipes and the launcher model list). If the enlarged render does not fit,
// the base render is served.
func RenderDoorMap(m DoorMap, now, observed time.Time) string {
	out := renderDoorMapWith(m, now, observed, 0, 0)
	slack := MaxServedBytes - len(out) - 8
	if slack <= 0 {
		return fitBlock(out)
	}
	if bigger := renderDoorMapWith(m, now, observed, slack, 0); len(bigger) <= MaxServedBytes {
		out = bigger
	} else {
		slack = 0
	}
	// A non-PASS line is cut at badLineBytes first. Bytes the cap still leaves
	// unused go to the cut ones, so a door's cause is not cut while room remains.
	// A line that becomes whole frees the rest of its share, so the share is
	// handed out again until no cut line can grow. A cut that lands after a
	// space can shift a line by a byte or two, so an overshoot halves the step.
	extra := 0
	for round := 0; round < 12; round++ {
		cut := cutNonPassDoors(m.Doors, badLineBytes+extra)
		if cut == 0 {
			break
		}
		step := (MaxServedBytes - len(out)) / cut
		for step > 0 {
			if grown := renderDoorMapWith(m, now, observed, slack, extra+step); len(grown) <= MaxServedBytes {
				out, extra = grown, extra+step
				break
			}
			step /= 2
		}
		if step == 0 {
			break
		}
	}
	return fitBlock(out)
}

func renderDoorMapWith(m DoorMap, now, observed time.Time, slack, badExtra int) string {
	var lines []string
	lines = append(lines, doorMapHeaderLine(now, observed))
	if m.fleet != "" {
		lines = append(lines, m.fleet)
	}
	lines = append(lines, WiringHint)
	jobs := renderDoorJobs(m.Doors, 960)
	lines = append(lines, jobs...)
	lines = append(lines, renderDoorLines(m.Doors, budgetDoors+slack/2-linesBytes(jobs), badExtra)...)
	if l := renderMCPLine(m.MCP, budgetMCP); l != "" {
		lines = append(lines, l)
	}
	if l := renderModelLine(m.Models, budgetModels+slack/2); l != "" {
		lines = append(lines, l)
	}
	if l := renderChangedLine(m.RecentChanges, now, budgetChanged); l != "" {
		lines = append(lines, l)
	}
	return strings.Join(lines, "\n")
}

// fitBlock is the unconditional cap.
func fitBlock(s string) string {
	if len(s) <= MaxServedBytes {
		return s
	}
	return truncBytes(s, MaxServedBytes)
}

// badLineBytes caps a non-PASS line in the base render.
const badLineBytes = 96

func doorLabel(d Door) string {
	version := truncBytes(d.Version, 48)
	check, checkErr := time.Parse(time.RFC3339Nano, d.LastCheckAt)
	proof, proofErr := time.Parse(time.RFC3339Nano, d.LastProofAt)
	var labels []string
	if version != "" {
		labels = append(labels, version)
	} else if proofErr == nil {
		labels = append(labels, "version unknown")
	}
	if checkErr == nil && (d.Status != StatusPass || !check.Equal(proof)) {
		labels = append(labels, "checked "+check.UTC().Format(time.DateOnly))
	}
	if proofErr == nil {
		label := "proof " + proof.UTC().Format(time.DateOnly)
		if d.ProofVersion != d.Version {
			shown := truncBytes(d.ProofVersion, 48)
			if shown == version {
				shown = "a different build"
			}
			label += " on " + shown
		}
		labels = append(labels, label)
	} else if version != "" && checkErr != nil && d.Status != StatusListed {
		labels = append(labels, "proof unknown")
	}
	if len(labels) == 0 {
		return d.Name
	}
	return fmt.Sprintf("%s [%s]", d.Name, strings.Join(labels, ", "))
}

func renderDoorJobs(doors []Door, budget int) []string {
	byJob := map[string][]string{}
	for _, door := range doors {
		for _, job := range door.Jobs {
			option := door.Name
			if door.Status != StatusPass {
				option += " (" + door.Status + ")"
			} else if door.JobScope != "" {
				option += " (" + door.JobScope + ")"
			}
			byJob[job] = append(byJob[job], option)
		}
	}
	var jobs []string
	for job := range byJob {
		jobs = append(jobs, job)
	}
	sort.Strings(jobs)
	var lines []string
	for _, job := range jobs {
		byJob[job] = uniqueStrings(byJob[job])
		sort.Strings(byJob[job])
		lines = append(lines, job+": "+strings.Join(byJob[job], ", "))
	}
	if budget <= 0 || len(strings.Join(lines, "\n")) <= budget {
		return lines
	}
	hint := "Full job options: compound doors show"
	room := budget - len(hint) - 1
	if room/len(lines) < 28 {
		return []string{hint}
	}
	for i, job := range jobs {
		lines[i] = job + ": " + joinCapped(byJob[job], room/len(lines)-len(job)-3)
	}
	return append(lines, hint)
}

func isDoorNotice(d Door) bool {
	return d.Status != StatusPass && d.Status != StatusListed
}

func doorUse(d Door) string {
	if d.UseStatus != "" && d.UseStatus != d.Status {
		return ""
	}
	return d.Use
}

func nonPassLine(d Door) string {
	return fmt.Sprintf("%s %s: %s", strings.ToUpper(d.Status), doorLabel(d), firstNonEmpty(d.Detail, doorUse(d)))
}

func doorLineAtWidth(d Door, recipe string, width int) string {
	label := strings.ToUpper(d.Status) + " " + doorLabel(d)
	if recipe == "" || len(label)+5 >= width {
		return label
	}
	return label + ": " + truncBytes(recipe, width-len(label)-2)
}

func cutNonPassDoors(doors []Door, limit int) int {
	n := 0
	for _, d := range doors {
		if isDoorNotice(d) && len(nonPassLine(d)) > limit {
			n++
		}
	}
	return n
}

// renderDoorLines sizes PASS recipes as if every non-PASS line were capped at
// badLineBytes; badExtra lets non-PASS lines grow past that cap afterwards.
func renderDoorLines(doors []Door, budget, badExtra int) []string {
	if len(doors) == 0 {
		return []string{"doors: none observed (no door report yet)"}
	}
	var bad, good []Door
	for _, d := range doors {
		if !isDoorNotice(d) {
			good = append(good, d)
		} else {
			bad = append(bad, d)
		}
	}
	var lines []string
	used := 0
	for _, d := range bad {
		recipe := firstNonEmpty(d.Detail, doorUse(d))
		used += len(doorLineAtWidth(d, recipe, badLineBytes)) + 1
		lines = append(lines, doorLineAtWidth(d, recipe, badLineBytes+badExtra))
	}
	if len(good) == 0 {
		return lines
	}
	room := budget - used
	// Every recipe whole when they all fit: an equal share would cut the long
	// ones while short ones leave bytes unused.
	whole := make([]string, 0, len(good))
	wholeBytes := 0
	for _, d := range good {
		whole = append(whole, strings.ToUpper(d.Status)+" "+doorLabel(d)+": "+doorUse(d))
		wholeBytes += len(whole[len(whole)-1]) + 1
	}
	if wholeBytes <= room {
		return append(lines, whole...)
	}
	var minimum int
	for _, d := range good {
		minimum += len(d.Status) + len(doorLabel(d)) + 2
	}
	if minimum <= room {
		extra := (room - minimum) / len(good)
		for _, d := range good {
			width := min(maxRecipeBytes, len(d.Status)+len(doorLabel(d))+1+extra)
			lines = append(lines, doorLineAtWidth(d, doorUse(d), width))
		}
		return lines
	}
	var proved, versioned, checked, remaining []Door
	for _, d := range good {
		switch {
		case d.LastProofAt != "":
			proved = append(proved, d)
		case d.Version != "":
			versioned = append(versioned, d)
		case d.LastCheckAt != "":
			checked = append(checked, d)
		default:
			remaining = append(remaining, d)
		}
	}
	if priority := append(append(proved, versioned...), checked...); len(priority) != 0 {
		const fullHint = "More doors: compound doors show"
		for i, d := range priority {
			line := doorLineAtWidth(d, "", 0)
			reserve := 0
			if i+1 < len(priority) || len(remaining) != 0 {
				reserve = len(fullHint) + 1
			}
			if len(line)+1+reserve > room {
				remaining = append(priority[i:], remaining...)
				break
			}
			lines = append(lines, line)
			room -= len(line) + 1
		}
		if len(remaining) != 0 && room > len(fullHint) {
			const namesPrefix = "More doors: "
			const namesSuffix = " (details: compound doors show)"
			names := make([]string, 0, len(remaining))
			for _, d := range remaining {
				names = append(names, d.Name)
			}
			if room > 65 {
				namesBudget := room - len(namesPrefix) - len(namesSuffix) - 1
				lines = append(lines, namesPrefix+truncBytes(joinCapped(names, namesBudget), namesBudget)+namesSuffix)
			} else {
				lines = append(lines, fullHint)
			}
		}
		return lines
	}
	per := 0
	if room > 0 {
		per = room/len(good) - 1
	}
	if per < 26 {
		names := make([]string, 0, len(good))
		for _, d := range good {
			name := doorLabel(d)
			if d.Status == StatusListed {
				name += " (listed)"
			}
			names = append(names, name)
		}
		return append(lines, truncBytes(doorOptionsHeading(good)+strings.Join(names, " ")+" (recipes: compound doors show)", maxInt(room, 40)))
	}
	if per > maxRecipeBytes {
		per = maxRecipeBytes
	}
	for _, d := range good {
		lines = append(lines, doorLineAtWidth(d, doorUse(d), per))
	}
	return lines
}

func doorOptionsHeading(doors []Door) string {
	for _, door := range doors {
		if door.Status == StatusListed {
			return "Options: "
		}
	}
	return "PASS: "
}

func renderMCPLine(sets []MCPSet, budget int) string {
	// A seat set ("family@home") is not served on its own: the block names the
	// seats whose list differs from their family's, and `compound harness check`
	// says how. Serving every seat would crowd out the families.
	family := map[string][]string{}
	var bases []MCPSet
	for _, s := range sets {
		if !strings.Contains(s.Harness, seatLabelSeparator) {
			bases = append(bases, s)
			family[s.Harness] = s.Servers
		}
	}
	differing := map[string][]string{}
	var fams []string
	for _, s := range sets {
		fam, seat, ok := strings.Cut(s.Harness, seatLabelSeparator)
		if ok && strings.Join(s.Servers, ",") != strings.Join(family[fam], ",") {
			if len(differing[fam]) == 0 {
				fams = append(fams, fam)
			}
			differing[fam] = append(differing[fam], seat)
		}
	}
	if len(bases) == 0 && len(fams) == 0 {
		return ""
	}
	suffix := ""
	for _, fam := range fams {
		suffix += "; " + fam + " seats differ: " + joinCapped(differing[fam], 60)
	}
	if suffix != "" {
		suffix += " (compound harness check)"
	}
	if len(bases) == 0 {
		return truncBytes("MCP:"+suffix, budget)
	}
	// Per-harness share keeps a 23-server bridge from crowding out the rest.
	share := (budget - len(suffix)) / len(bases)
	parts := make([]string, 0, len(bases))
	for _, s := range bases {
		parts = append(parts, fmt.Sprintf("%s[%s]", s.Harness, joinCapped(s.Servers, share-len(s.Harness)-3)))
	}
	return truncBytes("MCP: "+strings.Join(parts, " ")+suffix, budget)
}

func renderModelLine(ms []ModelLane, budget int) string {
	if len(ms) == 0 {
		return ""
	}
	parts := make([]string, 0, len(ms))
	for _, m := range ms {
		parts = append(parts, strings.TrimPrefix(m.Launcher, "claude-")+"="+m.Route)
	}
	return "Models: " + joinCapped(parts, budget-8)
}

func renderChangedLine(cs []Change, now time.Time, budget int) string {
	if len(cs) == 0 {
		return ""
	}
	sorted := append([]Change(nil), cs...)
	sort.SliceStable(sorted, func(i, j int) bool { return sorted[i].At > sorted[j].At })
	parts := make([]string, 0, len(sorted))
	for _, c := range sorted {
		age := ""
		if t, err := time.Parse(time.RFC3339, c.At); err == nil {
			age = " (" + humanAge(now.Sub(t)) + ")"
		}
		parts = append(parts, c.What+age)
	}
	return "Changed: " + joinCapped(parts, budget-9)
}

// joinCapped joins items with "," until the budget, then states how many were left out.
func joinCapped(items []string, budget int) string {
	if budget < 12 {
		budget = 12
	}
	var b strings.Builder
	for i, it := range items {
		sep := ""
		if i > 0 {
			sep = ","
		}
		tail := fmt.Sprintf(",+%d", len(items)-i)
		if b.Len()+len(sep)+len(it) > budget-len(tail) && i > 0 {
			b.WriteString(fmt.Sprintf(",+%d more", len(items)-i))
			return b.String()
		}
		if i == 0 && len(it) > budget {
			return truncBytes(it, budget)
		}
		b.WriteString(sep + it)
	}
	return b.String()
}

func maxInt(a, b int) int {
	if a > b {
		return a
	}
	return b
}
