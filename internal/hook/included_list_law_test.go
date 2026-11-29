package hook

import (
	"strconv"
	"strings"
	"testing"
	"unicode/utf8"

	"compound/internal/envelope"
)

const hlawUnlimitedBudget = 1 << 30

func hlawGenerateIncludedRefs(c *hlawCase) []envelope.IncludedRef {
	classes := []string{"source", "runtime", "generated", "evidence", "review", "private_overlay"}
	statuses := []string{"current", "stale", "superseded", "retired"}
	refs := make([]envelope.IncludedRef, c.rng.IntN(13))
	for i := range refs {
		reason := c.pick("", "", c.token(1, 12), c.token(20, 80), c.token(120, 400), "keep trust=first "+c.token(1, 20), "café → raison … "+c.token(1, 30))
		refs[i] = envelope.IncludedRef{
			Ref:         c.pick("decision://", "capability://", "note://", "skill://", "entry://", "docs/") + "ref-" + strconv.Itoa(i) + "-" + c.pick(c.token(1, 6), c.token(20, 60)),
			SourceClass: classes[c.rng.IntN(len(classes))],
			Status:      statuses[c.rng.IntN(len(statuses))],
			Confidence:  []float64{0, 0.59, 0.6, 0.75, 1, float64(c.rng.IntN(101)) / 100}[c.rng.IntN(6)],
			Reason:      reason,
		}
	}
	return refs
}

func hlawIncludedLimit(c *hlawCase, fullRunes int) int {
	fixed := []int{0, 1, 13, 100, 143, 200, 504, 904, 1004, 1100, 1105, 1500}
	switch c.rng.IntN(8) {
	case 0:
		return fullRunes
	case 1:
		return max(0, fullRunes+c.rng.IntN(7)-3)
	case 2:
		return max(0, fullRunes-includedOmissionReserve+c.rng.IntN(13)-6)
	case 3:
		return fixed[c.rng.IntN(len(fixed))]
	default:
		return c.rng.IntN(fullRunes + 301)
	}
}

func hlawIncludedHeading() string {
	var b strings.Builder
	writeIncludedList(&b, nil, hlawUnlimitedBudget)
	out := b.String()
	return out[:strings.Index(out, "- ")]
}

func hlawIncludedFixedText() string {
	var b strings.Builder
	writeIncludedList(&b, []envelope.IncludedRef{{Ref: "x", SourceClass: "source", Status: "current", Confidence: 1}}, hlawUnlimitedBudget)
	out := b.String()
	return out[:strings.Index(out, "- `")]
}

func hlawIncludedField(s string) string {
	return strings.ReplaceAll(strings.TrimSpace(s), "trust=", "trust_")
}

func hlawIncludedDemoted(ref envelope.IncludedRef) bool {
	if strings.TrimSpace(ref.Status) != "current" {
		return true
	}
	if class := strings.TrimSpace(ref.SourceClass); class != "source" && class != "runtime" {
		return true
	}
	return ref.Confidence < 0.6
}

func hlawIncludedHead(ref envelope.IncludedRef) string {
	var line strings.Builder
	line.WriteString("- `" + hlawIncludedField(ref.Ref) + "`")
	if hlawIncludedDemoted(ref) {
		line.WriteString(" " + includedRefTrustMarker)
	}
	line.WriteString(" source=" + hlawIncludedField(ref.SourceClass) + " status=" + hlawIncludedField(ref.Status) + " confidence=" + strconv.FormatFloat(ref.Confidence, 'f', 2, 64) + " reason=")
	return line.String()
}

func hlawIncludedTail(ref envelope.IncludedRef) string {
	if strings.HasPrefix(ref.Ref, "capability://") {
		return " [offer, not execution]\n"
	}
	return "\n"
}

func hlawIncludedReasonIsWholeOrMarked(ref envelope.IncludedRef, shown string) bool {
	full := hlawIncludedField(ref.Reason)
	marked := strings.TrimSuffix(shown, "…[elided]")
	switch {
	case full == "":
		return shown == ""
	case shown == full, shown == "…[elided]":
		return true
	case strings.HasSuffix(shown, "…[elided]"):
		return strings.HasPrefix(full, marked)
	}
	return false
}

func hlawIncludedLineIsWhole(ref envelope.IncludedRef, line string) bool {
	if !strings.HasSuffix(line, "\n") || strings.Count(line, "\n") != 1 {
		return false
	}
	head, tail := hlawIncludedHead(ref), hlawIncludedTail(ref)
	if !strings.HasPrefix(line, head) || !strings.HasSuffix(line, tail) {
		return false
	}
	return hlawIncludedReasonIsWholeOrMarked(ref, strings.TrimSuffix(strings.TrimPrefix(line, head), tail))
}

func (c *hlawCase) includedShown(refs []envelope.IncludedRef, out, fixed, heading string) ([]int, int) {
	c.t.Helper()
	if len(refs) == 0 {
		if out != heading+"- none\n" {
			c.fatalf("an empty pack rendered %q", out)
		}
		return nil, 0
	}
	if !strings.HasPrefix(out, fixed) {
		c.fatalf("section does not start with its fixed text: %q", out)
	}
	parts := strings.SplitAfter(strings.TrimPrefix(out, fixed), "\n")
	if len(parts) < 2 || parts[len(parts)-1] != "" {
		c.fatalf("the last line is not terminated by a newline: %q", out)
	}
	parts = parts[:len(parts)-1]
	reported := 0
	fields := strings.Fields(strings.TrimSuffix(parts[len(parts)-1], "\n"))
	if len(fields) > 2 && fields[0] == "-" && fields[2] == "more" {
		count, err := strconv.Atoi(fields[1])
		if err != nil || count <= 0 {
			c.fatalf("omission line does not name a positive count: %q", parts[len(parts)-1])
		}
		reported = count
		parts = parts[:len(parts)-1]
	}
	var shown []int
	previous := -1
	for _, line := range parts {
		match := -1
		for j := previous + 1; j < len(refs); j++ {
			if hlawIncludedLineIsWhole(refs[j], line) {
				match = j
				break
			}
		}
		if match < 0 {
			c.fatalf("line %q is a severed or reordered ref, or the identity of no remaining ref; output:\n%s", line, out)
		}
		shown = append(shown, match)
		previous = match
	}
	return shown, reported
}

func hlawIncludedIsSource(ref envelope.IncludedRef) bool {
	return strings.TrimSpace(ref.SourceClass) == "source"
}

func TestLaw_IncludedList_WholeRefsWithinBudgetAndExactOmissionCount(t *testing.T) {
	c := hlawStart(t)
	heading := hlawIncludedHeading()
	fixed := hlawIncludedFixedText()
	fixedRunes := utf8.RuneCountInString(fixed)
	for i := 0; i < c.iterations(3000); i++ {
		refs := hlawGenerateIncludedRefs(c)
		full := hlawRenderIncludedList(refs, hlawUnlimitedBudget)
		fullShown, fullReported := c.includedShown(refs, full, fixed, heading)
		if len(fullShown)+fullReported != len(refs) {
			c.fatalf("unlimited budget: %d shown and %d reported omitted for %d refs", len(fullShown), fullReported, len(refs))
		}
		served := map[int]bool{}
		for _, index := range fullShown {
			served[index] = true
		}
		for d, ref := range refs {
			if served[d] || hlawIncludedIsSource(ref) {
				continue
			}
			for _, index := range fullShown {
				if hlawIncludedIsSource(refs[index]) {
					c.fatalf("unlimited budget left out the runtime ref %q while serving the tracked-source ref %q; refs=%+v", ref.Ref, refs[index].Ref, refs)
				}
			}
		}
		limit := hlawIncludedLimit(c, utf8.RuneCountInString(full))
		out := hlawRenderIncludedList(refs, limit)
		shown, reported := c.includedShown(refs, out, fixed, heading)
		if runes := utf8.RuneCountInString(out); runes > max(limit, fixedRunes+includedOmissionReserve) {
			c.fatalf("limit=%d: the Included section is %d runes; refs=%+v\noutput:\n%s", limit, runes, refs, out)
		}
		if len(shown)+reported != len(refs) || (reported > 0) != (len(shown) < len(refs)) {
			c.fatalf("limit=%d: %d refs shown and %d reported omitted for %d refs; output:\n%s", limit, len(shown), reported, len(refs), out)
		}
		if len(refs) <= maxInjectionIncludedRefs && utf8.RuneCountInString(full) <= limit && out != full {
			c.fatalf("limit=%d: a pack that fits its limit was not rendered losslessly; full:\n%s\ngot:\n%s", limit, full, out)
		}
		served = map[int]bool{}
		for _, index := range shown {
			served[index] = true
		}
		for d, ref := range refs {
			if served[d] || hlawIncludedIsSource(ref) {
				continue
			}
			for e := d + 1; e < len(refs); e++ {
				if served[e] && !hlawIncludedIsSource(refs[e]) {
					c.fatalf("limit=%d: the runtime ref %q was left out while the later runtime ref %q is served; refs=%+v\noutput:\n%s", limit, ref.Ref, refs[e].Ref, refs, out)
				}
			}
		}
	}
}

func hlawRenderIncludedList(refs []envelope.IncludedRef, limit int) string {
	var b strings.Builder
	writeIncludedList(&b, refs, limit)
	return b.String()
}
