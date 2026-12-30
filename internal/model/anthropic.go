package model

import (
	"context"
	"errors"
	"log/slog"

	"github.com/anthropics/anthropic-sdk-go/v2"
	"github.com/anthropics/anthropic-sdk-go/v2/option"
)

type claude struct {
	client   anthropic.Client
	provider Provider
	model    string
}

func anthropicClient(p Provider) anthropic.Client {
	// Nothing comes from the server's environment, so a key there can't end up
	// at an address that a team typed.
	return anthropic.NewClient(option.WithoutEnvironmentDefaults(), option.WithBaseURL(p.URL), option.WithAPIKey(p.key()), option.WithHTTPClient(p.HTTP))
}

func newAnthropic(p Provider, name string) Model {
	return &claude{anthropicClient(p), p, name}
}

func listAnthropic(ctx context.Context, p Provider) ([]string, error) {
	client := anthropicClient(p)
	page, err := client.Models.List(ctx, anthropic.ModelListParams{Limit: anthropic.Int(1000)})
	if err != nil {
		return nil, anthropicProblem(p, "", err)
	}
	out := []string{}
	for _, m := range page.Data {
		out = append(out, m.ID)
	}
	return out, nil
}

func anthropicProblem(p Provider, name string, err error) error {
	var api *anthropic.Error
	if errors.As(err, &api) {
		slog.Error("a model provider refused a request", "provider", p.Name, "status", api.StatusCode, "error", err)
		return statusProblem(p, name, api.StatusCode, api.RawJSON())
	}
	return err
}

func (c *claude) Name() string { return c.model }
func (c *claude) Real() bool   { return true }

func (c *claude) Reply(ctx context.Context, r Request) (string, error) {
	params := anthropic.MessageNewParams{
		Model:     c.model,
		MaxTokens: 16000,
		System:    []anthropic.TextBlockParam{{Text: r.System, CacheControl: anthropic.NewCacheControlEphemeralParam()}},
	}
	for _, t := range r.Turns {
		if t.Bot {
			params.Messages = append(params.Messages, anthropic.NewAssistantMessage(anthropic.NewTextBlock(t.Text)))
		} else {
			params.Messages = append(params.Messages, anthropic.NewUserMessage(anthropic.NewTextBlock(t.Text)))
		}
	}
	for _, t := range r.Tools {
		params.Tools = append(params.Tools, anthropic.ToolUnionParam{OfTool: &anthropic.ToolParam{
			Name: t.Name, Description: anthropic.String(t.Description),
			InputSchema: anthropic.ToolInputSchemaParam{Properties: t.Properties, Required: t.Required, ExtraFields: t.Extra},
		}})
	}
	said := ""
	for round := range maxRounds {
		if round > 0 {
			if err := r.Check(ctx); err != nil {
				return said, err
			}
		}
		msg, text, err := c.stream(ctx, params, func(part string) { r.OnText(join(said, part)) })
		if err != nil {
			return said, err
		}
		u := msg.Usage
		r.Used(u.InputTokens + u.CacheCreationInputTokens + u.CacheReadInputTokens + u.OutputTokens)
		if text != "" {
			said = join(said, text)
		}
		switch msg.StopReason {
		case anthropic.StopReasonToolUse:
		case anthropic.StopReasonRefusal:
			return said, problem("The model declined to answer that.")
		case anthropic.StopReasonMaxTokens:
			return said + "\n\n(This answer was cut off because it got too long.)", nil
		default:
			return said, nil
		}
		// The whole message goes back unchanged, thinking blocks included.
		params.Messages = append(params.Messages, msg.ToParam())
		var results []anthropic.ContentBlockParamUnion
		for _, block := range msg.Content {
			if use, ok := block.AsAny().(anthropic.ToolUseBlock); ok {
				out, failed := r.CallTool(ctx, use.Name, use.Input)
				results = append(results, anthropic.NewToolResultBlock(use.ID, out, failed))
			}
		}
		params.Messages = append(params.Messages, anthropic.NewUserMessage(results...))
	}
	return join(said, tooMany), nil
}

func (c *claude) stream(ctx context.Context, params anthropic.MessageNewParams, onText func(string)) (*anthropic.Message, string, error) {
	stream := c.client.Messages.NewStreaming(ctx, params)
	defer stream.Close()
	msg := anthropic.Message{}
	text := ""
	for stream.Next() {
		event := stream.Current()
		if err := msg.Accumulate(event); err != nil {
			return nil, "", err
		}
		if d, ok := event.AsAny().(anthropic.ContentBlockDeltaEvent); ok {
			if t, ok := d.Delta.AsAny().(anthropic.TextDelta); ok {
				text += t.Text
				onText(text)
			}
		}
	}
	if err := stream.Err(); err != nil {
		return nil, "", anthropicProblem(c.provider, c.model, err)
	}
	return &msg, text, nil
}
