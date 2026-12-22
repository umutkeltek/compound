package agentloop

import (
	"encoding/json"
	"fmt"
	"slices"
	"strconv"
	"strings"
)

var argumentAliases = map[string]string{
	"file_path": "path", "filePath": "path", "filename": "path", "file": "path", "absolute_path": "path",
	"cmd": "command", "script": "command",
	"timeout_seconds": "timeout", "timeoutSeconds": "timeout", "timeout_sec": "timeout",
	"old_string": "old_text", "oldText": "old_text", "old_str": "old_text", "oldString": "old_text",
	"new_string": "new_text", "newText": "new_text", "new_str": "new_text", "newString": "new_text",
	"replaceAll": "replace_all", "text": "content", "contents": "content", "file_text": "content",
}

func parseArguments(raw string) (map[string]any, error) {
	if strings.TrimSpace(raw) == "" {
		return map[string]any{}, nil
	}
	var parsed map[string]any
	if err := json.Unmarshal([]byte(raw), &parsed); err != nil {
		if json.Unmarshal([]byte(escapeControls(raw)), &parsed) != nil {
			return nil, fmt.Errorf("the arguments are not valid JSON (%v), so nothing was run; a reply cut at the length limit also looks like this, so try a smaller call", err)
		}
	}
	return withoutAliases(parsed), nil
}

func withoutAliases(args map[string]any) map[string]any {
	for alias, name := range argumentAliases {
		if value, found := args[alias]; found {
			if _, taken := args[name]; !taken {
				args[name] = value
			}
			delete(args, alias)
		}
	}
	return args
}

func escapeControls(raw string) string {
	var out strings.Builder
	inString, escaped := false, false
	for _, r := range raw {
		switch {
		case inString && !escaped && r < 0x20:
			fmt.Fprintf(&out, `\u%04x`, r)
			continue
		case r == '"' && !escaped:
			inString = !inString
		}
		escaped = inString && r == '\\' && !escaped
		out.WriteRune(r)
	}
	return out.String()
}

func missing(tool string, args map[string]any, usage string, required ...string) error {
	var absent []string
	for _, name := range required {
		if _, found := args[name]; !found {
			absent = append(absent, name)
		}
	}
	if len(absent) == 0 {
		return nil
	}
	given := make([]string, 0, len(args))
	for name := range args {
		given = append(given, name)
	}
	slices.Sort(given)
	return fmt.Errorf("%s needs %s (given: %s). It takes: %s", tool, strings.Join(absent, ", "), strings.Join(given, ", "), usage)
}

func textArgument(args map[string]any, name string) string {
	switch value := args[name].(type) {
	case nil:
		return ""
	case string:
		return value
	default:
		encoded, _ := json.MarshalIndent(value, "", "  ")
		return string(encoded)
	}
}

func numberArgument(args map[string]any, name string) float64 {
	switch value := args[name].(type) {
	case float64:
		return value
	case string:
		number, _ := strconv.ParseFloat(strings.TrimSuffix(strings.TrimSpace(value), "s"), 64)
		return number
	}
	return 0
}

func flagArgument(args map[string]any, name string) bool {
	switch value := args[name].(type) {
	case bool:
		return value
	case string:
		return strings.EqualFold(value, "true")
	}
	return false
}
