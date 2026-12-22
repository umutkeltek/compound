package agentloop

import (
	"context"
	"fmt"
	"strings"
)

const (
	recentTokens   = 20_000
	oldResultLimit = 1_500
	imageTokens    = 1_500
)

func estimate(messages []Message) int {
	total := 0
	for _, message := range messages {
		total += weight(message)
	}
	return total
}

func weight(message Message) int {
	chars := len(message.ReasoningContent) + len(message.Reasoning) + 40
	switch content := message.Content.(type) {
	case string:
		chars += len(content)
	case []map[string]any:
		chars += len(content) * imageTokens * estimatedCharsPer / 2
	}
	for _, call := range message.ToolCalls {
		chars += len(call.Function.Name) + len(call.Function.Arguments) + 40
	}
	return chars / estimatedCharsPer
}

func (c *conversation) roomLimit() int {
	return c.cfg.ContextWindow - max(c.cfg.ContextWindow/5, 16_384)
}

func (c *conversation) makeRoom(ctx context.Context, last Usage) error {
	if max(last.Prompt+last.Completion, estimate(c.messages)) < c.roomLimit() {
		return nil
	}
	return c.shrink(ctx, false)
}

func (c *conversation) shrink(ctx context.Context, force bool) error {
	keepFrom := c.recentStart()
	before := estimate(c.messages)
	for i := 2; i < keepFrom; i++ {
		message := &c.messages[i]
		if text, isText := message.Content.(string); isText && message.Role == "tool" {
			message.Content = shorten(text, oldResultLimit, "")
		}
		if parts, hasImages := message.Content.([]map[string]any); hasImages {
			message.Content = fmt.Sprintf("[%d images shown earlier were dropped to save room; read them again if needed]", len(parts)/2)
		}
	}
	after := estimate(c.messages)
	c.cfg.Log("shortened old results: about %d to %d tokens", before, after)
	if !force && after < c.roomLimit()/2 {
		return nil
	}
	return c.handOff(ctx, keepFrom)
}

func (c *conversation) recentStart() int {
	total, start := 0, len(c.messages)
	for i := len(c.messages) - 1; i >= 2; i-- {
		total += weight(c.messages[i])
		if total > recentTokens && start < len(c.messages) {
			break
		}
		if c.messages[i].Role == "assistant" {
			start = i
		}
	}
	return start
}

func (c *conversation) handOff(ctx context.Context, keepFrom int) error {
	if keepFrom <= 2 {
		return ErrContextOverflow
	}
	request := append(append([]Message{}, c.messages[:keepFrom]...), Message{Role: "user", Content: handoffNote})
	reply, err := c.cfg.Client.Complete(ctx, request, nil, min(c.cfg.MaxOutputTokens, 16_384))
	if err != nil {
		return fmt.Errorf("writing hand-off notes: %w", err)
	}
	c.count(reply.Usage)
	c.outcome.ModelCalls++
	notes, _ := reply.Message.Content.(string)
	if strings.TrimSpace(notes) == "" {
		notes = reply.Message.ReasoningContent + reply.Message.Reasoning
	}
	bridge := "[The conversation so far was shortened. Your notes from before:]\n\n" + strings.TrimSpace(notes)
	kept := append([]Message{}, c.messages[:2]...)
	kept = append(kept, Message{Role: "user", Content: bridge})
	c.messages = append(kept, c.messages[keepFrom:]...)
	c.record.add(step{Source: "system", Message: bridge, Extra: map[string]any{"context_shortened": true}})
	c.cfg.Log("conversation shortened to about %d tokens", estimate(c.messages))
	return nil
}
