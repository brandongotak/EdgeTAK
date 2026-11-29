// Package ai talks to the language model an admin configures: Claude
// through Anthropic's API, or any server with an OpenAI-style chat API
// (Ollama, llama.cpp, LM Studio, vLLM, OpenRouter...). Callers give a
// system prompt, the conversation so far, and read-only tools; Complete
// runs the tool loop and returns the model's final answer.
package ai

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"
)

const (
	ProviderAnthropic = "anthropic"
	ProviderOpenAI    = "openai" // any OpenAI-style chat completions API

	DefaultAnthropicModel = "claude-opus-5-5"

	maxToolRounds = 8 // model turns per request, so a confused model can't loop forever
)

// Config selects and reaches the model.
type Config struct {
	Provider string
	APIKey   string
	Model    string
	BaseURL  string // OpenAI-style: e.g. http://192.168.1.20:11434/v1; Anthropic: empty, or a proxy
	HTTP     *http.Client
}

// Tool is a function the model may call. Run gets the model's JSON input
// and returns text for the model; an error is shown to the model as a
// failed call, not returned to the caller.
type Tool struct {
	Name        string
	Description string
	Properties  map[string]any // JSON Schema properties of the input object
	Required    []string
	Run         func(ctx context.Context, input json.RawMessage) (string, error)
}

// Message is an earlier turn: "user" or "assistant".
type Message struct {
	Role string `json:"role"`
	Text string `json:"text"`
}

// Request is one question for the model.
type Request struct {
	System    string // stable instructions, first so they can be cached
	History   []Message
	Prompt    string // this turn's user message, with the volatile data
	Tools     []Tool
	MaxTokens int
}

// Result is the model's answer.
type Result struct {
	Text         string
	Model        string
	InputTokens  int64
	OutputTokens int64
	ToolCalls    int
}

// ErrRefused is a request the model declined to answer.
var ErrRefused = errors.New("the model declined to answer")

// Client answers requests.
type Client interface {
	Complete(ctx context.Context, req Request) (Result, error)
}

// New makes a client for cfg.
func New(cfg Config) (Client, error) {
	if cfg.HTTP == nil {
		cfg.HTTP = &http.Client{Timeout: 5 * time.Minute}
	}
	switch cfg.Provider {
	case ProviderAnthropic:
		if strings.TrimSpace(cfg.APIKey) == "" {
			return nil, errors.New("an Anthropic API key is required")
		}
		if cfg.Model == "" {
			cfg.Model = DefaultAnthropicModel
		}
		return newAnthropic(cfg), nil
	case ProviderOpenAI:
		if strings.TrimSpace(cfg.BaseURL) == "" {
			return nil, errors.New("the server's address is required (for Ollama: http://<host>:11434/v1)")
		}
		if cfg.Model == "" {
			return nil, errors.New("a model name is required (for example llama3.1:8b)")
		}
		return &openAI{cfg: cfg}, nil
	}
	return nil, fmt.Errorf("unknown provider %q", cfg.Provider)
}

// runTool runs the named tool, returning its text or an error message for
// the model.
func runTool(ctx context.Context, tools []Tool, name string, input json.RawMessage) (string, bool) {
	for _, t := range tools {
		if t.Name == name {
			out, err := t.Run(ctx, input)
			if err != nil {
				return "Error: " + err.Error(), true
			}
			return out, false
		}
	}
	return "Error: no tool named " + name, true
}

func schema(t Tool) map[string]any {
	props := t.Properties
	if props == nil {
		props = map[string]any{}
	}
	s := map[string]any{"type": "object", "properties": props}
	if len(t.Required) > 0 {
		s["required"] = t.Required
	}
	return s
}
