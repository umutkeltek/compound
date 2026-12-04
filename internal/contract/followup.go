package contract

import (
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"time"
	"unicode"

	"compound/internal/work"
)

const (
	RecentAsksRelPath        = "state/recent-asks.json"
	RecentAsksSchemaVersion  = "compound.recent_asks.v0.1"
	FollowUpMaxBytes         = 2000
	followUpWindow           = 14 * 24 * time.Hour
	followUpStaleAfter       = 6 * time.Hour
	followUpCloseAsks        = time.Hour
	followUpMaxAsks          = 3
	followUpMaxWork          = 2
	followUpMaxTokens        = 8
	followUpMaxChars         = 80
	followUpWordsMax         = 260
	followUpFirstWordsMax    = 200
	followUpOutcomeMax       = 300
	followUpFieldMax         = 160
	followUpOtherWordsMax    = 140
	recentAsksMaxFileBytes   = 4 << 20
	followUpStampLayout      = "2006-01-02 15:04 UTC"
	followUpQuestionSentence = "Ask the user one short question: which task or chat do they mean?"
)

type RecentAsk struct {
	Roots      []string `json:"roots"`
	AskedAt    string   `json:"asked_at"`
	Words      string   `json:"words"`
	FirstWords string   `json:"first_words,omitempty"`
	Chat       string   `json:"chat"`
	ChatRef    string   `json:"chat_ref,omitempty"`
	Owner      string   `json:"owner,omitempty"`
	State      string   `json:"state,omitempty"`
	Outcome    string   `json:"outcome,omitempty"`
	OutcomeAt  string   `json:"outcome_at,omitempty"`
	WorkIDs    []string `json:"work_ids,omitempty"`
	Row        string   `json:"row,omitempty"`
}

type RecentAsks struct {
	SchemaVersion string        `json:"schema_version,omitempty"`
	GeneratedAt   string        `json:"generated_at,omitempty"`
	Asks          []RecentAsk   `json:"asks"`
	Said          []SaidMessage `json:"said,omitempty"`
}

type FollowUpWork struct {
	ID      string `json:"id"`
	State   string `json:"state"`
	Holder  string `json:"holder,omitempty"`
	Owner   string `json:"owner,omitempty"`
	Missing bool   `json:"missing,omitempty"`
	Outcome string `json:"outcome,omitempty"`
}

type FollowUpAsk struct {
	RecentAsk
	At   time.Time      `json:"-"`
	Work []FollowUpWork `json:"work,omitempty"`
}

type FollowUp struct {
	Message          string        `json:"message"`
	Cwd              string        `json:"cwd"`
	Contexts         []string      `json:"contexts"`
	GeneratedAt      string        `json:"generated_at,omitempty"`
	Problem          string        `json:"problem,omitempty"`
	Stale            string        `json:"stale,omitempty"`
	Asks             []FollowUpAsk `json:"asks"`
	recordFileAbsent bool
}

var followUpWords = wordSet(`
what whats wat about now and so any anything update updates status news how hows is it its going goes did does do
work works worked working done ready finished finish fix fixed yet well ok okay then still the this that those these
there we are where progress result results next continue go on hey check again please pls today latest new happen
happened happening up with all things thing of far more same was were be been have has had a an to for in at you u
can could tell me show should i my our us your yes no yep sure try retry live shipped released landed merged dude bro
man hmm hm hello hi
ne nedir oldu durum durumu durumda şimdi simdi peki nasıl nasil gitti bitti mi mı mu mü devam haber var yok ya ve bu şu su hala
hâlâ tamam evet hayır hayir nerede kaldı kaldi ettin ettik yaptın yaptin
`)

func wordSet(text string) map[string]bool {
	out := map[string]bool{}
	for _, word := range strings.Fields(text) {
		out[word] = true
	}
	return out
}

func followUpTokens(text string) []string {
	return strings.FieldsFunc(strings.ToLower(text), func(r rune) bool {
		return !unicode.IsLetter(r) && !unicode.IsDigit(r)
	})
}

func BareFollowUp(message string) bool {
	text := strings.TrimSpace(promptRecallText(message))
	if text == "" || len([]rune(text)) > followUpMaxChars || strings.HasPrefix(text, "/") {
		return false
	}
	tokens := followUpTokens(text)
	if len(tokens) == 0 || len(tokens) > followUpMaxTokens {
		return false
	}
	for _, token := range tokens {
		if !followUpWords[token] {
			return false
		}
	}
	return true
}

func LoadRecentAsks(homePath string) (RecentAsks, error) {
	if strings.TrimSpace(homePath) == "" {
		return RecentAsks{}, fs.ErrNotExist
	}
	path := filepath.Join(homePath, filepath.FromSlash(RecentAsksRelPath))
	info, err := os.Stat(path)
	if err != nil {
		return RecentAsks{}, err
	}
	if !info.Mode().IsRegular() {
		return RecentAsks{}, fmt.Errorf("%s is not a regular file", RecentAsksRelPath)
	}
	if info.Size() > recentAsksMaxFileBytes {
		return RecentAsks{}, fmt.Errorf("%s is %d bytes, above the %d-byte read limit", RecentAsksRelPath, info.Size(), recentAsksMaxFileBytes)
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return RecentAsks{}, err
	}
	var asks RecentAsks
	if err := json.Unmarshal(data, &asks); err != nil {
		return RecentAsks{}, fmt.Errorf("%s is not valid JSON: %w", RecentAsksRelPath, err)
	}
	return asks, nil
}

func FollowUpContexts(cwd string) []string {
	cwd = strings.TrimSpace(cwd)
	if cwd == "" {
		return nil
	}
	contexts := []string{cwd}
	if main := mainCheckoutOf(cwd); main != "" && !workspacePathContains(main, cwd) {
		contexts = append(contexts, main)
	}
	return contexts
}

func mainCheckoutOf(cwd string) string {
	dir, err := canonicalWorkspacePath(cwd)
	if err != nil {
		return ""
	}
	for {
		marker := filepath.Join(dir, ".git")
		info, err := os.Lstat(marker)
		if err == nil {
			if info.IsDir() || !info.Mode().IsRegular() || info.Size() > 4096 {
				return ""
			}
			data, err := os.ReadFile(marker)
			if err != nil {
				return ""
			}
			gitdir := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(string(data)), "gitdir:"))
			if !filepath.IsAbs(gitdir) {
				gitdir = filepath.Join(dir, gitdir)
			}
			sep := string(filepath.Separator)
			at := strings.LastIndex(gitdir, sep+".git"+sep+"worktrees"+sep)
			if at <= 0 {
				return ""
			}
			return gitdir[:at]
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

func FollowUpFor(homePath, cwd, message string, now time.Time) FollowUp {
	if now.IsZero() {
		now = time.Now()
	}
	out := FollowUp{Message: strings.TrimSpace(promptRecallText(message)), Cwd: cwd, Contexts: FollowUpContexts(cwd)}
	record, err := LoadRecentAsks(homePath)
	if errors.Is(err, fs.ErrNotExist) {
		out.Problem = "the record of recent asks (" + RecentAsksRelPath + ") is missing"
		out.recordFileAbsent = true
		return out
	}
	if err != nil {
		out.Problem = "the record of recent asks is unreadable: " + err.Error()
		return out
	}
	out.GeneratedAt = record.GeneratedAt
	if at, err := time.Parse(time.RFC3339, strings.TrimSpace(record.GeneratedAt)); err != nil {
		out.Stale = "the record of recent asks has no valid time"
	} else if age := now.Sub(at); age > followUpStaleAfter {
		out.Stale = fmt.Sprintf("the record of recent asks is %d hours old (as of %s): a newer ask may be missing", int(age.Hours()), at.UTC().Format(followUpStampLayout))
	}
	type scored struct {
		ask    FollowUpAsk
		direct int
		depth  int
	}
	var matched []scored
	for _, ask := range record.Asks {
		at, err := time.Parse(time.RFC3339, strings.TrimSpace(ask.AskedAt))
		if err != nil || now.Sub(at) > followUpWindow || at.After(now.Add(time.Hour)) {
			continue
		}
		best := scored{direct: -1}
		for _, root := range ask.Roots {
			canonical, err := canonicalWorkspacePath(root)
			if err != nil {
				continue
			}
			for i, context := range out.Contexts {
				if !workspacePathContains(root, context) {
					continue
				}
				direct := len(out.Contexts) - i
				if direct > best.direct || (direct == best.direct && len(canonical) > best.depth) {
					best = scored{direct: direct, depth: len(canonical)}
				}
			}
		}
		if best.direct < 0 {
			continue
		}
		best.ask = FollowUpAsk{RecentAsk: ask, At: at}
		matched = append(matched, best)
	}
	sort.SliceStable(matched, func(i, j int) bool {
		if matched[i].direct != matched[j].direct {
			return matched[i].direct > matched[j].direct
		}
		if !matched[i].ask.At.Equal(matched[j].ask.At) {
			return matched[i].ask.At.After(matched[j].ask.At)
		}
		return matched[i].depth > matched[j].depth
	})
	if len(matched) > followUpMaxAsks {
		matched = matched[:followUpMaxAsks]
	}
	var store *work.Store
	for _, m := range matched {
		ask := m.ask
		if len(ask.WorkIDs) > 0 && store == nil {
			store, _ = work.OpenReadOnly(homePath)
		}
		ask.Work = followUpWork(store, ask.WorkIDs)
		out.Asks = append(out.Asks, ask)
	}
	return out
}

func followUpWork(store *work.Store, ids []string) []FollowUpWork {
	var out []FollowUpWork
	seen := map[string]bool{}
	for _, id := range ids {
		id = strings.TrimSpace(id)
		if id == "" || seen[id] || len(out) == followUpMaxWork {
			continue
		}
		seen[id] = true
		item := FollowUpWork{ID: id}
		if store == nil {
			item.Missing = true
			out = append(out, item)
			continue
		}
		w, err := store.Get(id)
		if err != nil {
			item.Missing = true
			out = append(out, item)
			continue
		}
		item.State, item.Owner = w.State, w.Authority.Owner
		item.Outcome = oneLine(w.DesiredOutcome)
		if item.Outcome == "" {
			item.Outcome = oneLine(w.SuccessPredicate)
		}
		if lease, held, err := store.ReadLease(id); err == nil && held {
			item.Holder = lease.By
		}
		out = append(out, item)
	}
	return out
}

func (f FollowUp) Render() string {
	said := clip(sanitizeBriefText(f.Message), 60)
	if len(f.Asks) == 0 {
		lines := []string{
			fmt.Sprintf("The message %q names no task, and no ask from the last %d days is on record for this folder.", said, int(followUpWindow.Hours()/24)),
			"Do not guess from other folders or chats. " + followUpQuestionSentence,
		}
		if f.Problem != "" {
			lines = append(lines, "(Note: "+f.Problem+", so this is not proof that no ask exists.)")
		} else if f.Stale != "" {
			lines = append(lines, "(Note: "+f.Stale+".)")
		}
		return clip(strings.Join(lines, "\n"), FollowUpMaxBytes)
	}
	head := fmt.Sprintf("The message %q names no task. What the user last asked for in this folder (from their chats; check the chat before you rely on it):", said)
	first := f.Asks[0]
	main := []string{
		fmt.Sprintf("1. Asked %s in chat %q%s", first.At.UTC().Format(followUpStampLayout), followUpField(first.Chat), followUpRef(first.ChatRef)),
		fmt.Sprintf("   - The user's words: %q", clip(sanitizeBriefText(first.Words), followUpWordsMax)),
	}
	began := ""
	if fw := sanitizeBriefText(first.FirstWords); fw != "" && fw != sanitizeBriefText(first.Words) {
		began = fmt.Sprintf("   - The chat began with: %q", clip(fw, followUpFirstWordsMax))
	}
	tail := []string{"   - Latest owner: " + followUpOwner(first)}
	if state := followUpState(first); state != "" {
		tail = append(tail, "   - State: "+state)
	}
	if outcome := sanitizeBriefText(first.Outcome); outcome != "" {
		when := ""
		if at, err := time.Parse(time.RFC3339, strings.TrimSpace(first.OutcomeAt)); err == nil {
			when = " (" + at.UTC().Format(followUpStampLayout) + ")"
		}
		tail = append(tail, fmt.Sprintf("   - Outcome so far%s: %q", when, clip(outcome, followUpOutcomeMax)))
	}
	var others []string
	for i, ask := range f.Asks[1:] {
		state := followUpField(ask.State)
		if state != "" {
			state = " (" + state + ")"
		}
		others = append(others, fmt.Sprintf("%d. Also asked here %s in chat %q%s: %q%s", i+2, ask.At.UTC().Format(followUpStampLayout), clip(followUpField(ask.Chat), 60), followUpRef(clip(ask.ChatRef, 60)), clip(sanitizeBriefText(ask.Words), followUpOtherWordsMax), state))
	}
	note := ""
	if f.Stale != "" {
		note = "(Note: " + f.Stale + ".)"
	}
	assemble := func() string {
		lines := append([]string{head}, main...)
		if began != "" {
			lines = append(lines, began)
		}
		lines = append(lines, tail...)
		lines = append(lines, others...)
		if len(others) > 0 && first.At.Sub(f.Asks[1].At) <= followUpCloseAsks {
			lines = append(lines, "Ask 1 is the most likely, but ask 2 here is less than an hour older: ask the user one short question naming ask 1 and ask 2 before you act.")
		} else {
			lines = append(lines, "Answer about ask 1: what changed since the outcome above. If it does not fit, ask the user one short question naming it.")
		}
		if note != "" {
			lines = append(lines, note)
		}
		return strings.Join(lines, "\n")
	}
	out := assemble()
	for len(out) > FollowUpMaxBytes && len(others) > 1 {
		others = others[:len(others)-1]
		out = assemble()
	}
	if len(out) > FollowUpMaxBytes && began != "" {
		began = ""
		out = assemble()
	}
	if len(out) > FollowUpMaxBytes && len(others) > 0 {
		others = nil
		out = assemble()
	}
	return clip(out, FollowUpMaxBytes)
}

func followUpField(s string) string {
	return clip(sanitizeBriefText(s), followUpFieldMax)
}

func followUpRef(ref string) string {
	if ref = followUpField(ref); ref != "" {
		return " [" + ref + "]"
	}
	return ""
}

func followUpOwner(ask FollowUpAsk) string {
	owner := followUpField(ask.Owner)
	if owner == "" {
		owner = fmt.Sprintf("chat %q", followUpField(ask.Chat))
	}
	for _, w := range ask.Work {
		switch {
		case w.Missing:
			owner += "; work " + w.ID + " (no such work record here)"
		case w.Holder != "":
			owner += "; work " + w.ID + " held by " + followUpField(w.Holder)
		case w.Owner != "":
			owner += "; work " + w.ID + " owned by " + followUpField(w.Owner)
		default:
			owner += "; work " + w.ID
		}
	}
	if row := followUpField(ask.Row); row != "" {
		owner += "; tracked as " + row
	}
	return owner
}

func followUpState(ask FollowUpAsk) string {
	var parts []string
	if state := followUpField(ask.State); state != "" {
		parts = append(parts, "chat "+state)
	}
	for _, w := range ask.Work {
		if w.Missing || w.State == "" {
			continue
		}
		parts = append(parts, "work "+w.ID+" is "+w.State)
	}
	return strings.Join(parts, "; ")
}

func followUpBriefLines(in OrientBriefInput) []string {
	if !BareFollowUp(in.Input.Task) {
		return nil
	}
	f := FollowUpFor(in.HomePath, in.Input.Cwd, in.Input.Task, in.Now)
	if f.recordFileAbsent {
		return nil
	}
	text := f.Render()
	if text == "" {
		return nil
	}
	lines := strings.Split(text, "\n")
	for i, line := range lines {
		lines[i] = clipBytes(line, orientBriefLineMaxBytes)
	}
	return append(lines, "")
}
