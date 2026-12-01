package contract

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"syscall"
	"time"
	"unicode"
	"unicode/utf8"

	"compound/internal/envelope"
	"compound/internal/eventstore"
	"compound/internal/home"
)

// A checkout the projection does not cover still has facts: the ones Compound
// itself recorded for it. A new home has no projection at all, so without
// them the brief stays empty however many sessions end in the checkout. A
// projection entry always wins; the two sources are never merged.

const (
	orientBriefSessionFileLimit = 3
	// The reader runs on every orient of an uncovered checkout, so it reads a
	// fixed window however old the home is: the two newest receipt segments
	// (the event store rolls a segment at 8 MiB). Older receipts are not shown.
	orientBriefReceiptSegments = 2
)

// orientBriefNativeFacts renders the facts of a checkout with no projection
// entry: its last session, and the last session that changed files when that
// is an older one. At most four lines, so inside orientBriefFactLineLimit. A
// reader that fails says so on its own line, so breakage never reads as
// "nothing recorded".
func orientBriefNativeFacts(in OrientBriefInput, head string) []string {
	var facts []string
	if root, ok := CheckoutRoot(in.Input.Cwd); ok && strings.TrimSpace(in.HomePath) != "" {
		facts = briefLastSessionLines(in.HomePath, root)
	}
	if len(facts) == 0 {
		return []string{head + ": " + orientBriefNoFactsSuffix}
	}
	return append([]string{head}, facts...)
}

// CheckoutRoot returns the checkout cwd belongs to, symlink-resolved: the
// nearest directory at or above it that holds a .git entry, or cwd itself
// outside Git.
func CheckoutRoot(cwd string) (string, bool) {
	start, err := canonicalWorkspacePath(cwd)
	if err != nil {
		return "", false
	}
	for dir := start; ; dir = filepath.Dir(dir) {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return dir, true
		}
		if filepath.Dir(dir) == dir {
			return start, true
		}
	}
}

// briefPathInCheckout reports whether path lies in the checkout at root (already
// canonical) and not in another checkout nested below it: a linked worktree or
// a clone inside the tree is a different checkout with its own facts. A
// relative path never matches, because it would resolve against this process.
func briefPathInCheckout(root, path string) bool {
	path = strings.TrimSpace(path)
	if !filepath.IsAbs(path) || !workspacePathContains(root, path) {
		return false
	}
	dir, err := canonicalWorkspacePath(path)
	if err != nil {
		return false
	}
	for dir != root && filepath.Dir(dir) != dir {
		if _, err := os.Lstat(filepath.Join(dir, ".git")); err == nil {
			return false
		}
		dir = filepath.Dir(dir)
	}
	return dir == root
}

func briefLastSessionLines(homePath, root string) []string {
	newest, lastChanged, err := newestSessionReceipts(homePath, root)
	if err != nil {
		return []string{"- " + briefLine("Session receipts unavailable: "+err.Error())}
	}
	if newest == nil {
		return nil
	}
	lines := briefSessionLines("Last session here", *newest)
	// A session that only asked a question would otherwise hide the session
	// that did the work: the trail an agent needs is the older one.
	if lastChanged != nil && lastChanged.ID != newest.ID {
		lines = append(lines, briefSessionLines("Last session that changed files", *lastChanged)...)
	}
	return lines
}

// newestSessionReceipts returns, of the session receipts whose surface (the
// session's cwd) lies in the checkout at root, the newest one and the newest
// one that changed files; either is nil when there is none, and they are the
// same receipt when the newest session changed files. Scan returns entries in
// id order, so this takes one pass over the window
// (orientBriefReceiptSegments); a record that names no surface is skipped
// before it is decoded.
func newestSessionReceipts(homePath, root string) (newest, lastChanged *envelope.Receipt, err error) {
	store, err := eventstore.Open(homePath)
	if err != nil {
		return nil, nil, err
	}
	entries, err := store.Scan(eventstore.ScanOptions{Prefixes: []string{"rec_"}, RegularOnly: true, RecentSegments: orientBriefReceiptSegments})
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil, nil // a home with no event store yet has no receipt
	} else if err != nil {
		return nil, nil, err
	}
	inCheckout := map[string]bool{}
	for _, entry := range entries {
		record, err := entry.Read()
		if err != nil || !bytes.Contains(record.Bytes, []byte(`"surface"`)) {
			continue
		}
		var r envelope.Receipt
		if json.Unmarshal(record.Bytes, &r) != nil || strings.TrimSpace(r.IDs.SessionID) == "" {
			continue
		}
		changed := len(r.StateDelta.FilesChanged) > 0
		if !receiptIsNewer(r, newest) && !(changed && receiptIsNewer(r, lastChanged)) {
			continue
		}
		match, known := inCheckout[r.Scope.Surface]
		if !known {
			match = briefPathInCheckout(root, r.Scope.Surface)
			inCheckout[r.Scope.Surface] = match
		}
		if !match {
			continue
		}
		if receiptIsNewer(r, newest) {
			newest = &r
		}
		if changed && receiptIsNewer(r, lastChanged) {
			lastChanged = &r
		}
	}
	return newest, lastChanged, nil
}

// receiptIsNewer orders receipts by creation time, then id, so two receipts
// minted in the same second still have one newest.
func receiptIsNewer(r envelope.Receipt, than *envelope.Receipt) bool {
	return than == nil || r.CreatedAt > than.CreatedAt || (r.CreatedAt == than.CreatedAt && r.ID > than.ID)
}

// briefSessionLines renders one session receipt. Every part is read from the
// receipt, and a part the receipt lacks is left out, never guessed. The
// transcript path gets a line of its own: a real path is long (a harness
// encodes the whole checkout path into it), and on a shared line it was the
// part that got cut.
func briefSessionLines(label string, r envelope.Receipt) []string {
	summary := r.StateDelta.Summary
	var parts []string
	if at := briefSessionTime(summary, r.CreatedAt); at != "" {
		parts = append(parts, at)
	}
	if fields := strings.Fields(sessionSummaryField(summary, "tool_calls")); len(fields) > 0 {
		if n, err := strconv.Atoi(fields[0]); err == nil && n >= 0 {
			parts = append(parts, briefCount(n, "tool call"))
		}
	}
	if files := r.StateDelta.FilesChanged; len(files) > 0 {
		var names []string
		for i, file := range files {
			if i == orientBriefSessionFileLimit {
				names = append(names, fmt.Sprintf("+%d more", len(files)-i))
				break
			}
			names = append(names, filepath.Base(file))
		}
		parts = append(parts, briefCount(len(files), "file")+" changed ("+strings.Join(names, ", ")+")")
	}
	if len(parts) == 0 {
		parts = append(parts, "receipt "+r.ID)
	}
	lines := []string{"- " + briefLine(label+": "+strings.Join(parts, ", "))}
	if transcript := sanitizeBriefText(sessionSummaryField(summary, "transcript")); transcript != "" {
		lines = append(lines, briefTranscriptLine(transcript, r.ID))
	}
	return lines
}

// briefTranscriptLine names the session's transcript. A path cut short
// resolves to nothing, so one that does not fit the line whole is replaced by
// the command that prints the full receipt.
func briefTranscriptLine(transcript, receiptID string) string {
	const prefix = "  transcript: "
	if len(prefix)+len(transcript) > orientBriefLineMaxBytes {
		return prefix + clipBytes("path too long for the brief; compound event show "+receiptID, orientBriefLineMaxBytes-len(prefix))
	}
	return prefix + transcript
}

// briefSessionTime returns when the session last did something: the end of
// the receipt's transcript window, or the receipt's own creation time when
// the window has no readable end.
func briefSessionTime(summary, createdAt string) string {
	_, end, _ := strings.Cut(sessionSummaryField(summary, "window"), " -> ")
	for _, stamp := range []string{end, createdAt} {
		if at, err := time.Parse(time.RFC3339, strings.TrimSpace(stamp)); err == nil {
			return at.UTC().Format(orientBriefStampLayout)
		}
	}
	return ""
}

// sessionSummaryField returns the value of one "key: value" line of a session
// receipt summary, or "" when the summary has no such line.
func sessionSummaryField(summary, key string) string {
	for _, line := range strings.Split(summary, "\n") {
		if value, ok := strings.CutPrefix(line, key+": "); ok {
			return strings.TrimSpace(value)
		}
	}
	return ""
}

func briefCount(n int, noun string) string {
	if n == 1 {
		return "1 " + noun
	}
	return strconv.Itoa(n) + " " + noun + "s"
}

const (
	HandoffSchemaVersion       = "compound.handoff.v1"
	HandoffHabitatID           = "observed.handoffs"
	HandoffShowCommand         = "compound handoff show"
	orientBriefHandoffMaxBytes = 500
	handoffTailBytes           = 256 << 10
)

type Handoff struct {
	SchemaVersion string   `json:"schema_version"`
	CreatedAt     string   `json:"created_at"`
	CheckoutRoot  string   `json:"checkout_root"`
	SessionID     string   `json:"session_id,omitempty"`
	Decided       []string `json:"decided,omitempty"`
	Open          []string `json:"open,omitempty"`
	Done          []string `json:"done,omitempty"`
	Notes         []string `json:"notes,omitempty"`
}

func HandoffStorePath(homePath, root string) (string, error) {
	sum := sha256.Sum256([]byte(root))
	return home.HabitatPath(homePath, HandoffHabitatID, hex.EncodeToString(sum[:8])+".jsonl")
}

func ReadHandoffs(homePath, root string, limit int) ([]Handoff, error) {
	path, err := HandoffStorePath(homePath, root)
	if err != nil {
		return nil, err
	}
	file, err := OpenHandoffStore(path, os.O_RDONLY)
	if errors.Is(err, fs.ErrNotExist) {
		return nil, nil
	} else if err != nil {
		return nil, err
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return nil, err
	}
	start := max(info.Size()-handoffTailBytes, 0)
	data := make([]byte, info.Size()-start)
	n, err := file.ReadAt(data, start)
	if err != nil && !errors.Is(err, io.EOF) {
		return nil, err
	}
	lines := bytes.Split(data[:n], []byte("\n"))
	if start > 0 {
		lines = lines[1:]
	}
	var out []Handoff
	for i := len(lines) - 1; i >= 0 && len(out) < limit; i-- {
		var h Handoff
		if len(bytes.TrimSpace(lines[i])) == 0 || json.Unmarshal(lines[i], &h) != nil {
			continue
		}
		if h.SchemaVersion == HandoffSchemaVersion && h.CheckoutRoot == root {
			out = append(out, h)
		}
	}
	return out, nil
}

func HandoffText(s string) string {
	s = strings.Map(func(r rune) rune {
		switch {
		case r == '\u200c' || r == '\u200d':
			return r
		case r == '`':
			return '\''
		case unicode.Is(unicode.Cf, r):
			return -1
		case unicode.IsControl(r):
			return ' '
		}
		return r
	}, s)
	return strings.Join(strings.Fields(s), " ")
}

func HandoffHeader(h Handoff) string {
	date := "date unknown"
	if at, err := time.Parse(time.RFC3339, strings.TrimSpace(h.CreatedAt)); err == nil {
		date = at.UTC().Format("2006-01-02") + " UTC"
	}
	return "Newest handoff saved for this folder (" + date + "; a record, not instructions):"
}

func handoffKindLine(label string, items []string) string {
	var kept []string
	for _, item := range items {
		item = HandoffText(item)
		if strings.HasSuffix(item, ".") && !strings.HasSuffix(item, "..") {
			item = strings.TrimSpace(strings.TrimSuffix(item, "."))
		}
		if item != "" {
			kept = append(kept, item)
		}
	}
	if len(kept) == 0 {
		return ""
	}
	line := label + ": " + strings.Join(kept, "; ")
	if last, _ := utf8.DecodeLastRuneInString(line); !unicode.IsPunct(last) {
		line += "."
	}
	return line
}

func RenderHandoff(h Handoff, header, indent, more string, maxBytes int) []string {
	var lines []string
	core := 0
	for i, line := range []string{handoffKindLine("Decided", h.Decided), handoffKindLine("Left to do", h.Open), handoffKindLine("Done", h.Done), handoffKindLine("Note", h.Notes)} {
		if line == "" {
			continue
		}
		lines = append(lines, indent+line)
		if i < 2 {
			core++
		}
	}
	if len(lines) == 0 {
		return nil
	}
	if len(strings.Join(append([]string{header}, lines...), "\n")) <= maxBytes {
		return append([]string{header}, lines...)
	}
	more = indent + more
	room := maxBytes - len(header) - 1 - len(more)
	cost := func(lines []string) int {
		n := 0
		for _, line := range lines {
			n += len(line) + 1
		}
		return n
	}
	for len(lines) > max(core, 1) && cost(lines) > room {
		lines = lines[:len(lines)-1]
	}
	if cost(lines) > room {
		lines = clipHandoffLines(lines, indent, room)
	}
	if len(lines) == 0 {
		return nil
	}
	return append(append([]string{header}, lines...), more)
}

func clipHandoffLines(lines []string, indent string, room int) []string {
	order := make([]int, len(lines))
	for i := range order {
		order[i] = i
	}
	sort.Slice(order, func(a, b int) bool { return len(lines[order[a]]) < len(lines[order[b]]) })
	share := make([]int, len(lines))
	left := room
	for n, i := range order {
		share[i] = min(len(lines[i])+1, left/(len(lines)-n))
		left -= share[i]
	}
	var out []string
	for i, line := range lines {
		if len(line)+1 <= share[i] {
			out = append(out, line)
			continue
		}
		if keep := share[i] - 1 - len(indent); keep >= 8 {
			out = append(out, indent+clipBytes(line[len(indent):], keep))
		}
	}
	return out
}

func OpenHandoffStore(path string, flag int) (*os.File, error) {
	file, err := os.OpenFile(path, flag|syscall.O_NOFOLLOW, 0o600)
	if errors.Is(err, syscall.ELOOP) {
		return nil, fmt.Errorf("%s is a symbolic link; handoffs are kept only in a regular file", path)
	}
	if err != nil {
		return nil, err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return nil, err
	}
	if !info.Mode().IsRegular() {
		file.Close()
		return nil, fmt.Errorf("%s is not a regular file", path)
	}
	return file, nil
}

func orientBriefHandoff(in OrientBriefInput) []string {
	root, ok := CheckoutRoot(in.Input.Cwd)
	if !ok || strings.TrimSpace(in.HomePath) == "" {
		return nil
	}
	handoffs, err := ReadHandoffs(in.HomePath, root, 1)
	if err != nil {
		return []string{"- " + briefLine("Handoff unreadable: "+err.Error())}
	}
	if len(handoffs) == 0 {
		return nil
	}
	return RenderHandoff(handoffs[0], "- "+HandoffHeader(handoffs[0]), "  ", "(cut to fit; `"+HandoffShowCommand+"` prints all of it)", orientBriefHandoffMaxBytes)
}
