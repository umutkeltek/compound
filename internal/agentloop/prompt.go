package agentloop

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

func systemPrompt(cfg Config) string {
	text := fmt.Sprintf(`You are Compound, a coding agent working alone in a terminal. Nobody can answer questions, so decide yourself and keep working until the task is done.

Tools: bash, read, edit, write.
- bash: every call is a new shell in %s, so cd does not carry over. A command is stopped after %d seconds unless you pass a larger timeout. Long output keeps its start and end, and the whole of it is saved to a file.
- Run builds and tests in the foreground with a timeout that is long enough, so you see how they end. Start servers with: nohup CMD > /tmp/NAME.log 2>&1 &
- read shows a file or an image. edit replaces exact text; put all changes to one file in one call. write creates or replaces a file.
- Calls that do not depend on each other belong together in one reply.

How to work:
- Take names, paths, versions, formats and data from the task and its files, not from memory.
- You can be stopped at any moment and are not told when, so get a complete working version in place early and improve it from there. Bash results show the time used so far.
- Finished means shown by a command, not believed. Check the real result against every requirement in the task, not only against tests you wrote yourself.
- End with a short summary and no tool call.`, cfg.Dir, int(cfg.CommandTimeout.Seconds()))
	for _, file := range instructionFiles(cfg.Dir) {
		if body, err := os.ReadFile(file); err == nil {
			text += fmt.Sprintf("\n\nInstructions from %s:\n%s", file, shorten(string(body), 40_000, file))
		}
	}
	return text
}

func instructionFiles(dir string) []string {
	var found []string
	for {
		for _, name := range []string{"AGENTS.md", "CLAUDE.md"} {
			path := filepath.Join(dir, name)
			if info, err := os.Stat(path); err == nil && info.Mode().IsRegular() {
				found = append([]string{path}, found...)
				break
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return found
		}
		dir = parent
	}
}

func recheckPrompt(task string) string {
	return `Before this counts as finished, check it the way the person who receives it will. The task again, word for word:

<task>
` + strings.TrimSpace(task) + `
</task>

Go through it one requirement at a time: behaviour, names, signatures, paths, formats, limits, what must keep running, what must stay unchanged. For each one, run something that shows the real result now. Do not rely on memory, or on tests you wrote from your own reading of the task. Look hardest at requirements that nothing has exercised yet, and at inputs the task implies without spelling them out.

A result you did not expect is a defect until you have found its cause, even when everything else looks right; never leave it out of the summary. A search whose output was cut has not shown you everything: narrow it and run it again.

Fix what is wrong and check it again. If everything already holds, change nothing. Put back whatever your checking itself changed: data, settings, running programs. Then reply with the short final summary.`
}

const (
	leakedCallNote = "That reply had a tool call written out as text, so nothing was run. Make the call again as a real tool call."
	emptyReplyNote = "That reply was empty. If work is left, go on with it; if the task is done, reply with a short summary."
	cutReplyNote   = "That reply was cut off at the length limit. Go on from there in smaller steps."
	handoffNote    = `The conversation is about to be shortened. Write notes for yourself so you can go on without it: what the task needs, what is done and how it was checked, files changed and why, commands that work here, what failed and why, services left running, and the exact next steps. Reply with the notes only, no tool call.`
)
