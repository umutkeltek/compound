package agentloop

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strings"
	"time"
)

type Message struct {
	Role             string     `json:"role"`
	Content          any        `json:"content"`
	ReasoningContent string     `json:"reasoning_content,omitempty"`
	Reasoning        string     `json:"reasoning,omitempty"`
	ToolCalls        []ToolCall `json:"tool_calls,omitempty"`
	ToolCallID       string     `json:"tool_call_id,omitempty"`
}

type ToolCall struct {
	ID       string       `json:"id"`
	Type     string       `json:"type"`
	Function FunctionCall `json:"function"`
}

type FunctionCall struct {
	Name      string `json:"name"`
	Arguments string `json:"arguments"`
}

type Usage struct {
	Prompt     int
	Completion int
	Cached     int
}

type Reply struct {
	Message      Message
	FinishReason string
	Usage        Usage
}

type Client struct {
	BaseURL     string
	Key         string
	Model       string
	Effort      string
	HTTP        *http.Client
	IdleTimeout time.Duration
	MaxRetries  int
	Backoff     func(attempt int) time.Duration
	Log         func(format string, args ...any)
}

var ErrContextOverflow = errors.New("the conversation no longer fits the model's context window")

var overflowText = regexp.MustCompile(`(?i)context (length|window)|maximum context|too many tokens|prompt is too long|input is too long|exceeds? the (model|max)`)

type httpFailure struct {
	status int
	body   string
}

func (f httpFailure) Error() string {
	return fmt.Sprintf("model endpoint answered %d: %s", f.status, f.body)
}

func (f httpFailure) retryable() bool {
	return f.status == http.StatusRequestTimeout || f.status == http.StatusConflict || f.status == http.StatusTooManyRequests || f.status >= 500
}

func defaultBackoff(attempt int) time.Duration {
	wait := 2 * time.Second << min(attempt, 5)
	return min(wait, time.Minute)
}

func (c *Client) Complete(ctx context.Context, messages []Message, tools []map[string]any, maxTokens int) (Reply, error) {
	body := map[string]any{
		"model": c.Model, "messages": messages, "stream": true,
		"stream_options": map[string]any{"include_usage": true},
	}
	if len(tools) > 0 {
		body["tools"] = tools
	}
	if maxTokens > 0 {
		body["max_tokens"] = maxTokens
	}
	if c.Effort != "" && c.Effort != "default" {
		body["reasoning_effort"] = c.Effort
	}
	payload, err := json.Marshal(body)
	if err != nil {
		return Reply{}, err
	}
	for attempt := 0; ; attempt++ {
		reply, err := c.once(ctx, payload)
		if err == nil {
			return reply, nil
		}
		if ctx.Err() != nil {
			return Reply{}, ctx.Err()
		}
		var failure httpFailure
		if errors.As(err, &failure) {
			if (failure.status == http.StatusBadRequest || failure.status == http.StatusRequestEntityTooLarge) && overflowText.MatchString(failure.body) {
				return Reply{}, fmt.Errorf("%w: %s", ErrContextOverflow, failure.body)
			}
			if !failure.retryable() {
				return Reply{}, err
			}
		}
		if attempt >= c.MaxRetries {
			return Reply{}, fmt.Errorf("gave up after %d tries: %w", attempt+1, err)
		}
		wait := c.Backoff(attempt)
		c.Log("model call failed (%v); next try in %s", err, wait)
		select {
		case <-ctx.Done():
			return Reply{}, ctx.Err()
		case <-time.After(wait):
		}
	}
}

type streamChunk struct {
	Error   json.RawMessage `json:"error"`
	Choices []struct {
		Delta struct {
			Content          string `json:"content"`
			ReasoningContent string `json:"reasoning_content"`
			Reasoning        string `json:"reasoning"`
			ToolCalls        []struct {
				Index    int          `json:"index"`
				ID       string       `json:"id"`
				Function FunctionCall `json:"function"`
			} `json:"tool_calls"`
		} `json:"delta"`
		FinishReason string `json:"finish_reason"`
	} `json:"choices"`
	Usage *struct {
		PromptTokens     int `json:"prompt_tokens"`
		CompletionTokens int `json:"completion_tokens"`
		CacheHit         int `json:"prompt_cache_hit_tokens"`
		Details          struct {
			Cached int `json:"cached_tokens"`
		} `json:"prompt_tokens_details"`
	} `json:"usage"`
}

func (c *Client) once(parent context.Context, payload []byte) (Reply, error) {
	ctx, cancel := context.WithCancel(parent)
	defer cancel()
	request, err := http.NewRequestWithContext(ctx, http.MethodPost, strings.TrimRight(c.BaseURL, "/")+"/chat/completions", bytes.NewReader(payload))
	if err != nil {
		return Reply{}, err
	}
	request.Header.Set("Content-Type", "application/json")
	request.Header.Set("Accept", "text/event-stream")
	if c.Key != "" {
		request.Header.Set("Authorization", "Bearer "+c.Key)
	}
	idle := time.AfterFunc(c.IdleTimeout, cancel)
	defer idle.Stop()
	response, err := c.HTTP.Do(request)
	if err != nil {
		return Reply{}, err
	}
	defer response.Body.Close()
	if response.StatusCode != http.StatusOK {
		text, _ := io.ReadAll(io.LimitReader(response.Body, 4000))
		return Reply{}, httpFailure{response.StatusCode, strings.TrimSpace(string(text))}
	}
	return readStream(response.Body, func() { idle.Reset(c.IdleTimeout) })
}

func readStream(body io.Reader, alive func()) (Reply, error) {
	reply := Reply{Message: Message{Role: "assistant"}}
	var content, reasoningContent, reasoning strings.Builder
	calls := map[int]*ToolCall{}
	var order []int
	reader := bufio.NewReaderSize(body, 1<<16)
	for {
		line, readErr := reader.ReadString('\n')
		alive()
		data, isData := strings.CutPrefix(strings.TrimSpace(line), "data:")
		data = strings.TrimSpace(data)
		if isData && data != "" && data != "[DONE]" {
			var chunk streamChunk
			if err := json.Unmarshal([]byte(data), &chunk); err != nil {
				return Reply{}, fmt.Errorf("unreadable stream chunk: %w", err)
			}
			if len(chunk.Error) > 0 && string(chunk.Error) != "null" {
				return Reply{}, httpFailure{http.StatusBadGateway, string(chunk.Error)}
			}
			if u := chunk.Usage; u != nil {
				reply.Usage = Usage{Prompt: u.PromptTokens, Completion: u.CompletionTokens, Cached: max(u.CacheHit, u.Details.Cached)}
			}
			for _, choice := range chunk.Choices {
				content.WriteString(choice.Delta.Content)
				reasoningContent.WriteString(choice.Delta.ReasoningContent)
				reasoning.WriteString(choice.Delta.Reasoning)
				for _, part := range choice.Delta.ToolCalls {
					call, known := calls[part.Index]
					if !known {
						call = &ToolCall{Type: "function"}
						calls[part.Index] = call
						order = append(order, part.Index)
					}
					if part.ID != "" {
						call.ID = part.ID
					}
					if part.Function.Name != "" {
						call.Function.Name = part.Function.Name
					}
					call.Function.Arguments += part.Function.Arguments
				}
				if choice.FinishReason != "" {
					reply.FinishReason = choice.FinishReason
				}
			}
		}
		if data == "[DONE]" || errors.Is(readErr, io.EOF) {
			break
		}
		if readErr != nil {
			return Reply{}, fmt.Errorf("stream broke: %w", readErr)
		}
	}
	if reply.FinishReason == "" {
		return Reply{}, errors.New("stream ended before the reply was finished")
	}
	reply.Message.Content = content.String()
	reply.Message.ReasoningContent = reasoningContent.String()
	if reply.Message.ReasoningContent == "" {
		reply.Message.Reasoning = reasoning.String()
	}
	for _, index := range order {
		reply.Message.ToolCalls = append(reply.Message.ToolCalls, *calls[index])
	}
	return reply, nil
}
