package contract

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"compound/internal/envelope"
	"compound/internal/machine"
	"compound/internal/mem"
	"compound/internal/work"
)

// `compound orient --brief` serves the same materialized ContextPack as plain
// text an agent can read in one glance. The full pack measured 57-77 KB on
// 2026-11-10 and agents used about 3% of its items (pack hit rate, 2026-11-03),
// so the brief leads with the checkout's own facts and keeps four short
// sections. The pack is still materialized and recorded; the brief only
// changes what is printed. The facts come from the projection when it has an
// entry for the checkout, and from Compound's own records when it has none
// (orient_brief_native.go).

// OrientBriefMaxBytes is the hard cap on the whole brief, footer included.
const OrientBriefMaxBytes = 7500

// RepoBriefsRelPath is the optional per-checkout fact projection under
// COMPOUND_HOME. Any private tool may write it; Compound only reads it.
const RepoBriefsRelPath = "state/repo-briefs.json"

const (
	orientBriefMemoryLimit     = 5
	orientBriefOfferLimit      = 5
	orientBriefFactLineLimit   = 12
	orientBriefLineMaxBytes    = 300
	orientBriefTitleMaxBytes   = 120
	orientBriefCommandMax      = 1200
	orientBriefStaleAfter      = 36 * time.Hour
	repoBriefsMaxFileBytes     = 4 << 20
	orientBriefTruncatedLine   = "(brief cut at the size cap; the full pack has the rest)"
	orientBriefControlPlane    = "control-plane"
	orientBriefNoFactsSuffix   = "no sessions recorded for this checkout yet"
	orientBriefTaskPlaceholder = "<same task>"
	orientBriefStampLayout     = "2006-01-02 15:04 UTC"
	orientBriefNotesHeader     = "Notes for this task (open the file in "
)

// RepoBrief is one checkout's facts in the projection: the repository root it
// covers, a display title, and short fact lines, most important first.
type RepoBrief struct {
	RepoRoot string   `json:"repo_root"`
	Title    string   `json:"title"`
	Lines    []string `json:"lines"`
}

// RepoBriefs is the projection file. GeneratedAt lets the brief say how old
// the facts are; the projection is evidence, not authority.
type RepoBriefs struct {
	SchemaVersion string      `json:"schema_version,omitempty"`
	GeneratedAt   string      `json:"generated_at,omitempty"`
	Briefs        []RepoBrief `json:"briefs"`
}

// OrientBriefInput is everything the brief renders from. Pack is the pack
// orient already materialized and recorded for the same Input.
type OrientBriefInput struct {
	HomePath    string
	Input       Input
	Pack        envelope.ContextPack
	FullCommand string
	Now         time.Time
	// Recall is the memory the brief serves. Nil loads it from HomePath
	// (LoadOrientBriefRecallWith): the current memory view and the note folders.
	Recall *OrientBriefRecall
	// MemoryView is the memory read the pack was built from; the brief
	// reuses it instead of reading the ledger a second time. Nil reads it.
	MemoryView *mem.CurrentView
	// Meaning is the task's query vector being computed (nil: word match
	// only). See orient_brief_meaning.go.
	Meaning *OrientBriefMeaning
	// Picker is the note picker request started for this brief (nil: no
	// picker). See orient_brief_picker.go.
	Picker *OrientBriefPicker
	Facets []string
}

// RenderOrientBrief returns the plain-text brief, never longer than
// OrientBriefMaxBytes. Order: repo facts, task-matched memory, capability
// offers, then one line naming the command for the full pack.
func RenderOrientBrief(in OrientBriefInput) string {
	brief, _ := RenderOrientBriefServed(in)
	return brief
}

func RenderOrientBriefServed(in OrientBriefInput) (string, OrientBriefServed) {
	var body []string
	body = append(body, followUpBriefLines(in)...)
	body = append(body, pastAskBriefLines(in)...)
	body = append(body, orientBriefFacts(in)...)
	factLines := len(body)
	if line := machine.FleetLine(in.HomePath, in.Now); line != "" {
		body = append(body, line)
	}
	body = append(body, "")
	if words := MatchingOperatorWords(in.HomePath, in.Input.Task, in.Now); words != "" {
		body = append(body, strings.Split(words, "\n")...)
		body = append(body, "")
	}
	recall := in.Recall
	if recall == nil {
		loaded := loadOrientBriefRecall(in.HomePath, in.Input, in.Pack, in.Now, in.MemoryView, in.Meaning, in.Picker, in.Facets)
		recall = &loaded
	}
	facts := body
	memory := orientBriefMemory(in.Input, in.Pack, *recall)
	// With the note picker's list, the cap is first fitted to the list
	// words and meaning chose, so every other line gives way exactly as it
	// would without the picker; the picked notes then take the room left.
	baseNotes := recall.Notes
	if recall.NotesBeforePicker != nil {
		baseNotes = recall.NotesBeforePicker
	}
	keptNotes := len(baseNotes)
	notes := orientBriefNotes(baseNotes)
	offers := orientBriefOffers(in.Pack)
	knowledge := orientBriefKnowledge(recall.Knowledge)
	knowledgeRoom := 0
	for _, line := range knowledge {
		knowledgeRoom += len(line) + 1
	}
	if knowledgeRoom > 0 {
		knowledgeRoom++
	}

	footer := orientBriefFooter(in)
	budget := OrientBriefMaxBytes - orientBriefKnowledgeMaxBytes - len(footer) - 1
	size := func(lines []string) int {
		n := 0
		for _, line := range lines {
			n += len(line) + 1
		}
		return n
	}
	overWith := func(memory, notes []string) bool {
		return size(facts)+size(memory)+1+size(notes)+1+size(offers)+1 > budget-len(orientBriefTruncatedLine)-1
	}
	over := func() bool { return overWith(memory, notes) }
	// Notes give way before the first offers do: drop the lowest-ranked
	// notes until the facts, memory, remaining notes and offers fit. The
	// best orientBriefNoteFloor notes hold their place while a lower
	// memory line (a tried-and-failed item, a second lesson, a third
	// rule) can give way instead; his decisions never give way here.
	for keptNotes > orientBriefNoteFloor && over() {
		keptNotes--
		notes = orientBriefNotes(baseNotes[:keptNotes])
	}
	for over() {
		trimmed, ok := dropLowestMemoryLine(memory)
		if !ok {
			break
		}
		memory = trimmed
	}
	for keptNotes > 0 && over() {
		keptNotes-- // the notes are best first: the lowest-ranked one goes
		notes = orientBriefNotes(baseNotes[:keptNotes])
	}
	shown := baseNotes[:keptNotes]
	if recall.NotesBeforePicker != nil {
		shown = fitPickedNotes(recall.Notes, baseNotes, baseNotes[:keptNotes], func(trial []BriefNote) bool {
			return !overWith(memory, orientBriefNotes(trial))
		})
		notes = orientBriefNotes(shown)
	}
	// The picker's notice is the first line to give way: at the cap it is
	// left out rather than cost a note or a memory line.
	if recall.PickerOff != "" {
		if withNotice := withPickerNotice(memory, recall.PickerOff); !overWith(withNotice, notes) {
			memory = withNotice
		}
	}
	body = append(body, memory...)
	body = append(body, "")
	if len(knowledge) > 0 {
		body = append(body, knowledge...)
		body = append(body, "")
	}
	notesAt := len(body)
	if len(notes) > 0 {
		body = append(body, notes...)
		body = append(body, "")
	}
	body = append(body, offers...)
	body = append(body, "")
	body = withNoteCorrections(body, notes, offers, recall.NoteCorrections, budget+knowledgeRoom-len(orientBriefTruncatedLine)-1)
	if handoff := orientBriefHandoff(in); len(handoff) > 0 && size(body)+size(handoff) <= budget+knowledgeRoom-len(orientBriefTruncatedLine)-1 {
		body = slices.Insert(body, factLines, handoff...)
		notesAt += len(handoff)
	}
	room := budget + knowledgeRoom - len(orientBriefTruncatedLine) - 1
	var named []BriefNote
	if free := OrientBriefMaxBytes - len(footer) - len(orientBriefTruncatedLine) - 2 - size(body); size(body) <= room {
		var line string
		if line, named = namedNotesLine(unshownPicks(*recall, shown), shown, free-2); line != "" {
			body = withNamedNotes(body, notesAt, len(notes), line)
			room = max(room, size(body))
		}
	}
	var b strings.Builder
	written := 0
	for _, line := range body {
		if b.Len()+len(line)+1 > room {
			b.WriteString(orientBriefTruncatedLine + "\n")
			break
		}
		b.WriteString(line + "\n")
		written++
	}
	b.WriteString(footer + "\n")
	served := orientBriefServed(*recall, shown, body[:written], written-notesAt)
	served.Named = named
	served.Knowledge, served.KnowledgeBytes = knowledgeServed(recall.Knowledge, body[:written])
	served.KnowledgeMS, served.KnowledgeCandidates = recall.KnowledgeMS, recall.KnowledgeCandidates
	served.KnowledgeProblems, served.KnowledgeTimedOut = recall.KnowledgeProblems, recall.KnowledgeTimedOut
	served.TaskFacets = recall.KnowledgeTaskFacets
	return b.String(), served
}

func orientBriefFacts(in OrientBriefInput) []string {
	kind := strings.TrimSpace(in.Input.RepoKind)
	if kind == "" {
		kind = defaultRepoKind
	}
	repoName := filepath.Base(filepath.Clean(strings.TrimSpace(in.Input.Cwd)))
	briefs, err := LoadRepoBriefs(in.HomePath)
	if err != nil {
		return []string{
			briefLine(repoName) + " (" + kind + " repo)",
			briefLine("Repo facts unavailable: " + err.Error()),
		}
	}
	match, ok := MatchRepoBrief(briefs, in.Input.Cwd)
	if !ok {
		return orientBriefNativeFacts(in, briefLine(repoName)+" ("+kind+" repo)")
	}
	title := clipBytes(sanitizeBriefText(match.Title), orientBriefTitleMaxBytes)
	if title == "" {
		title = briefLine(repoName)
	}
	lines := []string{title + " (" + kind + " repo)"}
	facts := withoutClosedUnfinished(in.HomePath, match.Lines)
	for i, line := range facts {
		if i == orientBriefFactLineLimit {
			lines = append(lines, fmt.Sprintf("- (+%d more fact lines in %s)", len(facts)-i, RepoBriefsRelPath))
			break
		}
		if text := briefLine(line); text != "" {
			lines = append(lines, "- "+text)
		}
	}
	lines = append(lines, briefLine(repoBriefsAge(briefs.GeneratedAt, in.Now)))
	return lines
}

const orientBriefUnfinishedPrefix = "Unfinished here: "

func withoutClosedUnfinished(homePath string, lines []string) []string {
	var store *work.Store
	opened := false
	out := make([]string, 0, len(lines))
	for _, line := range lines {
		id := unfinishedWorkID(line)
		if id != "" && !opened {
			opened = true
			store, _ = work.OpenReadOnly(homePath)
		}
		if id != "" && store != nil {
			if w, err := store.Get(id); err == nil && envelope.IsTerminalWorkState(w.State) {
				continue
			}
		}
		out = append(out, line)
	}
	return out
}

func unfinishedWorkID(line string) string {
	line = strings.TrimSpace(line)
	if !strings.HasPrefix(line, orientBriefUnfinishedPrefix) || !strings.HasSuffix(line, "]") {
		return ""
	}
	open := strings.LastIndex(line, "[")
	if open < 0 {
		return ""
	}
	id := line[open+1 : len(line)-1]
	if !strings.HasPrefix(id, "work_") || strings.ContainsAny(id, " /\\[") {
		return ""
	}
	return id
}

func repoBriefsAge(generatedAt string, now time.Time) string {
	at, err := time.Parse(time.RFC3339, strings.TrimSpace(generatedAt))
	if err != nil {
		return "(facts from " + RepoBriefsRelPath + ", generation time unknown)"
	}
	age := now.Sub(at)
	stamp := at.UTC().Format(orientBriefStampLayout)
	if age > orientBriefStaleAfter {
		return fmt.Sprintf("(facts from %s as of %s: STALE, %d days old)", RepoBriefsRelPath, stamp, int(age.Hours()/24))
	}
	return "(facts from " + RepoBriefsRelPath + " as of " + stamp + ")"
}

// LoadRepoBriefs reads the optional projection. A missing file is not an
// error and returns no briefs; an unreadable or malformed one is an error the
// brief prints, so absence and breakage never look the same.
func LoadRepoBriefs(homePath string) (RepoBriefs, error) {
	if strings.TrimSpace(homePath) == "" {
		return RepoBriefs{}, nil
	}
	path := filepath.Join(homePath, filepath.FromSlash(RepoBriefsRelPath))
	info, err := os.Stat(path)
	if errors.Is(err, fs.ErrNotExist) {
		return RepoBriefs{}, nil
	}
	if err != nil {
		return RepoBriefs{}, fmt.Errorf("%s: %w", RepoBriefsRelPath, err)
	}
	if !info.Mode().IsRegular() {
		return RepoBriefs{}, fmt.Errorf("%s is not a regular file", RepoBriefsRelPath)
	}
	if info.Size() > repoBriefsMaxFileBytes {
		return RepoBriefs{}, fmt.Errorf("%s is %d bytes, above the %d-byte read limit", RepoBriefsRelPath, info.Size(), repoBriefsMaxFileBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return RepoBriefs{}, fmt.Errorf("%s: %w", RepoBriefsRelPath, err)
	}
	var briefs RepoBriefs
	if err := json.Unmarshal(data, &briefs); err != nil {
		return RepoBriefs{}, fmt.Errorf("%s is not valid JSON: %w", RepoBriefsRelPath, err)
	}
	return briefs, nil
}

// MatchRepoBrief returns the brief whose repo_root contains cwd. When roots
// nest, the deepest root wins. Paths are compared after symlink resolution.
func MatchRepoBrief(briefs RepoBriefs, cwd string) (RepoBrief, bool) {
	var best RepoBrief
	bestLen := -1
	for _, brief := range briefs.Briefs {
		root := strings.TrimSpace(brief.RepoRoot)
		if !workspacePathContains(root, cwd) {
			continue
		}
		canonical, err := canonicalWorkspacePath(root)
		if err != nil {
			continue
		}
		if len(canonical) > bestLen {
			best, bestLen = brief, len(canonical)
		}
	}
	return best, bestLen >= 0
}

// orientBriefMemory serves the operator's recorded decisions and words first,
// then lessons that match the task and checkout, then at most two
// already-tried-and-failed approaches that share two or more words with the
// task. Folded positions are not served here: most are Compound's own state
// (counts, doctor output), and a brief that served them as memory misled the
// agent. They stay in the full pack. Outside the control-plane repo only
// failure patterns are kept among the negatives.
func orientBriefMemory(in Input, pack envelope.ContextPack, recall OrientBriefRecall) []string {
	compoundRepo := strings.EqualFold(strings.TrimSpace(in.RepoKind), orientBriefControlPlane)
	var lines []string
	for _, d := range recall.Decisions {
		lines = append(lines, briefDecisionLine(d))
	}
	for _, r := range recall.Rules {
		lines = append(lines, briefRuleQuote(r))
	}
	for _, l := range recall.Lessons {
		lines = append(lines, briefLessonLine(l))
	}
	more := recall.More
	query := briefQueryTokens(in)
	type negLine struct {
		text   string
		shared int
	}
	var negs []negLine
	for _, neg := range pack.Negatives {
		if !compoundRepo && neg.Source != "failure_pattern" {
			continue
		}
		shared := 0
		for token := range briefTokens(neg.ApproachKey + " " + neg.WhyItFailed) {
			if query[token] {
				shared++
			}
		}
		if shared < 2 {
			continue
		}
		text := "Tried before and failed: " + neg.ApproachKey
		if why := strings.TrimSpace(neg.WhyItFailed); why != "" {
			text += " (" + why + ")"
		}
		negs = append(negs, negLine{text: briefLine(text + " [" + neg.Ref + "]"), shared: shared})
	}
	sort.SliceStable(negs, func(i, j int) bool { return negs[i].shared > negs[j].shared })
	for i, n := range negs {
		if i == orientBriefNegativeLimit {
			more += len(negs) - i
			break
		}
		lines = append(lines, n.text)
	}
	out := []string{"Memory for this task (the user's decisions and words, then lessons):"}
	if len(lines) == 0 && len(recall.Knowledge) > 0 {
		out[0] = "No matching decisions, rules or lessons."
	} else if len(lines) == 0 {
		out[0] = "Memory: nothing task-matched for this task and repo."
	}
	for _, line := range lines {
		out = append(out, "- "+line)
	}
	for _, problem := range recall.Problems {
		out = append(out, "- "+briefLine(problem))
	}
	if recall.MeaningOff != "" {
		out = append(out, "- "+briefLine(recall.MeaningOff))
	}
	if more > 0 {
		out = append(out, fmt.Sprintf("(+%d more matching memory items; `compound memory recall` or the full pack has them)", more))
	}
	return out
}

func briefRuleQuote(r BriefMemoryItem) string {
	const whole = "read the whole rule with `compound rules show`)"
	line := sanitizeBriefText(briefRuleLine(r))
	note := ""
	if r.Part {
		note = " (one part of a longer rule: " + whole
	}
	if len(line)+len(note) <= briefRuleLineMax {
		return line + note
	}
	if wholePartNote := " (a part: " + whole; r.Part && len(line)+len(wholePartNote) <= briefRuleLineMax {
		return line + wholePartNote
	}
	note = "… (cut: " + whole
	cut := briefRuleLineMax - len(note)
	if cut > len(line) {
		cut = len(line)
	}
	for cut > 0 && cut < len(line) && !utf8.RuneStart(line[cut]) {
		cut--
	}
	return strings.TrimRight(line[:cut], " ") + note
}

func briefRuleLine(r BriefMemoryItem) string {
	if heading := strings.TrimSpace(r.Heading); heading != "" {
		return "Rule (" + heading + "): " + r.Text
	}
	return "Rule: " + r.Text
}

// orientBriefNotes lists the matching notes per folder: the file and its
// one-line description. The agent opens the file for the why and the how.
// orientBriefNoteFloor is how many of the best notes hold their place
// against lower memory lines at the size cap.
const orientBriefNoteFloor = 3

// dropLowestMemoryLine removes the lowest-value memory line the brief may
// give up at the size cap: the last tried-and-failed item, else the last
// lesson while more than one is shown, else the last standing rule while
// more than two are shown. It reports false when none may go.
func dropLowestMemoryLine(memory []string) ([]string, bool) {
	groups := []struct {
		prefixes []string
		keep     int
	}{
		{[]string{"- Tried before and failed:"}, 0},
		{[]string{"- Lesson:", "- Agent-judged lesson:"}, 1},
		{[]string{"- Rule (", "- Rule: "}, 2},
	}
	for _, g := range groups {
		last, count := -1, 0
		for i, line := range memory {
			for _, p := range g.prefixes {
				if strings.HasPrefix(line, p) {
					last = i
					count++
					break
				}
			}
		}
		if count > g.keep && last >= 0 {
			out := append(append([]string(nil), memory[:last]...), memory[last+1:]...)
			return out, true
		}
	}
	return memory, false
}

func orientBriefNotes(ranked []BriefNote) []string {
	if len(ranked) == 0 {
		return nil
	}
	notes := append([]BriefNote(nil), ranked...)
	sort.SliceStable(notes, func(i, j int) bool { return notes[i].DirOrder < notes[j].DirOrder })
	var out []string
	lastDir := ""
	for _, note := range notes {
		if note.Dir != lastDir {
			out = append(out, orientBriefNotesHeader+clipBytes(sanitizeBriefText(shortHomePath(note.Dir)), orientBriefLineMaxBytes)+" before acting):")
			lastDir = note.Dir
		}
		out = append(out, briefNoteLine(note))
	}
	return out
}

func shortHomePath(path string) string {
	home, _ := os.UserHomeDir()
	if home != "" && strings.HasPrefix(path, home+string(filepath.Separator)) {
		return "~" + strings.TrimPrefix(path, home)
	}
	return path
}

func briefNoteLine(note BriefNote) string {
	text, room := note.File+": ", orientBriefNoteLineMax
	if note.Marker != "" {
		text, room = text+note.Marker+" ", room+len(note.Marker)+1
	}
	return "- " + clipBytes(sanitizeBriefText(text+note.Line), room)
}

func productScopedEntity(entity string) bool {
	entity = strings.ToLower(strings.TrimSpace(entity))
	return strings.HasPrefix(entity, "product:") && len(entity) > len("product:")
}

// orientBriefOffers lists the top offers with the one thing to use: the
// procedure file to read, or the skill/tool/server name.
func orientBriefOffers(pack envelope.ContextPack) []string {
	if len(pack.CapabilityOffers) == 0 {
		return []string{"Capabilities: none offered for this task."}
	}
	out := []string{"Capabilities (offers, not execution):"}
	for i, offer := range pack.CapabilityOffers {
		if i == orientBriefOfferLimit {
			break
		}
		name := strings.TrimSpace(offer.Name)
		use := capabilityOfferUse(offer)
		if name == "" {
			name = use
		}
		out = append(out, "- "+briefLine(name+": "+use))
	}
	return out
}

func capabilityOfferUse(offer envelope.CapabilityOffer) string {
	for _, req := range offer.Required {
		if req.Kind == "read" && strings.TrimSpace(req.Ref) != "" {
			return "read " + strings.TrimSpace(req.Ref)
		}
	}
	ref := strings.TrimPrefix(strings.TrimSpace(offer.Ref), "capability://")
	kind, id, ok := strings.Cut(ref, ":")
	if !ok || id == "" {
		return strings.TrimSpace(offer.Ref)
	}
	return kind + " " + id
}

func orientBriefFooter(in OrientBriefInput) string {
	command := clipBytes(sanitizeBriefText(in.FullCommand), orientBriefCommandMax)
	if command == "" {
		command = "compound orient without --brief"
	}
	line := "Full pack: " + command
	if id := strings.TrimSpace(in.Pack.ID); id != "" {
		line += "   (this brief's pack: " + id + ")"
	}
	return line
}

// OrientFullPackCommand renders the orient command for the full pack: the
// same arguments with --brief removed. Values of value flags are kept even
// when they read "--brief". A task too long for one line becomes a
// placeholder so the footer stays inside the cap.
func OrientFullPackCommand(args []string) string {
	valueFlags := map[string]bool{"--harness": true, "--cwd": true, "--task": true, "--repo-kind": true, "--mode": true, "--topic": true, "--body-budget": true, "--facet": true}
	words := []string{"compound", "orient"}
	for i := 0; i < len(args); i++ {
		arg := args[i]
		if arg == "--brief" {
			continue
		}
		words = append(words, shellWord(arg))
		if valueFlags[arg] && i+1 < len(args) {
			i++
			words = append(words, shellWord(args[i]))
		}
	}
	command := strings.Join(words, " ")
	if len(command) <= orientBriefCommandMax {
		return command
	}
	for i := 0; i+1 < len(words); i++ {
		if words[i] == "--task" {
			words[i+1] = shellWord(orientBriefTaskPlaceholder)
		}
	}
	return clipBytes(strings.Join(words, " "), orientBriefCommandMax)
}

func shellWord(s string) string {
	if s != "" && !strings.ContainsAny(s, " \t\n'\"$&;|<>()*?![]{}~#\\`") {
		return s
	}
	return "'" + strings.ReplaceAll(s, "'", `'\''`) + "'"
}

// briefLine makes one display line: control characters become spaces, so a
// projection line cannot start a fake section, and the line is clipped.
func briefLine(s string) string {
	return clipBytes(sanitizeBriefText(s), orientBriefLineMaxBytes)
}

func sanitizeBriefText(s string) string {
	s = strings.Map(func(r rune) rune {
		if unicode.IsControl(r) {
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func clipBytes(s string, max int) string {
	if len(s) <= max {
		return s
	}
	const ellipsis = "..."
	cut := max - len(ellipsis)
	for cut > 0 && !utf8.RuneStart(s[cut]) {
		cut--
	}
	return s[:cut] + ellipsis
}
