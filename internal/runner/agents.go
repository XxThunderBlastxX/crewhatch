package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/crewhatch/crewhatch/internal/protocol"
)

// Event is one line of progress.
type Event struct {
	Kind string // text, tool, note or error
	Text string
}

// Agent is a coding agent this runner knows how to start. The agent is always
// the one its owner installed and signed in to, started unchanged.
type Agent struct {
	ID, Name, Program string
	Args              func(dir string, repo *Repo) []string
	// Read turns one line of the agent's output into progress. It also reports
	// the agent's closing words, and what went wrong if it failed.
	Read func(line []byte) (events []Event, last string, failed string)
}

var known = []Agent{
	{
		ID: "claude-code", Name: "Claude Code", Program: "claude",
		Args: func(_ string, repo *Repo) []string {
			allow := append([]string{"Read", "Edit", "Write", "Glob", "Grep", "Bash(git status:*)", "Bash(git diff:*)", "Bash(git log:*)", "Bash(ls:*)"}, repo.Allow...)
			return []string{
				"--print", "--output-format", "stream-json", "--verbose",
				"--permission-mode", "acceptEdits", "--allowedTools", strings.Join(allow, ","),
			}
		},
		Read: readClaude,
	},
	{
		ID: "codex", Name: "Codex", Program: "codex",
		Args: func(dir string, _ *Repo) []string {
			return []string{"exec", "--json", "--sandbox", "workspace-write", "--cd", dir, "-"}
		},
		Read: readCodex,
	},
}

// Find returns the agents installed on this computer.
func Find(ctx context.Context) []protocol.Agent {
	var out []protocol.Agent
	for _, a := range known {
		path, err := exec.LookPath(a.Program)
		if err != nil {
			continue
		}
		ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
		v, err := exec.CommandContext(ctx, path, "--version").Output()
		cancel()
		if err != nil {
			continue
		}
		first, _, _ := strings.Cut(strings.TrimSpace(string(v)), "\n")
		out = append(out, protocol.Agent{ID: a.ID, Name: a.Name, Version: first})
	}
	return out
}

func agent(id string) *Agent {
	for i := range known {
		if known[i].ID == id {
			return &known[i]
		}
	}
	return nil
}

func readClaude(line []byte) (events []Event, last, failed string) {
	var m struct {
		Type    string
		Subtype string
		Message struct {
			Content json.RawMessage
		}
		Result  string
		IsError bool `json:"is_error"`
		Errors  []string
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	switch m.Type {
	case "assistant", "user":
		var blocks []struct {
			Type    string
			Text    string
			Name    string
			Input   map[string]any
			IsError bool `json:"is_error"`
			Content json.RawMessage
		}
		if json.Unmarshal(m.Message.Content, &blocks) != nil {
			return
		}
		for _, b := range blocks {
			switch {
			case b.Type == "text" && m.Type == "assistant" && strings.TrimSpace(b.Text) != "":
				events = append(events, Event{"text", strings.TrimSpace(b.Text)})
			case b.Type == "tool_use":
				events = append(events, Event{"tool", describe(b.Name, b.Input)})
			case b.Type == "tool_result" && b.IsError:
				events = append(events, Event{"error", plain(b.Content)})
			}
		}
	case "result":
		last = m.Result
		if m.IsError || m.Subtype != "success" {
			failed = m.Result
			if failed == "" {
				failed = strings.Join(m.Errors, "\n")
			}
			if failed == "" {
				failed = "Claude Code stopped early (" + m.Subtype + ")."
			}
		}
	}
	return
}

// plain reads a tool result, which is either text or a list of blocks.
func plain(raw json.RawMessage) string {
	var s string
	if json.Unmarshal(raw, &s) == nil {
		return s
	}
	var blocks []struct{ Text string }
	json.Unmarshal(raw, &blocks)
	var b bytes.Buffer
	for _, x := range blocks {
		b.WriteString(x.Text)
	}
	return b.String()
}

func describe(tool string, in map[string]any) string {
	get := func(k string) string { s, _ := in[k].(string); return s }
	switch tool {
	case "Bash":
		return "Ran " + get("command")
	case "Read":
		return "Read " + get("file_path")
	case "Edit", "MultiEdit":
		return "Edited " + get("file_path")
	case "Write":
		return "Wrote " + get("file_path")
	case "Glob", "Grep":
		return "Searched for " + get("pattern")
	}
	return "Used " + tool
}

// unwrap turns `/bin/bash -lc "npm test"` into what a person would type.
func unwrap(command string) string {
	_, rest, ok := strings.Cut(command, "sh -lc ")
	if !ok {
		return command
	}
	if s, err := strconv.Unquote(rest); err == nil {
		return s
	}
	return strings.Trim(rest, "'")
}

func readCodex(line []byte) (events []Event, last, failed string) {
	var m struct {
		Type    string
		Message string
		Error   struct{ Message string }
		Item    struct {
			Type     string
			Text     string
			Message  string
			Command  string
			ExitCode *int `json:"exit_code"`
			Changes  []struct{ Path, Kind string }
		}
	}
	if json.Unmarshal(line, &m) != nil {
		return
	}
	switch m.Type {
	case "item.completed":
		switch m.Item.Type {
		case "agent_message":
			return []Event{{"text", m.Item.Text}}, m.Item.Text, ""
		case "command_execution":
			events = append(events, Event{"tool", "Ran " + unwrap(m.Item.Command)})
			if m.Item.ExitCode != nil && *m.Item.ExitCode != 0 {
				events = append(events, Event{"error", fmt.Sprintf("It ended with code %d", *m.Item.ExitCode)})
			}
		case "file_change":
			for _, c := range m.Item.Changes {
				verb := map[string]string{"add": "Wrote ", "delete": "Deleted "}[c.Kind]
				if verb == "" {
					verb = "Edited "
				}
				events = append(events, Event{"tool", verb + c.Path})
			}
		case "error":
			events = append(events, Event{"note", m.Item.Message})
		}
	case "turn.failed":
		failed = m.Error.Message
		if failed == "" {
			failed = "Codex stopped early."
		}
	case "error":
		events = append(events, Event{"error", m.Message})
	}
	return
}

// tidy keeps this computer's folder names out of the chat.
func tidy(text, dir, home string) string {
	if real, err := filepath.EvalSymlinks(dir); err == nil && real != dir {
		text = strings.ReplaceAll(text, real+string(filepath.Separator), "")
		text = strings.ReplaceAll(text, real, ".")
	}
	text = strings.ReplaceAll(text, dir+string(filepath.Separator), "")
	text = strings.ReplaceAll(text, dir, ".")
	if len(home) > 1 {
		text = strings.ReplaceAll(text, home, "~")
	}
	return text
}
