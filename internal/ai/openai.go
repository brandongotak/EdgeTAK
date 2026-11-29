package ai

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
)

// openAI talks to an OpenAI-style chat completions API: Ollama, llama.cpp,
// LM Studio, vLLM, OpenRouter and the like.
type openAI struct{ cfg Config }

type oaiMessage struct {
	Role       string        `json:"role"`
	Content    string        `json:"content"`
	ToolCalls  []oaiToolCall `json:"tool_calls,omitempty"`
	ToolCallID string        `json:"tool_call_id,omitempty"`
}

type oaiToolCall struct {
	ID       string `json:"id"`
	Type     string `json:"type"`
	Function struct {
		Name      string `json:"name"`
		Arguments string `json:"arguments"`
	} `json:"function"`
}

func (c *openAI) Complete(ctx context.Context, req Request) (Result, error) {
	res := Result{Model: c.cfg.Model}
	var tools []map[string]any
	for _, t := range req.Tools {
		tools = append(tools, map[string]any{"type": "function", "function": map[string]any{
			"name": t.Name, "description": t.Description, "parameters": schema(t)}})
	}
	msgs := []oaiMessage{{Role: "system", Content: req.System}}
	for _, m := range req.History {
		role := "user"
		if m.Role == "assistant" {
			role = "assistant"
		}
		msgs = append(msgs, oaiMessage{Role: role, Content: m.Text})
	}
	msgs = append(msgs, oaiMessage{Role: "user", Content: req.Prompt})
	url := strings.TrimRight(c.cfg.BaseURL, "/") + "/chat/completions"
	for round := 0; ; round++ {
		body := map[string]any{"model": c.cfg.Model, "messages": msgs}
		if len(tools) > 0 {
			body["tools"] = tools
		}
		if req.MaxTokens > 0 {
			body["max_tokens"] = req.MaxTokens
		}
		b, _ := json.Marshal(body)
		hr, err := http.NewRequestWithContext(ctx, "POST", url, bytes.NewReader(b))
		if err != nil {
			return res, err
		}
		hr.Header.Set("Content-Type", "application/json")
		if c.cfg.APIKey != "" {
			hr.Header.Set("Authorization", "Bearer "+c.cfg.APIKey)
		}
		resp, err := c.cfg.HTTP.Do(hr)
		if err != nil {
			return res, fmt.Errorf("can't reach the model server: %w", err)
		}
		raw, _ := io.ReadAll(io.LimitReader(resp.Body, 8<<20))
		resp.Body.Close()
		var out struct {
			Model   string `json:"model"`
			Choices []struct {
				Message      oaiMessage `json:"message"`
				FinishReason string     `json:"finish_reason"`
			} `json:"choices"`
			Usage struct {
				Prompt     int64 `json:"prompt_tokens"`
				Completion int64 `json:"completion_tokens"`
			} `json:"usage"`
			Error *struct {
				Message string `json:"message"`
			} `json:"error"`
		}
		json.Unmarshal(raw, &out)
		if resp.StatusCode != http.StatusOK {
			msg := resp.Status
			if out.Error != nil && out.Error.Message != "" {
				msg = out.Error.Message
			}
			return res, errors.New("the model server answered: " + msg)
		}
		if len(out.Choices) == 0 {
			return res, errors.New("the model server sent no answer")
		}
		res.InputTokens += out.Usage.Prompt
		res.OutputTokens += out.Usage.Completion
		if out.Model != "" {
			res.Model = out.Model
		}
		m := out.Choices[0].Message
		if len(m.ToolCalls) == 0 || len(req.Tools) == 0 {
			res.Text = strings.TrimSpace(m.Content)
			return res, nil
		}
		if round+1 >= maxToolRounds {
			return res, errors.New("the model kept calling tools without answering")
		}
		m.Role = "assistant"
		msgs = append(msgs, m)
		for i, tc := range m.ToolCalls {
			res.ToolCalls++
			id := tc.ID
			if id == "" {
				id = fmt.Sprintf("call_%d_%d", round, i)
			}
			args := tc.Function.Arguments
			if strings.TrimSpace(args) == "" {
				args = "{}"
			}
			text, _ := runTool(ctx, req.Tools, tc.Function.Name, json.RawMessage(args))
			msgs = append(msgs, oaiMessage{Role: "tool", ToolCallID: id, Content: text})
		}
	}
}
