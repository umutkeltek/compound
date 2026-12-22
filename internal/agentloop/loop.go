package agentloop

import (
	"context"
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

type Config struct {
	Dir             string
	Task            string
	Version         string
	Client          *Client
	ContextWindow   int
	MaxOutputTokens int
	Images          bool
	CommandTimeout  time.Duration
	OutputDir       string
	Rechecks        int
	TrajectoryPath  string
	HiddenEnv       []string
	Log             func(format string, args ...any)
}

type Outcome struct {
	Summary          string
	ModelCalls       int
	Rechecks         int
	ChangedByRecheck bool
	Usage            Usage
}

type conversation struct {
	cfg      Config
	tools    *Toolbox
	record   *trajectory
	messages []Message
	seen     map[[32]byte]int
	outcome  Outcome
	callID   int
	nudges   int
}

const (
	maxNudges         = 3
	repeatNoticeAt    = 3
	estimatedCharsPer = 4
	replyMargin       = 4_096
	smallestReply     = 1_024
)

var leakedCall = regexp.MustCompile(`<｜DSML｜|</?tool_call>|<function=|</?invoke\b|<\|tool_calls?_|"name"\s*:\s*"(bash|read|edit|write)"\s*,\s*"(arguments|parameters)"`)

func Run(ctx context.Context, cfg Config) (Outcome, error) {
	tools := &Toolbox{Dir: cfg.Dir, OutputDir: cfg.OutputDir, CommandTimeout: cfg.CommandTimeout, Images: cfg.Images, HiddenEnv: cfg.HiddenEnv, Started: time.Now()}
	record := &trajectory{
		SchemaVersion: "ATIF-v1.6", SessionID: fmt.Sprintf("compound-%d", time.Now().UnixNano()), path: cfg.TrajectoryPath, secret: cfg.Client.Key,
		Agent: trajectoryTool{Name: "compound-agent", Version: cfg.Version, ModelName: cfg.Client.Model, Definitions: tools.Definitions()},
	}
	c := &conversation{cfg: cfg, tools: tools, record: record, seen: map[[32]byte]int{}}
	c.messages = []Message{{Role: "system", Content: systemPrompt(cfg)}}
	record.add(step{Source: "system", Message: systemPrompt(cfg)})
	c.say(cfg.Task)
	err := c.work(ctx)
	record.Extra = map[string]any{"rechecks": c.outcome.Rechecks, "changed_by_recheck": c.outcome.ChangedByRecheck}
	return c.outcome, errors.Join(err, record.save())
}

func (c *conversation) say(text string) {
	c.messages = append(c.messages, Message{Role: "user", Content: text})
	c.record.add(step{Source: "user", Message: text})
}

func (c *conversation) work(ctx context.Context) error {
	for {
		reply, err := c.ask(ctx)
		if err != nil {
			return err
		}
		text, _ := reply.Message.Content.(string)
		if len(reply.Message.ToolCalls) > 0 {
			c.nudges = 0
			c.runCalls(ctx, reply)
			if err := c.record.save(); err != nil {
				return err
			}
			if err := c.makeRoom(ctx, reply.Usage); err != nil {
				return err
			}
			continue
		}
		c.recordReply(reply, nil, nil)
		if note := unfinished(reply, text); note != "" && c.nudges < maxNudges {
			c.nudges++
			c.say(note)
			continue
		}
		c.outcome.Summary = strings.TrimSpace(text)
		if c.outcome.Rechecks >= c.cfg.Rechecks {
			return nil
		}
		c.outcome.Rechecks++
		c.say(recheckPrompt(c.cfg.Task))
	}
}

func unfinished(reply Reply, text string) string {
	switch {
	case leakedCall.MatchString(text):
		return leakedCallNote
	case reply.FinishReason == "length":
		return cutReplyNote
	case strings.TrimSpace(text) == "":
		return emptyReplyNote
	}
	return ""
}

func (c *conversation) ask(ctx context.Context) (Reply, error) {
	for attempt := 0; ; attempt++ {
		reply, err := c.cfg.Client.Complete(ctx, c.messages, c.tools.Definitions(), c.replyLimit())
		if errors.Is(err, ErrContextOverflow) && attempt < 2 {
			if err := c.shrink(ctx, attempt > 0); err != nil {
				return Reply{}, err
			}
			continue
		}
		if err != nil {
			return Reply{}, err
		}
		c.outcome.ModelCalls++
		c.count(reply.Usage)
		used := map[string]bool{}
		for i := range reply.Message.ToolCalls {
			call := &reply.Message.ToolCalls[i]
			if call.ID == "" || used[call.ID] {
				c.callID++
				call.ID = fmt.Sprintf("call_%d", c.callID)
			}
			used[call.ID] = true
		}
		c.messages = append(c.messages, reply.Message)
		return reply, nil
	}
}

func (c *conversation) count(used Usage) {
	c.outcome.Usage.Prompt += used.Prompt
	c.outcome.Usage.Completion += used.Completion
	c.outcome.Usage.Cached += used.Cached
}

func (c *conversation) replyLimit() int {
	room := c.cfg.ContextWindow - estimate(c.messages) - replyMargin
	return max(min(c.cfg.MaxOutputTokens, room), smallestReply)
}

func (c *conversation) runCalls(ctx context.Context, reply Reply) {
	var calls []stepCall
	var results []stepResult
	var images []Result
	for i, call := range reply.Message.ToolCalls {
		args, err := parseArguments(call.Function.Arguments)
		var result Result
		if err != nil {
			args = map[string]any{"unreadable": call.Function.Arguments}
			reply.Message.ToolCalls[i].Function.Arguments = "{}"
			result.Text = "Error: " + err.Error()
		} else {
			result = c.tools.Run(ctx, call.Function.Name, args)
		}
		name := strings.ToLower(call.Function.Name)
		if c.outcome.Rechecks > 0 && (name == "edit" || name == "write") && !strings.Contains(result.Text, "Error: ") {
			c.outcome.ChangedByRecheck = true
		}
		result.Text = redact(result.Text, c.cfg.Client.Key) + c.repeatNotice(call, result.Text)
		c.messages = append(c.messages, Message{Role: "tool", ToolCallID: call.ID, Content: result.Text})
		calls = append(calls, stepCall{call.ID, call.Function.Name, args})
		results = append(results, stepResult{call.ID, result.Text})
		if result.Image != "" {
			images = append(images, result)
		}
	}
	if len(images) > 0 {
		var parts []map[string]any
		for _, image := range images {
			parts = append(parts, map[string]any{"type": "text", "text": image.Name + ":"},
				map[string]any{"type": "image_url", "image_url": map[string]any{"url": image.Image}})
		}
		c.messages = append(c.messages, Message{Role: "user", Content: parts})
	}
	c.recordReply(reply, calls, results)
}

func (c *conversation) recordReply(reply Reply, calls []stepCall, results []stepResult) {
	text, _ := reply.Message.Content.(string)
	entry := step{
		Source: "agent", ModelName: c.cfg.Client.Model, Message: text, ToolCalls: calls,
		ReasoningContent: reply.Message.ReasoningContent + reply.Message.Reasoning,
		Metrics:          &stepMetrics{reply.Usage.Prompt, reply.Usage.Completion, reply.Usage.Cached},
	}
	if len(results) > 0 {
		entry.Observation = &observation{results}
	}
	c.record.add(entry)
}

var changingPart = regexp.MustCompile(`(?m)^\[.* since the start\]$`)

func (c *conversation) repeatNotice(call ToolCall, text string) string {
	key := sha256.Sum256([]byte(call.Function.Name + "\x00" + call.Function.Arguments + "\x00" + changingPart.ReplaceAllString(text, "")))
	c.seen[key]++
	if c.seen[key] < repeatNoticeAt {
		return ""
	}
	return fmt.Sprintf("\n[This exact call has given this exact result %d times. Try something different.]", c.seen[key])
}

func redact(text, secret string) string {
	if len(secret) < 8 {
		return text
	}
	return strings.ReplaceAll(text, secret, "[hidden key]")
}
