package hook

import (
	"os"
	"strings"
	"testing"
)

func TestMain(m *testing.M) {
	t3ThreadID = func() string { return "" }
	os.Exit(m.Run())
}

func TestSessionStartNamesBackgroundWaitRuleOnlyInT3(t *testing.T) {
	t.Setenv(SessionPackEnv, "")
	fx := Fixture{Hook: "session-start", Harness: "claude_code", Cwd: "/repo/productX", RepoKind: "product", Live: true}
	run := func(thread string) string {
		t3ThreadID = func() string { return thread }
		t.Cleanup(func() { t3ThreadID = func() string { return "" } })
		deps := baseDeps()
		deps.HomePath = doorMapHome(t)
		res, err := Run(fx, deps, fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		return res.ContextOutput
	}
	in := run("thread-example")
	if !strings.Contains(in, "needs no `t3_background_wait`") || !strings.Contains(in, `{"taskIds": ["<id>"]}`) {
		t.Fatalf("T3 session start lacks the wait rule:\n%s", in)
	}
	if at := strings.Index(in, "t3_background_wait"); at < 0 || at > SessionStartPreviewBytes {
		t.Fatalf("wait rule at byte %d, want inside the %d-byte preview", at, SessionStartPreviewBytes)
	}
	if out := run(""); strings.Contains(out, "t3_background_wait") {
		t.Fatalf("non-T3 session start names the wait rule:\n%s", out)
	}
}

func TestSessionStartNamesSleepWaitForClaudeCodeNotCodex(t *testing.T) {
	t.Setenv(SessionPackEnv, "")
	run := func(harness string) string {
		fx := Fixture{Hook: "session-start", Harness: harness, Cwd: "/repo/productX", RepoKind: "product", Live: true}
		deps := baseDeps()
		deps.HomePath = doorMapHome(t)
		res, err := Run(fx, deps, fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		return res.ContextOutput
	}
	for _, harness := range []string{"claude_code", "claude-code"} {
		out := run(harness)
		at := strings.Index(out, "a foreground `sleep` is blocked")
		if at < 0 || !strings.Contains(out, "`until grep -q DONE out.log; do sleep 5; done`") || !strings.Contains(out, "`run_in_background: true`") {
			t.Fatalf("%s session start lacks the sleep wait line:\n%s", harness, out)
		}
		if at > SessionStartPreviewBytes {
			t.Fatalf("%s sleep wait line at byte %d, want inside the %d-byte preview", harness, at, SessionStartPreviewBytes)
		}
	}
	if out := run("codex"); strings.Contains(out, "a foreground `sleep` is blocked") {
		t.Fatalf("codex session start names the sleep wait line:\n%s", out)
	}
}

func TestSessionStartNamesShellChainEndForClaudeCodeAndCodex(t *testing.T) {
	t.Setenv(SessionPackEnv, "")
	for _, harness := range []string{"claude_code", "codex"} {
		fx := Fixture{Hook: "session-start", Harness: harness, Cwd: "/repo/productX", RepoKind: "product", Live: true}
		deps := baseDeps()
		deps.HomePath = doorMapHome(t)
		res, err := Run(fx, deps, fixedNow)
		if err != nil {
			t.Fatal(err)
		}
		at := strings.Index(res.ContextOutput, "losing `ls`/`cat X 2>/dev/null` needs `|| true`.")
		if at < 0 || strings.Count(res.ContextOutput, "2>/dev/null` needs `|| true`") != 1 {
			t.Fatalf("%s session start lacks the shell chain line:\n%s", harness, res.ContextOutput)
		}
		if at > SessionStartPreviewBytes {
			t.Fatalf("%s shell chain line at byte %d, want inside the %d-byte preview", harness, at, SessionStartPreviewBytes)
		}
	}
}
