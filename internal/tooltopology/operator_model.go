package tooltopology

import (
	"io"
	"path/filepath"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"
)

// Operator model: the operator's standing preferences and decisions, written
// once as private runtime state under COMPOUND_HOME and served to every
// harness at session start beside the door map, so no harness needs its own
// partial copy. It is never tracked in a repository.
const (
	// OperatorModelPath is the file, relative to COMPOUND_HOME.
	OperatorModelPath = "config/operator-model.md"
	// MaxOperatorModelBytes is the budget for background sections: past it
	// they are left out and named, while every rule section is served whole.
	// The hard ceiling on the whole session-start text is not this number: the
	// hook composes the text at runtime (ServeOperatorModelWithin gives the
	// model the room the ceiling leaves), and only there may late rule
	// sections give way.
	MaxOperatorModelBytes = 5120

	operatorModelHeader  = "## Operator model (private, from " + OperatorModelPath + ")"
	maxOperatorModelRead = 1 << 20
)

// ServeOperatorModel returns the operator-model block for a session start, or
// "" when the file is absent, unreadable or blank. Unlike the door map it is
// silent when missing: most installs never write one, so absence is the
// normal state, not a gap to announce. The output is a pure function of the
// file bytes.
func ServeOperatorModel(home string) string {
	return ServeOperatorModelWithin(home, 0)
}

// ServeOperatorModelWithin is ServeOperatorModel held to room bytes; room <= 0
// means no limit beyond MaxOperatorModelBytes for background sections.
func ServeOperatorModelWithin(home string, room int) string {
	if strings.TrimSpace(home) == "" {
		return ""
	}
	f, info, err := openRegularFile(filepath.Join(home, filepath.FromSlash(OperatorModelPath)))
	if err != nil {
		return ""
	}
	defer f.Close()
	data, err := io.ReadAll(io.LimitReader(f, maxOperatorModelRead))
	if err != nil {
		return ""
	}
	unread := info.Size() - int64(len(data))
	if unread < 0 {
		unread = 0
	}
	return renderOperatorModelWithin(string(data), unread, room)
}

// operatorModelSection is one "## " section of the model, or the text before
// the first one.
type operatorModelSection struct {
	heading string
	text    string
	rule    bool
}

// backgroundHeadingWords open a section heading that describes rather than
// rules: who he is, background, notes. Every other section, including one
// with a heading this list does not know, is a rule and is always served
// whole, so a miss serves more, never less.
var backgroundHeadingWords = []string{"who", "about", "background", "context", "notes", "history", "examples", "reference"}

func isBackgroundHeading(heading string) bool {
	words := strings.FieldsFunc(strings.ToLower(heading), func(r rune) bool {
		return !(r >= 'a' && r <= 'z')
	})
	if len(words) == 0 {
		return false
	}
	for _, w := range backgroundHeadingWords {
		if words[0] == w {
			return true
		}
	}
	return false
}

func splitOperatorModel(content string) []operatorModelSection {
	var out []operatorModelSection
	current := operatorModelSection{rule: true}
	for _, line := range strings.SplitAfter(content, "\n") {
		if strings.HasPrefix(line, "## ") {
			if current.text != "" {
				out = append(out, current)
			}
			heading := strings.TrimSpace(strings.TrimPrefix(line, "## "))
			current = operatorModelSection{heading: heading, rule: !isBackgroundHeading(heading)}
		}
		current.text += line
	}
	if current.text != "" {
		out = append(out, current)
	}
	return out
}

// renderOperatorModel trims trailing whitespace and serves the model whole
// when it fits MaxOperatorModelBytes. When it does not, it keeps every rule
// section (and the text before the first section) whole, adds background
// sections in file order while they fit, and names each section it left
// out, with its size, in one closing line. It never cuts inside a section.
// unread counts file bytes past the read limit; the closing line names them
// too.
func renderOperatorModel(raw string, unread int64) string {
	return renderOperatorModelWithin(raw, unread, 0)
}

// renderOperatorModelWithin is renderOperatorModel held to room bytes when room
// is positive: the whole block, closing line included, stays within room.
// Past whole sections, every heading stays and each rule is served whole or cut
// ("… [S.R]"); rules leave from the end only below operatorRuleMinOpening.
func renderOperatorModelWithin(raw string, unread int64, room int) string {
	content := strings.TrimRight(raw, " \t\r\n\v\f")
	if strings.TrimSpace(content) == "" {
		return ""
	}
	if len(content) <= MaxOperatorModelBytes && unread == 0 {
		if whole := operatorModelHeader + "\n" + content; room <= 0 || len(whole) <= room {
			return whole
		}
	}
	sections := splitOperatorModel(content)
	used := 0
	for _, section := range sections {
		if section.rule {
			used += len(section.text)
		}
	}
	keep := make([]bool, len(sections))
	for i, section := range sections {
		switch {
		case section.rule:
			keep[i] = true
		case used+len(section.text) <= MaxOperatorModelBytes:
			keep[i] = true
			used += len(section.text)
		}
	}
	out := renderKeptSections(sections, keep, -1, 0, unread, room)
	if room <= 0 || len(out) <= room {
		return out
	}
	return renderOperatorRulesWithin(content, unread, room)
}

// renderKeptSections serves the kept sections in file order, plus the first
// partBytes of section part when part >= 0, and names every section left out or
// cut, with its size, in one closing line.
func renderKeptSections(sections []operatorModelSection, keep []bool, part, partBytes int, unread int64, room int) string {
	var b strings.Builder
	var left []string
	ruleLeft := false
	for i, section := range sections {
		switch {
		case keep[i]:
			b.WriteString(section.text)
		case i == part && partBytes > 0:
			b.WriteString(section.text[:partBytes])
			left = append(left, strconv.Quote(section.heading)+" (cut after "+strconv.Itoa(partBytes)+" of "+strconv.Itoa(len(section.text))+" bytes)")
			ruleLeft = true
		default:
			left = append(left, strconv.Quote(section.heading)+" ("+strconv.Itoa(len(section.text))+" bytes)")
			ruleLeft = ruleLeft || section.rule
		}
	}
	out := operatorModelHeader + "\n" + strings.TrimRight(b.String(), " \t\r\n\v\f")
	if unread > 0 {
		left = append(left, strconv.FormatInt(unread, 10)+" bytes past the "+strconv.Itoa(maxOperatorModelRead)+"-byte read limit")
	}
	if len(left) == 0 {
		return out
	}
	limit := MaxOperatorModelBytes
	if ruleLeft && room > 0 {
		limit = room
	}
	return out + "\n(not served here, to keep the session start within " + strconv.Itoa(limit) +
		" bytes: " + strings.Join(left, ", ") + "; full text in " + OperatorModelPath + ")"
}

// ServeSessionStart is the one session-start payload every harness receives:
// the operator model first, then the door map, one blank line apart when both
// exist. The operator's rules lead because a harness may keep only the start
// of a long hook output. `compound doors serve` and the full-pack session start
// call it, so a lane that only gets `doors serve` (no session hook) still
// receives the operator model; the on-demand session start composes the same
// parts within its ceiling (internal/hook composeSessionStart).
func ServeSessionStart(home string, now time.Time, ttl time.Duration) string {
	doorMap := ServeDoorMap(home, now, ttl)
	if model := ServeOperatorModel(home); model != "" && doorMap != "" {
		return model + "\n\n" + doorMap
	} else if model != "" {
		return model
	}
	return doorMap
}

type OperatorRule struct {
	Section int
	Number  int
	Heading string
	Text    string
}

func (r OperatorRule) Address() string {
	return strconv.Itoa(r.Section) + "." + strconv.Itoa(r.Number)
}

func (r OperatorRule) marker() string {
	marker, _ := ruleMarker(r.Text)
	return marker
}

func (r OperatorRule) Body() string {
	_, rest := ruleMarker(r.Text)
	return strings.Join(strings.Fields(rest), " ")
}

func OperatorRules(content string) []OperatorRule {
	_, rules := parseOperatorModel(content)
	return rules
}

type operatorModelLine struct {
	heading string
	rule    int
}

func parseOperatorModel(content string) ([]operatorModelLine, []OperatorRule) {
	var lines []operatorModelLine
	var rules []OperatorRule
	section, number, heading, open, comment := 0, 0, "", -1, false
	headings, scanErr := scanRulesHeadings(content)
	byOffset := make(map[int]rulesHeading, len(headings))
	for _, h := range headings {
		if h.level > 0 {
			byOffset[h.start] = h
		}
	}
	offset := 0
	for _, raw := range strings.Split(content, "\n") {
		line := strings.TrimRight(raw, " \t\r")
		trimmed := strings.TrimSpace(line)
		h := byOffset[offset]
		offset += len(raw) + 1
		if scanErr != nil {
			h.level = rulesHeadingLevel(line)
			h.title = strings.TrimSpace(strings.TrimLeft(line, "#"))
		}
		switch {
		case comment && (h.level == 0 || scanErr != nil):
			comment = !strings.Contains(trimmed, "-->")
			open = -1
		case strings.HasPrefix(trimmed, "<!--"):
			comment = !strings.Contains(trimmed[len("<!--"):], "-->")
			open = -1
		case trimmed == "":
			open = -1
		case h.level > 0:
			comment = false
			if h.level == 2 {
				section, number = section+1, 0
				heading = h.title
			}
			lines = append(lines, operatorModelLine{heading: line, rule: -1})
			open = -1
		case open >= 0 && !startsRule(line):
			rules[open].Text += "\n" + line
		default:
			number++
			rules = append(rules, OperatorRule{Section: section, Number: number, Heading: heading, Text: line})
			open = len(rules) - 1
			lines = append(lines, operatorModelLine{rule: open})
		}
	}
	return lines, rules
}

func startsRule(line string) bool {
	marker, _ := ruleMarker(line)
	return marker != ""
}

func ruleMarker(text string) (marker, rest string) {
	if len(text) >= 2 && strings.IndexByte("-*+", text[0]) >= 0 && text[1] == ' ' {
		return text[:2], text[2:]
	}
	digits := 0
	for digits < len(text) && digits < 9 && text[digits] >= '0' && text[digits] <= '9' {
		digits++
	}
	if digits > 0 && digits+1 < len(text) && (text[digits] == '.' || text[digits] == ')') && text[digits+1] == ' ' {
		return text[:digits+2], text[digits+2:]
	}
	return "", text
}

const operatorRuleMinOpening = 60

func renderOperatorRulesWithin(content string, unread int64, room int) string {
	lines, rules := parseOperatorModel(content)
	longest := operatorRuleMinOpening
	for _, rule := range rules {
		if n := len(rule.Body()); n > longest {
			longest = n
		}
	}
	fits := func(limit, served int) (string, bool) {
		out := renderRuleOpenings(lines, rules, limit, served, unread)
		return out, len(out) <= room
	}
	if out, ok := fits(longest, len(rules)); ok {
		return out
	}
	best := ""
	for lo, hi := operatorRuleMinOpening, longest-1; lo <= hi; {
		mid := lo + (hi-lo)/2
		if out, ok := fits(mid, len(rules)); ok {
			best, lo = out, mid+1
		} else {
			hi = mid - 1
		}
	}
	if best != "" {
		return best
	}
	best, _ = fits(operatorRuleMinOpening, 0)
	served := 0
	for lo, hi := 1, len(rules)-1; lo <= hi; {
		mid := lo + (hi-lo)/2
		if out, ok := fits(operatorRuleMinOpening, mid); ok {
			best, served, lo = out, mid, mid+1
		} else {
			hi = mid - 1
		}
	}
	// One more rule can shorten the "not served" list by more than it costs,
	// so the size is not monotonic in the count: try the next few counts too.
	for n := served + 1; n < len(rules) && n <= served+operatorRuleCountSlack; n++ {
		if out, ok := fits(operatorRuleMinOpening, n); ok {
			best = out
		}
	}
	return best
}

const operatorRuleCountSlack = 4

func renderRuleOpenings(lines []operatorModelLine, rules []OperatorRule, limit, served int, unread int64) string {
	var b strings.Builder
	b.WriteString(operatorModelHeader)
	firstCut := ""
	for _, line := range lines {
		if line.rule < 0 {
			b.WriteString("\n" + line.heading)
			continue
		}
		if line.rule >= served {
			continue
		}
		rule := rules[line.rule]
		opening, cut := ruleOpening(rule.Body(), limit)
		b.WriteString("\n" + rule.marker() + opening)
		if cut {
			b.WriteString("… [" + rule.Address() + "]")
			if firstCut == "" {
				firstCut = rule.Address()
			}
		}
	}
	b.WriteString("\n(")
	if firstCut != "" {
		b.WriteString("Rules are cut to fit the session start: one ending in \"… [" + firstCut + "]\" goes on; `compound rules show " +
			firstCut + "` prints that rule whole and `compound rules show` all of them. ")
	}
	if served < len(rules) {
		b.WriteString("Not served here, for lack of room: rules " + ruleRanges(rules[served:]) + ". ")
	}
	if unread > 0 {
		b.WriteString(strconv.FormatInt(unread, 10) + " bytes past the " + strconv.Itoa(maxOperatorModelRead) + "-byte read limit are not read. ")
	}
	b.WriteString("Full text in " + OperatorModelPath + ".)")
	return b.String()
}

func ruleRanges(rules []OperatorRule) string {
	var parts []string
	for i := 0; i < len(rules); {
		j := i
		for j+1 < len(rules) && rules[j+1].Section == rules[i].Section {
			j++
		}
		part := rules[i].Address()
		if j > i {
			part += "-" + rules[j].Address()
		}
		parts = append(parts, part)
		i = j + 1
	}
	return strings.Join(parts, ", ")
}

func ruleOpening(body string, limit int) (string, bool) {
	if len(body) <= limit {
		return body, false
	}
	cut := limit
	for cut > 0 && !utf8.RuneStart(body[cut]) {
		cut--
	}
	s := body[:cut]
	if end := lastSentenceEnd(s); end >= len(s)*2/3 {
		s = s[:end]
	} else if space := strings.LastIndexByte(s, ' '); space >= len(s)/2 {
		s = s[:space]
	}
	if trimmed := strings.TrimRight(s, " ,;:(-–—"); trimmed != "" {
		s = trimmed
	}
	return s, true
}

func lastSentenceEnd(s string) int {
	for i := len(s) - 2; i >= 0; i-- {
		if strings.IndexByte(".!?;", s[i]) >= 0 && s[i+1] == ' ' {
			return i + 1
		}
	}
	return -1
}
