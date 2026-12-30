package model

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"

	"github.com/openai/openai-go/v3"
	"github.com/openai/openai-go/v3/option"
)

// compatible talks to OpenAI and to anything that speaks its chat format, such
// as OpenRouter or a model running on your own machine.
type compatible struct {
	chat     openai.ChatCompletionService
	provider Provider
	model    string
}

// The kit's own client would add keys and headers from the server's environment.
// These go to an address that a team typed, so each service is made on its own.
func openAIOptions(p Provider) []option.RequestOption {
	return []option.RequestOption{option.WithBaseURL(p.URL), option.WithAPIKey(p.key()), option.WithHTTPClient(p.HTTP)}
}

func newOpenAI(p Provider, name string) Model {
	return &compatible{openai.NewChatCompletionService(openAIOptions(p)...), p, name}
}

func listOpenAI(ctx context.Context, p Provider) ([]string, error) {
	models := openai.NewModelService(openAIOptions(p)...)
	page, err := models.List(ctx)
	if err != nil {
		return nil, openAIProblem(p, "", err)
	}
	out := []string{}
	for _, m := range page.Data {
		out = append(out, m.ID)
	}
	return out, nil
}

func openAIProblem(p Provider, name string, err error) error {
	var api *openai.Error
	if errors.As(err, &api) {
		slog.Error("a model provider refused a request", "provider", p.Name, "status", api.StatusCode, "error", err)
		return statusProblem(p, name, api.StatusCode, api.RawJSON())
	}
	return err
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
		choice, extra, used, err := c.stream(ctx, params, func(part string) { r.OnText(join(said, part)) })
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
		mine := choice.Message.ToParam()
		for i, call := range mine.OfAssistant.ToolCalls {
			if e := extra[int64(i)]; e != nil && call.OfFunction != nil {
				call.OfFunction.SetExtraFields(e)
			}
		}
		params.Messages = append(params.Messages, mine)
		for _, call := range choice.Message.ToolCalls {
			out, _ := r.CallTool(ctx, call.Function.Name, json.RawMessage(call.Function.Arguments))
			params.Messages = append(params.Messages, openai.ToolMessage(out, call.ID))
		}
	}
	return join(said, tooMany), nil
}

// extra holds what a provider attaches to a tool call beyond the usual format.
// It goes back with the call: Google turns the next request down without it.
func (c *compatible) stream(ctx context.Context, params openai.ChatCompletionNewParams, onText func(string)) (choice *openai.ChatCompletionChoice, extra map[int64]map[string]any, used int64, err error) {
	extra = map[int64]map[string]any{}
	stream := c.chat.NewStreaming(ctx, params)
	defer stream.Close()
	acc := openai.ChatCompletionAccumulator{}
	text := ""
	for stream.Next() {
		chunk := stream.Current()
		acc.AddChunk(chunk)
		if len(chunk.Choices) > 0 {
			for _, call := range chunk.Choices[0].Delta.ToolCalls {
				for name, f := range call.JSON.ExtraFields {
					if f.Raw() == "" || f.Raw() == "null" {
						continue
					}
					if extra[call.Index] == nil {
						extra[call.Index] = map[string]any{}
					}
					extra[call.Index][name] = json.RawMessage(f.Raw())
				}
			}
		}
		if len(chunk.Choices) > 0 && chunk.Choices[0].Delta.Content != "" {
			text += chunk.Choices[0].Delta.Content
			onText(text)
		}
	}
	if err := stream.Err(); err != nil {
		return nil, nil, 0, openAIProblem(c.provider, c.model, err)
	}
	if len(acc.Choices) == 0 {
		return nil, nil, 0, errors.New("the model sent an empty answer")
	}
	return &acc.Choices[0], extra, acc.Usage.TotalTokens, nil
}
