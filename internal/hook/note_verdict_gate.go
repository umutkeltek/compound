package hook

import (
	"strings"
	"time"

	"compound/internal/contract"
	"compound/internal/policy"
)

func NoteVerdictPolicyGate(command []string, cwd string, now time.Time) contract.NoteVerdictGateDecision {
	words := make([]string, 0, len(command))
	for i, word := range command {
		if i == 0 {
			words = append(words, word)
			continue
		}
		words = append(words, noteVerdictShellWord(word))
	}
	monitored := policy.MonitorToolAction(policy.ToolActionRequest{
		Actor: "mcp:" + contract.NoteVerdictToolName, Harness: "mcp", Tool: "Bash", Cwd: cwd,
		Arguments:          map[string]any{"command": strings.Join(words, " ")},
		ToolSchemaRevision: "builtin:bash",
		FirstPartyCommands: LiveFirstPartyCommands(),
	}, policy.DefaultConfig(), now)
	return contract.NoteVerdictGateDecision{
		ActionIntent:   monitored.Intent.ID,
		PolicyDecision: monitored.Decision.ID,
		Outcome:        monitored.Decision.Outcome,
		Allowed:        policy.Allowed(monitored.Decision) && monitored.Intent.Validate() == nil,
	}
}

func noteVerdictShellWord(word string) string {
	if !strings.Contains(word, "'") {
		return "'" + word + "'"
	}
	return `"` + strings.NewReplacer(`\`, `\\`, `"`, `\"`, "$", `\$`, "`", "\\`").Replace(word) + `"`
}
