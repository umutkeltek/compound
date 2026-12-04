package contract

import (
	"fmt"
	"regexp"
	"strings"
	"time"
	"unicode/utf8"

	"compound/internal/work"
)

const (
	pastAsksMax            = 3
	PastAsksMaxBytes       = 2400
	pastAskPassageMax      = 1400
	pastAskPassageMin      = 200
	pastAskWordsMax        = 250
	pastAskRowsShown       = 2
	pastAskRowStateMax     = 90
	pastAskReplyMax        = 180
	pastAskSameTextShare   = 0.8
	pastAskRelative        = 0.5
	pastAskQuotedLineBonus = 2
	pastAskQuoteWords      = 6
)

type SaidRow struct {
	Key   string `json:"key"`
	What  string `json:"what,omitempty"`
	State string `json:"state,omitempty"`
	Next  string `json:"next,omitempty"`
	Role  string `json:"role,omitempty"`
}

type SaidMessage struct {
	At         string    `json:"at"`
	Chat       string    `json:"chat,omitempty"`
	ChatRef    string    `json:"chat_ref,omitempty"`
	MessageRef string    `json:"message_ref,omitempty"`
	Text       string    `json:"text"`
	Owner      string    `json:"owner,omitempty"`
	Reply      string    `json:"reply,omitempty"`
	ReplyAt    string    `json:"reply_at,omitempty"`
	WorkIDs    []string  `json:"work_ids,omitempty"`
	Rows       []SaidRow `json:"rows,omitempty"`
}

type PastAsk struct {
	SaidMessage
	At    time.Time      `json:"-"`
	Words string         `json:"words"`
	Work  []FollowUpWork `json:"work,omitempty"`
}

type PastAsks struct {
	Task        string    `json:"task"`
	GeneratedAt string    `json:"generated_at,omitempty"`
	Searched    int       `json:"searched"`
	Stale       string    `json:"stale,omitempty"`
	Asks        []PastAsk `json:"asks"`
}

const pastAskThings = `(request|requests|ask|asks|question|questions|words|idea|ideas|requirement|requirements|instruction|instructions)`

var pastAskCue = regexp.MustCompile(`(?i)\b(i|we)\s+(had\s+|have\s+|already\s+)?(asked|said|wanted|requested|told|mentioned|wrote|meant)\b` +
	`|\bmy\s+(actual|original|earlier|previous|old|last|first)\s+` + pastAskThings + `\b` +
	`|\b(find|recover|recall|remember|where\s+is|what\s+happened\s+to|what\s+became\s+of)\s+(me\s+)?my\s+` + pastAskThings + `\b` +
	`|\b(what|did|when)\s+(did\s+)?i\s+(ask|say|want|request|tell)\b` +
	`|(^|[^\p{L}])(istemiştim|istedim|istediğim|söyledim|söylemiştim|söylediğim|sordum|sorduğum|demiştim|dedim)([^\p{L}]|$)`)

func PastAskCue(task string) bool {
	text := strings.TrimSpace(promptRecallText(task))
	return text != "" && !BareFollowUp(text) && pastAskCue.MatchString(text)
}

func PastAsksFor(homePath, task string, now time.Time) (PastAsks, bool) {
	if now.IsZero() {
		now = time.Now()
	}
	out := PastAsks{Task: strings.TrimSpace(promptRecallText(task))}
	record, err := LoadRecentAsks(homePath)
	if err != nil || record.Said == nil {
		return out, false
	}
	out.GeneratedAt = record.GeneratedAt
	if at, err := time.Parse(time.RFC3339, strings.TrimSpace(record.GeneratedAt)); err == nil && now.Sub(at) > followUpStaleAfter {
		out.Stale = fmt.Sprintf("the record of the user's messages is %d hours old (as of %s): a newer ask may be missing", int(now.Sub(at).Hours()), at.UTC().Format(followUpStampLayout))
	}
	query := briefTokens(out.Task)
	if len(query) == 0 {
		return out, true
	}
	type located struct {
		msg     int
		at      time.Time
		passage string
	}
	var docs []briefDoc
	where := map[string]located{}
	for i, msg := range record.Said {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(msg.At))
		if err != nil || now.Sub(at) > followUpWindow || at.After(now.Add(time.Hour)) {
			continue
		}
		out.Searched++
		var rowWords []string
		for _, row := range msg.Rows {
			rowWords = append(rowWords, row.What)
		}
		for j, passage := range saidPassages(msg.Text) {
			key := fmt.Sprintf("%d/%d", i, j)
			docs = append(docs, briefDoc{key: key, text: passage, body: strings.Join(rowWords, " "), seq: at.Unix()})
			where[key] = located{msg: i, at: at, passage: passage}
		}
	}
	minShared := (len(query) + 3) / 4
	if minShared < 2 {
		minShared = 2
	}
	ranked := rankBriefDocs(docs, query, briefRank{minShared: minShared, relative: pastAskRelative, noRare: true})
	seen := map[int]bool{}
	var kept []map[string]bool
	var store *work.Store
	for _, doc := range ranked {
		if len(out.Asks) == pastAsksMax {
			break
		}
		loc := where[doc.key]
		if seen[loc.msg] {
			continue
		}
		seen[loc.msg] = true
		tokens := briefTokens(loc.passage)
		if sameTextAsKept(tokens, kept) {
			continue
		}
		kept = append(kept, tokens)
		msg := record.Said[loc.msg]
		if len(msg.WorkIDs) > 0 && store == nil {
			if opened, err := work.OpenReadOnly(homePath); err == nil {
				store = opened
			}
		}
		msg.Rows = rowsForPassage(msg.Rows, loc.passage)
		out.Asks = append(out.Asks, PastAsk{SaidMessage: msg, At: loc.at, Words: pastAskWords(loc.passage, query, rowWhats(msg.Rows)), Work: followUpWork(store, msg.WorkIDs)})
	}
	return out, true
}

func rowsForPassage(rows []SaidRow, passage string) []SaidRow {
	var about, other []SaidRow
	for _, row := range rows {
		if rowQuotes(passage, []string{" " + strings.Join(followUpTokens(row.What), " ") + " "}) {
			about = append(about, row)
		} else {
			other = append(other, row)
		}
	}
	return append(about, other...)
}

func sameTextAsKept(tokens map[string]bool, kept []map[string]bool) bool {
	for _, other := range kept {
		both, either := 0, len(other)
		for token := range tokens {
			if other[token] {
				both++
			} else {
				either++
			}
		}
		if either > 0 && float64(both)/float64(either) >= pastAskSameTextShare {
			return true
		}
	}
	return false
}

func saidPassages(text string) []string {
	var out, cur []string
	size := 0
	flush := func() {
		if s := strings.TrimSpace(strings.Join(cur, "\n")); s != "" {
			out = append(out, s)
		}
		cur, size = cur[:0], 0
	}
	for _, line := range strings.Split(text, "\n") {
		trimmed := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(trimmed, "#") && size > 0:
			flush()
		case trimmed == "" && size >= pastAskPassageMin:
			flush()
			continue
		case size > 0 && size+len(line) > pastAskPassageMax:
			flush()
		}
		cur = append(cur, line)
		size += len(line) + 1
	}
	flush()
	var split []string
	for _, passage := range out {
		for len(passage) > pastAskPassageMax {
			cut := strings.LastIndex(passage[:pastAskPassageMax], ". ") + 1
			if cut < pastAskPassageMin {
				cut = pastAskPassageMax
				for cut > 0 && !utf8.RuneStart(passage[cut]) {
					cut--
				}
			}
			split = append(split, strings.TrimSpace(passage[:cut]))
			passage = strings.TrimSpace(passage[cut:])
		}
		if passage != "" {
			split = append(split, passage)
		}
	}
	return split
}

var pastAskSentenceEnd = regexp.MustCompile(`[.?!]\s+`)

func rowQuotes(line string, quoted []string) bool {
	words := followUpTokens(line)
	for i := 0; i+pastAskQuoteWords <= len(words); i++ {
		window := " " + strings.Join(words[i:i+pastAskQuoteWords], " ") + " "
		for _, what := range quoted {
			if strings.Contains(what, window) {
				return true
			}
		}
	}
	return false
}

func pastAskWords(passage string, query map[string]bool, rowWhats []string) string {
	var lines []string
	heading := ""
	for i, line := range strings.Split(passage, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		if i == 0 && strings.HasPrefix(line, "#") {
			heading = strings.TrimSpace(strings.TrimLeft(line, "#"))
			continue
		}
		line = strings.TrimSpace(strings.TrimLeft(line, "-*•"))
		if len(line) <= pastAskWordsMax {
			lines = append(lines, line)
			continue
		}
		at := 0
		for _, end := range pastAskSentenceEnd.FindAllStringIndex(line, -1) {
			lines = append(lines, strings.TrimSpace(line[at:end[1]]))
			at = end[1]
		}
		if rest := strings.TrimSpace(line[at:]); rest != "" {
			lines = append(lines, rest)
		}
	}
	var quoted []string
	for _, what := range rowWhats {
		if words := strings.Join(followUpTokens(what), " "); words != "" {
			quoted = append(quoted, " "+words+" ")
		}
	}
	shared := func(line string) int {
		n := 0
		for token := range briefTokens(line) {
			if query[token] {
				n++
			}
		}
		if rowQuotes(line, quoted) {
			n += pastAskQuotedLineBonus
		}
		return n
	}
	best, second := -1, -1
	for i, line := range lines {
		switch n := shared(line); {
		case best < 0 || n > shared(lines[best]):
			best, second = i, best
		case second < 0 || n > shared(lines[second]):
			second = i
		}
	}
	var picked []string
	if heading != "" {
		picked = append(picked, heading)
	}
	if best >= 0 {
		order := []int{best}
		if second >= 0 && shared(lines[second]) > 0 && len(heading)+len(lines[best])+len(lines[second]) <= pastAskWordsMax {
			if second < best {
				order = []int{second, best}
			} else {
				order = append(order, second)
			}
		}
		for _, i := range order {
			picked = append(picked, lines[i])
		}
	}
	return clip(sanitizeBriefText(strings.Join(picked, " … ")), pastAskWordsMax)
}

func (p PastAsks) Render() string {
	if len(p.Asks) == 0 {
		if p.Searched == 0 {
			return ""
		}
		line := fmt.Sprintf("No message the user typed in the last %d days shares enough words with this task to be the ask it means (%d searched).", int(followUpWindow.Hours()/24), p.Searched)
		if p.Stale != "" {
			line += " (Note: " + p.Stale + ".)"
		}
		return line
	}
	head := "Earlier asks of the user that share this task's words, best first (their own messages; open the chat or row before you rely on it):"
	blocks := make([][]string, len(p.Asks))
	replies := make([]string, len(p.Asks))
	for i, ask := range p.Asks {
		ref := ask.ChatRef
		if ask.MessageRef != "" {
			ref = strings.TrimSpace(ref + ", message " + ask.MessageRef)
		}
		block := []string{
			fmt.Sprintf("%d. Asked %s in chat %q%s", i+1, ask.At.UTC().Format(followUpStampLayout), followUpField(ask.Chat), followUpRef(ref)),
			fmt.Sprintf("   - The user's words: %q", ask.Words),
		}
		for j, row := range ask.Rows {
			if j == pastAskRowsShown {
				block = append(block, fmt.Sprintf("   - Also tracked as %d more row(s)", len(ask.Rows)-j))
				break
			}
			block = append(block, pastAskRowLine(row))
		}
		block = append(block, "   - Owner: "+pastAskOwner(ask))
		if reply := sanitizeBriefText(ask.Reply); reply != "" && len(ask.Rows) == 0 {
			when := ""
			if at, err := time.Parse(time.RFC3339, strings.TrimSpace(ask.ReplyAt)); err == nil {
				when = " (" + at.UTC().Format(followUpStampLayout) + ")"
			}
			replies[i] = fmt.Sprintf("   - Reply then%s: %q", when, clip(reply, pastAskReplyMax))
		}
		blocks[i] = block
	}
	tail := "Answer from ask 1 unless another fits the task better, and name which one you used. These are word matches, not proof: if none is what the task means, ask the user one short question."
	if p.Stale != "" {
		tail += " (Note: " + p.Stale + ".)"
	}
	assemble := func(asks, withReplies int) string {
		lines := []string{head}
		for i := 0; i < asks; i++ {
			lines = append(lines, blocks[i]...)
			if i < withReplies && replies[i] != "" {
				lines = append(lines, replies[i])
			}
		}
		return strings.Join(append(lines, tail), "\n")
	}
	for asks := len(blocks); asks > 0; asks-- {
		if out := assemble(asks, asks); len(out) <= PastAsksMaxBytes {
			return out
		}
		if out := assemble(asks, 1); len(out) <= PastAsksMaxBytes {
			return out
		}
	}
	return clip(assemble(1, 0), PastAsksMaxBytes)
}

func rowWhats(rows []SaidRow) []string {
	var out []string
	for _, row := range rows {
		out = append(out, row.What)
	}
	return out
}

func pastAskRowLine(row SaidRow) string {
	line := "   - Tracked as " + followUpField(row.Key)
	if role := followUpField(row.Role); role != "" {
		line += " (" + role + ")"
	}
	if state := clip(sanitizeBriefText(row.State), pastAskRowStateMax); state != "" {
		line += ", state: " + state
	}
	if next := sanitizeBriefText(row.Next); next != "" && strings.Trim(next, "-–— ") != "" && !strings.EqualFold(next, "none") {
		room := orientBriefLineMaxBytes - len(line) - len("; next step: \"\"")
		if room > 40 {
			line += fmt.Sprintf("; next step: %q", clip(next, room))
		}
	}
	return line
}

func pastAskOwner(ask PastAsk) string {
	owner := followUpField(ask.Owner)
	if owner == "" {
		owner = fmt.Sprintf("chat %q", followUpField(ask.Chat))
	}
	for _, w := range ask.Work {
		switch {
		case w.Missing:
			owner += "; work " + w.ID + " (no such work record here)"
		case w.Holder != "":
			owner += "; work " + w.ID + " is " + w.State + ", held by " + followUpField(w.Holder)
		case w.Owner != "":
			owner += "; work " + w.ID + " is " + w.State + ", owned by " + followUpField(w.Owner)
		default:
			owner += "; work " + w.ID + " is " + w.State
		}
	}
	return owner
}

func pastAskBriefLines(in OrientBriefInput) []string {
	if !PastAskCue(in.Input.Task) {
		return nil
	}
	asks, ok := PastAsksFor(in.HomePath, in.Input.Task, in.Now)
	if !ok {
		return nil
	}
	text := asks.Render()
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = clipBytes(line, orientBriefLineMaxBytes)
	}
	return append(lines, "")
}
