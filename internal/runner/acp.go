package runner

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"github.com/crewhatch/crewhatch/internal/protocol"
)

// This file talks to agents through the Agent Client Protocol, version 1.
// See https://agentclientprotocol.com

type acpOption struct {
	ID       string
	Category string
	Type     string
	Options  []struct {
		Value, Name string
		Options     []struct{ Value, Name string } // when this is a group
	}
	CurrentValue any
}

type acpSession struct {
	SessionID     string      `json:"sessionId"`
	ConfigOptions []acpOption `json:"configOptions"`
}

func acpHello(ctx context.Context, r *rpc) (canDelete bool, err error) {
	var hi struct {
		ProtocolVersion   int `json:"protocolVersion"`
		AgentCapabilities struct {
			SessionCapabilities struct{ Delete *struct{} } `json:"sessionCapabilities"`
		} `json:"agentCapabilities"`
	}
	// It gets no powers through us: no file system and no terminal.
	err = r.ask(ctx, "initialize", map[string]any{
		"protocolVersion": 1, "clientCapabilities": map[string]any{},
		"clientInfo": map[string]any{"name": "crewhatch", "title": "Crewhatch", "version": "1"},
	}, &hi)
	if err == nil && hi.ProtocolVersion != 1 {
		err = fmt.Errorf("it speaks version %d of ACP, and this runner speaks version 1", hi.ProtocolVersion)
	}
	return hi.AgentCapabilities.SessionCapabilities.Delete != nil, err
}

func acpOpen(ctx context.Context, r *rpc, dir string) (s acpSession, err error) {
	err = r.ask(ctx, "session/new", map[string]any{"cwd": dir, "mcpServers": []any{}}, &s)
	return
}

func (s acpSession) model() *acpOption {
	for i, o := range s.ConfigOptions {
		if o.Category == "model" || o.Category == "" && o.ID == "model" {
			return &s.ConfigOptions[i]
		}
	}
	return nil
}

// acpModels asks an agent which models it offers. A model only answers in a
// session, so this opens an empty one and deletes it again.
func acpModels(ctx context.Context, program string, a *Agent, dir string) ([]protocol.Model, error) {
	r, err := dial(program, a.Args(job{dir: dir, repo: &Repo{}}), dir, agentEnv(a.env(&Repo{})...), nil)
	if err != nil {
		return nil, err
	}
	defer r.close()
	canDelete, err := acpHello(ctx, r)
	if err != nil {
		return nil, err
	}
	s, err := acpOpen(ctx, r, dir)
	if err != nil {
		return nil, err
	}
	if canDelete {
		defer r.ask(ctx, "session/delete", map[string]any{"sessionId": s.SessionID}, nil)
	}
	var list []protocol.Model
	if o := s.model(); o != nil {
		for _, v := range o.Options {
			if v.Value != "" {
				list = append(list, protocol.Model{ID: v.Value, Name: v.Name})
			}
			for _, v := range v.Options {
				list = append(list, protocol.Model{ID: v.Value, Name: v.Name})
			}
		}
	}
	return list, nil
}

// acpCall is a tool the agent uses. It arrives in pieces.
type acpCall struct {
	Title     string
	Kind      string
	Status    string
	Locations []struct{ Path string }
	RawInput  map[string]any `json:"rawInput"`
	Content   []struct {
		Content struct{ Text string }
	}
}

func (c acpCall) describe() string {
	get := func(keys ...string) string {
		for _, k := range keys {
			if s, _ := c.RawInput[k].(string); s != "" {
				return s
			}
		}
		return ""
	}
	path := get("path", "filePath", "file_path")
	if len(c.Locations) > 0 && c.Locations[0].Path != "" {
		path = c.Locations[0].Path
	}
	switch {
	case c.Kind == "execute" && get("command") != "":
		return "Ran " + get("command")
	case c.Kind == "read" && path != "":
		return "Read " + path
	case c.Kind == "edit" && path != "":
		return "Edited " + path
	case c.Kind == "delete" && path != "":
		return "Deleted " + path
	case c.Kind == "search" && get("pattern", "query") != "":
		return "Searched for " + get("pattern", "query")
	}
	return "Used " + c.Title
}

// listener turns what an ACP agent says into progress.
type listener struct {
	note    func(kind, text string)
	calls   map[string]*acpCall
	text    strings.Builder
	last    string // the closing words so far
	refused string // what it asked for and didn't get
}

// flush ends a piece of text, which arrives a few letters at a time.
func (l *listener) flush() {
	if s := strings.TrimSpace(l.text.String()); s != "" {
		l.last = s
		l.note("text", s)
	}
	l.text.Reset()
}

func (l *listener) heard(method string, params json.RawMessage) (any, error) {
	switch method {
	case "session/update":
		var p struct {
			Update struct {
				SessionUpdate string `json:"sessionUpdate"`
				ToolCallID    string `json:"toolCallId"`
				// A message has one piece of content, and a tool has a list.
				Content json.RawMessage
			}
		}
		if json.Unmarshal(params, &p) != nil {
			return nil, nil
		}
		switch u := p.Update; u.SessionUpdate {
		case "agent_message_chunk":
			var c struct{ Text string }
			json.Unmarshal(u.Content, &c)
			l.text.WriteString(c.Text)
		case "tool_call", "tool_call_update":
			l.flush()
			c := l.calls[u.ToolCallID]
			if c == nil {
				c = &acpCall{}
				l.calls[u.ToolCallID] = c
			}
			was := c.Status
			json.Unmarshal(params, &struct{ Update *acpCall }{c}) // adds what is new
			if c.Status == was || c.Status != "completed" && c.Status != "failed" {
				break
			}
			l.note("tool", c.describe())
			if c.Status == "failed" {
				why := "It didn't work"
				if len(c.Content) > 0 && c.Content[0].Content.Text != "" {
					why = c.Content[0].Content.Text
				}
				l.note("error", why)
			}
		}
		return nil, nil
	case "session/request_permission":
		// Nobody is here to ask, and what is allowed was already said in the
		// agent's settings. So whatever it still asks for is refused.
		var p struct {
			ToolCall acpCall `json:"toolCall"`
			Options  []struct {
				OptionID string `json:"optionId"`
				Kind     string
			}
		}
		json.Unmarshal(params, &p)
		l.flush()
		l.refused = p.ToolCall.describe()
		l.note("error", "Not allowed on this computer: "+l.refused)
		for _, o := range p.Options {
			if o.Kind == "reject_once" {
				return map[string]any{"outcome": map[string]any{"outcome": "selected", "optionId": o.OptionID}}, nil
			}
		}
		return map[string]any{"outcome": map[string]any{"outcome": "cancelled"}}, nil
	}
	return nil, errors.New("not supported")
}

// runACP does one job with an agent that speaks ACP.
func runACP(ctx context.Context, program string, a *Agent, j job, note func(kind, text string)) (last, problem string) {
	l := &listener{note: note, calls: map[string]*acpCall{}}
	r, err := dial(program, a.Args(j), j.dir, agentEnv(a.env(j.repo)...), l.heard)
	if err != nil {
		return "", a.Name + " couldn't be started. " + err.Error()
	}
	closed := false
	end := func() {
		if !closed {
			closed = true
			r.close()
		}
	}
	defer end()
	wrong := func(doing string, err error) (string, string) {
		end() // so that everything it said has arrived
		l.flush()
		if ctx.Err() != nil {
			return l.last, "Stopped."
		}
		problem := fmt.Sprintf("%s %s: %s", a.Name, doing, err)
		if s := strings.TrimSpace(r.errs.String()); errors.Is(err, errGone) && s != "" {
			problem += "\n" + s
		}
		return l.last, problem
	}
	begin, cancel := context.WithTimeout(ctx, time.Minute)
	defer cancel()
	if _, err := acpHello(begin, r); err != nil {
		return wrong("couldn't be started", err)
	}
	s, err := acpOpen(begin, r, j.dir)
	if err != nil {
		return wrong("couldn't open the project", err)
	}
	if j.model != "" {
		o := s.model()
		if o == nil {
			return wrong("couldn't use "+j.model, errors.New("it offers no choice of model"))
		}
		var now acpSession
		err := r.ask(begin, "session/set_config_option", map[string]any{"sessionId": s.SessionID, "configId": o.ID, "value": j.model}, &now)
		if err == nil {
			// Never work with another model than the one that was picked.
			if o = now.model(); o == nil || o.CurrentValue != j.model {
				err = errors.New("it kept another model")
			}
		}
		if err != nil {
			return wrong("couldn't use "+j.model, err)
		}
	}

	var done struct {
		StopReason string `json:"stopReason"`
	}
	finished := make(chan error, 1)
	go func() {
		finished <- r.ask(context.WithoutCancel(ctx), "session/prompt", map[string]any{
			"sessionId": s.SessionID, "prompt": []any{map[string]any{"type": "text", "text": j.task}},
		}, &done)
	}()
	select {
	case err = <-finished:
	case <-ctx.Done():
		// Ask politely first: its work may happen in a program it didn't start.
		r.tell("session/cancel", map[string]any{"sessionId": s.SessionID})
		select {
		case <-finished:
		case <-time.After(3 * time.Second):
		}
		return wrong("stopped", ctx.Err())
	}
	if err != nil {
		return wrong("stopped with an error", err)
	}
	end()
	l.flush()
	switch done.StopReason {
	case "end_turn":
	case "max_tokens", "max_turn_requests":
		problem = a.Name + " reached its own limit before it finished."
	case "refusal":
		problem = a.Name + " refused to do this."
	case "cancelled":
		problem = a.Name + " stopped early."
		if l.refused != "" {
			problem = a.Name + " stopped, because it asked for something this computer doesn't allow: " + l.refused
		}
	default:
		problem = a.Name + " stopped early (" + done.StopReason + ")."
	}
	return l.last, problem
}
