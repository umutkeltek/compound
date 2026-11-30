package tooldoor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"time"

	"compound/internal/home"
)

const (
	MCPFindToolName = "compound_tools_find"
	MCPRunToolName  = "compound_tools_run"
	mcpMaxQueryRune = 300
)

type MCPDescriptor struct {
	Name        string
	Description string
	InputSchema map[string]interface{}
}

func MCPDescriptors() []MCPDescriptor {
	return []MCPDescriptor{
		{
			Name:        MCPFindToolName,
			Description: "Find tools across every tool server Compound knows (search, analytics, app sales, store data and more) by plain words. Returns call signatures to use in compound_tools_run and says which tools are allowed (read-only) and which are refused.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"query": map[string]interface{}{"type": "string", "minLength": 1, "maxLength": mcpMaxQueryRune, "description": "What the tool should do, in plain words"},
					"limit": map[string]interface{}{"type": "integer", "minimum": 1, "maximum": 25},
				},
				"required":             []string{"query"},
				"additionalProperties": false,
			},
		},
		{
			Name:        MCPRunToolName,
			Description: "Run a short TypeScript script in a sandbox with no file, settings or network access except the tool gateway. Call tools as `const r = await tools.<server>.<tool>({...})` (signatures from compound_tools_find), chain several calls, and print only what you need with console.log; the printed text is returned. Only read-only tools are allowed; keys stay outside the sandbox; import is not available.",
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"code":            map[string]interface{}{"type": "string", "minLength": 1, "maxLength": MaxScriptBytes},
					"timeout_seconds": map[string]interface{}{"type": "integer", "minimum": 1, "maximum": int(MaxRunTimeout.Seconds())},
				},
				"required":             []string{"code"},
				"additionalProperties": false,
			},
		},
	}
}

func IsMCPTool(name string) bool {
	return name == MCPFindToolName || name == MCPRunToolName
}

func MCPCall(name string, raw json.RawMessage) (string, bool) {
	homePath, err := home.Resolve("")
	if err != nil {
		return "error: " + err.Error(), true
	}
	switch name {
	case MCPFindToolName:
		var args struct {
			Query string `json:"query"`
			Limit int    `json:"limit"`
		}
		if err := strictDecode(raw, &args); err != nil || len([]rune(args.Query)) > mcpMaxQueryRune || args.Limit < 0 || args.Limit > 25 {
			return "error: invalid arguments: want {query, limit?}", true
		}
		text, _, err := FindText(homePath, args.Query, args.Limit)
		if err != nil {
			return "error: " + err.Error(), true
		}
		return text, false
	case MCPRunToolName:
		var args struct {
			Code           string `json:"code"`
			TimeoutSeconds int    `json:"timeout_seconds"`
		}
		if err := strictDecode(raw, &args); err != nil || args.TimeoutSeconds < 0 || time.Duration(args.TimeoutSeconds)*time.Second > MaxRunTimeout {
			return "error: invalid arguments: want {code, timeout_seconds?}", true
		}
		door, err := OpenDoor(homePath)
		if err != nil {
			return "error: " + err.Error(), true
		}
		outcome, runErr := door.Run(context.Background(), RunOptions{Script: args.Code, Timeout: time.Duration(args.TimeoutSeconds) * time.Second, Caller: "mcp"})
		return RunText(outcome, runErr), runErr != nil || outcome.ExitCode != 0
	}
	return "error: unknown tool", true
}

func strictDecode(raw json.RawMessage, target any) error {
	if len(raw) == 0 {
		return errors.New("arguments required")
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	return decoder.Decode(target)
}
