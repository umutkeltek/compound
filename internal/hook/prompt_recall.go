package hook

import (
	"strings"
	"time"

	"compound/internal/contract"
	"compound/internal/hookplan"
)

const promptRecallBudget = 700 * time.Millisecond

func userPromptOnDemand(name string, fx Fixture, deps Deps, now time.Time) (Result, error) {
	mode := hookRequestedMode(name, fx)
	recorded := fx
	recorded.Prompt = ""
	ev := newCapabilityEvent(name, recorded, fx.Harness, deps, contextHookInputHash(name, fx, mode), fx.AdapterSideEffects, now)
	return Result{
		Event:         ev,
		Summary:       "per-message check (on demand): no ContextPack built",
		ContextOutput: promptRecallWithin(deps.HomePath, fx.Prompt, promptRecallBudget),
	}, nil
}

func promptRecallWithin(homePath, prompt string, budget time.Duration) string {
	if strings.TrimSpace(homePath) == "" || strings.TrimSpace(prompt) == "" {
		return ""
	}
	done := make(chan string, 1)
	go func() {
		done <- contract.PromptRecallFor(homePath, prompt).Render()
	}()
	select {
	case text := <-done:
		return text
	case <-time.After(budget):
		return ""
	}
}

func userPromptIsOnDemand(fx Fixture) bool {
	return fx.Live && NormalizeHarness(fx.Harness) == "claude_code" && sessionPackMode(fx) == hookplan.SessionPackMinimal
}
