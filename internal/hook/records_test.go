package hook

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

const lightSettingJSON = `{"schema_version":"compound.records_setting.v0.1","mode":"light","keep_days":30}`

func lightLine(t *testing.T, raw string) (SpoolLine, string) {
	t.Helper()
	in := DecodeSpoolInput([]byte(raw))
	if in.Err != nil {
		t.Fatalf("test input is not JSON: %v\n%s", in.Err, raw)
	}
	line := LightSpoolLine(NewSpoolLine("pre-tool-use", "claude_code", in, recordsTestNow, nil))
	encoded, _ := json.Marshal(line)
	return line, string(encoded)
}

func keptToolInput(t *testing.T, line SpoolLine) map[string]any {
	t.Helper()
	var input struct {
		ToolInput map[string]any `json:"tool_input"`
	}
	if err := json.Unmarshal(line.Input, &input); err != nil {
		t.Fatalf("light input: %v: %s", err, line.Input)
	}
	return input.ToolInput
}

func oldDayFile(t *testing.T, dir string, days int) string {
	t.Helper()
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(dir, recordsTestNow.AddDate(0, 0, -days).Format("2006-01-02")+".ndjson")
	if err := os.WriteFile(path, []byte("{}\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func spoolDayBytes(t *testing.T, homePath string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(SpoolDir(homePath), recordsTestNow.Format("2006-01-02")+".ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	return string(data)
}

func TestLightLineKeepsOnlyNamesAndFingerprintsEverythingElse(t *testing.T) {
	raw, _ := json.Marshal(map[string]any{
		"hook_event_name": "PreToolUse", "session_id": "s1", "cwd": "/w", "tool_name": "Grep",
		"transcript_path": "/t.jsonl", "prompt_echo": "CANARY top-level text that is long enough",
		"tool_input": map[string]any{
			"pattern": "invoice", "path": "/w", "paths": []string{"/w/a", "/w/b"}, "url": "https://example.com",
			"command": `grep -n invoice "CANARY in quotes"`, "content": "CANARY body of a letter, long enough to hash",
			"edits": []map[string]string{{"old_string": "CANARY"}}, "file_path": map[string]string{"nested": "CANARY"},
		},
	})
	line, encoded := lightLine(t, string(raw))
	if strings.Contains(encoded, "CANARY") {
		t.Fatalf("light line kept free text: %s", encoded)
	}
	kept := keptToolInput(t, line)
	if kept["pattern"] != "invoice" || kept["path"] != "/w" || kept["url"] != "https://example.com" || len(kept["paths"].([]any)) != 2 || kept["command"] != "grep -n invoice " {
		t.Fatalf("light line lost a naming field or the command beginning: %s", line.Input)
	}
	if !strings.Contains(string(line.Input), `"transcript_path":"/t.jsonl"`) || !strings.Contains(string(line.Input), `"cwd":"/w"`) {
		t.Fatalf("light line lost a top-level name: %s", line.Input)
	}
	for _, key := range []string{"prompt_echo", "tool_input.command", "tool_input.content", "tool_input.edits", "tool_input.file_path"} {
		if fp, ok := line.Omitted[key]; !ok || fp.Bytes == 0 {
			t.Fatalf("omitted[%s] = %+v (all: %+v)", key, fp, line.Omitted)
		}
	}
	if line.Records != RecordsLight {
		t.Fatalf("records marker = %q", line.Records)
	}
}

func TestAllowlistedNamesAreKeptOnlyWhenShortSingleLineText(t *testing.T) {
	letter := "Dear client, CANARY " + strings.Repeat("your balance is due. ", 30)
	manyPaths := make([]string, 51)
	for i := range manyPaths {
		manyPaths[i] = "/w/CANARY" + strings.Repeat("x", i)
	}
	cases := map[string]any{
		"list holding a whole letter": map[string]any{"pattern": []string{letter}},
		"long string":                 map[string]any{"path": "/w/" + letter},
		"string with a line break":    map[string]any{"file_path": "/w/a.txt\nCANARY"},
		"nested object":               map[string]any{"url": map[string]string{"href": "CANARY"}},
		"list of 51":                  map[string]any{"paths": manyPaths},
		"property name with spaces":   map[string]any{"Dear Alice, CANARY": true},
		"property name too long":      map[string]any{"CANARY" + strings.Repeat("k", 70): 1},
	}
	for name, toolInput := range cases {
		raw, _ := json.Marshal(map[string]any{"session_id": "s1", "tool_name": "mcp__new__tool", "tool_input": toolInput})
		line, encoded := lightLine(t, string(raw))
		if strings.Contains(encoded, "CANARY") || len(line.Omitted) == 0 {
			t.Fatalf("%s: kept text or no fingerprint: %s", name, encoded)
		}
	}
	top := `{"session_id":"s1\nCANARY","tool_name":"Bash","CANARY top key":"x","tool_input":{"command":"ls"}}`
	line, encoded := lightLine(t, top)
	if strings.Contains(encoded, "CANARY") || line.SessionID != "" {
		t.Fatalf("top-level ids were not shape-checked: %s", encoded)
	}
}

func TestCommandKeepsOnlyItsBeginningUpToQuotesHereDocsAndLineBreaks(t *testing.T) {
	cases := []struct{ command, kept string }{
		{"cat <<EOF > letter.txt\nCANARY Dear Alice\nEOF", "cat "},
		{"cat <<'EOF'\nCANARY\nEOF", "cat "},
		{`echo "Dear Alice CANARY" > a.txt`, "echo "},
		{`git commit -m "CANARY summary"`, "git commit -m "},
		{"printf 'CANARY'", "printf "},
		{"echo `CANARY`", "echo "},
		{"ls -la\nCANARY on the second line", "ls -la"},
		{"python3 -c x " + strings.Repeat("a", 200) + " CANARY", "python3 -c x " + strings.Repeat("a", 107)},
		{"go test ./internal/hook", "go test ./internal/hook"},
	}
	for _, tc := range cases {
		raw, _ := json.Marshal(map[string]any{"session_id": "s1", "tool_name": "Bash", "tool_input": map[string]any{"command": tc.command}})
		line, encoded := lightLine(t, string(raw))
		if strings.Contains(encoded, "CANARY") {
			t.Fatalf("command %q leaked: %s", tc.command, encoded)
		}
		if got := keptToolInput(t, line)["command"]; got != tc.kept {
			t.Fatalf("command %q kept %q, want %q", tc.command, got, tc.kept)
		}
		fp, cut := line.Omitted["tool_input.command"]
		commandJSON, _ := json.Marshal(tc.command)
		if (tc.kept != tc.command) != cut || (cut && fp.Bytes != len(commandJSON)) {
			t.Fatalf("command %q: fingerprint %+v present=%v", tc.command, fp, cut)
		}
	}
}

func TestShortValuesKeepOnlyTheirSize(t *testing.T) {
	line, _ := lightLine(t, `{"session_id":"s1","tool_name":"mcp__bank__pin","tool_input":{"pin":"0427","ok":"yes","note":"a value that is long enough to fingerprint"}}`)
	for _, key := range []string{"tool_input.pin", "tool_input.ok"} {
		if fp := line.Omitted[key]; fp.SHA256 != "" || fp.Bytes == 0 {
			t.Fatalf("short value %s = %+v, want its size only", key, fp)
		}
	}
	if fp := line.Omitted["tool_input.note"]; len(fp.SHA256) != 64 {
		t.Fatalf("long value fingerprint = %+v", fp)
	}
}

func TestUnknownToolInputShapeLandsAsFingerprints(t *testing.T) {
	for _, raw := range []string{
		`{"session_id":"s1","tool_name":"mcp__new__tool","tool_input":{"subject":"CANARY","body":{"html":"CANARY"},"count":3}}`,
		`{"session_id":"s1","tool_name":"mcp__new__tool","tool_input":"CANARY as a bare string"}`,
		`{"session_id":"s1","tool_name":"mcp__new__tool","tool_input":["CANARY"],"future_field":{"text":"CANARY"}}`,
		`{"session_id":"s1","tool_name":"Bash","tool_input":{"command":{"script":"CANARY"}}}`,
	} {
		line, encoded := lightLine(t, raw)
		if strings.Contains(encoded, "CANARY") || len(line.Omitted) == 0 {
			t.Fatalf("unknown shape kept text or no fingerprint:\n in %s\nout %s", raw, encoded)
		}
	}
}

func TestSettingStatesDecideTextAndRemoval(t *testing.T) {
	schema := `"schema_version":"compound.records_setting.v0.1"`
	cases := []struct {
		name, setting string
		light, prune  bool
		damaged       bool
	}{
		{name: "light, days missing means 30", setting: `{` + schema + `,"mode":"light"}`, light: true, prune: true},
		{name: "light, 0 keeps forever", setting: `{` + schema + `,"mode":"light","keep_days":0}`, light: true},
		{name: "full with removal", setting: `{` + schema + `,"mode":"full","keep_days":30}`, prune: true},
		{name: "truncated", setting: `{`, light: true, damaged: true},
		{name: "not an object", setting: `[]`, light: true, damaged: true},
		{name: "null", setting: `null`, light: true, damaged: true},
		{name: "unknown mode", setting: `{` + schema + `,"mode":"typo","keep_days":1}`, light: true, damaged: true},
		{name: "full with negative days", setting: `{` + schema + `,"mode":"full","keep_days":-1}`, light: true, damaged: true},
		{name: "days as text", setting: `{` + schema + `,"mode":"full","keep_days":"30"}`, light: true, damaged: true},
		{name: "days not whole", setting: `{` + schema + `,"mode":"light","keep_days":1.5}`, light: true, damaged: true},
		{name: "unknown schema", setting: `{"schema_version":"compound.records_setting.v9","mode":"full","keep_days":30}`, light: true, damaged: true},
		{name: "no schema", setting: `{"mode":"full","keep_days":30}`, light: true, damaged: true},
		{name: "unreadable", setting: "DIR", light: true, damaged: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			homePath := recordsTestHome(t, "")
			settingPath := filepath.Join(homePath, "config", "records.json")
			var err error
			if tc.setting == "DIR" {
				err = os.MkdirAll(filepath.Join(settingPath, "x"), 0o700)
			} else {
				err = os.WriteFile(settingPath, []byte(tc.setting), 0o600)
			}
			if err != nil {
				t.Fatal(err)
			}
			old := oldDayFile(t, SpoolDir(homePath), 31)
			runRecordsSpool(t, `{"session_id":"s1","tool_name":"Write","tool_input":{"file_path":"/w/a","content":"CANARY letter text"}}`, recordsTestNow)
			if text := spoolDayBytes(t, homePath); strings.Contains(text, "CANARY") == tc.light {
				t.Fatalf("light=%v but the spool line is: %s", tc.light, text)
			}
			if _, err := os.Stat(old); (err != nil) != tc.prune {
				t.Fatalf("31-day file removed=%v, want %v", err != nil, tc.prune)
			}
			var stdout, stderr bytes.Buffer
			RunRecordsCommand([]string{"show"}, &stdout, &stderr)
			initRecordsLine(&stdout, homePath, false, false)
			out := stdout.String()
			if tc.damaged != (strings.Count(out, "damaged") >= 2 && strings.Count(out, "compound records light") >= 2) {
				t.Fatalf("damaged=%v but show and init say:\n%s", tc.damaged, out)
			}
		})
	}
}

func TestRemovalNeverTouchesLinksFoldersOrALinkedSpool(t *testing.T) {
	homePath := recordsTestHome(t, lightSettingJSON)
	dir := SpoolDir(homePath)
	old := oldDayFile(t, dir, 31)
	outside := filepath.Join(t.TempDir(), "keep.txt")
	if err := os.WriteFile(outside, []byte("other home"), 0o600); err != nil {
		t.Fatal(err)
	}
	linkName := filepath.Join(dir, recordsTestNow.AddDate(0, 0, -40).Format("2006-01-02")+".ndjson")
	folderName := filepath.Join(dir, recordsTestNow.AddDate(0, 0, -50).Format("2006-01-02")+".ndjson")
	if err := os.Symlink(outside, linkName); err != nil {
		t.Skip("no symlinks here:", err)
	}
	if err := os.Mkdir(folderName, 0o700); err != nil {
		t.Fatal(err)
	}
	runRecordsSpool(t, `{"session_id":"s1","tool_name":"Read","tool_input":{"file_path":"/w/a"}}`, recordsTestNow)
	if _, err := os.Stat(old); err == nil {
		t.Fatal("the regular 31-day file was not removed")
	}
	if info, err := os.Lstat(linkName); err != nil || info.Mode()&os.ModeSymlink == 0 {
		t.Fatalf("a link named like a day file was removed: %v", err)
	}
	if info, err := os.Lstat(folderName); err != nil || !info.IsDir() {
		t.Fatalf("a folder named like a day file was removed: %v", err)
	}

	for _, linked := range []string{SpoolRelDir, "observed"} {
		homePath := recordsTestHome(t, lightSettingJSON)
		other := t.TempDir()
		target := other
		if linked == "observed" {
			target = filepath.Join(other, "hook-spool")
		}
		otherOld := oldDayFile(t, target, 31)
		linkPath := filepath.Join(homePath, filepath.FromSlash(linked))
		if err := os.RemoveAll(linkPath); err != nil {
			t.Fatal(err)
		}
		if err := os.Symlink(other, linkPath); err != nil {
			t.Fatal(err)
		}
		runRecordsSpool(t, `{"session_id":"s1","tool_name":"Write","tool_input":{"file_path":"/w/a","content":"CANARY letter text"}}`, recordsTestNow)
		if _, err := os.Stat(otherOld); err != nil {
			t.Fatalf("%s linked: removal reached the link target: %v", linked, err)
		}
		written, err := os.ReadFile(filepath.Join(target, recordsTestNow.Format("2006-01-02")+".ndjson"))
		if err != nil || !strings.Contains(string(written), `"records":"light"`) || strings.Contains(string(written), "CANARY") {
			t.Fatalf("%s linked: writing stopped or was not light: %v %s", linked, err, written)
		}
		var stdout, stderr bytes.Buffer
		RunRecordsCommand([]string{"show"}, &stdout, &stderr)
		if !strings.Contains(stdout.String(), "Removal is off") || !strings.Contains(stdout.String(), "is a link") {
			t.Fatalf("%s linked: show does not say removal is off:\n%s", linked, stdout.String())
		}
	}
}

func TestRecordsTakesExactlyOneVerb(t *testing.T) {
	homePath := recordsTestHome(t, "")
	for _, args := range [][]string{{"show", "full"}, {"steps", "light"}, {"show", "show"}, {"full", "light"}} {
		var stdout, stderr bytes.Buffer
		if code := RunRecordsCommand(args, &stdout, &stderr); code != 2 {
			t.Fatalf("records %v exit %d, want 2", args, code)
		}
		if _, err := os.Stat(RecordsSettingPath(homePath)); err == nil {
			t.Fatalf("records %v changed the setting", args)
		}
	}
}

func TestRecordsCommandSwitchesAndSaysOldRecordsStay(t *testing.T) {
	homePath := recordsTestHome(t, "")
	runRecordsSpool(t, `{"session_id":"s1","tool_name":"Write","tool_input":{"file_path":"/w/a","content":"FIRSTFULLTEXT"}}`, recordsTestNow)
	var stdout, stderr bytes.Buffer
	if code := RunRecordsCommand([]string{"show"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "Records: full") {
		t.Fatalf("show on a home without the setting: %d %s %s", code, stdout.String(), stderr.String())
	}
	stdout.Reset()
	if code := RunRecordsCommand([]string{"light"}, &stdout, &stderr); code != 0 {
		t.Fatalf("light: %d %s", code, stderr.String())
	}
	out := stdout.String()
	if !strings.Contains(out, "Records: light") || !strings.Contains(out, "not rewritten") || !strings.Contains(out, "delete the day files") {
		t.Fatalf("light output = %s", out)
	}
	setting, exists, err := LoadRecordsSetting(homePath)
	if err != nil || !exists || setting.Mode != RecordsLight || setting.KeepDays != RecordsDefaultKeepDays {
		t.Fatalf("saved setting = %+v exists=%v err=%v", setting, exists, err)
	}
	runRecordsSpool(t, `{"session_id":"s1","tool_name":"Write","tool_input":{"file_path":"/w/a","content":"SECONDLIGHTTEXT"}}`, recordsTestNow.Add(time.Minute))
	onDisk := spoolDayBytes(t, homePath)
	if !strings.Contains(onDisk, "FIRSTFULLTEXT") || strings.Contains(onDisk, "SECONDLIGHTTEXT") {
		t.Fatalf("on disk after switching: want the old full line kept and the new line light:\n%s", onDisk)
	}
	stdout.Reset()
	if code := RunRecordsCommand([]string{"steps", "--last", "5"}, &stdout, &stderr); code != 0 {
		t.Fatalf("steps: %d %s", code, stderr.String())
	}
	if steps := stdout.String(); strings.Count(steps, "\n") != 2 || !strings.Contains(steps, "fingerprint only: content") {
		t.Fatalf("steps output = %s", steps)
	}
	stdout.Reset()
	if code := RunRecordsCommand([]string{"full", "--keep-days", "7"}, &stdout, &stderr); code != 0 || !strings.Contains(stdout.String(), "Records: full") {
		t.Fatalf("full: %d %s", code, stdout.String())
	}
	if setting, _, _ := LoadRecordsSetting(homePath); setting.Mode != RecordsFull || setting.KeepDays != 7 {
		t.Fatalf("full setting = %+v", setting)
	}
}
