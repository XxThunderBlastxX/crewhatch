package runner

import (
	"context"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"time"
)

// fakeOpenCode speaks just enough ACP. What it does depends on the task.
const fakeOpenCode = `#!/bin/sh
[ "$1" = "--version" ] && { echo "2.0.0"; exit 0; }
[ "$1" = "acp" ] || exit 9
say() { printf '%s\n' "$1"; }
update() { say "{\"jsonrpc\":\"2.0\",\"method\":\"session/update\",\"params\":{\"sessionId\":\"s\",\"update\":$1}}"; }
options() { echo "{\"sessionId\":\"s\",\"configOptions\":[{\"id\":\"mode\",\"category\":\"mode\",\"type\":\"select\",\"currentValue\":\"build\",\"options\":[]},{\"id\":\"m\",\"category\":\"model\",\"type\":\"select\",\"currentValue\":\"$1\",\"options\":[{\"value\":\"a/one\",\"name\":\"One\"},{\"group\":\"g\",\"name\":\"G\",\"options\":[{\"value\":\"a/two\",\"name\":\"Two\"}]}]}]}"; }
while read -r line; do
  id=$(printf '%s' "$line" | sed -n 's/.*"id":\([0-9]*\).*/\1/p')
  case "$line" in
  *'"initialize"'*) say "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":{\"protocolVersion\":1,\"agentCapabilities\":{\"sessionCapabilities\":{\"delete\":{}}}}}";;
  *'"session/new"'*) say "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":$(options a/one)}";;
  *'"session/delete"'*) echo deleted >> "$HOME/log"; say "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":{}}";;
  *'"session/set_config_option"'*) echo "$line" >> "$HOME/log"; if [ -f "$HOME/stubborn" ]; then say "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":$(options a/one)}"; else say "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":$(options a/two)}"; fi;;
  *'"session/cancel"'*) echo cancelled >> "$HOME/log"; say "{\"jsonrpc\":\"2.0\",\"id\":$turn,\"result\":{\"stopReason\":\"cancelled\"}}";;
  *'"session/prompt"'*slow*) turn=$id; update '{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Working"}}'; update '{"sessionUpdate":"tool_call","toolCallId":"1","title":"read","kind":"read"}';;
  *'"session/prompt"'*crash*) echo "it broke" >&2; exit 3;;
  *'"session/prompt"'*greedy*) turn=$id; say '{"jsonrpc":"2.0","id":"q-1","method":"session/request_permission","params":{"toolCall":{"kind":"execute","rawInput":{"command":"rm -rf /"}},"options":[{"optionId":"yes","kind":"allow_once"},{"optionId":"no","kind":"reject_once"}]}}';;
  *'"q-1"'*) echo "$line" >> "$HOME/log"; say "{\"jsonrpc\":\"2.0\",\"id\":$turn,\"result\":{\"stopReason\":\"cancelled\"}}";;
  *'"session/prompt"'*)
    update '{"sessionUpdate":"agent_thought_chunk","content":{"type":"text","text":"private"}}'
    update '{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"Look"}}'
    update '{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"ing."}}'
    update '{"sessionUpdate":"tool_call","toolCallId":"1","title":"shell","kind":"execute","status":"pending","rawInput":{}}'
    update '{"sessionUpdate":"tool_call_update","toolCallId":"1","status":"in_progress","rawInput":{"command":"npm test"}}'
    update '{"sessionUpdate":"tool_call_update","toolCallId":"1","status":"failed","content":[{"type":"content","content":{"type":"text","text":"Permission denied: shell"}}]}'
    update '{"sessionUpdate":"tool_call","toolCallId":"2","title":"edit","kind":"edit","status":"pending"}'
    update '{"sessionUpdate":"tool_call_update","toolCallId":"2","status":"completed","locations":[{"path":"a.js"}]}'
    update '{"sessionUpdate":"agent_message_chunk","content":{"type":"text","text":"All done."}}'
    say "{\"jsonrpc\":\"2.0\",\"id\":$id,\"result\":{\"stopReason\":\"end_turn\"}}";;
  esac
done
`

const fakeCodex = `#!/bin/sh
[ "$1" = "--version" ] && { echo "codex 1"; exit 0; }
while read -r line; do case "$line" in
*'"initialize"'*) echo '{"id":1,"result":{}}';;
*account/read*) echo '{"id":2,"result":{"account":ACCOUNT,"requiresOpenaiAuth":true}}';;
*model/list*) echo '{"id":3,"result":{"data":[{"model":"gpt-big","displayName":"GPT Big","supportedReasoningEfforts":[{"reasoningEffort":"low"},{"reasoningEffort":"high"}]},{"model":"gpt-old","hidden":true}]}}';;
esac; done
`

const quietClaude = `#!/bin/sh
case "$*" in
--version) echo "1 (Claude)";;
"auth status") echo '{"loggedIn": SIGNED}'; [ SIGNED = true ];;
*) read -r line; echo '{"type":"control_response","response":{"response":{"models":[{"value":"default","displayName":"Default (recommended)","supportedEffortLevels":["low"]},{"value":"sonnet","displayName":"Sonnet"}]}}}';;
esac
`

// laptop makes a computer with only these programs on it.
func laptop(t *testing.T, programs map[string]string) (home string) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("the stand-ins are shell scripts")
	}
	home = t.TempDir()
	for path, script := range programs {
		path = filepath.Join(home, path)
		os.MkdirAll(filepath.Dir(path), 0o755)
		if err := os.WriteFile(path, []byte(script), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("PATH", filepath.Join(home, "bin")+":/usr/bin:/bin")
	return home
}

func TestFindAsksAgentsForTheirModels(t *testing.T) {
	home := laptop(t, map[string]string{
		"bin/claude":       strings.ReplaceAll(quietClaude, "SIGNED", "true"),
		"bin/codex":        "#!/bin/sh\nexit 127\n", // a broken one hides a good one
		".local/bin/codex": strings.Replace(fakeCodex, "ACCOUNT", "{}", 1),
		"bin/opencode":     fakeOpenCode,
	})
	got, _ := json.Marshal(Find(t.Context(), t.TempDir()))
	want := `[{"id":"claude-code","name":"Claude Code","version":"1 (Claude)","models":[{"id":"","name":"Default","efforts":["low"]},{"id":"sonnet","name":"Sonnet"}]},` +
		`{"id":"codex","name":"Codex","version":"codex 1","models":[{"id":"gpt-big","name":"GPT Big","efforts":["low","high"]}]},` +
		`{"id":"opencode","name":"OpenCode","version":"2.0.0","models":[{"id":"a/one","name":"One"},{"id":"a/two","name":"Two"}]}]`
	if string(got) != want {
		t.Fatalf("got  %s\nwant %s", got, want)
	}
	if log, _ := os.ReadFile(filepath.Join(home, "log")); string(log) != "deleted\n" {
		t.Errorf("the empty session should be deleted, got %q", log)
	}
}

func TestFindSaysWhyAnAgentCannotWork(t *testing.T) {
	laptop(t, map[string]string{
		"bin/claude":   strings.ReplaceAll(quietClaude, "SIGNED", "false"),
		"bin/codex":    strings.Replace(fakeCodex, "ACCOUNT", "null", 1),
		"bin/opencode": "#!/bin/sh\nexit 1\n",
	})
	var got []string
	for _, a := range Find(t.Context(), t.TempDir()) {
		got = append(got, a.Problem)
		if a.Offers("", "") {
			t.Errorf("%s can't work and is still offered", a.Name)
		}
	}
	want := []string{"It needs a sign-in. Run: claude auth login", "It needs a sign-in. Run: codex login", "It is installed but doesn't start. Install it again."}
	if !slices.Equal(got, want) {
		t.Fatalf("got %q", got)
	}
}

func TestACP(t *testing.T) {
	home := laptop(t, map[string]string{"bin/opencode": fakeOpenCode})
	program, a := filepath.Join(home, "bin/opencode"), agent("opencode")
	run := func(ctx context.Context, task, model string) (said, last, problem string) {
		var notes []string
		last, problem = runACP(ctx, program, a, job{dir: home, repo: &Repo{}, task: task, model: model}, func(kind, text string) { notes = append(notes, kind+":"+text) })
		return strings.Join(notes, "|"), last, problem
	}
	log := func() string {
		b, _ := os.ReadFile(filepath.Join(home, "log"))
		os.Remove(filepath.Join(home, "log"))
		return string(b)
	}

	said, last, problem := run(t.Context(), "fix it", "a/two")
	if want := "text:Looking.|tool:Ran npm test|error:Permission denied: shell|tool:Edited a.js|text:All done."; said != want || last != "All done." || problem != "" {
		t.Errorf("got %q, %q, %q", said, last, problem)
	}
	if l := log(); !strings.Contains(l, `"configId":"m"`) || !strings.Contains(l, `"value":"a/two"`) {
		t.Errorf("the model wasn't set: %s", l)
	}

	said, _, problem = run(t.Context(), "greedy", "")
	if !strings.Contains(said, "Not allowed on this computer: Ran rm -rf /") || !strings.Contains(problem, "asked for something this computer doesn't allow") {
		t.Errorf("got %q, %q", said, problem)
	}
	if l := log(); !strings.Contains(l, `"optionId":"no"`) {
		t.Errorf("it should be refused: %s", l)
	}

	if _, _, problem = run(t.Context(), "crash", ""); !strings.Contains(problem, "it broke") {
		t.Errorf("the reason was lost: %q", problem)
	}

	ctx, cancel := context.WithTimeout(t.Context(), 500*time.Millisecond)
	defer cancel()
	began := time.Now()
	if said, _, problem = run(ctx, "slow", ""); problem != "Stopped." || said != "text:Working" {
		t.Errorf("got %q, %q", said, problem)
	}
	if l := log(); l != "cancelled\n" || time.Since(began) > 3*time.Second {
		t.Errorf("it should be asked to stop, and soon: %q after %s", l, time.Since(began))
	}

	os.WriteFile(filepath.Join(home, "stubborn"), nil, 0o600)
	if said, _, problem = run(t.Context(), "fix it", "a/two"); said != "" || !strings.Contains(problem, "it kept another model") {
		t.Errorf("it worked with a model nobody picked: %q, %q", said, problem)
	}
}

func TestOpenCodeRules(t *testing.T) {
	rules := openCodeRules(&Repo{Allow: []string{"Bash(npm test:*)", `Bash(echo "hi")`, "WebFetch"}})
	if !json.Valid([]byte(rules)) {
		t.Fatal(rules)
	}
	// The last rule that fits wins, so everything is denied first.
	want := `"bash":{"*":"deny","pwd":"allow","ls":"allow","ls -l":"allow","ls -a":"allow","ls -la":"allow","git status *":"allow","git diff *":"allow","git log *":"allow",` +
		`"git * --output*":"deny","git * --no-index*":"deny","git * /*":"deny","git * ~*":"deny","git *../*":"deny","git *$*":"deny","git *\"*":"deny","git *'*":"deny","npm test *":"allow","echo \"hi\"":"allow"}`
	if strings.Count(rules, want) != 2 || strings.Count(rules, `{"*":"deny","edit":"allow"`) != 2 || strings.Contains(rules, "WebFetch") {
		t.Fatal(rules)
	}
}

func TestArguments(t *testing.T) {
	j := job{dir: "/w", repo: &Repo{}, model: "m-1", effort: "high"}
	for id, want := range map[string][]string{
		"claude-code": {"--model=m-1", "--effort=high"},
		"codex":       {"--model=m-1", `--config=model_reasoning_effort="high"`, "-"},
	} {
		if args := agent(id).Args(j); !slices.Equal(args[len(args)-len(want):], want) {
			t.Errorf("%s: %q", id, args)
		}
		if args := strings.Join(agent(id).Args(job{dir: "/w", repo: &Repo{}}), " "); strings.Contains(args, "model") || strings.Contains(args, "effort") {
			t.Errorf("%s: the default should be left alone: %s", id, args)
		}
	}
}
