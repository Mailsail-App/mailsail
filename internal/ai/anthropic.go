package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

// anthropicProvider talks to the Claude Messages API with the official SDK.
type anthropicProvider struct {
	client anthropic.Client
	model  string
}

func newAnthropicProvider(cfg Config, hc *http.Client) *anthropicProvider {
	opts := []option.RequestOption{option.WithAPIKey(cfg.APIKey), option.WithHTTPClient(hc), option.WithMaxRetries(2)}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	model := cfg.Model
	if model == "" {
		model = DefaultAnthropicModel
	}
	return &anthropicProvider{client: anthropic.NewClient(opts...), model: model}
}

// current reports whether the model is of the generation that takes
// effort levels and server-side refusal fallbacks.
func current(model string) bool {
	for _, p := range []string{"claude-sonnet-5", "claude-opus-5", "claude-fable-5", "claude-mythos-5"} {
		if strings.HasPrefix(model, p) {
			return true
		}
	}
	return false
}

func (p *anthropicProvider) start(system string, history []Turn, tools []ToolSpec) conversation {
	c := &anthropicConversation{p: p}
	c.params = anthropic.BetaMessageNewParams{
		Model: p.model,
		// Streaming, so a long answer does not run into a request timeout.
		MaxTokens:    64000,
		System:       []anthropic.BetaTextBlockParam{{Text: system}},
		CacheControl: anthropic.NewBetaCacheControlEphemeralParam(),
	}
	if current(p.model) {
		// Mail questions rarely need deep reasoning; medium keeps answers
		// quick while still planning several tool calls well.
		c.params.OutputConfig = anthropic.BetaOutputConfigParam{Effort: "medium"}
		// A declined request is answered by a fallback model instead of
		// stopping.
		c.params.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		c.params.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}
	for _, t := range tools {
		props := t.Schema["properties"]
		required, _ := t.Schema["required"].([]string)
		tool := anthropic.BetaToolParam{
			Name:        t.Name,
			Description: anthropic.String(t.Description),
			InputSchema: anthropic.BetaToolInputSchemaParam{Properties: props, Required: required,
				ExtraFields: map[string]any{"additionalProperties": false}},
		}
		c.params.Tools = append(c.params.Tools, anthropic.BetaToolUnionParam{OfTool: &tool})
	}
	for _, h := range history {
		block := anthropic.NewBetaTextBlock(h.Text)
		if h.Role == "assistant" {
			c.params.Messages = append(c.params.Messages, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{
				Content: []anthropic.BetaContentBlockParamUnion{block}}})
		} else {
			c.params.Messages = append(c.params.Messages, anthropic.NewBetaUserMessage(block))
		}
	}
	return c
}

type anthropicConversation struct {
	p      *anthropicProvider
	params anthropic.BetaMessageNewParams
}

func (c *anthropicConversation) Next(ctx context.Context, onText func(string)) (Step, error) {
	stream := c.p.client.Beta.Messages.NewStreaming(ctx, c.params)
	defer stream.Close()
	msg := anthropic.BetaMessage{}
	for stream.Next() {
		ev := stream.Current()
		if err := msg.Accumulate(ev); err != nil {
			return Step{}, err
		}
		if d, ok := ev.AsAny().(anthropic.BetaRawContentBlockDeltaEvent); ok {
			if t, ok := d.Delta.AsAny().(anthropic.BetaTextDelta); ok && t.Text != "" {
				onText(t.Text)
			}
		}
	}
	usage := Usage{
		InputTokens:  msg.Usage.InputTokens + msg.Usage.CacheCreationInputTokens + msg.Usage.CacheReadInputTokens,
		OutputTokens: msg.Usage.OutputTokens,
	}
	if err := stream.Err(); err != nil {
		return Step{Usage: usage}, providerError(err)
	}
	// What the model returned, thinking included, goes back unchanged.
	c.params.Messages = append(c.params.Messages, msg.ToParam())
	step := Step{Usage: usage, Stop: StopEnd}
	switch msg.StopReason {
	case anthropic.BetaStopReasonToolUse:
		step.Stop = StopTools
	case anthropic.BetaStopReasonMaxTokens:
		step.Stop = StopLength
	case anthropic.BetaStopReasonRefusal:
		step.Stop = StopRefusal
	}
	var text strings.Builder
	for _, b := range msg.Content {
		switch v := b.AsAny().(type) {
		case anthropic.BetaTextBlock:
			text.WriteString(v.Text)
		case anthropic.BetaToolUseBlock:
			step.Calls = append(step.Calls, ToolCall{ID: v.ID, Name: v.Name, Input: json.RawMessage(v.JSON.Input.Raw())})
		}
	}
	step.Text = text.String()
	return step, nil
}

func (c *anthropicConversation) AddResults(results []ToolResult) {
	blocks := make([]anthropic.BetaContentBlockParamUnion, 0, len(results))
	for _, r := range results {
		blocks = append(blocks, anthropic.NewBetaToolResultBlock(r.CallID, r.Content, r.IsError))
	}
	// All results in one user message.
	c.params.Messages = append(c.params.Messages, anthropic.NewBetaUserMessage(blocks...))
}

// ErrProvider is a failure the model provider reported; Message is safe to
// show to users.
type ErrProvider struct {
	Status  int
	Message string
}

func (e *ErrProvider) Error() string {
	return fmt.Sprintf("model provider: %d %s", e.Status, e.Message)
}

func providerError(err error) error {
	var apiErr *anthropic.Error
	if errors.As(err, &apiErr) {
		return &ErrProvider{Status: apiErr.StatusCode, Message: statusText(apiErr.StatusCode)}
	}
	return err
}

// statusText explains a provider's HTTP status to the user without
// echoing what the provider said (which may include the key's prefix).
func statusText(status int) string {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return "The model provider refused the workspace's key. An admin can check it under Admin → AI."
	case status == http.StatusNotFound:
		return "The model provider does not know the model. An admin can check it under Admin → AI."
	case status == http.StatusTooManyRequests:
		return "The model provider's rate limit was reached. Try again in a minute."
	case status == http.StatusBadRequest:
		return "The model provider rejected the request."
	default:
		return "The model provider is not answering right now. Try again later."
	}
}
