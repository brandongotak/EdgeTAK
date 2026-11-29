package ai

import (
	"context"
	"errors"
	"strings"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

type anthropicClient struct {
	cfg    Config
	client anthropic.Client
}

func newAnthropic(cfg Config) *anthropicClient {
	opts := []option.RequestOption{option.WithAPIKey(cfg.APIKey), option.WithHTTPClient(cfg.HTTP)}
	if cfg.BaseURL != "" {
		opts = append(opts, option.WithBaseURL(cfg.BaseURL))
	}
	return &anthropicClient{cfg: cfg, client: anthropic.NewClient(opts...)}
}

// hasServerFallback reports whether the model takes server-side refusal
// fallbacks, so a request a safety classifier declines is answered by
// another model instead of failing.
func hasServerFallback(model string) bool {
	for _, m := range []string{"claude-fable-5-2", "claude-fable-5-1", "claude-opus-5-5", "claude-opus-5", "claude-sonnet-5-5"} {
		if model == m {
			return true
		}
	}
	return false
}

func (c *anthropicClient) Complete(ctx context.Context, req Request) (Result, error) {
	res := Result{Model: c.cfg.Model}
	var tools []anthropic.BetaToolUnionParam
	for _, t := range req.Tools {
		s := schema(t)
		tp := anthropic.BetaToolParam{
			Name:        t.Name,
			Description: anthropic.String(t.Description),
			InputSchema: anthropic.BetaToolInputSchemaParam{Properties: s["properties"]},
		}
		if len(t.Required) > 0 {
			tp.InputSchema.Required = t.Required
		}
		tools = append(tools, anthropic.BetaToolUnionParam{OfTool: &tp})
	}
	var msgs []anthropic.BetaMessageParam
	for _, m := range req.History {
		if m.Role == "assistant" {
			msgs = append(msgs, anthropic.BetaMessageParam{OfAssistant: &anthropic.BetaAssistantMessageParam{
				Content: []anthropic.BetaContentBlockParamUnion{anthropic.NewBetaTextBlock(m.Text)}}})
		} else {
			msgs = append(msgs, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(m.Text)))
		}
	}
	msgs = append(msgs, anthropic.NewBetaUserMessage(anthropic.NewBetaTextBlock(req.Prompt)))
	maxTokens := int64(req.MaxTokens)
	if maxTokens <= 0 {
		maxTokens = 16000
	}
	params := anthropic.BetaMessageNewParams{
		Model:     c.cfg.Model,
		MaxTokens: maxTokens,
		// The instructions don't change between requests: cache them (with
		// the tools, which come before them).
		System: []anthropic.BetaTextBlockParam{{Text: req.System, CacheControl: anthropic.NewBetaCacheControlEphemeralParam()}},
		Tools:  tools,
	}
	if hasServerFallback(c.cfg.Model) {
		params.Betas = []anthropic.AnthropicBeta{anthropic.AnthropicBetaServerSideFallback2026_07_01}
		params.Fallbacks = anthropic.BetaFallbacksParamOfDefault()
	}
	for round := 0; ; round++ {
		params.Messages = msgs
		resp, err := c.client.Beta.Messages.New(ctx, params)
		if err != nil {
			var apiErr *anthropic.Error
			if errors.As(err, &apiErr) {
				switch apiErr.StatusCode {
				case 401, 403:
					return res, errors.New("Anthropic refused the API key")
				case 404:
					return res, errors.New("Anthropic doesn't know the model " + c.cfg.Model)
				case 429:
					return res, errors.New("Anthropic's rate limit was reached; try again shortly")
				}
			}
			return res, err
		}
		res.InputTokens += resp.Usage.InputTokens + resp.Usage.CacheReadInputTokens + resp.Usage.CacheCreationInputTokens
		res.OutputTokens += resp.Usage.OutputTokens
		if resp.Model != "" {
			res.Model = string(resp.Model)
		}
		if resp.StopReason == anthropic.BetaStopReasonRefusal {
			return res, ErrRefused
		}
		msgs = append(msgs, resp.ToParam())
		var text []string
		var results []anthropic.BetaContentBlockParamUnion
		for _, block := range resp.Content {
			switch b := block.AsAny().(type) {
			case anthropic.BetaTextBlock:
				text = append(text, b.Text)
			case anthropic.BetaToolUseBlock:
				res.ToolCalls++
				out, isErr := runTool(ctx, req.Tools, b.Name, []byte(b.JSON.Input.Raw()))
				results = append(results, anthropic.NewBetaToolResultBlock(b.ID, out, isErr))
			}
		}
		if resp.StopReason != anthropic.BetaStopReasonToolUse || len(results) == 0 {
			res.Text = strings.TrimSpace(strings.Join(text, "\n"))
			return res, nil
		}
		if round+1 >= maxToolRounds {
			return res, errors.New("the model kept calling tools without answering")
		}
		msgs = append(msgs, anthropic.NewBetaUserMessage(results...))
	}
}
