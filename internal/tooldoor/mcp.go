package tooldoor

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"compound/internal/home"
)

const (
	MCPFindToolName = "compound_tools_find"
	MCPRunToolName  = "compound_tools_run"
	MCPCallToolName = "compound_tools_call"
	maxCallTextByte = 64 << 10
	mcpMaxQueryRune = 300
)

type MCPDescriptor struct {
	Name        string
	Description string
	InputSchema map[string]interface{}
}

func MCPDescriptors() []MCPDescriptor {
	reach := ""
	if homePath, err := home.Resolve(""); err == nil {
		reach = ServerSummary(homePath)
	}
	return []MCPDescriptor{
		{
			Name:        MCPFindToolName,
			Description: "Find tools across every tool server Compound knows by plain words. Returns call signatures to use in compound_tools_run and says which tools are allowed (read-only) and which are refused." + reach,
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
			Name:        MCPCallToolName,
			Description: "Call one tool on any tool server Compound knows, directly: use it for tools that act (simulator, browser, design, deploy, store and ad tools) or return pictures, and for a single read. Read-only tools run at once; acting tools run only when Compound's policy allows that action (standing grants decide outward and money actions); anything else is refused. Pictures come back as images and are saved on disk. Pass work=<work id> when the action belongs to a tracked job." + reach,
			InputSchema: map[string]interface{}{
				"type": "object",
				"properties": map[string]interface{}{
					"server": map[string]interface{}{"type": "string", "minLength": 1, "maxLength": 128},
					"tool":   map[string]interface{}{"type": "string", "minLength": 1, "maxLength": 128},
					"args":   map[string]interface{}{"type": "object"},
					"work":   map[string]interface{}{"type": "string", "maxLength": 134},
				},
				"required":             []string{"server", "tool"},
				"additionalProperties": false,
			},
		},
		{
			Name:        MCPRunToolName,
			Description: "Run a short TypeScript script in a sandbox with no file, settings or network access except the tool gateway. Call tools as `const r = await tools.<server>.<tool>({...})` (signatures from compound_tools_find), chain several calls, and print only what you need with console.log; the printed text is returned. Only read-only tools are allowed; keys stay outside the sandbox; import is not available." + reach,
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
	return name == MCPFindToolName || name == MCPRunToolName || name == MCPCallToolName
}

type Content struct {
	Type     string
	Text     string
	Data     string
	MimeType string
}

func MCPCallContent(name string, raw json.RawMessage) ([]Content, bool) {
	if name != MCPCallToolName {
		text, isError := MCPCall(name, raw)
		return []Content{{Type: "text", Text: text}}, isError
	}
	homePath, err := home.Resolve("")
	if err != nil {
		return []Content{{Type: "text", Text: "error: " + err.Error()}}, true
	}
	var args struct {
		Server string          `json:"server"`
		Tool   string          `json:"tool"`
		Args   json.RawMessage `json:"args"`
		Work   string          `json:"work"`
	}
	if err := strictDecode(raw, &args); err != nil {
		return []Content{{Type: "text", Text: "error: invalid arguments: want {server, tool, args?, work?}"}}, true
	}
	door, err := OpenDoor(homePath)
	if err != nil {
		return []Content{{Type: "text", Text: "error: " + err.Error()}}, true
	}
	outcome, callErr := door.Call(context.Background(), CallOptions{Server: args.Server, Tool: args.Tool, Args: args.Args, WorkID: args.Work, Caller: "mcp"})
	return CallContent(outcome, callErr), callErr != nil
}

func CallContent(outcome CallOutcome, callErr error) []Content {
	var text strings.Builder
	if callErr != nil {
		text.WriteString("Refused or failed: " + callErr.Error() + "\n")
	}
	if len(outcome.Result) > 0 {
		var pretty bytes.Buffer
		if json.Indent(&pretty, outcome.Result, "", "  ") != nil {
			pretty.Reset()
			pretty.Write(outcome.Result)
		}
		body := pretty.String()
		if len(body) > maxCallTextByte {
			body = body[:maxCallTextByte] + "\n[result cut at 64 KiB]"
		}
		text.WriteString(body + "\n")
	}
	for _, image := range outcome.Images {
		text.WriteString("[picture saved at " + image.Path + "]\n")
	}
	text.WriteString("[call " + outcome.CallID + " " + outcome.Kind)
	if outcome.PolicyOutcome != "" {
		text.WriteString(", policy " + outcome.PolicyOutcome)
	}
	text.WriteString("]")
	content := []Content{{Type: "text", Text: text.String()}}
	for _, image := range outcome.Images {
		if len(image.Data) > 0 {
			content = append(content, Content{Type: "image", Data: image.Base64(), MimeType: image.MimeType})
		}
	}
	return content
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

func ServerSummary(homePath string) string {
	catalog, err := LoadCatalog(homePath)
	if err != nil {
		return ""
	}
	loaded, err := LoadPolicy(homePath)
	if err != nil {
		return ""
	}
	var allowed, other []string
	for _, server := range catalog.Servers {
		if len(server.Tools) == 0 {
			continue
		}
		usable := false
		for _, tool := range server.Tools {
			if loaded.Policy.DecideCall(server.Name, tool.Name).Kind != "refused" {
				usable = true
				break
			}
		}
		if usable {
			allowed = append(allowed, server.Name)
		} else {
			other = append(other, server.Name)
		}
	}
	summary := ""
	if len(allowed) > 0 {
		summary += " Servers with allowed tools: " + strings.Join(allowed, ", ") + "."
	}
	if len(other) > 0 {
		summary += " Listed but refused: " + strings.Join(other, ", ") + "."
	}
	return summary
}
