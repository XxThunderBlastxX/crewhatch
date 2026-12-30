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

func open(url string) Provider {
	return Provider{Name: "It", Format: "openai", URL: url, HTTP: http.DefaultClient}
}
func claudeAt(url string) Provider {
	return Provider{Name: "It", Format: "anthropic", URL: url, Key: "k", HTTP: http.DefaultClient}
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
	got, err := New(open(url), "m").Reply(context.Background(), r)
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
	r, _, called := ask()
	got, err := New(claudeAt(url), "m").Reply(context.Background(), r)
	if err != nil || got != "Looking.\n\nDone." || *called != `do{"x":"1"}` {
		t.Fatalf("got %q, %v, tool %q", got, err, *called)
	}
	if !strings.Contains((*bodies)[1], "sig123") || !strings.Contains((*bodies)[1], "tool says ok") {
		t.Error("the second request must repeat the first answer whole, thinking included")
	}
}

func TestTroubleIsExplainedWithoutDetails(t *testing.T) {
	url, _ := serve(t, 401)
	for _, c := range []Provider{claudeAt(url), open(url)} {
		r, _, _ := ask()
		_, err := New(c, "m").Reply(context.Background(), r)
		var p *Problem
		if !errors.As(err, &p) || !strings.Contains(p.Message, "refused the team's key") || strings.Contains(ForPeople(err), "secret") {
			t.Errorf("%s: %v", c.Format, err)
		}
	}
	refusing, _ := serve(t, 200, claudeSays("refusal"))
	r, _, _ := ask()
	if _, err := New(claudeAt(refusing), "m").Reply(context.Background(), r); err == nil || !strings.Contains(err.Error(), "declined") {
		t.Errorf("a refusal should say so, got %v", err)
	}
}

func TestUsageIsCountedAndCheckEndsTheReply(t *testing.T) {
	use := event("content_block_start", `{"type":"content_block_start","index":INDEX,"content_block":{"type":"tool_use","id":"t1","name":"do","input":{}}}`)
	claude, claudeBodies := serve(t, 200, claudeSays("tool_use", words("Looking."), use))
	call := chunk(`{"role":"assistant","content":"Looking.","tool_calls":[{"index":0,"id":"t1","type":"function","function":{"name":"do","arguments":"{}"}}]}`, `"tool_calls"`)
	counted, countedBodies := serve(t, 200, call+`data: {"id":"c","object":"chat.completion.chunk","created":1,"model":"m","choices":[],"usage":{"prompt_tokens":30,"completion_tokens":12,"total_tokens":42}}`+"\n\ndata: [DONE]\n\n")
	silent, silentBodies := serve(t, 200, call+"data: [DONE]\n\n")
	for name, c := range map[string]struct {
		config Provider
		bodies *[]string
		ok     func(int64) bool
	}{
		"anthropic":       {claudeAt(claude), claudeBodies, func(n int64) bool { return n == 2 }},
		"openai":          {open(counted), countedBodies, func(n int64) bool { return n == 42 }},
		"without a count": {open(silent), silentBodies, func(n int64) bool { return n > 20 && n < 500 }},
	} {
		r, _, _ := ask()
		stop, used := errors.New("stop"), int64(0)
		r.Used = func(n int64) { used += n }
		r.Check = func(context.Context) error { return stop }
		said, err := New(c.config, "m").Reply(context.Background(), r)
		if !errors.Is(err, stop) || said != "Looking." || len(*c.bodies) != 1 || !c.ok(used) {
			t.Errorf("%s: said %q, %v, %d requests, %d tokens", name, said, err, len(*c.bodies), used)
		}
	}
}

func TestWhatComesWithAToolCallGoesBack(t *testing.T) {
	url, bodies := serve(t, 200,
		chunk(`{"role":"assistant","tool_calls":[{"index":0,"id":"t1","type":"function","extra_content":{"google":{"thought_signature":"sig456"}},"function":{"name":"do","arguments":"{}"}},{"index":1,"id":"t2","type":"function","function":{"name":"do","arguments":"{}"}}]}`, `"tool_calls"`)+"data: [DONE]\n\n",
		chunk(`{"content":"Done."}`, `"stop"`)+"data: [DONE]\n\n")
	r, _, _ := ask()
	if _, err := New(open(url), "m").Reply(context.Background(), r); err != nil {
		t.Fatal(err)
	}
	if strings.Count((*bodies)[1], `"extra_content":{"google":{"thought_signature":"sig456"}}`) != 1 {
		t.Errorf("the signature is missing: %s", (*bodies)[1])
	}
}

func TestEmptyAccountsAreNamed(t *testing.T) {
	for status, words := range map[int]string{400: "Your credit balance is too low to access the Anthropic API.", 429: `insufficient_quota`, 402: "x"} {
		if err := statusProblem(Provider{Name: "It"}, "m", status, words); !strings.Contains(err.Error(), "no credit left") {
			t.Errorf("%d: %v", status, err)
		}
	}
}

func TestARefusedKeyIsNamed(t *testing.T) {
	for _, status := range []int{400, 401} { // Google says 400
		if err := Refused(Provider{Name: "It"}, status); !strings.Contains(err.Error(), "refused this key") {
			t.Errorf("%d: %v", status, err)
		}
	}
}
