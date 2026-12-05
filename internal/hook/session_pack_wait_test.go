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
