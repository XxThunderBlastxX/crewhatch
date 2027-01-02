package runner

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/crewhatch/crewhatch/internal/protocol"
)

// Event is one line of progress.
type Event struct {
	Kind string // text, tool, note or error
	Text string
}

// job is what an agent is asked to do.
type job struct {
	dir, task, model, effort string
	repo                     *Repo
}

// Agent is a coding agent this runner knows how to start. The agent is always
// the one its owner installed and signed in to, started unchanged.
type Agent struct {
	ID, Name, Program string
	Args              func(job) []string
	// Env is added to the agent's environment.
	Env func(*Repo) []string
	// Read turns one line of the agent's output into progress. It also reports
	// the agent's closing words, and what went wrong if it failed. Agents
	// without it speak ACP.
	Read func(line []byte) (events []Event, last string, failed string)
	// Ask finds out which models the agent offers, without using any of them.
	// The problem is for the owner: why the agent can't work yet.
	Ask func(ctx context.Context, program string, a *Agent, dir string) (models []protocol.Model, problem string, err error)
}

func (a *Agent) env(repo *Repo) []string {
	if a.Env == nil {
		return nil
	}
	return a.Env(repo)
}

// reading lists the git commands that Claude Code and OpenCode may run.
var reading = []string{"git status", "git diff", "git log"}

var known = []Agent{
	{
		ID: "claude-code", Name: "Claude Code", Program: "claude",
		Args: func(j job) []string {
			allow := []string{"Read", "Edit", "Write", "Glob", "Grep"}
			for _, c := range append(reading, "ls") {
				allow = append(allow, "Bash("+c+":*)")
			}
			args := []string{
				"--print", "--output-format", "stream-json", "--verbose",
				"--permission-mode", "acceptEdits", "--allowedTools", strings.Join(append(allow, j.repo.Allow...), ","),
			}
			if j.model != "" {
				args = append(args, "--model="+j.model)
			}
			if j.effort != "" {
				args = append(args, "--effort="+j.effort)
			}
			return args
		},
		Read: readClaude, Ask: askClaude,
	},
	{
		ID: "codex", Name: "Codex", Program: "codex",
		Args: func(j job) []string {
			args := []string{"exec", "--json", "--sandbox", "workspace-write", "--cd", j.dir}
			if j.model != "" {
				args = append(args, "--model="+j.model)
			}
			if j.effort != "" {
				args = append(args, "--config=model_reasoning_effort="+strconv.Quote(j.effort))
			}
			return append(args, "-")
		},
		Read: readCodex, Ask: askCodex,
	},
	{
		ID: "opencode", Name: "OpenCode", Program: "opencode",
		Args: func(job) []string { return []string{"acp"} },
		Env:  func(r *Repo) []string { return []string{"OPENCODE_CONFIG_CONTENT=" + openCodeRules(r)} },
		Ask: func(ctx context.Context, program string, a *Agent, dir string) ([]protocol.Model, string, error) {
			models, err := acpModels(ctx, program, a, dir)
			if err == nil && len(models) == 0 {
				return nil, "It has no model yet. Run: opencode auth login", nil
			}
			return models, "", err
		},
	},
}

// openCodeRules keeps OpenCode inside the job's folder. Left alone it runs any
// command without asking. The last rule that fits wins, so the order counts.
// A denied step fails and the work goes on, while a refused question ends it.
func openCodeRules(repo *Repo) string {
	type rule struct{ what, effect string }
	object := func(rules []rule, more string) string {
		var b strings.Builder
		for i, r := range rules {
			if i > 0 {
				b.WriteByte(',')
			}
			k, _ := json.Marshal(r.what)
			v, _ := json.Marshal(r.effect)
			fmt.Fprintf(&b, "%s:%s", k, v)
		}
		return "{" + b.String() + more + "}"
	}
	// It has its own tool to list other folders, which stays inside.
	shell := []rule{{"*", "deny"}, {"pwd", "allow"}, {"ls", "allow"}, {"ls -l", "allow"}, {"ls -a", "allow"}, {"ls -la", "allow"}}
	for _, c := range reading {
		shell = append(shell, rule{c + " *", "allow"})
	}
	// Git can read and write files anywhere when it is given their place.
	for _, c := range []string{"--output*", "--no-index*", "/*", "~*"} {
		shell = append(shell, rule{"git * " + c, "deny"})
	}
	shell = append(shell, rule{"git *../*", "deny"}, rule{"git *$*", "deny"}, rule{"git *\"*", "deny"}, rule{"git *'*", "deny"})
	for _, a := range repo.Allow {
		c, ok := strings.CutPrefix(a, "Bash(")
		if c, ok = strings.CutSuffix(c, ")"); !ok {
			continue
		}
		if all, ok := strings.CutSuffix(c, ":*"); ok {
			c = all + " *"
		}
		shell = append(shell, rule{c, "allow"})
	}
	rules := object([]rule{{"*", "deny"}, {"edit", "allow"}, {"glob", "allow"}, {"grep", "allow"}, {"list", "allow"}, {"external_directory", "deny"}},
		`,"read":{"*":"allow","*.env":"deny","*.env.*":"deny","*.env.example":"allow"},"bash":`+object(shell, ""))
	// A project's own settings can give an agent its own rules, which would
	// come after the general ones. So they are set for the agent too.
	return `{"share":"disabled","autoupdate":false,"default_agent":"build","permission":` + rules + `,"agent":{"build":{"permission":` + rules + `}}}`
}

// Installed is an agent on this computer. One that can't work has a Problem.
type Installed struct {
	protocol.Agent
	path string
}

// Find looks for agents on this computer and asks each which models it offers.
// The folder dir is where they are started for that.
func Find(ctx context.Context, dir string) []Installed {
	found := make([]*Installed, len(known))
	var wg sync.WaitGroup
	for i := range known {
		wg.Go(func() { found[i] = known[i].find(ctx, dir) })
	}
	wg.Wait()
	var out []Installed
	for _, f := range found {
		if f != nil {
			out = append(out, *f)
		}
	}
	return out
}

func (a *Agent) find(ctx context.Context, dir string) *Installed {
	f := &Installed{Agent: protocol.Agent{ID: a.ID, Name: a.Name}}
	paths := places(a.Program)
	if len(paths) == 0 {
		return nil
	}
	for _, path := range paths {
		version, err := ask(ctx, path, dir, "", "--version")
		if err == nil {
			first, _, _ := strings.Cut(strings.TrimSpace(version), "\n")
			f.path, f.Version = path, first
			break
		}
	}
	if f.path == "" {
		f.Problem = "It is installed but doesn't start. Install it again."
		return f
	}
	ctx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	// Not knowing the models isn't a problem: the agent still has its default.
	f.Models, f.Problem, _ = a.Ask(ctx, f.path, a, dir)
	return f
}

// places lists where a program is. One that is broken can hide a good one, and
// the agents' own installers use folders that aren't always searched.
func places(program string) []string {
	dirs := filepath.SplitList(os.Getenv("PATH"))
	if home, err := os.UserHomeDir(); err == nil {
		dirs = append(dirs, filepath.Join(home, ".local", "bin"), filepath.Join(home, "."+program, "bin"))
	}
	var out []string
	for _, d := range dirs {
		if !filepath.IsAbs(d) {
			continue
		}
		if p, err := exec.LookPath(filepath.Join(d, program)); err == nil && !slices.Contains(out, p) {
			out = append(out, p)
		}
	}
	return out
}

// ask runs a short command of an agent and returns what it prints.
func ask(ctx context.Context, path, dir, input string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(ctx, path, args...)
	cmd.Dir, cmd.Env, cmd.Stdin = dir, agentEnv(), strings.NewReader(input)
	cmd.WaitDelay = time.Second
	ownGroup(cmd)
	out, err := cmd.Output()
	return string(out), err
}

func pick(list []Installed, id string) *Installed {
	for i := range list {
		if list[i].ID == id {
			return &list[i]
		}
	}
	return nil
}

func agent(id string) *Agent {
	for i := range known {
		if known[i].ID == id {
			return &known[i]
		}
	}
	return nil
}

func askClaude(ctx context.Context, program string, _ *Agent, dir string) (models []protocol.Model, problem string, err error) {
	// This command ends with an error when nobody is signed in, and older
	// versions don't have it.
	said, _ := ask(ctx, program, dir, "", "auth", "status")
	var who struct{ LoggedIn *bool }
	if json.Unmarshal([]byte(said), &who) == nil && who.LoggedIn != nil && !*who.LoggedIn {
		return nil, "It needs a sign-in. Run: claude auth login", nil
	}
	said, err = ask(ctx, program, dir, `{"type":"control_request","request_id":"1","request":{"subtype":"initialize"}}`+"\n",
		"--print", "--input-format", "stream-json", "--output-format", "stream-json", "--verbose")
	for line := range strings.Lines(said) {
		var m struct {
			Type     string
			Response struct {
				Response struct {
					Models []struct {
						Value, DisplayName    string
						SupportedEffortLevels []string
					}
				}
			}
		}
		if json.Unmarshal([]byte(line), &m) != nil || m.Type != "control_response" {
			continue
		}
		for _, x := range m.Response.Response.Models {
			if x.Value == "default" {
				x.Value, x.DisplayName = "", "Default"
			}
			models = append(models, protocol.Model{ID: x.Value, Name: x.DisplayName, Efforts: x.SupportedEffortLevels})
		}
		return models, "", nil
	}
	return nil, "", err
}

func askCodex(ctx context.Context, program string, _ *Agent, dir string) (models []protocol.Model, problem string, err error) {
	r, err := dial(program, []string{"app-server"}, dir, agentEnv(), nil)
	if err != nil {
		return nil, "", err
	}
	defer r.close()
	err = r.ask(ctx, "initialize", map[string]any{"clientInfo": map[string]any{"name": "crewhatch", "title": "Crewhatch", "version": "1"}}, nil)
	if err != nil {
		return nil, "", err
	}
	r.tell("initialized", nil)
	var who struct {
		Account      json.RawMessage
		NeedsAccount bool `json:"requiresOpenaiAuth"`
	}
	if r.ask(ctx, "account/read", map[string]any{}, &who) == nil && who.NeedsAccount && (len(who.Account) == 0 || string(who.Account) == "null") {
		return nil, "It needs a sign-in. Run: codex login", nil
	}
	var page struct {
		Data []struct {
			Model, DisplayName        string
			Hidden                    bool
			SupportedReasoningEfforts []struct{ ReasoningEffort string }
		}
	}
	if err := r.ask(ctx, "model/list", map[string]any{}, &page); err != nil {
		return nil, "", err
	}
	for _, x := range page.Data {
		if x.Hidden || x.Model == "" {
			continue
		}
		m := protocol.Model{ID: x.Model, Name: x.DisplayName}
		for _, e := range x.SupportedReasoningEfforts {
			m.Efforts = append(m.Efforts, e.ReasoningEffort)
		}
		models = append(models, m)
	}
	return models, "", nil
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
