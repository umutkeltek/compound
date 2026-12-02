package hook

import (
	"bytes"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/home"
)

var recordsTestNow = time.Date(2026, 12, 2, 9, 30, 0, 0, time.UTC)

func recordsTestHome(t *testing.T, setting string) string {
	t.Helper()
	homePath := t.TempDir()
	t.Setenv("COMPOUND_HOME", homePath)
	if err := home.Init(homePath, "test", recordsTestNow); err != nil {
		t.Fatal(err)
	}
	if setting != "" {
		if err := os.WriteFile(filepath.Join(homePath, "config", "records.json"), []byte(setting), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	return homePath
}

func runRecordsSpool(t *testing.T, input string, now time.Time) {
	t.Helper()
	var stdout, stderr bytes.Buffer
	if code := RunSpoolCommand("claude_code", "pre-tool-use", strings.NewReader(input), &stdout, &stderr, now, func(string) any { return map[string]string{} }); code != 0 {
		t.Fatalf("spool exit %d: %s", code, stderr.String())
	}
}

func TestHomeWithoutSettingWritesByteIdenticalSpoolLines(t *testing.T) {
	homePath := recordsTestHome(t, "")
	input := "{\"hook_event_name\": \"PreToolUse\", \"session_id\": \"s1\", \"cwd\": \"/w\", \"tool_name\": \"Write\",\n \"tool_input\": {\"file_path\": \"/w/a.txt\", \"content\": \"Dear client, the whole letter.\"}, \"zeta\": 1}"
	runRecordsSpool(t, input, recordsTestNow)
	got, err := os.ReadFile(filepath.Join(SpoolDir(homePath), "2026-12-02.ndjson"))
	if err != nil {
		t.Fatal(err)
	}
	want := `{"schema_version":"compound.hook_spool.v0.1","hook":"pre-tool-use","harness":"claude_code","spooled_at":"2026-12-02T09:30:00Z","session_id":"s1","tool_name":"Write",` +
		`"input":{"hook_event_name":"PreToolUse","session_id":"s1","cwd":"/w","tool_name":"Write","tool_input":{"file_path":"/w/a.txt","content":"Dear client, the whole letter."},"zeta":1},"lesson_index":"missing"}` + "\n"
	if string(got) != want {
		t.Fatalf("full-home spool line changed:\n got %s\nwant %s", got, want)
	}
}

func TestLightHookRemovesStepRecordsOlderThanKeepDays(t *testing.T) {
	cases := []struct {
		setting string
		oldGone bool
	}{
		{setting: `{"schema_version":"compound.records_setting.v0.1","mode":"light","keep_days":30}`, oldGone: true},
		{setting: "", oldGone: false},
		{setting: `{"schema_version":"compound.records_setting.v0.1","mode":"full","keep_days":0}`, oldGone: false},
	}
	for _, tc := range cases {
		homePath := recordsTestHome(t, tc.setting)
		dir := SpoolDir(homePath)
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		old := recordsTestNow.AddDate(0, 0, -31).Format("2006-01-02") + ".ndjson"
		recent := recordsTestNow.AddDate(0, 0, -29).Format("2006-01-02") + ".ndjson"
		edge := recordsTestNow.AddDate(0, 0, -30).Format("2006-01-02") + ".ndjson"
		kept := map[string]string{
			filepath.Join(dir, recent):                                 "{}\n",
			filepath.Join(dir, edge):                                   "{}\n",
			filepath.Join(dir, "rejected.ndjson"):                      "{}\n",
			filepath.Join(homePath, "receipts", "2025-01-01-old.json"): "receipt",
			filepath.Join(homePath, "notes", "old-note.md"):            "note",
			filepath.Join(homePath, "memory", "lessons.json"):          "lessons",
		}
		for path, body := range kept {
			if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
		}
		oldPath := filepath.Join(dir, old)
		if err := os.WriteFile(oldPath, []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		ancient := time.Now().AddDate(-1, 0, 0)
		for path := range kept {
			_ = os.Chtimes(path, ancient, ancient)
		}
		runRecordsSpool(t, `{"session_id":"s1","tool_name":"Read","tool_input":{"file_path":"/w/a"}}`, recordsTestNow)
		if _, err := os.Stat(oldPath); (err != nil) != tc.oldGone {
			t.Fatalf("setting %q: 31-day file gone=%v, want %v", tc.setting, err != nil, tc.oldGone)
		}
		for path, body := range kept {
			data, err := os.ReadFile(path)
			if err != nil || string(data) != body {
				t.Fatalf("setting %q removed or changed %s", tc.setting, path)
			}
		}
	}
}
