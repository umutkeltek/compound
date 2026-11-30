package tooldoor

import (
	"encoding/json"
	"fmt"
	"regexp"
	"sort"
	"strings"
)

const (
	maxSchemaDepth       = 3
	maxSignatureDescRune = 200
)

var jsIdentifier = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$]*$`)

func accessor(name string) string {
	if jsIdentifier.MatchString(name) {
		return "." + name
	}
	quoted, _ := json.Marshal(name)
	return "[" + string(quoted) + "]"
}

func CallExpression(server, tool string) string {
	return "tools" + accessor(server) + accessor(tool)
}

func Signature(server string, tool Tool) string {
	args := "{}"
	if len(tool.InputSchema) > 0 {
		var schema map[string]any
		if err := json.Unmarshal(tool.InputSchema, &schema); err == nil {
			args = tsType(schema, 0)
		}
	}
	optional := "?"
	if requiresArgs(tool.InputSchema) {
		optional = ""
	}
	return fmt.Sprintf("%s(args%s: %s): Promise<unknown>", CallExpression(server, tool.Name), optional, args)
}

func ShortDescription(text string) string {
	text = strings.Join(strings.Fields(text), " ")
	runes := []rune(text)
	if len(runes) <= maxSignatureDescRune {
		return text
	}
	return strings.TrimSpace(string(runes[:maxSignatureDescRune])) + "…"
}

func requiresArgs(raw json.RawMessage) bool {
	var schema struct {
		Required []string `json:"required"`
	}
	if json.Unmarshal(raw, &schema) != nil {
		return false
	}
	return len(schema.Required) > 0
}

func tsType(schema map[string]any, depth int) string {
	if schema == nil {
		return "unknown"
	}
	if values, ok := schema["enum"].([]any); ok && len(values) > 0 {
		parts := make([]string, 0, len(values))
		for _, value := range values {
			literal, err := json.Marshal(value)
			if err != nil {
				return "unknown"
			}
			parts = append(parts, string(literal))
		}
		return strings.Join(parts, " | ")
	}
	if value, ok := schema["const"]; ok {
		literal, err := json.Marshal(value)
		if err == nil {
			return string(literal)
		}
	}
	for _, key := range []string{"anyOf", "oneOf"} {
		if options, ok := schema[key].([]any); ok && len(options) > 0 {
			return unionOf(options, depth)
		}
	}
	switch typed := schema["type"].(type) {
	case []any:
		parts := make([]string, 0, len(typed))
		for _, item := range typed {
			name, _ := item.(string)
			parts = append(parts, tsType(withType(schema, name), depth))
		}
		return strings.Join(uniqueStrings(parts), " | ")
	case string:
		return tsTypeNamed(schema, typed, depth)
	}
	if _, ok := schema["properties"]; ok {
		return tsTypeNamed(schema, "object", depth)
	}
	return "unknown"
}

func tsTypeNamed(schema map[string]any, name string, depth int) string {
	switch name {
	case "string":
		return "string"
	case "integer", "number":
		return "number"
	case "boolean":
		return "boolean"
	case "null":
		return "null"
	case "array":
		item, _ := schema["items"].(map[string]any)
		inner := tsType(item, depth+1)
		if strings.Contains(inner, "|") {
			inner = "(" + inner + ")"
		}
		return inner + "[]"
	case "object":
		return tsObject(schema, depth)
	}
	return "unknown"
}

func tsObject(schema map[string]any, depth int) string {
	properties, _ := schema["properties"].(map[string]any)
	if len(properties) == 0 || depth >= maxSchemaDepth {
		return "Record<string, unknown>"
	}
	required := map[string]bool{}
	if list, ok := schema["required"].([]any); ok {
		for _, item := range list {
			if name, ok := item.(string); ok {
				required[name] = true
			}
		}
	}
	names := make([]string, 0, len(properties))
	for name := range properties {
		names = append(names, name)
	}
	sort.Slice(names, func(i, j int) bool {
		if required[names[i]] != required[names[j]] {
			return required[names[i]]
		}
		return names[i] < names[j]
	})
	fields := make([]string, 0, len(names))
	for _, name := range names {
		property, _ := properties[name].(map[string]any)
		key := name
		if !jsIdentifier.MatchString(name) {
			quoted, _ := json.Marshal(name)
			key = string(quoted)
		}
		marker := "?"
		if required[name] {
			marker = ""
		}
		fields = append(fields, fmt.Sprintf("%s%s: %s", key, marker, tsType(property, depth+1)))
	}
	return "{ " + strings.Join(fields, "; ") + " }"
}

func unionOf(options []any, depth int) string {
	parts := make([]string, 0, len(options))
	for _, option := range options {
		schema, _ := option.(map[string]any)
		parts = append(parts, tsType(schema, depth))
	}
	return strings.Join(uniqueStrings(parts), " | ")
}

func withType(schema map[string]any, name string) map[string]any {
	copied := make(map[string]any, len(schema))
	for key, value := range schema {
		copied[key] = value
	}
	copied["type"] = name
	return copied
}

func uniqueStrings(values []string) []string {
	seen := map[string]bool{}
	out := make([]string, 0, len(values))
	for _, value := range values {
		if seen[value] {
			continue
		}
		seen[value] = true
		out = append(out, value)
	}
	return out
}
