package hook

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"compound/internal/contract"
)

func TestLiveSessionStartAndPromptServeRecentOperatorWords(t *testing.T) {
	deps := baseDeps()
	deps.HomePath = t.TempDir()
	path := filepath.Join(deps.HomePath, contract.RecentOperatorWordsRelPath)
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatal(err)
	}
	const words = "Enable both offers in Türkiye at the existing Apple prices"
	at := fixedNow.Add(-time.Hour).UTC()
	row := fmt.Sprintf(`{"id":"offers","v":1,"date":%q,"source":{"time":%q},"words":%q,"class":"decision"}`, at.Format(time.DateOnly), at.Format(time.RFC3339), words)
	if err := os.WriteFile(path, []byte(row+"\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	fx := Fixture{Hook: "session-start", Harness: "codex", Cwd: t.TempDir(), SessionID: "recent-operator-words", Live: true}
	for _, mode := range []string{"minimal", "full"} {
		t.Run(mode, func(t *testing.T) {
			t.Setenv(SessionPackEnv, mode)
			start := fx
			start.SessionID += "-" + mode
			start.Cwd = t.TempDir()
			res, err := Run(start, deps, fixedNow)
			if err != nil {
				t.Fatal(err)
			}
			if !strings.Contains(res.ContextOutput, words) || len(res.ContextOutput) > SessionStartMaxBytes {
				t.Fatalf("session-start missed the quote or exceeded its budget:\n%s", res.ContextOutput)
			}
		})
	}
	fx.Hook, fx.Prompt = "user-prompt-submit", "what price should the new app have in Turkey"
	res, err := Run(fx, deps, fixedNow)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(res.ContextOutput, words) || res.Injection == nil {
		t.Fatalf("live prompt missed the quote:\n%s", res.ContextOutput)
	}
	persisted, err := os.ReadFile(res.Injection.Path)
	if err != nil || string(persisted) != res.ContextOutput || strings.Contains(string(persisted), fx.Prompt) {
		t.Fatalf("context must match its receipt and omit the transient query: %v", err)
	}
}
