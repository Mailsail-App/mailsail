package ai

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"sort"
	"strings"
)

// DefaultOpenAIBaseURL is used when an admin chooses the OpenAI-compatible
// provider without a base URL.
const DefaultOpenAIBaseURL = "https://api.openai.com/v1"

// openAIProvider talks to any server with an OpenAI-compatible chat
// completions endpoint.
type openAIProvider struct {
	cfg    Config
	client *http.Client
}

type oaMessage struct {
	Role       string       `json:"role"`
	Content    *string      `json:"content"`
	ToolCalls  []oaToolCall `json:"tool_calls,omitempty"`
	ToolCallID string       `json:"tool_call_id,omitempty"`
}

type oaToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

type oaTool struct {
	Type     string `json:"type"`
	Function struct {
		Name        string         `json:"name"`
		Description string         `json:"description"`
		Parameters  map[string]any `json:"parameters"`
	} `json:"function"`
}

func str(s string) *string { return &s }

func (p *openAIProvider) start(system string, history []Turn, tools []ToolSpec) conversation {
	c := &openAIConversation{p: p, messages: []oaMessage{{Role: "system", Content: str(system)}}}
	for _, t := range tools {
		var ot oaTool
		ot.Type = "function"
		ot.Function.Name, ot.Function.Description, ot.Function.Parameters = t.Name, t.Description, t.Schema
		c.tools = append(c.tools, ot)
	}
	for _, h := range history {
		role := "user"
		if h.Role == "assistant" {
			role = "assistant"
		}
		c.messages = append(c.messages, oaMessage{Role: role, Content: str(h.Text)})
	}
	return c
}

type openAIConversation struct {
	p        *openAIProvider
	messages []oaMessage
	tools    []oaTool
}

// maxStreamLine bounds one line of the event stream.
const maxStreamLine = 4 << 20

func (c *openAIConversation) Next(ctx context.Context, onText func(string)) (Step, error) {
	body, err := json.Marshal(map[string]any{
		"model": c.p.cfg.Model, "messages": c.messages, "tools": c.tools, "stream": true,
		"stream_options": map[string]bool{"include_usage": true},
	})
	if err != nil {
		return Step{}, err
	}
	base := strings.TrimRight(c.p.cfg.BaseURL, "/")
	if base == "" {
		base = DefaultOpenAIBaseURL
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, base+"/chat/completions", bytes.NewReader(body))
	if err != nil {
		return Step{}, err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "text/event-stream")
	req.Header.Set("Authorization", "Bearer "+c.p.cfg.APIKey)
	res, err := c.p.client.Do(req)
	if err != nil {
		return Step{}, fmt.Errorf("model provider: %w", err)
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		_, _ = io.Copy(io.Discard, io.LimitReader(res.Body, 1<<16))
		return Step{}, &ErrProvider{Status: res.StatusCode, Message: statusText(res.StatusCode)}
	}

	type callAcc struct {
		id, name string
		args     strings.Builder
	}
	var (
		text   strings.Builder
		calls  = map[int]*callAcc{}
		finish string
		usage  Usage
	)
	sc := bufio.NewScanner(res.Body)
	sc.Buffer(make([]byte, 64<<10), maxStreamLine)
	for sc.Scan() {
		line := sc.Text()
		data, ok := strings.CutPrefix(line, "data:")
		if !ok {
			continue
		}
		data = strings.TrimSpace(data)
		if data == "[DONE]" {
			break
		}
		var chunk struct {
			Choices []struct {
				Delta struct {
					Content   string `json:"content"`
					ToolCalls []struct {
						Index    int    `json:"index"`
						ID       string `json:"id"`
						Function struct {
							Name      string `json:"name"`
							Arguments string `json:"arguments"`
						} `json:"function"`
					} `json:"tool_calls"`
				} `json:"delta"`
				FinishReason *string `json:"finish_reason"`
			} `json:"choices"`
			Usage *struct {
				PromptTokens     int64 `json:"prompt_tokens"`
				CompletionTokens int64 `json:"completion_tokens"`
			} `json:"usage"`
		}
		if err := json.Unmarshal([]byte(data), &chunk); err != nil {
			continue
		}
		if chunk.Usage != nil {
			usage = Usage{InputTokens: chunk.Usage.PromptTokens, OutputTokens: chunk.Usage.CompletionTokens}
		}
		for _, ch := range chunk.Choices {
			if ch.Delta.Content != "" {
				text.WriteString(ch.Delta.Content)
				onText(ch.Delta.Content)
			}
			for _, tc := range ch.Delta.ToolCalls {
				acc := calls[tc.Index]
				if acc == nil {
					acc = &callAcc{}
					calls[tc.Index] = acc
				}
				if tc.ID != "" {
					acc.id = tc.ID
				}
				if tc.Function.Name != "" {
					acc.name = tc.Function.Name
				}
				acc.args.WriteString(tc.Function.Arguments)
			}
			if ch.FinishReason != nil {
				finish = *ch.FinishReason
			}
		}
	}
	if err := sc.Err(); err != nil {
		return Step{Usage: usage}, fmt.Errorf("model provider: %w", err)
	}

	step := Step{Text: text.String(), Usage: usage, Stop: StopEnd}
	switch finish {
	case "tool_calls":
		step.Stop = StopTools
	case "length":
		step.Stop = StopLength
	case "content_filter":
		step.Stop = StopRefusal
	}
	msg := oaMessage{Role: "assistant"}
	if step.Text != "" {
		msg.Content = str(step.Text)
	}
	idx := make([]int, 0, len(calls))
	for i := range calls {
		idx = append(idx, i)
	}
	sort.Ints(idx)
	for _, i := range idx {
		acc := calls[i]
		if acc.id == "" {
			acc.id = fmt.Sprintf("call_%d", i)
		}
		args := acc.args.String()
		if args == "" {
			args = "{}"
		}
		var tc oaToolCall
		tc.ID, tc.Type = acc.id, "function"
		tc.Function.Name, tc.Function.Arguments = acc.name, args
		msg.ToolCalls = append(msg.ToolCalls, tc)
		step.Calls = append(step.Calls, ToolCall{ID: acc.id, Name: acc.name, Input: json.RawMessage(args)})
	}
	if len(step.Calls) > 0 {
		step.Stop = StopTools
	}
	c.messages = append(c.messages, msg)
	return step, nil
}

func (c *openAIConversation) AddResults(results []ToolResult) {
	for _, r := range results {
		content := r.Content
		if r.IsError {
			content = "Error: " + content
		}
		c.messages = append(c.messages, oaMessage{Role: "tool", ToolCallID: r.CallID, Content: str(content)})
	}
}
