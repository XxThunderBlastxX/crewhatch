package api

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/cookiejar"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/config"
	"github.com/crewhatch/crewhatch/internal/model"
	"github.com/crewhatch/crewhatch/internal/runner"
	rolefiles "github.com/crewhatch/crewhatch/roles"
)

// Tests need a PostgreSQL they may create databases on:
// CREWHATCH_TEST_DATABASE=postgres://user:pass@localhost/postgres
func database(t *testing.T) string {
	t.Helper()
	admin := os.Getenv("CREWHATCH_TEST_DATABASE")
	if admin == "" {
		t.Skip("CREWHATCH_TEST_DATABASE is not set")
	}
	ctx := context.Background()
	c, err := pgx.Connect(ctx, admin)
	if err != nil {
		t.Fatal(err)
	}
	name := "crewhatch_test_" + strings.ReplaceAll(uuid.NewString(), "-", "")
	if _, err := c.Exec(ctx, "CREATE DATABASE "+name); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		c.Exec(ctx, "DROP DATABASE "+name+" WITH (FORCE)")
		c.Close(ctx)
	})
	cfg := c.Config()
	return fmt.Sprintf("postgres://%s:%s@%s:%d/%s", cfg.User, cfg.Password, cfg.Host, cfg.Port, name)
}

// scripted is a model that does what the test says.
type scripted func(ctx context.Context, r model.Request) (string, error)

func (scripted) Name() string { return "scripted" }
func (scripted) Real() bool   { return true }
func (s scripted) Reply(ctx context.Context, r model.Request) (string, error) {
	return s(ctx, r)
}

type world struct {
	t   *testing.T
	srv *httptest.Server
	s   *Server
}

func start(t *testing.T, m model.Model, change ...func(*config.Config)) *world {
	t.Helper()
	cfg := &config.Config{DatabaseURL: database(t), Signup: "open"}
	srv := httptest.NewUnstartedServer(nil)
	cfg.PublicURL = "http://" + srv.Listener.Addr().String()
	for _, f := range change {
		f(cfg)
	}
	s, stop, err := New(context.Background(), cfg, rolefiles.FS, nil, m)
	if err != nil {
		t.Fatal(err)
	}
	srv.Config.Handler = s.Handler()
	s.perAddress.Allow("") // the limiters exist only after Handler
	srv.Start()
	t.Cleanup(func() { srv.Close(); stop() })
	return &world{t, srv, s}
}

type person struct {
	*world
	http *http.Client
	id   string
}

type obj = map[string]any

func (w *world) anon() *person {
	jar, _ := cookiejar.New(nil)
	return &person{world: w, http: &http.Client{Jar: jar}}
}

func (w *world) signup(name string) *person {
	w.t.Helper()
	p := w.anon()
	p.id = p.do(201, "POST", "/api/auth/signup", obj{"name": name, "email": strings.ToLower(name) + "@example.com", "password": "long enough pw"})["id"].(string)
	return p
}

func (p *person) do(want int, method, path string, body any) obj {
	p.t.Helper()
	var r io.Reader
	if body != nil {
		b, _ := json.Marshal(body)
		r = bytes.NewReader(b)
	}
	req, _ := http.NewRequest(method, p.srv.URL+path, r)
	req.Header.Set("Content-Type", "application/json")
	res, err := p.http.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	data, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		p.t.Fatalf("%s %s: got %d, want %d: %s", method, path, res.StatusCode, want, data)
	}
	out := obj{}
	json.Unmarshal(data, &out)
	return out
}

func (p *person) team(roles ...string) (workspace, general string) {
	p.t.Helper()
	r := p.do(201, "POST", "/api/workspaces", obj{"name": "Acme", "roles": roles})
	return r["id"].(string), r["channel_id"].(string)
}

func (p *person) invite(w, role string) string {
	p.t.Helper()
	url := p.do(201, "POST", "/api/workspaces/"+w+"/invites", obj{"role": role})["url"].(string)
	return url[strings.LastIndex(url, "/")+1:]
}

func (p *person) say(channel, body string) obj {
	p.t.Helper()
	return p.do(201, "POST", "/api/channels/"+channel+"/messages", obj{"body": body, "client_id": uuid.NewString()})
}

func (p *person) messages(channel, query string) []obj {
	p.t.Helper()
	var out []obj
	for _, m := range p.do(200, "GET", "/api/channels/"+channel+"/messages"+query, nil)["messages"].([]any) {
		out = append(out, m.(obj))
	}
	return out
}

func eventually(t *testing.T, what string, ok func() bool) {
	t.Helper()
	for end := time.Now().Add(15 * time.Second); time.Now().Before(end); time.Sleep(30 * time.Millisecond) {
		if ok() {
			return
		}
	}
	t.Fatalf("never happened: %s", what)
}

// watch collects live events as a browser tab would.
type tab struct {
	mu     sync.Mutex
	events []obj
}

func (p *person) watch(w string) *tab {
	p.t.Helper()
	ws, _, err := websocket.Dial(context.Background(), p.srv.URL+"/api/workspaces/"+w+"/ws", &websocket.DialOptions{HTTPClient: p.http})
	if err != nil {
		p.t.Fatal(err)
	}
	ws.SetReadLimit(1 << 22)
	p.t.Cleanup(func() { ws.CloseNow() })
	tb := &tab{}
	go func() {
		for {
			_, data, err := ws.Read(context.Background())
			if err != nil {
				tb.add(obj{"type": "closed"})
				return
			}
			var e obj
			json.Unmarshal(data, &e)
			tb.add(e)
		}
	}()
	return tb
}

func (t *tab) add(e obj) { t.mu.Lock(); t.events = append(t.events, e); t.mu.Unlock() }

func (t *tab) count(kind string, ok func(obj) bool) int {
	t.mu.Lock()
	defer t.mu.Unlock()
	n := 0
	for _, e := range t.events {
		d, _ := e["data"].(obj)
		if e["type"] == kind && (ok == nil || ok(d)) {
			n++
		}
	}
	return n
}

func echo(_ context.Context, r model.Request) (string, error) {
	r.OnText("thinking")
	return "heard: " + r.Turns[len(r.Turns)-1].Text, nil
}

func TestTaggedBotAnswersEveryoneLive(t *testing.T) {
	t.Parallel()
	w := start(t, scripted(echo))
	asha, ben := w.signup("Asha"), w.signup("Ben")
	ws, general := asha.team("engineer", "marketer")
	ben.do(200, "POST", "/api/invites/"+asha.invite(ws, "member")+"/accept", obj{})
	tabs := []*tab{asha.watch(ws), ben.watch(ws)}

	asha.say(general, "hello team, mail me at x@marketer.example")
	asha.say(general, "@Marketer who are our competitors?")
	for _, tb := range tabs {
		eventually(t, "both people see the answer", func() bool {
			return tb.count("message", func(d obj) bool {
				return d["status"] == "done" && strings.HasSuffix(d["body"].(string), "Asha: @Marketer who are our competitors?") && strings.HasPrefix(d["body"].(string), "heard:")
			}) == 1
		})
		if tb.count("partial", nil) == 0 {
			t.Error("the answer didn't stream")
		}
	}
	// 2 greetings, 2 messages, 1 answer. The address didn't tag anyone.
	if got := ben.messages(general, ""); len(got) != 5 {
		t.Fatalf("got %d messages, want 5", len(got))
	}
}

func TestSinceReturnsOnlyWhatChanged(t *testing.T) {
	t.Parallel()
	w := start(t, scripted(echo))
	a := w.signup("Asha")
	_, general := a.team("hr")
	a.say(general, "@HR hi")
	var all []obj
	eventually(t, "answer", func() bool {
		all = a.messages(general, "")
		task, _ := all[1]["task"].(obj)
		return len(all) == 3 && task["status"] == "done"
	})
	// Since the greeting: the question, whose task ended, and the finished answer.
	got := a.messages(general, fmt.Sprintf("?since=%v", all[0]["rev"]))
	if len(got) != 2 || got[0]["id"] != all[2]["id"] || got[0]["status"] != "done" || got[1]["id"] != all[1]["id"] {
		t.Fatalf("got %v, want each change once, as it is now", got)
	}
	seen := map[any]bool{}
	for _, m := range all {
		if seen[m["rev"]] {
			t.Fatal("two changes share a number")
		}
		seen[m["rev"]] = true
	}
}

func TestSameMessageSentTwiceIsKeptOnce(t *testing.T) {
	t.Parallel()
	w := start(t, scripted(echo))
	a := w.signup("Asha")
	_, general := a.team("hr")
	body := obj{"body": "once", "client_id": uuid.NewString()}
	first := a.do(201, "POST", "/api/channels/"+general+"/messages", body)
	second := a.do(200, "POST", "/api/channels/"+general+"/messages", body)
	if first["id"] != second["id"] {
		t.Fatal("a repeated send made a second message")
	}
}

func TestManyPeopleWritingAtOnceKeepOrder(t *testing.T) {
	t.Parallel()
	w := start(t, scripted(echo))
	a := w.signup("Asha")
	ws, general := a.team("hr")
	tb := a.watch(ws)
	var wg sync.WaitGroup
	for i := range 40 {
		wg.Add(1)
		go func() { defer wg.Done(); a.say(general, fmt.Sprint("n", i)) }()
	}
	wg.Wait()
	eventually(t, "all arrive", func() bool { return tb.count("message", nil) == 40 })
	last := 0.0
	for _, e := range tb.events {
		if e["type"] != "message" {
			continue
		}
		rev := e["data"].(obj)["rev"].(float64)
		if rev != last+1 && last != 0 {
			t.Fatalf("event %v came after %v", rev, last)
		}
		last = rev
	}
}

func TestPrivateChatStaysPrivate(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	var prompts []string
	w := start(t, scripted(func(ctx context.Context, r model.Request) (string, error) {
		mu.Lock()
		prompts = append(prompts, fmt.Sprint(r.System, r.Turns))
		mu.Unlock()
		return echo(ctx, r)
	}))
	owner, ben := w.signup("Asha"), w.signup("Ben")
	ws, general := owner.team("hr")
	ben.do(200, "POST", "/api/invites/"+owner.invite(ws, "member")+"/accept", obj{})
	tb := owner.watch(ws)

	hr := ben.do(200, "GET", "/api/workspaces/"+ws, nil)["bots"].([]any)[0].(obj)["id"]
	dm := ben.do(200, "POST", "/api/workspaces/"+ws+"/dms", obj{"bot_id": hr})["id"].(string)
	if again := ben.do(200, "POST", "/api/workspaces/"+ws+"/dms", obj{"bot_id": hr})["id"]; again != dm {
		t.Fatal("opening the same chat twice made two")
	}
	ben.say(dm, "my secret is mango")
	eventually(t, "HR answers without a tag", func() bool { return len(ben.messages(dm, "")) == 2 && ben.messages(dm, "")[1]["status"] == "done" })

	// Even the workspace owner can't read, write or list it.
	owner.do(404, "GET", "/api/channels/"+dm+"/messages", nil)
	owner.do(404, "POST", "/api/channels/"+dm+"/messages", obj{"body": "x", "client_id": uuid.NewString()})
	for _, c := range owner.do(200, "GET", "/api/workspaces/"+ws, nil)["channels"].([]any) {
		if c.(obj)["id"] == dm {
			t.Fatal("the owner can see someone else's private chat in the list")
		}
	}
	if tb.count("message", nil)+tb.count("partial", nil) != 0 {
		t.Fatal("a private message reached someone else live")
	}
	// Nor does the bot carry it into the shared channel.
	owner.say(general, "@HR what did Ben tell you?")
	eventually(t, "HR answers in general", func() bool { m := owner.messages(general, ""); return len(m) == 3 && m[2]["status"] == "done" })
	mu.Lock()
	defer mu.Unlock()
	if strings.Contains(prompts[len(prompts)-1], "mango") {
		t.Fatal("the private chat was in the shared channel's prompt")
	}
}

func TestOutsidersAndMembersAreLimited(t *testing.T) {
	t.Parallel()
	w := start(t, scripted(echo))
	owner, ben, out := w.signup("Asha"), w.signup("Ben"), w.signup("Out")
	ws, general := owner.team("hr")
	ben.do(200, "POST", "/api/invites/"+owner.invite(ws, "member")+"/accept", obj{})

	out.do(404, "GET", "/api/workspaces/"+ws, nil)
	out.do(404, "GET", "/api/channels/"+general+"/messages", nil)
	out.do(404, "POST", "/api/workspaces/"+ws+"/invites", obj{"role": "member"})
	w.anon().do(401, "GET", "/api/workspaces/"+ws, nil)
	ben.do(403, "POST", "/api/workspaces/"+ws+"/invites", obj{"role": "admin"})
	ben.do(403, "POST", "/api/workspaces/"+ws+"/bots", obj{"role_id": "cto"})
	ben.do(403, "DELETE", "/api/workspaces/"+ws+"/members/"+owner.id, nil)
	owner.do(403, "DELETE", "/api/workspaces/"+ws+"/members/"+owner.id, nil)

	tb := ben.watch(ws)
	owner.do(204, "DELETE", "/api/workspaces/"+ws+"/members/"+ben.id, nil)
	eventually(t, "the removed person's tab closes", func() bool { return tb.count("closed", nil) == 1 })
	ben.do(404, "GET", "/api/channels/"+general+"/messages", nil)
}

func TestAccounts(t *testing.T) {
	t.Parallel()
	w := start(t, scripted(echo), func(c *config.Config) { c.Signup = "invite" })
	a := w.signup("Asha") // the first person can always join
	stranger := w.anon()
	stranger.do(403, "POST", "/api/auth/signup", obj{"name": "S", "email": "s@example.com", "password": "long enough pw"})
	ws, _ := a.team("hr")
	token := a.invite(ws, "member")
	stranger.do(200, "GET", "/api/invites/"+token, nil)
	stranger.do(400, "POST", "/api/auth/signup", obj{"name": "S", "email": "s@example.com", "password": "short", "invite": token})
	stranger.do(201, "POST", "/api/auth/signup", obj{"name": "S", "email": "s@example.com", "password": "long enough pw", "invite": token})
	w.anon().do(409, "POST", "/api/auth/signup", obj{"name": "S", "email": "S@Example.com", "password": "long enough pw", "invite": token})

	b := w.anon()
	b.do(401, "POST", "/api/auth/login", obj{"email": "asha@example.com", "password": "wrong password"})
	b.do(401, "POST", "/api/auth/login", obj{"email": "nobody@example.com", "password": "wrong password"})
	b.do(200, "POST", "/api/auth/login", obj{"email": "ASHA@example.com", "password": "long enough pw"})
	b.do(200, "GET", "/api/me", nil)
	b.do(204, "POST", "/api/auth/logout", nil)
	b.do(401, "GET", "/api/me", nil)
	for range 8 {
		w.anon().do(401, "POST", "/api/auth/login", obj{"email": "asha@example.com", "password": "guess guess"})
	}
	w.anon().do(429, "POST", "/api/auth/login", obj{"email": "asha@example.com", "password": "long enough pw"})

	req, _ := http.NewRequest("POST", w.srv.URL+"/api/auth/logout", nil)
	req.Header.Set("Origin", "https://evil.example")
	req.Header.Set("Sec-Fetch-Site", "cross-site")
	res, err := a.http.Do(req)
	if err != nil || res.StatusCode != 403 {
		t.Fatalf("another website could send a change: %v %v", res, err)
	}
}

func TestToolChoicesAndState(t *testing.T) {
	t.Parallel()
	w := start(t, scripted(echo))
	a := w.signup("Asha")
	ws, _ := a.team("hr", "engineer")
	bots := func() map[string]obj {
		out := map[string]obj{}
		for _, b := range a.do(200, "GET", "/api/workspaces/"+ws, nil)["bots"].([]any) {
			out[b.(obj)["role_id"].(string)] = b.(obj)
		}
		return out
	}
	hr := bots()["hr"]
	base := "/api/workspaces/" + ws + "/bots/" + hr["id"].(string) + "/tools/"
	a.do(204, "PUT", base+"hr_records", obj{"option_id": "excel"})
	a.do(400, "PUT", base+"hr_records", obj{"option_id": "nonsense"})
	a.do(400, "PUT", base+"crm", obj{"option_id": "hubspot"}) // not HR's business
	tool := bots()["hr"]["tools"].([]any)[0].(obj)
	if tool["option"] != "excel" || tool["status"] != "connected" || bots()["hr"]["state"] != "ready" {
		t.Fatalf("a built-in file needs nothing more: %v", bots()["hr"])
	}
	a.do(204, "PUT", base+"hr_records", obj{"option_id": "bamboohr"})
	if b := bots()["hr"]; b["state"] != "needs_setup" || b["tools"].([]any)[0].(obj)["status"] != "chosen" {
		t.Fatalf("a tool that isn't connected yet must not count as ready: %v", b)
	}
	a.do(400, "PUT", base+"contracts", obj{"option_id": "team-files"}) // comes later
	a.do(409, "POST", "/api/workspaces/"+ws+"/bots", obj{"role_id": "hr"})
	a.do(201, "POST", "/api/workspaces/"+ws+"/bots", obj{"role_id": "sales"})
}

func TestModelTroubleIsSaidInWords(t *testing.T) {
	t.Parallel()
	w := start(t, scripted(func(context.Context, model.Request) (string, error) {
		return "", &model.Problem{Message: "The key was refused."}
	}))
	a := w.signup("Asha")
	_, general := a.team("hr")
	a.say(general, "@hr hi")
	eventually(t, "error shown", func() bool {
		m := a.messages(general, "")
		return m[len(m)-1]["status"] == "error" && m[len(m)-1]["body"] == "The key was refused."
	})
}

// --- coding jobs ---

func sh(t *testing.T, dir, script string) string {
	t.Helper()
	cmd := exec.Command("sh", "-ec", script)
	cmd.Dir = dir
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", script, err, out)
	}
	return strings.TrimSpace(string(out))
}

const fakeClaude = `#!/bin/sh
[ "$1" = "--version" ] && { echo "9.9.9 (Fake Claude)"; exit 0; }
[ "$1" = "auth" ] && { echo '{"loggedIn":true}'; exit 0; }
task=$(cat)
case "$task" in *control_request*)
echo '{"type":"control_response","response":{"response":{"models":[{"value":"sonnet","displayName":"Sonnet","supportedEffortLevels":["low","high"]},{"value":"haiku","displayName":"Haiku"}]}}}'; exit 0;;
esac
line() { printf '%s\n' "$1"; }
line '{"type":"system","subtype":"init"}'
line '{"type":"assistant","message":{"content":[{"type":"text","text":"Looking at the code."}]}}'
case "$task" in
*slow*) echo half > half.txt; sleep 60 & wait;;
*crash*) echo "it broke" >&2; exit 3;;
*nothing*) ;;
*) echo "$*" > "made by $$.txt"; line "{\"type\":\"assistant\",\"message\":{\"content\":[{\"type\":\"tool_use\",\"name\":\"Write\",\"input\":{\"file_path\":\"$PWD/new.txt\"}}]}}";;
esac
line '{"type":"result","subtype":"success","is_error":false,"result":"All done."}'
`

// computer pairs a runner for p and starts it. Tests that use it can't run in
// parallel with each other, because agents are found through PATH.
func (p *person) computer(ws string) (runnerID, repo string, stop func()) {
	p.t.Helper()
	home := p.t.TempDir()
	bin := filepath.Join(home, "bin")
	os.MkdirAll(bin, 0o755)
	os.WriteFile(filepath.Join(bin, "claude"), []byte(fakeClaude), 0o755)
	p.t.Setenv("HOME", home) // not the real agents of whoever runs the tests
	p.t.Setenv("PATH", bin+":/usr/bin:/bin")
	p.t.Setenv("CREWHATCH_RUNNER_HOME", filepath.Join(home, "runner"))
	p.t.Setenv("CREWHATCH_TOKEN_FILE", "1")
	repo = filepath.Join(home, "shop")
	sh(p.t, home, "git init -q -b main shop; cd shop; git config user.email t@example.com; git config user.name T; echo hi > a.txt; git add .; git commit -qm first; echo unsaved > mine.txt")

	ctx, cancel := context.WithCancel(context.Background())
	cfg, err := runner.Open()
	if err != nil {
		p.t.Fatal(err)
	}
	code := p.do(201, "POST", "/api/workspaces/"+ws+"/runners/pair", obj{})["code"].(string)
	if _, err := cfg.Pair(ctx, p.srv.URL, strings.ToLower(code), "Laptop"); err != nil {
		p.t.Fatal(err)
	}
	if _, err := cfg.Pair(ctx, p.srv.URL, code, "Again"); err == nil {
		p.t.Fatal("a pairing code worked twice")
	}
	r, err := runner.AddRepo(ctx, repo)
	if err != nil {
		p.t.Fatal(err)
	}
	cfg.Repos = append(cfg.Repos, *r)
	run := runner.NewRunner(cfg, p.t.Logf)
	done := make(chan error, 1)
	go func() { done <- run.Run(ctx) }()
	stop = sync.OnceFunc(func() { cancel(); run.StopAll(); <-done })
	p.t.Cleanup(stop)
	eventually(p.t, "computer online", func() bool {
		rs := p.do(200, "GET", "/api/workspaces/"+ws, nil)["runners"].([]any)
		return len(rs) == 1 && rs[0].(obj)["online"] == true
	})
	return cfg.RunnerID, repo, stop
}

func (p *person) job(channel, message string) obj {
	for _, m := range p.messages(channel, "") {
		if m["id"] == message {
			j, _ := m["job"].(obj)
			return j
		}
	}
	return nil
}

func TestTwoPeopleWatchAnEngineerJob(t *testing.T) {
	w := start(t, scripted(echo))
	asha, ben := w.signup("Asha"), w.signup("Ben")
	ws, general := asha.team("engineer")
	ben.do(200, "POST", "/api/invites/"+asha.invite(ws, "admin")+"/accept", obj{})
	rid, repo, _ := asha.computer(ws)
	tabs := []*tab{asha.watch(ws), ben.watch(ws)}

	ask := obj{"runner_id": rid, "repo": "shop", "agent": "claude-code", "task": "Fix the login page"}
	// Ben is an admin and still can't use Asha's computer.
	ben.do(400, "POST", "/api/channels/"+general+"/jobs", ask)
	asha.do(400, "POST", "/api/channels/"+general+"/jobs", obj{"runner_id": rid, "repo": "other", "agent": "claude-code", "task": "x"})

	m := asha.do(201, "POST", "/api/channels/"+general+"/jobs", ask)
	id, jid := m["id"].(string), m["job"].(obj)["id"].(string)
	for _, tb := range tabs {
		eventually(t, "both see it finish", func() bool {
			return tb.count("message", func(d obj) bool { j, _ := d["job"].(obj); return j != nil && j["status"] == "done" }) == 1
		})
		if tb.count("job.event", func(d obj) bool { return d["text"] == "Looking at the code." }) != 1 {
			t.Error("a person didn't see the progress live")
		}
		if tb.count("job.event", func(d obj) bool { return d["text"] == "Wrote new.txt" }) != 1 {
			t.Error("the file's folder should be left out of the chat")
		}
	}
	j := ben.job(general, id)
	branch := j["branch"].(string)
	if !strings.HasPrefix(branch, "crewhatch/fix-the-login-page-") || j["summary"] != "All done." || !strings.Contains(j["diffstat"].(string), "1 file changed") {
		t.Fatalf("unexpected job: %v", j)
	}
	if n := len(ben.do(200, "GET", "/api/jobs/"+jid+"/events", nil)["events"].([]any)); n != 3 {
		t.Errorf("got %d saved events, want 3", n)
	}
	// The work is on its branch, and what Asha had open wasn't touched.
	if got := sh(t, repo, "git log --format=%s "+branch+" | head -1; git status --porcelain; git rev-parse --abbrev-ref HEAD; git worktree list | wc -l | tr -d ' '"); got != "Fix the login page\n?? mine.txt\nmain\n1" {
		t.Fatalf("unexpected repository:\n%s", got)
	}
}

func TestJobStopFailureAndNoChanges(t *testing.T) {
	w := start(t, scripted(echo))
	a, ben := w.signup("Asha"), w.signup("Ben")
	ws, general := a.team("engineer")
	ben.do(200, "POST", "/api/invites/"+a.invite(ws, "member")+"/accept", obj{})
	rid, repo, _ := a.computer(ws)
	begin := func(task string) (string, string) {
		m := a.do(201, "POST", "/api/channels/"+general+"/jobs", obj{"runner_id": rid, "repo": "shop", "agent": "claude-code", "task": task})
		return m["id"].(string), m["job"].(obj)["id"].(string)
	}
	slow, slowJob := begin("slow work")
	eventually(t, "progress", func() bool {
		return len(a.do(200, "GET", "/api/jobs/"+slowJob+"/events", nil)["events"].([]any)) >= 2
	})
	time.Sleep(200 * time.Millisecond)
	ben.do(403, "POST", "/api/jobs/"+slowJob+"/stop", nil)
	a.do(204, "POST", "/api/jobs/"+slowJob+"/stop", nil)
	eventually(t, "stopped", func() bool { return a.job(general, slow)["status"] == "stopped" })
	if b := a.job(general, slow)["branch"].(string); sh(t, repo, "git show "+b+":half.txt") != "half" {
		t.Error("half-done work was lost")
	}

	crash, _ := begin("crash please")
	eventually(t, "failed", func() bool { return a.job(general, crash)["status"] == "failed" })
	if s := a.job(general, crash)["summary"].(string); !strings.Contains(s, "it broke") {
		t.Errorf("the reason was lost: %q", s)
	}
	// Two jobs run at a time. One that waits its turn and is stopped never runs.
	one, oneJob := begin("slow one")
	two, twoJob := begin("slow two")
	eventually(t, "both run", func() bool {
		return a.job(general, one)["status"] == "running" && a.job(general, two)["status"] == "running"
	})
	wait, waitJob := begin("waiting work")
	time.Sleep(200 * time.Millisecond)
	a.do(204, "POST", "/api/jobs/"+waitJob+"/stop", nil)
	a.do(204, "POST", "/api/jobs/"+oneJob+"/stop", nil)
	a.do(204, "POST", "/api/jobs/"+twoJob+"/stop", nil)
	eventually(t, "both stop", func() bool {
		return a.job(general, one)["status"] == "stopped" && a.job(general, two)["status"] == "stopped"
	})
	time.Sleep(300 * time.Millisecond)
	if j := a.job(general, wait); j["status"] != "stopped" || j["started_at"] != nil || j["summary"] != "Stopped before it started." {
		t.Errorf("got %v", j)
	}
	if out := sh(t, repo, "git branch --list 'crewhatch/waiting*'"); out != "" {
		t.Errorf("a job that was stopped while it waited still ran: %s", out)
	}

	none, _ := begin("nothing to do")
	eventually(t, "done", func() bool { return a.job(general, none)["status"] == "done" })
	if out := sh(t, repo, "git branch --list 'crewhatch/nothing*'"); out != "" {
		t.Errorf("an empty branch was left: %s", out)
	}
	if b := a.job(general, none)["branch"]; b != "" {
		t.Errorf("the job still names a branch that is gone: %v", b)
	}
}

func TestPickingAModel(t *testing.T) {
	w := start(t, scripted(func(ctx context.Context, r model.Request) (string, error) {
		in, _ := json.Marshal(obj{"computer": "Laptop", "repo": "shop", "agent": "claude-code", "task": "Add search"})
		r.CallTool(ctx, "propose_coding_job", in)
		return "Have a look.", nil
	}))
	a := w.signup("Asha")
	ws, general := a.team("engineer")
	rid, repo, _ := a.computer(ws)
	models := a.do(200, "GET", "/api/workspaces/"+ws, nil)["runners"].([]any)[0].(obj)["agents"].([]any)[0].(obj)["models"].([]any)
	if len(models) != 2 || models[0].(obj)["name"] != "Sonnet" {
		t.Fatalf("got %v", models)
	}
	at := "/api/channels/" + general + "/jobs"
	ask := func(model, effort string) obj {
		return obj{"runner_id": rid, "repo": "shop", "agent": "claude-code", "task": "Tidy up", "model": model, "effort": effort}
	}
	for _, bad := range []obj{ask("opus", ""), ask("--dangerously-skip-permissions", ""), ask("haiku", "high"), ask("", "high"), ask("sonnet", "huge")} {
		a.do(400, "POST", at, bad)
	}
	used := func(j obj) string { return sh(t, repo, "git show "+j["branch"].(string)+" | grep '^+--print'") }

	id := a.do(201, "POST", at, ask("sonnet", "high"))["id"].(string)
	eventually(t, "done", func() bool { return a.job(general, id)["status"] == "done" })
	j := a.job(general, id)
	if got := used(j); j["model"] != "sonnet" || j["effort"] != "high" || !strings.HasSuffix(got, "--model=sonnet --effort=high") {
		t.Errorf("got %v with %s", j, got)
	}

	// The person can change what a teammate proposed, and only to what is there.
	a.say(general, "@Engineer add search please")
	var job obj
	eventually(t, "proposal", func() bool {
		for _, m := range a.messages(general, "") {
			if j, ok := m["job"].(obj); ok && j["status"] == "proposed" {
				job = j
			}
		}
		return job != nil
	})
	path := "/api/jobs/" + job["id"].(string) + "/start"
	a.do(400, "POST", path, obj{"agent": "codex"})
	a.do(400, "POST", path, obj{"agent": "claude-code", "model": "opus"})
	a.do(204, "POST", path, obj{"agent": "claude-code", "model": "haiku"})
	eventually(t, "done", func() bool { return a.job(general, job["message_id"].(string))["status"] == "done" })
	j = a.job(general, job["message_id"].(string))
	if got := used(j); j["model"] != "haiku" || !strings.HasSuffix(got, "--model=haiku") {
		t.Errorf("got %v with %s", j, got)
	}
}

// A model that read about a finished job once wrote the next one itself.
func TestBotCannotMakeUpAJob(t *testing.T) {
	var mu sync.Mutex
	var last model.Request
	answer, second := "", ""
	set := func(s string) { mu.Lock(); answer = s; mu.Unlock() }
	setSecond := func(s string) { mu.Lock(); second = s; mu.Unlock() }
	w := start(t, scripted(func(ctx context.Context, r model.Request) (string, error) {
		mu.Lock()
		defer mu.Unlock()
		if strings.Contains(r.Turns[len(r.Turns)-1].Text, "You didn't use propose_coding_job") {
			if len(r.Tools) != 1 {
				t.Errorf("more than the job tool on the second chance: %d", len(r.Tools))
			}
			if second == "propose" {
				in, _ := json.Marshal(obj{"computer": "Laptop", "repo": "shop", "agent": "claude-code", "task": "Add a footer"})
				r.CallTool(ctx, "propose_coding_job", in)
				return "Proposed.", nil
			}
			return second, nil
		}
		last = r
		if answer == "propose" {
			in, _ := json.Marshal(obj{"computer": "Laptop", "repo": "shop", "agent": "claude-code", "task": "Add search"})
			r.CallTool(ctx, "propose_coding_job", in)
			return "Press **Start** to run it.\n\n[coding job in shop, done] Add search\nResult: Done.", nil
		}
		return answer, nil
	}))
	a := w.signup("Asha")
	ws, general := a.team("engineer")
	rid, _, _ := a.computer(ws)
	ask := func(text string) string {
		t.Helper()
		before := len(a.messages(general, ""))
		a.say(general, "@Engineer "+text)
		said := ""
		eventually(t, "an answer", func() bool {
			list := a.messages(general, "")
			for _, m := range list {
				if m["bot_id"] != nil && m["job"] == nil && m["status"] == "working" {
					return false
				}
			}
			newest := 0.0
			for _, m := range list {
				if seq := m["seq"].(float64); m["bot_id"] != nil && m["job"] == nil && seq > newest {
					newest, said = seq, m["body"].(string)
				}
			}
			return len(list) >= before+2
		})
		return said
	}
	id := a.do(201, "POST", "/api/channels/"+general+"/jobs", obj{"runner_id": rid, "repo": "shop", "agent": "claude-code", "task": "Fix the login page"})["id"].(string)
	eventually(t, "done", func() bool { return a.job(general, id)["status"] == "done" })
	branch := a.job(general, id)["branch"].(string)

	set("Plan: I change the README.\n\n[coding job in shop, done] Rewrite the README\nResult: Done on branch `chore/readme`.")
	if got := ask("rewrite the readme"); got != "Plan: I change the README.\n\nNo coding job was created in this reply, so nothing will run. Ask me again and I'll propose one." {
		t.Errorf("a made-up job got through: %q", got)
	}
	for _, turn := range last.Turns {
		if turn.Bot && strings.Contains(turn.Text, "Fix the login page") {
			t.Errorf("a job is shown as the bot's own words: %q", turn.Text)
		}
	}
	if all := last.Turns[len(last.Turns)-1].Text; !strings.Contains(all, "[Crewhatch] The coding job for Asha in shop is finished. Branch: "+branch+".") {
		t.Errorf("the news about the job is missing: %q", all)
	}
	if !strings.Contains(last.System, `"Fix the login page". It is finished. Branch: `+branch) {
		t.Error("the list of real jobs is missing")
	}
	set("[Crewhatch] The coding job for Asha in shop is finished.")
	if got := ask("is it done?"); !strings.HasPrefix(got, "No coding job was created") {
		t.Errorf("the app's voice was copied: %q", got)
	}
	set("The job is ready, press **Start** to run it.")
	if got := ask("and now?"); !strings.HasPrefix(got, "No coding job was created") {
		t.Errorf("a card that isn't there was promised: %q", got)
	}
	setSecond("Which page do you mean?")
	if got := ask("change the page"); got != "Which page do you mean?" {
		t.Errorf("the corrected answer is missing: %q", got)
	}
	setSecond("propose")
	for _, text := range []string{"Job proposed. Press Start to run it.", "Plan: add a footer. Check: the tests pass."} {
		set(text)
		if got := ask("add a footer"); got != text {
			t.Errorf("got %q", got)
		}
		made := 0
		for _, m := range a.messages(general, "") {
			if j, ok := m["job"].(obj); ok && j["status"] == "proposed" {
				made++
				a.do(204, "POST", "/api/jobs/"+j["id"].(string)+"/stop", nil)
			}
		}
		if made != 1 {
			t.Errorf("%d jobs after %q", made, text)
		}
	}
	set("propose")
	if got := ask("propose it"); got != "Press **Start** to run it." {
		t.Errorf("got %q", got)
	}
	var job obj
	for _, m := range a.messages(general, "") {
		if j, ok := m["job"].(obj); ok && j["status"] == "proposed" {
			job = j
		}
	}
	if job == nil {
		t.Fatal("no real job")
	}
	// While a card waits, pointing at its button is right.
	set("Press Start on the card above.")
	if got := ask("what do I do?"); got != "Press Start on the card above." {
		t.Errorf("got %q", got)
	}
	a.do(204, "POST", "/api/jobs/"+job["id"].(string)+"/stop", nil)
	if j := a.job(general, job["message_id"].(string)); j["summary"] != "Declined, so nothing ran." || j["started_at"] != nil {
		t.Errorf("got %v", j)
	}
}

func TestJobWaitsForAComputerThatIsAway(t *testing.T) {
	w := start(t, scripted(echo))
	a := w.signup("Asha")
	ws, general := a.team("engineer")
	rid, _, stop := a.computer(ws)
	stop()
	eventually(t, "offline", func() bool {
		return a.do(200, "GET", "/api/workspaces/"+ws, nil)["runners"].([]any)[0].(obj)["online"] == false
	})
	m := a.do(201, "POST", "/api/channels/"+general+"/jobs", obj{"runner_id": rid, "repo": "shop", "agent": "claude-code", "task": "later"})
	cfg, err := runner.Open()
	if err != nil {
		t.Fatal(err)
	}
	r, _ := runner.AddRepo(context.Background(), filepath.Join(filepath.Dir(cfg.Dir()), "shop"))
	cfg.Repos = append(cfg.Repos, *r)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	run := runner.NewRunner(cfg, t.Logf)
	go func() { done <- run.Run(ctx) }()
	defer func() { cancel(); <-done }()
	eventually(t, "it runs when the computer is back", func() bool { return a.job(general, m["id"].(string))["status"] == "done" })

	a.do(204, "DELETE", "/api/workspaces/"+ws+"/runners/"+rid, nil)
	if err := <-done; err == nil || !strings.Contains(err.Error(), "removed") {
		t.Fatalf("a removed computer should stop for good, got %v", err)
	}
	done <- nil
}

func TestBotProposesAndOnlyTheAskerStarts(t *testing.T) {
	var said string
	w := start(t, scripted(func(ctx context.Context, r model.Request) (string, error) {
		in, _ := json.Marshal(obj{"computer": "Laptop", "repo": "shop", "agent": "claude-code", "task": "Add search"})
		said, _ = r.CallTool(ctx, "propose_coding_job", in)
		if _, failed := r.CallTool(ctx, "propose_coding_job", in); !failed {
			said = "proposed twice"
		}
		return "Have a look.", nil
	}))
	a, ben := w.signup("Asha"), w.signup("Ben")
	ws, general := a.team("engineer")
	ben.do(200, "POST", "/api/invites/"+a.invite(ws, "member")+"/accept", obj{})
	a.computer(ws)
	a.say(general, "@Engineer add search please")
	var job obj
	eventually(t, "proposal", func() bool {
		for _, m := range a.messages(general, "") {
			if j, ok := m["job"].(obj); ok {
				job = j
			}
		}
		return job != nil
	})
	if job["status"] != "proposed" || !strings.HasPrefix(said, "Proposed.") {
		t.Fatalf("got %v, tool said %q", job["status"], said)
	}
	path := "/api/jobs/" + job["id"].(string) + "/start"
	ben.do(400, "POST", path, nil)
	a.do(204, "POST", path, nil)
	a.do(400, "POST", path, nil)
	eventually(t, "it runs after Start", func() bool { return a.job(general, job["message_id"].(string))["status"] == "done" })
}
