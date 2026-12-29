package model

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/crewhatch/crewhatch/internal/config"
)

// serve answers each request with the next list of stream lines.
func serve(t *testing.T, status int, answers ...string) (url string, bodies *[]string) {
	bodies = &[]string{}
	s := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		b, _ := io.ReadAll(r.Body)
		*bodies = append(*bodies, string(b))
		if status != 200 {
			w.Header().Set("Content-Type", "application/json")
			w.Header().Set("X-Should-Retry", "false")
			w.WriteHeader(status)
			io.WriteString(w, `{"type":"error","error":{"type":"x","message":"secret detail"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		io.WriteString(w, answers[min(len(*bodies)-1, len(answers)-1)])
	}))
	t.Cleanup(s.Close)
	return s.URL, bodies
}

func ask() (Request, *[]string, *string) {
	parts, called := &[]string{}, new(string)
	return Request{
		System: "sys",
		Turns:  []Turn{{Text: "Asha: hi"}, {Bot: true, Text: "yes?"}, {Text: "Asha: go"}},
		Tools:  []Tool{{Name: "do", Description: "d", Properties: map[string]any{"x": map[string]any{"type": "string"}}, Required: []string{"x"}}},
		OnText: func(s string) { *parts = append(*parts, s) },
		CallTool: func(_ context.Context, name string, in json.RawMessage) (string, bool) {
			*called = name + string(in)
			return "tool says ok", false
		},
		Check: func(context.Context) error { return nil },
		Used:  func(int64) {},
	}, parts, called
}

func chunk(delta, finish string) string {
	if finish == "" {
		finish = "null"
	}
	return fmt.Sprintf(`data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[{"index":0,"delta":%s,"finish_reason":%s}]}`+"\n\n", delta, finish)
}

func TestOpenAIFormat(t *testing.T) {
	url, bodies := serve(t, 200,
		chunk(`{"role":"assistant","content":"Let me "}`, "")+chunk(`{"content":"look."}`, "")+
			chunk(`{"tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"do","arguments":"{\"x\":"}}]}`, "")+
			chunk(`{"tool_calls":[{"index":0,"function":{"arguments":"\"1\"}"}}]}`, "")+chunk(`{}`, `"tool_calls"`)+"data: [DONE]\n\n",
		chunk(`{"role":"assistant","content":"Done."}`, "")+chunk(`{}`, `"stop"`)+"data: [DONE]\n\n")
	r, parts, called := ask()
	got, err := New(&config.Config{Provider: "openai", Model: "m", OpenAIBaseURL: url}).Reply(context.Background(), r)
	if err != nil || got != "Let me look.\n\nDone." || *called != `do{"x":"1"}` {
		t.Fatalf("got %q, %v, tool %q", got, err, *called)
	}
	if strings.Join(*parts, "|") != "Let me |Let me look.|Let me look.\n\nDone." {
		t.Errorf("streamed %q", *parts)
	}
	if len(*bodies) != 2 || !strings.Contains((*bodies)[1], "tool says ok") || !strings.Contains((*bodies)[1], `"t1"`) {
		t.Error("the tool's answer didn't go back to the model")
	}
}

func event(kind, data string) string { return "event: " + kind + "\ndata: " + data + "\n\n" }

func claudeSays(stop string, blocks ...string) string {
	out := event("message_start", `{"type":"message_start","message":{"id":"m","type":"message","role":"assistant","model":"m","content":[],"stop_reason":null,"stop_sequence":null,"usage":{"input_tokens":1,"output_tokens":1}}}`)
	for i, b := range blocks {
		out += strings.ReplaceAll(b, "INDEX", fmt.Sprint(i)) + event("content_block_stop", fmt.Sprintf(`{"type":"content_block_stop","index":%d}`, i))
	}
	return out + event("message_delta", `{"type":"message_delta","delta":{"stop_reason":"`+stop+`","stop_sequence":null},"usage":{"output_tokens":1}}`) + event("message_stop", `{"type":"message_stop"}`)
}

func words(s string) string {
	return event("content_block_start", `{"type":"content_block_start","index":INDEX,"content_block":{"type":"text","text":""}}`) +
		event("content_block_delta", `{"type":"content_block_delta","index":INDEX,"delta":{"type":"text_delta","text":"`+s+`"}}`)
}

func TestAnthropicKeepsThinkingAcrossTools(t *testing.T) {
	think := event("content_block_start", `{"type":"content_block_start","index":INDEX,"content_block":{"type":"thinking","thinking":"","signature":""}}`) +
		event("content_block_delta", `{"type":"content_block_delta","index":INDEX,"delta":{"type":"signature_delta","signature":"sig123"}}`)
	use := event("content_block_start", `{"type":"content_block_start","index":INDEX,"content_block":{"type":"tool_use","id":"t1","name":"do","input":{}}}`) +
		event("content_block_delta", `{"type":"content_block_delta","index":INDEX,"delta":{"type":"input_json_delta","partial_json":"{\"x\":\"1\"}"}}`)
	url, bodies := serve(t, 200, claudeSays("tool_use", think, words("Looking."), use), claudeSays("end_turn", words("Done.")))
	t.Setenv("ANTHROPIC_BASE_URL", url)
	r, _, called := ask()
	got, err := New(&config.Config{Provider: "anthropic", Model: "m", AnthropicKey: "k"}).Reply(context.Background(), r)
	if err != nil || got != "Looking.\n\nDone." || *called != `do{"x":"1"}` {
		t.Fatalf("got %q, %v, tool %q", got, err, *called)
	}
	if !strings.Contains((*bodies)[1], "sig123") || !strings.Contains((*bodies)[1], "tool says ok") {
		t.Error("the second request must repeat the first answer whole, thinking included")
	}
}

func TestTroubleIsExplainedWithoutDetails(t *testing.T) {
	url, _ := serve(t, 401)
	t.Setenv("ANTHROPIC_BASE_URL", url)
	for _, c := range []*config.Config{
		{Provider: "anthropic", Model: "m", AnthropicKey: "k"}, {Provider: "openai", Model: "m", OpenAIBaseURL: url},
	} {
		r, _, _ := ask()
		_, err := New(c).Reply(context.Background(), r)
		var p *Problem
		if !errors.As(err, &p) || !strings.Contains(p.Message, "refused the team's key") || strings.Contains(ForPeople(err), "secret") {
			t.Errorf("%s: %v", c.Provider, err)
		}
	}
	refusing, _ := serve(t, 200, claudeSays("refusal"))
	t.Setenv("ANTHROPIC_BASE_URL", refusing)
	r, _, _ := ask()
	if _, err := New(&config.Config{Provider: "anthropic", Model: "m", AnthropicKey: "k"}).Reply(context.Background(), r); err == nil || !strings.Contains(err.Error(), "declined") {
		t.Errorf("a refusal should say so, got %v", err)
	}
}

func TestUsageIsCountedAndCheckEndsTheReply(t *testing.T) {
	use := event("content_block_start", `{"type":"content_block_start","index":INDEX,"content_block":{"type":"tool_use","id":"t1","name":"do","input":{}}}`)
	claude, claudeBodies := serve(t, 200, claudeSays("tool_use", words("Looking."), use))
	call := chunk(`{"role":"assistant","content":"Looking.","tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"do","arguments":"{}"}}]}`, `"tool_calls"`)
	counted, countedBodies := serve(t, 200, call+`data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":30,"completion_tokens":12,"total_tokens":42}}`+"\n\ndata: [DONE]\n\n")
	silent, silentBodies := serve(t, 200, call+"data: [DONE]\n\n")
	t.Setenv("ANTHROPIC_BASE_URL", claude)
	for name, c := range map[string]struct {
		config *config.Config
		bodies *[]string
		ok     func(int64) bool
	}{
		"anthropic":       {&config.Config{Provider: "anthropic", Model: "m", AnthropicKey: "k"}, claudeBodies, func(n int64) bool { return n == 2 }},
		"openai":          {&config.Config{Provider: "openai", Model: "m", OpenAIBaseURL: counted}, countedBodies, func(n int64) bool { return n == 42 }},
		"without a count": {&config.Config{Provider: "openai", Model: "m", OpenAIBaseURL: silent}, silentBodies, func(n int64) bool { return n > 20 && n < 500 }},
	} {
		r, _, _ := ask()
		stop, used := errors.New("stop"), int64(0)
		r.Used = func(n int64) { used += n }
		r.Check = func(context.Context) error { return stop }
		said, err := New(c.config).Reply(context.Background(), r)
		if !errors.Is(err, stop) || said != "Looking." || len(*c.bodies) != 1 || !c.ok(used) {
			t.Errorf("%s: said %q, %v, %d requests, %d tokens", name, said, err, len(*c.bodies), used)
		}
	}
}
