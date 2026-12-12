package ai

import (
	"context"
	"encoding/json"
	"net/http"
)

// Providers.
const (
	ProviderAnthropic = "anthropic"
	// ProviderOpenAI is any server that speaks the OpenAI chat completions
	// API at a base URL (OpenAI itself, a gateway, a local model server).
	ProviderOpenAI = "openai"
)

// DefaultAnthropicModel is the model used when an admin names none.
const DefaultAnthropicModel = "claude-sonnet-5-5"

// Config is how to reach a model: the provider, the model and the key.
type Config struct {
	Provider string
	Model    string
	// BaseURL is empty for the provider's own address.
	BaseURL string
	APIKey  string
	// Hosted marks a key the service provides rather than the workspace
	// (see Service.SetHostedProvider).
	Hosted bool
}

// Turn is one earlier message of the conversation, as plain text.
type Turn struct {
	Role string `json:"role"` // user or assistant
	Text string `json:"text"`
}

// ToolSpec describes a tool to the model.
type ToolSpec struct {
	Name        string
	Description string
	// Schema is the JSON Schema of the input object.
	Schema map[string]any
}

// ToolCall is the model asking to use a tool.
type ToolCall struct {
	ID    string
	Name  string
	Input json.RawMessage
}

// ToolResult answers a ToolCall.
type ToolResult struct {
	CallID  string
	Content string
	IsError bool
}

// Usage is what one call to the model cost.
type Usage struct {
	InputTokens  int64 `json:"input_tokens"`
	OutputTokens int64 `json:"output_tokens"`
}

// Stop reasons, normalised across providers.
const (
	StopEnd     = "end"
	StopTools   = "tools"
	StopLength  = "length"
	StopRefusal = "refusal"
)

// Step is the outcome of one call to the model.
type Step struct {
	Text  string
	Calls []ToolCall
	Stop  string
	Usage Usage
}

// conversation is one exchange with a model, in the provider's own
// message format, so that what the model returned (thinking included) goes
// back to it unchanged between tool calls.
type conversation interface {
	// Next calls the model with the conversation so far, streaming its text
	// to onText, and appends its answer.
	Next(ctx context.Context, onText func(string)) (Step, error)
	// AddResults appends the results of the last step's tool calls.
	AddResults(results []ToolResult)
}

// provider starts conversations.
type provider interface {
	start(system string, history []Turn, tools []ToolSpec) conversation
}

func newProvider(cfg Config, client *http.Client) provider {
	if cfg.Provider == ProviderOpenAI {
		return &openAIProvider{cfg: cfg, client: client}
	}
	return newAnthropicProvider(cfg, client)
}
