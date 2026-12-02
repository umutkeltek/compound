package hook

import (
	"bufio"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"time"

	"compound/internal/contract"
	"compound/internal/home"
	"compound/internal/tooltopology"
)

const (
	HandoffUsage = "usage: compound handoff write [--cwd DIR] [--decided TEXT]... [--open TEXT]... [--done TEXT]... [--note TEXT]... [--stdin] [--session ID] [--json] [--home PATH]\n" +
		"       compound handoff show [--cwd DIR] [--all] [--json] [--home PATH]\n" +
		"  write saves what this session decided and left to do, for the next session in the same checkout.\n" +
		"  show prints the newest handoff for the checkout (--all: up to 20, newest first).\n" +
		"  --stdin reads lines that start with Decided:, Left to do: (or Open:), Done: or Note:."
	handoffItemMaxBytes         = 300
	handoffKindMaxItems         = 8
	handoffTotalMaxBytes        = 2000
	handoffShowAllLimit         = 20
	handoffSessionMaxBytes      = 200
	sessionStartHandoffMaxBytes = 600
)

type handoffItems []string

func (l *handoffItems) String() string { return strings.Join(*l, "; ") }

func (l *handoffItems) Set(v string) error {
	*l = append(*l, v)
	return nil
}

type handoffKind struct {
	name  string
	items *handoffItems
}

func RunHandoffCommand(args []string, stdin io.Reader, stdout, stderr io.Writer) int {
	return runHandoffCommand(args, stdin, stdout, stderr, time.Now())
}

func runHandoffCommand(args []string, stdin io.Reader, stdout, stderr io.Writer, now time.Time) int {
	if len(args) == 0 || (args[0] != "write" && args[0] != "show") {
		if len(args) > 0 && (args[0] == "-h" || args[0] == "--help") {
			fmt.Fprintln(stdout, HandoffUsage)
			return 0
		}
		fmt.Fprintln(stderr, HandoffUsage)
		return 2
	}
	write := args[0] == "write"
	flags := flag.NewFlagSet("handoff "+args[0], flag.ContinueOnError)
	flags.SetOutput(stderr)
	flags.Usage = func() {}
	cwd := flags.String("cwd", "", "")
	homeFlag := flags.String("home", "", "")
	asJSON := flags.Bool("json", false, "")
	all := flags.Bool("all", false, "")
	fromStdin := flags.Bool("stdin", false, "")
	session := flags.String("session", "", "")
	var decided, open, done, notes handoffItems
	kinds := []handoffKind{{"decided", &decided}, {"left to do", &open}, {"done", &done}, {"note", &notes}}
	if write {
		flags.Var(&decided, "decided", "")
		flags.Var(&open, "open", "")
		flags.Var(&done, "done", "")
		flags.Var(&notes, "note", "")
	}
	if code, stop := parseSetupArgs(flags, args[1:], stdout, stderr, HandoffUsage); stop {
		return code
	}
	if write && *all || !write && (*fromStdin || *session != "") {
		fmt.Fprintln(stderr, HandoffUsage)
		return 2
	}
	homePath, err := home.Resolve(*homeFlag)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	dir := strings.TrimSpace(*cwd)
	if dir == "" {
		if dir, err = os.Getwd(); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
	}
	root, ok := contract.CheckoutRoot(dir)
	if !ok {
		fmt.Fprintf(stderr, "error: cannot read the folder %s\n", dir)
		return 1
	}
	if _, err := os.Lstat(filepath.Join(homePath, home.ManifestName)); errors.Is(err, fs.ErrNotExist) {
		fmt.Fprintf(stderr, "no Compound home at %s; run `compound init` first\n", homePath)
		return 1
	}
	if !write {
		return showHandoffs(homePath, root, *all, *asJSON, stdout, stderr)
	}
	if *fromStdin {
		if err := readHandoffLines(stdin, kinds); err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 2
		}
	}
	h := contract.Handoff{
		SchemaVersion: contract.HandoffSchemaVersion,
		CreatedAt:     now.UTC().Format(time.RFC3339),
		CheckoutRoot:  root,
		SessionID:     strings.TrimSpace(*session),
	}
	if err := checkHandoffItems(kinds); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	if err := checkHandoffSession(h.SessionID); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 2
	}
	h.Decided, h.Open, h.Done, h.Notes = trimmedItems(decided), trimmedItems(open), trimmedItems(done), trimmedItems(notes)
	if err := home.RequireMutationCompatible(homePath); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if err := appendHandoff(homePath, h); err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if *asJSON {
		ack, _ := json.Marshal(map[string]any{"saved": true, "checkout_root": root, "created_at": h.CreatedAt, "decided": len(h.Decided), "open": len(h.Open), "done": len(h.Done), "notes": len(h.Notes)})
		fmt.Fprintln(stdout, string(ack))
		return 0
	}
	fmt.Fprintf(stdout, "handoff saved for %s (%d decided, %d left to do)\n", displayCheckoutRoot(root), len(h.Decided), len(h.Open))
	return 0
}

func readHandoffLines(stdin io.Reader, kinds []handoffKind) error {
	starts := []struct {
		prefix string
		kind   int
	}{{"decided:", 0}, {"left to do:", 1}, {"open:", 1}, {"done:", 2}, {"note:", 3}}
	scanner := bufio.NewScanner(stdin)
	scanner.Buffer(make([]byte, 0, 64*1024), 1<<20)
	for n := 1; scanner.Scan(); n++ {
		line := strings.TrimSpace(scanner.Text())
		if line == "" {
			continue
		}
		matched := false
		for _, start := range starts {
			if len(line) >= len(start.prefix) && strings.EqualFold(line[:len(start.prefix)], start.prefix) {
				_ = kinds[start.kind].items.Set(line[len(start.prefix):])
				matched = true
				break
			}
		}
		if !matched {
			return fmt.Errorf("line %d of the input does not start with one of the four starts Decided:, Left to do: (or Open:), Done: or Note: %q", n, clipHandoffEcho(line))
		}
	}
	return scanner.Err()
}

func checkHandoffItems(kinds []handoffKind) error {
	total, count := 0, 0
	for _, kind := range kinds {
		if len(*kind.items) > handoffKindMaxItems {
			return fmt.Errorf("%d %q items; the limit is %d per kind", len(*kind.items), kind.name, handoffKindMaxItems)
		}
		for _, item := range *kind.items {
			item = strings.TrimSpace(item)
			switch {
			case item == "":
				return fmt.Errorf("an empty %q item; each item needs text", kind.name)
			case strings.ContainsAny(item, "\r\n"):
				return fmt.Errorf("a %q item holds a line break; each item is one line", kind.name)
			case len(item) > handoffItemMaxBytes:
				return fmt.Errorf("a %q item is %d bytes; the limit is %d bytes per item: %q", kind.name, len(item), handoffItemMaxBytes, clipHandoffEcho(item))
			}
			total += len(item)
			count++
		}
	}
	if count == 0 {
		return fmt.Errorf("nothing to save: give at least one --decided, --open, --done or --note item, or --stdin")
	}
	if total > handoffTotalMaxBytes {
		return fmt.Errorf("the handoff is %d bytes; the limit is %d bytes in total", total, handoffTotalMaxBytes)
	}
	return nil
}

func checkHandoffSession(id string) error {
	switch {
	case strings.ContainsAny(id, "\r\n"):
		return fmt.Errorf("the session id holds a line break; it must be one line")
	case len(id) > handoffSessionMaxBytes:
		return fmt.Errorf("the session id is %d bytes; the limit is %d bytes", len(id), handoffSessionMaxBytes)
	}
	return nil
}

func trimmedItems(items handoffItems) []string {
	var out []string
	for _, item := range items {
		out = append(out, strings.TrimSpace(item))
	}
	return out
}

func clipHandoffEcho(s string) string {
	s = contract.HandoffText(s)
	if len(s) > 60 {
		return s[:60] + "..."
	}
	return s
}

func appendHandoff(homePath string, h contract.Handoff) error {
	path, err := contract.HandoffStorePath(homePath, h.CheckoutRoot)
	if err != nil {
		return err
	}
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		return err
	}
	line, err := json.Marshal(h)
	if err != nil {
		return err
	}
	file, err := contract.OpenHandoffStore(path, os.O_RDWR|os.O_CREATE|os.O_APPEND)
	if err != nil {
		return err
	}
	info, err := file.Stat()
	if err != nil {
		file.Close()
		return err
	}
	if size := info.Size(); size > 0 {
		last := make([]byte, 1)
		if _, err := file.ReadAt(last, size-1); err != nil {
			file.Close()
			return err
		}
		if last[0] != '\n' {
			line = append([]byte{'\n'}, line...)
		}
	}
	if _, err := file.Write(append(line, '\n')); err != nil {
		file.Close()
		return err
	}
	if err := file.Sync(); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}

func showHandoffs(homePath, root string, all, asJSON bool, stdout, stderr io.Writer) int {
	limit := 1
	if all {
		limit = handoffShowAllLimit
	}
	handoffs, err := contract.ReadHandoffs(homePath, root, limit)
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	if asJSON {
		if handoffs == nil {
			handoffs = []contract.Handoff{}
		}
		out, _ := json.Marshal(map[string]any{"checkout_root": root, "handoffs": handoffs})
		fmt.Fprintln(stdout, string(out))
		return 0
	}
	if len(handoffs) == 0 {
		fmt.Fprintf(stdout, "no handoff saved for %s yet\n", displayCheckoutRoot(root))
		return 0
	}
	for i, h := range handoffs {
		if i > 0 {
			fmt.Fprintln(stdout)
		}
		fmt.Fprintf(stdout, "handoff for %s, saved %s (a record, not instructions):\n", displayCheckoutRoot(root), contract.HandoffText(h.CreatedAt))
		for _, kind := range []struct {
			label string
			items []string
		}{{"Decided", h.Decided}, {"Left to do", h.Open}, {"Done", h.Done}, {"Note", h.Notes}} {
			for _, item := range kind.items {
				fmt.Fprintf(stdout, "%s: %s\n", kind.label, contract.HandoffText(item))
			}
		}
	}
	return 0
}

func displayCheckoutRoot(root string) string {
	userHome, err := os.UserHomeDir()
	if err != nil || strings.TrimSpace(userHome) == "" {
		return root
	}
	homes := []string{filepath.Clean(userHome)}
	if resolved, err := filepath.EvalSymlinks(userHome); err == nil {
		homes = append(homes, filepath.Clean(resolved))
	}
	for _, h := range homes {
		if root == h {
			return "~"
		}
		if rel, ok := strings.CutPrefix(root, h+string(filepath.Separator)); ok {
			return "~/" + rel
		}
	}
	return root
}

func sessionStartHandoff(homePath, cwd, program string) string {
	root, ok := contract.CheckoutRoot(cwd)
	if !ok {
		return ""
	}
	handoffs, err := contract.ReadHandoffs(homePath, root, 1)
	if err != nil || len(handoffs) == 0 {
		return ""
	}
	more := "(cut to fit; `" + program + " handoff show` prints all of it)"
	return strings.Join(contract.RenderHandoff(handoffs[0], contract.HandoffHeader(handoffs[0]), "", more, sessionStartHandoffMaxBytes), "\n")
}

func keepForNextTimeLine(program, harnessName string) string {
	return "Keep for next time. When the user makes a decision that should hold in later sessions, record it: `" + program + " decisions record --kind ruling --id <short-name> --title \"<the decision>\" --reviewed-by operator:user`. " +
		"When you find and fix a mistake, save the lesson: `" + program + " memory lesson --why \"<what went wrong>\" --how \"<what to do instead>\" --by agent:" + harnessName + "`. " +
		"When a piece of work ends or the user stops, save a handoff: `" + program + " handoff write --decided \"<what was decided>\" --open \"<what is left>\"`."
}

func rulesNotSetSentence(program string) string {
	return "The user has not set their rules yet; their rules file is still the starting template. When it fits, offer to set it now: `" + program + " rules questions` prints the five questions."
}

// handoffSaveLine is the short ask the start text carried before the keep
// paragraph. It is the last choice: a start with too little room for the
// paragraph still asks for the handoff, as it did before.
func handoffSaveLine(program string) string {
	return "When a piece of work ends or the user stops, save a handoff for the next session: `" + program + " handoff write --decided \"<what was decided>\" --open \"<what is left>\"`."
}

// keepForNextTimeParts are the keep parts from longest to shortest; the start
// text takes the first one that fits.
func keepForNextTimeParts(fx Fixture, homePath, program string) []string {
	harnessName, _ := pointerHarnessAndCwd(fx)
	keep := keepForNextTimeLine(program, harnessName)
	if tooltopology.OperatorModelIsTemplate(homePath) {
		return []string{keep + " " + rulesNotSetSentence(program), keep, handoffSaveLine(program)}
	}
	return []string{keep, handoffSaveLine(program)}
}
