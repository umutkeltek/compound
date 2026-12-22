package contract

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"time"
)

const MemoryPromptCheckUsage = "usage: compound memory prompt-check [--words] [--json] [--fresh [--cwd DIR]] < message\n" +
	"  reads one operator message on stdin and prints the open work items, memory tree notes and typed knowledge notes (at most 3) that match it (at most 1,600 bytes; nothing for a short reply)\n" +
	"  --words  also the user's earlier words from the words pages (words_dirs); off by default because the per-message hook already carries them\n" +
	"  --fresh  the message is the first one of a new chat: a message that names no task (\"what about now?\") gets the asks the user last made in --cwd (default: this folder) with owner, state and outcome from " + RecentAsksRelPath + ", or one short question when none was made there"

func RunMemoryPromptCheckCLI(homePath string, args []string, stdin io.Reader, stdout, stderr io.Writer, now time.Time) int {
	asJSON, words, fresh, cwd := false, false, false, ""
	for i := 0; i < len(args); i++ {
		switch a := args[i]; {
		case a == "--json":
			asJSON = true
		case a == "--words":
			words = true
		case a == "--fresh":
			fresh = true
		case a == "--cwd" && i+1 < len(args):
			i++
			cwd = args[i]
		default:
			fmt.Fprintln(stderr, MemoryPromptCheckUsage)
			return 2
		}
	}
	message, err := io.ReadAll(io.LimitReader(stdin, 256<<10))
	if err != nil {
		fmt.Fprintln(stderr, "error:", err)
		return 1
	}
	emit := func(value any, text string) int {
		if !asJSON {
			if text != "" {
				fmt.Fprintln(stdout, text)
			}
			return 0
		}
		data, err := json.MarshalIndent(value, "", "  ")
		if err != nil {
			fmt.Fprintln(stderr, "error:", err)
			return 1
		}
		fmt.Fprintln(stdout, string(data))
		return 0
	}
	if fresh && BareFollowUp(string(message)) {
		if cwd == "" {
			if cwd, err = os.Getwd(); err != nil {
				fmt.Fprintln(stderr, "error:", err)
				return 1
			}
		}
		f := FollowUpFor(homePath, cwd, string(message), now)
		text := f.Render()
		return emit(map[string]any{"follow_up": f, "text": text}, text)
	}
	r := PromptRecallWith(homePath, string(message), PromptRecallOptions{Words: words, Now: now})
	text := r.Render()
	return emit(map[string]any{"recall": r, "text": text}, text)
}
