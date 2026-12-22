package agentloop

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
)

const editEchoLimit = 1_500

type replacement struct {
	old, new string
	all      bool
}

func replacements(args map[string]any) ([]replacement, error) {
	raw := args["edits"]
	if encoded, isText := raw.(string); isText {
		var decoded any
		if err := json.Unmarshal([]byte(encoded), &decoded); err != nil {
			return nil, fmt.Errorf("edits must be a list, not text: %w", err)
		}
		raw = decoded
	}
	list, isList := raw.([]any)
	if single, isSingle := raw.(map[string]any); isSingle {
		list, isList = []any{single}, true
	}
	if raw == nil {
		list, isList = []any{args}, true
	}
	if !isList || len(list) == 0 {
		return nil, errors.New("edits must be a list with at least one {old_text, new_text}")
	}
	edits := make([]replacement, 0, len(list))
	for i, item := range list {
		fields, isObject := item.(map[string]any)
		if !isObject {
			return nil, fmt.Errorf("edit %d is not an object with old_text and new_text", i+1)
		}
		fields = withoutAliases(fields)
		if err := missing(fmt.Sprintf("edit %d", i+1), fields, "old_text, new_text, replace_all", "old_text", "new_text"); err != nil {
			return nil, err
		}
		edits = append(edits, replacement{textArgument(fields, "old_text"), textArgument(fields, "new_text"), flagArgument(fields, "replace_all")})
	}
	return edits, nil
}

func (t *Toolbox) edit(args map[string]any) (Result, error) {
	if err := missing("edit", args, editUsage, "path"); err != nil {
		return Result{}, err
	}
	edits, err := replacements(args)
	if err != nil {
		return Result{}, err
	}
	path := t.path(args)
	info, err := os.Stat(path)
	if err != nil {
		return Result{}, err
	}
	body, err := os.ReadFile(path)
	if err != nil {
		return Result{}, err
	}
	content := string(body)
	var problems []string
	var echo strings.Builder
	for i, edit := range edits {
		changed, at, err := edit.apply(content)
		if err != nil {
			problems = append(problems, fmt.Sprintf("edit %d: %v", i+1, err))
			continue
		}
		content = changed
		echo.WriteString(numbered(content, at, edit.new))
	}
	if len(problems) > 0 {
		return Result{}, fmt.Errorf("nothing was changed in %s\n%s", path, strings.Join(problems, "\n"))
	}
	if err := os.WriteFile(path, []byte(content), info.Mode().Perm()); err != nil {
		return Result{}, err
	}
	return Result{Text: fmt.Sprintf("Changed %s. It now reads:\n%s", path, shorten(echo.String(), editEchoLimit, ""))}, nil
}

func (r replacement) apply(content string) (string, int, error) {
	if r.old == "" {
		return "", 0, errors.New("old_text is empty; use write to create a file")
	}
	if r.old == r.new {
		return "", 0, errors.New("old_text and new_text are the same")
	}
	found := strings.Count(content, r.old)
	switch {
	case found == 1 || (found > 1 && r.all):
		return strings.ReplaceAll(content, r.old, r.new), strings.Index(content, r.old), nil
	case found > 1:
		return "", 0, fmt.Errorf("old_text occurs %d times; add surrounding lines or set replace_all", found)
	}
	if start, end, unique := looseMatch(content, r.old); unique {
		replaced := r.new
		if strings.HasSuffix(content[start:end], "\n") && !strings.HasSuffix(replaced, "\n") {
			replaced += "\n"
		}
		return content[:start] + replaced + content[end:], start, nil
	}
	return "", 0, fmt.Errorf("old_text is not in the file%s", closest(content, r.old))
}

func looseMatch(content, old string) (int, int, bool) {
	have, want := strings.SplitAfter(content, "\n"), strings.Split(strings.TrimRight(old, "\r\n"), "\n")
	start, end, matches, offset := 0, 0, 0, 0
	for i := 0; i+len(want) <= len(have); i++ {
		size, same := 0, true
		for j, line := range want {
			same = same && strings.TrimRight(have[i+j], " \t\r\n") == strings.TrimRight(line, " \t\r")
			size += len(have[i+j])
		}
		if same {
			start, end = offset, offset+size
			matches++
		}
		offset += len(have[i])
	}
	return start, end, matches == 1
}

func closest(content, old string) string {
	wanted := ""
	for line := range strings.Lines(old) {
		if trimmed := strings.TrimSpace(line); len(trimmed) > len(wanted) {
			wanted = trimmed
		}
	}
	lines := strings.Split(content, "\n")
	for i, line := range lines {
		if len(wanted) > 5 && strings.Contains(line, wanted) {
			from, to := max(i-3, 0), min(i+4, len(lines))
			return fmt.Sprintf("; the nearest place, lines %d-%d, reads:\n%s", from+1, to, strings.Join(lines[from:to], "\n"))
		}
	}
	return "; read the file again and copy the text exactly"
}

func numbered(content string, at int, text string) string {
	from := strings.Count(content[:at], "\n")
	lines := strings.Split(content, "\n")
	to := min(from+strings.Count(text, "\n")+2, len(lines))
	from = max(from-1, 0)
	var out strings.Builder
	for i := from; i < to; i++ {
		fmt.Fprintf(&out, "%d: %s\n", i+1, lines[i])
	}
	return out.String()
}
