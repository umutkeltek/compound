package agentloop

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func box(t *testing.T) *Toolbox {
	return &Toolbox{Dir: t.TempDir(), OutputDir: t.TempDir(), CommandTimeout: 20 * time.Second, Started: time.Now()}
}

func TestTimeoutStopsTheCommandAndKeepsTheServer(t *testing.T) {
	t.Parallel()
	tools := box(t)
	began := time.Now()
	result := tools.Run(context.Background(), "bash", map[string]any{
		"command": "(sleep 1.5; echo alive > server.txt) > /dev/null 2>&1 & echo started; sleep 30; echo never", "timeout": 0.5})
	if took := time.Since(began); took > 6*time.Second {
		t.Fatalf("took %s", took)
	}
	if !strings.Contains(result.Text, "started") || !strings.Contains(result.Text, "stopped after the 500ms limit") || strings.Contains(result.Text, "never") {
		t.Fatalf("result = %q", result.Text)
	}
	if runtime.GOOS != "linux" {
		return
	}
	for range 50 {
		if _, err := os.Stat(filepath.Join(tools.Dir, "server.txt")); err == nil {
			return
		}
		time.Sleep(100 * time.Millisecond)
	}
	t.Fatal("the background job was stopped with the command")
}

func TestBackgroundJobDoesNotHoldTheCall(t *testing.T) {
	t.Parallel()
	began := time.Now()
	result := box(t).Run(context.Background(), "bash", map[string]any{"command": "sleep 5 & echo up; exit 3"})
	if time.Since(began) > 3*time.Second || !strings.HasPrefix(result.Text, "up\n[exit 3 ") {
		t.Fatalf("after %s: %q", time.Since(began), result.Text)
	}
}

func TestEdit(t *testing.T) {
	t.Parallel()
	const original = "one\ntwo  \ntwo and\nthree\n"
	for name, c := range map[string]struct {
		args map[string]any
		want string
		says string
	}{
		"exact":           {map[string]any{"edits": []any{map[string]any{"old_text": "one", "new_text": "1"}}}, "1\ntwo  \ntwo and\nthree\n", "1: 1"},
		"other names":     {map[string]any{"old_string": "three", "new_string": "3"}, "one\ntwo  \ntwo and\n3\n", "4: 3"},
		"list as text":    {map[string]any{"edits": `[{"old_text":"one","new_text":"1"}]`}, "1\ntwo  \ntwo and\nthree\n", "Changed"},
		"space at end":    {map[string]any{"edits": []any{map[string]any{"old_text": "one\ntwo\n", "new_text": "x"}}}, "x\ntwo and\nthree\n", "Changed"},
		"all":             {map[string]any{"edits": []any{map[string]any{"old_text": "two", "new_text": "2", "replace_all": true}}}, "one\n2  \n2 and\nthree\n", "Changed"},
		"twice":           {map[string]any{"edits": []any{map[string]any{"old_text": "two", "new_text": "2"}}}, original, "occurs 2 times"},
		"one bad of two":  {map[string]any{"edits": []any{map[string]any{"old_text": "one", "new_text": "1"}, map[string]any{"old_text": "zzz", "new_text": "y"}}}, original, "nothing was changed"},
		"nearest":         {map[string]any{"edits": []any{map[string]any{"old_text": "    two and\nfour", "new_text": "y"}}}, original, "the nearest place"},
		"missing replace": {map[string]any{"edits": []any{map[string]any{"old_text": "one"}}}, original, "needs new_text"},
	} {
		tools := box(t)
		path := filepath.Join(tools.Dir, "f.txt")
		if err := os.WriteFile(path, []byte(original), 0o755); err != nil {
			t.Fatal(err)
		}
		c.args["file_path"] = "f.txt"
		result := tools.Run(context.Background(), "edit", withoutAliases(c.args))
		got, _ := os.ReadFile(path)
		if string(got) != c.want || !strings.Contains(result.Text, c.says) {
			t.Errorf("%s: file %q, result %q", name, got, result.Text)
		}
		if info, _ := os.Stat(path); info.Mode().Perm() != 0o755 {
			t.Errorf("%s: mode changed to %v", name, info.Mode())
		}
	}
}

func TestReadShowsPartsImagesAndRefusals(t *testing.T) {
	t.Parallel()
	tools := box(t)
	write := func(name, body string) {
		if err := os.WriteFile(filepath.Join(tools.Dir, name), []byte(body), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	write("lines", "a\nb\nc\nd\n")
	write("binary", "x\x00y")
	write("picture.png", "\x89PNG\r\n\x1a\n0000")
	for path, want := range map[string]string{"lines": "b\nc\n[lines 2-3 of 4", "binary": "binary file", "picture.png": "cannot see images", ".": "lines\n", "gone": "no such file"} {
		if got := tools.Run(context.Background(), "read", map[string]any{"path": path, "offset": 2.0, "limit": "2"}); !strings.Contains(got.Text, want) {
			t.Errorf("%s: %q", path, got.Text)
		}
	}
	tools.Images = true
	if got := tools.Run(context.Background(), "read", map[string]any{"path": "picture.png"}); !strings.HasPrefix(got.Image, "data:image/png;base64,") {
		t.Errorf("image = %+v", got)
	}
}

func TestOutputAndArguments(t *testing.T) {
	t.Parallel()
	long := strings.Repeat("line é\n", 5_000)
	short := shorten(long, 3_000, "/tmp/all.log")
	if len(short) > 3_400 || !strings.Contains(short, "of 5001; everything is in /tmp/all.log") || strings.ToValidUTF8(short, "") != short {
		t.Errorf("shortened to %d: %q", len(short), short[900:1300])
	}
	found := shorten("a.json: "+strings.Repeat("x", 90_000)+"\nb.yaml: key\nc.json: "+strings.Repeat("y", 90_000), 3_000, "/tmp/all.log")
	if len(found) > 1_700 || !strings.Contains(found, "\nb.yaml: key\nc.json: yyy") || !strings.Contains(found, "/tmp/all.log") {
		t.Errorf("one long line hides the others: %q", found)
	}
	if got := collapseProgress("1%\r50%\r100%\r\nnext\rlast\r"); got != "100%\nlast" {
		t.Errorf("progress = %q", got)
	}
	args, err := parseArguments("{\"cmd\":\"echo a\nb\\\\\",\"timeoutSeconds\":\"30s\"}")
	if err != nil || args["command"] != "echo a\nb\\" || numberArgument(args, "timeout") != 30 {
		t.Errorf("args = %v, %v", args, err)
	}
	if _, err := parseArguments(`{"path":"a","content":"cut of`); err == nil || !strings.Contains(err.Error(), "nothing was run") {
		t.Errorf("err = %v", err)
	}
}
