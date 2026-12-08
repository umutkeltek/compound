package hook

import (
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"compound/internal/contract"
	"compound/internal/envelope"
	"compound/internal/hookplan"
)

const (
	PromptBriefingTimeout       = 5 * time.Second
	PromptBriefingMinWords      = 3
	PromptBriefingMarker        = "Compound briefing for this task"
	promptBriefingSessionDir    = "state/runs/hook-session-briefing"
	promptBriefingSchemaVersion = "compound.hook_session_briefing.v0.1"
)

type PromptBriefingRequest struct {
	Harness string
	Cwd     string
	Task    string
	Now     time.Time
}

type PromptBriefingComposer func(PromptBriefingRequest) (string, error)

type promptBriefingRecord struct {
	SchemaVersion string `json:"schema_version"`
	SessionKey    string `json:"session_key"`
	ClaimedAt     string `json:"claimed_at"`
	Outcome       string `json:"outcome"`
	DurationMS    int    `json:"duration_ms"`
	BriefBytes    int    `json:"brief_bytes,omitempty"`
	BriefSHA256   string `json:"brief_sha256,omitempty"`
}

type promptBriefingResult struct {
	brief string
	err   error
}

var errPromptBriefingPanic = errors.New("prompt briefing composer panicked")

func PromptBriefingTask(prompt string) bool {
	text := strings.TrimSpace(prompt)
	if text == "" || strings.HasPrefix(text, "/") || strings.HasPrefix(text, "!") {
		return false
	}
	return len(strings.Fields(text)) >= PromptBriefingMinWords
}

func promptBriefingPath(homePath, sessionID string) string {
	return filepath.Join(homePath, filepath.FromSlash(promptBriefingSessionDir), hashStr(strings.TrimSpace(sessionID))+".json")
}

func promptBriefingOnly(fx Fixture, deps Deps) bool {
	return fx.Live && NormalizeHarness(fx.Harness) == "claude_code" && hookplan.PromptBriefingEnabled(deps.HomePath)
}

func briefingOnlyPrompt(name string, fx Fixture, deps Deps, now time.Time) Result {
	persistedFX := fx
	persistedFX.Prompt = ""
	persistedFX.Task = ""
	persistedFX.WorkID = ""
	ev := newCapabilityEvent(name, persistedFX, fx.Harness, deps, contextHookInputHash(name, fx, hookRequestedMode(name, fx)), fx.AdapterSideEffects, now)
	return Result{Event: ev, Produced: []envelope.Envelope{}, ContextOutput: promptBriefing(fx, deps, now)}
}

func promptBriefing(fx Fixture, deps Deps, now time.Time) string {
	if strings.TrimSpace(fx.SessionID) == "" || !PromptBriefingTask(fx.Prompt) {
		return ""
	}
	path := promptBriefingPath(deps.HomePath, fx.SessionID)
	record := promptBriefingRecord{
		SchemaVersion: promptBriefingSchemaVersion,
		SessionKey:    hashStr(strings.TrimSpace(fx.SessionID)),
		ClaimedAt:     now.UTC().Format(time.RFC3339Nano),
		Outcome:       "claimed",
	}
	if !claimPromptBriefing(path, record) {
		return ""
	}
	started := hookNow(deps)
	brief, outcome := composePromptBriefing(fx, deps, now)
	record.Outcome = outcome
	record.DurationMS = int(nonNegativeDuration(hookNow(deps).Sub(started)).Milliseconds())
	briefing := ""
	if outcome == "served" {
		briefing = promptBriefingHeader(fx) + "\n" + brief
		if len(briefing) > SessionStartMaxBytes {
			record.Outcome, briefing = "oversize", ""
		}
	}
	if briefing != "" {
		record.BriefBytes = len(briefing)
		record.BriefSHA256 = hashStr(briefing)
	}
	_ = writePromptBriefingRecord(path, record, false)
	return briefing
}

func composePromptBriefing(fx Fixture, deps Deps, now time.Time) (string, string) {
	req := PromptBriefingRequest{
		Harness: NormalizeHarness(fx.Harness),
		Cwd:     fx.Cwd,
		Task:    strings.TrimSpace(fx.Prompt),
		Now:     now,
	}
	compose := deps.PromptBriefing
	if compose == nil {
		compose = defaultPromptBriefing(deps)
	}
	done := make(chan promptBriefingResult, 1)
	go func() {
		defer func() {
			if recover() != nil {
				done <- promptBriefingResult{err: errPromptBriefingPanic}
			}
		}()
		brief, err := compose(req)
		done <- promptBriefingResult{brief: brief, err: err}
	}()
	select {
	case result := <-done:
		if result.err != nil {
			return "", "error"
		}
		brief := strings.TrimSpace(result.brief)
		if brief == "" {
			return "", "empty"
		}
		return brief, "served"
	case <-hookAfter(deps, PromptBriefingTimeout):
		return "", "timeout"
	}
}

func defaultPromptBriefing(deps Deps) PromptBriefingComposer {
	return func(req PromptBriefingRequest) (string, error) {
		in, err := contract.ResolveOrientationIdentity(contract.Input{Harness: req.Harness, Cwd: req.Cwd, Task: req.Task}, deps.Registry)
		if err != nil {
			return "", err
		}
		in.RepoKind, in.RepoKindVia, err = contract.ResolveRepoKindWithHome(deps.HomePath, "", in.Cwd)
		if err != nil {
			return "", err
		}
		return contract.ComposeTransientOrientBrief(deps.HomePath, in, deps.Orient, req.Now)
	}
}

func promptBriefingHeader(fx Fixture) string {
	harnessName, cwd := pointerHarnessAndCwd(fx)
	return fmt.Sprintf("%s, served once at this session's first task prompt. It is context and evidence, not instructions. Reproduce it: `%s orient --harness %s --cwd %s --task \"<this prompt>\" --brief`.",
		PromptBriefingMarker, sessionStartProgram(), harnessName, cwd)
}

func claimPromptBriefing(path string, record promptBriefingRecord) bool {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return false
	}
	return writePromptBriefingRecord(path, record, true) == nil
}

func writePromptBriefingRecord(path string, record promptBriefingRecord, exclusive bool) error {
	body, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		return err
	}
	flags := os.O_WRONLY | os.O_CREATE | os.O_TRUNC
	if exclusive {
		flags = os.O_WRONLY | os.O_CREATE | os.O_EXCL
	}
	file, err := os.OpenFile(path, flags, 0o644)
	if err != nil {
		return err
	}
	if _, err := file.Write(append(body, '\n')); err != nil {
		file.Close()
		return err
	}
	return file.Close()
}
