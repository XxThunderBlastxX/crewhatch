package model

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"

	"github.com/crewhatch/crewhatch/internal/config"
)

// compatible talks to OpenAI and to anything that speaks its chat format, such
// as OpenRouter or a model running on your own machine.
type compatible struct {
	client openai.Client
	model  string
}

func newOpenAI(c *config.Config) Model {
	key := c.OpenAIKey
	if key == "" {
		key = "none" // local servers don't check it
	}
	opts := []option.RequestOption{option.WithAPIKey(key)}
	if c.OpenAIBaseURL != "" {
		opts = append(opts, option.WithBaseURL(c.OpenAIBaseURL))
	}
	return &compatible{client: openai.NewClient(opts...), model: c.Model}
}

func (c *compatible) Name() string { return c.model }
func (c *compatible) Real() bool   { return true }

func (c *compatible) Reply(ctx context.Context, r Request) (string, error) {
	params := openai.ChatCompletionNewParams{
		Model:         c.model,
		Messages:      []openai.ChatCompletionMessageParamUnion{openai.SystemMessage(r.System)},
		StreamOptions: openai.ChatCompletionStreamOptionsParam{IncludeUsage: openai.Bool(true)},
	}
	for _, t := range r.Turns {
		if t.Bot {
			params.Messages = append(params.Messages, openai.AssistantMessage(t.Text))
		} else {
			params.Messages = append(params.Messages, openai.UserMessage(t.Text))
		}
	}
	for _, t := range r.Tools {
		schema := openai.FunctionParameters{"type": "object", "properties": t.Properties}
		if len(t.Required) > 0 {
			schema["required"] = t.Required
		}
		maps.Copy(schema, t.Extra)
		params.Tools = append(params.Tools, openai.ChatCompletionFunctionTool(openai.FunctionDefinitionParam{
			Name: t.Name, Description: openai.String(t.Description),
			Parameters: schema,
		}))
	}
	said := ""
	for round := range maxRounds {
		if round > 0 {
			if err := r.Check(ctx); err != nil {
				return said, err
			}
		}
		choice, used, err := c.stream(ctx, params, func(part string) { r.OnText(join(said, part)) })
		if err != nil {
			return said, err
		}
		if used == 0 {
			sent, _ := json.Marshal(params)
			got, _ := json.Marshal(choice.Message)
			used = guess(len(sent) + len(got))
		}
		r.Used(used)
		if choice.Message.Content != "" {
			said = join(said, choice.Message.Content)
		}
		if choice.Message.Refusal != "" {
			return said, problem("The model declined to answer that.")
		}
		if choice.FinishReason == "length" {
			return said + "\n\n(This answer was cut off because it got too long.)", nil
		}
		if len(choice.Message.ToolCalls) == 0 {
			return said, nil
		}
		params.Messages = append(params.Messages, choice.Message.ToParam())
		for _, call := range choice.Message.ToolCalls {
			out, _ := r.CallTool(ctx, call.Function.Name, json.RawMessage(call.Function.Arguments))
			params.Messages = append(params.Messages, openai.ToolMessage(out, call.ID))
		}
	}
	return join(said, tooMany), nil
}

func (c *compatible) stream(ctx context.Context, params openai.ChatCompletionNewParams, onText func(string)) (*openai.ChatCompletionChoice, int64, error) {
	stream := c.client.Chat.Completions.NewStreaming(ctx, params)
	defer stream.Close()
	acc := openai.ChatCompletionAccumulator{}
	text := ""
	for stream.Next() {
		chunk := stream.Current()
		acc.AddChunk(chunk)
		if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
			text += chunk.Choices[0].Delta.Content
			onText(text)
		}
	}
	if err := stream.Err(); err != nil {
		var api *openai.Error
		if errors.As(err, &api) {
			slog.Error("The model service refused a request", "status", api.StatusCode, "error", err)
			return nil, 0, statusProblem("The model service", api.StatusCode)
		}
		return nil, 0, err
	}
	if len(acc.Choices) == 0 {
		return nil, 0, errors.New("the model sent an empty answer")
	}
	return &acc.Choices[0], acc.Usage.TotalTokens, nil
}
