package api

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/model"
	rolefiles "github.com/crewhatch/crewhatch/roles"
)

// cast is a model where each role follows its own script.
type cast struct {
	mu   sync.Mutex
	play map[string]func(ctx context.Context, r model.Request) (string, error)
	seen map[string][]string // each role's prompts
}

func (*cast) Name() string { return "cast" }
func (*cast) Real() bool   { return true }
func (c *cast) Reply(ctx context.Context, r model.Request) (string, error) {
	who, _, _ := strings.Cut(strings.TrimPrefix(r.System, "You are "), ",")
	c.mu.Lock()
	if c.seen == nil {
		c.seen = map[string][]string{}
	}
	c.seen[who] = append(c.seen[who], r.System+"\n===\n"+fmt.Sprint(r.Turns))
	f := c.play[who]
	c.mu.Unlock()
	if f == nil {
		return who + " has nothing to say", nil
	}
	return f(ctx, r)
}

func (c *cast) prompts(who string) []string { c.mu.Lock(); defer c.mu.Unlock(); return c.seen[who] }

func use(ctx context.Context, r model.Request, tool string, input obj) string {
	b, _ := json.Marshal(input)
	out, _ := r.CallTool(ctx, tool, b)
	return out
}

func askFor(ctx context.Context, r model.Request, who, goal string) string {
	return use(ctx, r, "ask_teammate", obj{"teammate": who, "goal": goal, "context": "for the site", "wants": "a list"})
}

func last(r model.Request) string { return r.Turns[len(r.Turns)-1].Text }

// settled waits until what a message set off has ended and returns the task and
// the chat.
func (p *person) settled(channel, message string) (task obj, all []obj) {
	p.t.Helper()
	eventually(p.t, "the task ends", func() bool {
		all = p.messages(channel, "")
		for _, m := range all {
			if m["id"] == message {
				task, _ = m["task"].(obj)
			}
		}
		if task == nil || task["status"] == "running" {
			return false
		}
		for _, m := range all {
			if m["status"] == "working" && m["action"] == nil {
				return false
			}
		}
		return true
	})
	return task, all
}

func (p *person) run(channel, body string) (task obj, all []obj) {
	p.t.Helper()
	return p.settled(channel, p.say(channel, body)["id"].(string))
}

func requests(all []obj) (out []obj) {
	for _, m := range all {
		if q, ok := m["request"].(obj); ok {
			out = append(out, q)
		}
	}
	return out
}

func answer(t *testing.T, all []obj, has string) {
	t.Helper()
	for _, m := range all {
		if m["bot_id"] != nil && strings.Contains(m["body"].(string), has) {
			return
		}
	}
	t.Fatalf("no answer has %q in %v", has, all)
}

// The plan's test for this phase, first two parts.
func TestTeammatesGetDataFromEachOther(t *testing.T) {
	t.Parallel()
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"Engineer": func(ctx context.Context, r model.Request) (string, error) {
			if strings.Contains(last(r), "asks you") {
				return "Features: login, search. Limit: 10 MB files. Source: README", nil
			}
			return "Built with " + askFor(ctx, r, "@Marketer", "competitor prices"), nil
		},
		"Marketer": func(_ context.Context, r model.Request) (string, error) {
			return "Acme costs 9 euro, source acme.example/pricing", nil
		},
		"Designer": func(ctx context.Context, r model.Request) (string, error) {
			return "Drew it from " + askFor(ctx, r, "Engineer", "the list of features"), nil
		},
	}}
	w := start(t, c)
	a, b := w.signup("Asha"), w.signup("Ben")
	ws, general := a.team("engineer", "marketer", "designer")
	b.do(200, "POST", "/api/invites/"+a.invite(ws, "member")+"/accept", obj{})
	a.say(general, "the launch code word is pomelo")

	task, all := a.run(general, "@Engineer build a price table")
	answer(t, all, "Acme costs 9 euro, source acme.example/pricing")
	if q := requests(all); len(q) != 1 || q[0]["status"] != "done" || q[0]["goal"] != "competitor prices" || task["status"] != "done" || task["requests"] != 1.0 {
		t.Fatalf("requests %v, task %v", q, task)
	}
	// The asked bot sees the request and nothing else of the chat.
	if p := c.prompts("Marketer"); len(p) != 1 || strings.Contains(p[0], "pomelo") || !strings.Contains(p[0], "Engineer asks you for help with a task for Asha") {
		t.Errorf("Marketer saw: %v", p)
	}
	_, all = b.run(general, "@Designer draw the page")
	answer(t, all, "Features: login, search.")
	if q := requests(all); len(q) != 2 {
		t.Fatalf("Ben sees %d requests, want 2", len(q))
	}
	// A later turn knows what was asked and answered.
	a.run(general, "@Marketer thanks")
	p := c.prompts("Marketer")
	if !strings.Contains(p[len(p)-1], "[Crewhatch] Engineer asked Marketer: competitor prices\nAnswer: Acme") {
		t.Error("history doesn't tell about the request")
	}
	// Thanks woke only the bot that was tagged, and nobody asked again.
	if len(p) != 2 || len(c.prompts("Engineer")) != 2 {
		t.Error("a thank-you set something off")
	}
}

// The third part: bots that only want to pass work on stop by themselves.
func TestForcedLoopStopsByItself(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	said := map[string]int{}
	n := 0
	greedy := func(ctx context.Context, r model.Request) (string, error) {
		for i := 0; ; i++ {
			for _, who := range []string{"Engineer", "Marketer", "Designer", "CTO", "Sales"} {
				mu.Lock()
				n++
				goal := fmt.Sprint("do it for me ", n)
				mu.Unlock()
				out := askFor(ctx, r, who, goal)
				mu.Lock()
				for _, why := range []string{"is waiting for this answer", "has had its 8 requests", "no tool with that name", "That is you"} {
					if strings.Contains(out, why) {
						said[why]++
					}
				}
				mu.Unlock()
				if strings.Contains(out, "8 requests") || strings.Contains(out, "no tool") {
					return "gave up", nil
				}
			}
		}
	}
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){}}
	for _, who := range []string{"Engineer", "Marketer", "Designer", "CTO", "Sales"} {
		c.play[who] = greedy
	}
	w := start(t, c)
	a := w.signup("Asha")
	_, general := a.team("engineer", "marketer", "designer", "cto", "sales")
	task, all := a.run(general, "@Engineer @Marketer go")
	q := requests(all)
	if len(q) != 8 || task["requests"] != 8.0 || task["status"] != "done" {
		t.Fatalf("%d requests, task %v", len(q), task)
	}
	for _, why := range []string{"is waiting for this answer", "has had its 8 requests", "no tool with that name", "That is you"} {
		if said[why] == 0 {
			t.Errorf("no bot was told %q: %v", why, said)
		}
	}
	time.Sleep(300 * time.Millisecond)
	if got := len(a.messages(general, "")); got != len(all) {
		t.Errorf("it went on after the end: %d messages, then %d", len(all), got)
	}
}

func TestStopEndsEveryStep(t *testing.T) {
	t.Parallel()
	deep := make(chan struct{})
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"Engineer": func(ctx context.Context, r model.Request) (string, error) {
			out := askFor(ctx, r, "CTO", "a decision")
			if err := r.Check(ctx); err != nil {
				return "So far", err
			}
			return "went on after stop: " + out, nil
		},
		"CTO": func(ctx context.Context, r model.Request) (string, error) {
			return askFor(ctx, r, "Marketer", "numbers"), ctx.Err()
		},
		"Marketer": func(ctx context.Context, r model.Request) (string, error) {
			close(deep)
			<-ctx.Done()
			return "", ctx.Err()
		},
	}}
	w := start(t, c)
	a, b := w.signup("Asha"), w.signup("Ben")
	ws, general := a.team("engineer", "cto", "marketer")
	b.do(200, "POST", "/api/invites/"+a.invite(ws, "member")+"/accept", obj{})
	id := a.say(general, "@Engineer go")["id"].(string)
	<-deep
	task := ""
	for _, m := range b.messages(general, "") {
		if m["id"] == id {
			task = m["task"].(obj)["id"].(string)
		}
	}
	b.do(403, "POST", "/api/tasks/"+task+"/stop", nil)
	w.signup("Eve").do(404, "POST", "/api/tasks/"+task+"/stop", nil)
	a.do(204, "POST", "/api/tasks/"+task+"/stop", nil)
	got, all := a.settled(general, id)
	if got["status"] != "stopped" || got["stopped_by"] != a.id {
		t.Fatalf("task %v", got)
	}
	answer(t, all, "Stopped.")
	for _, q := range requests(all) {
		if q["status"] != "stopped" {
			t.Errorf("request %v", q)
		}
	}
	if len(requests(all)) != 2 {
		t.Errorf("%d requests", len(requests(all)))
	}
	a.do(409, "POST", "/api/tasks/"+task+"/stop", nil)
}

func TestBudgetsAndMonthlyLimits(t *testing.T) {
	t.Parallel()
	var tell string
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"Engineer": func(ctx context.Context, r model.Request) (string, error) {
			r.Used(10_000)
			first := askFor(ctx, r, "Marketer", "one")
			tell = askFor(ctx, r, "Marketer", "two")
			r.Used(20_000)
			return first, r.Check(ctx)
		},
		"Marketer": func(_ context.Context, r model.Request) (string, error) { r.Used(6_000); return "fine", nil },
	}}
	w := start(t, c)
	a, b := w.signup("Asha"), w.signup("Ben")
	ws, general := a.team("engineer", "marketer")
	b.do(200, "POST", "/api/invites/"+a.invite(ws, "member")+"/accept", obj{})
	limits := "/api/workspaces/" + ws + "/limits"
	b.do(403, "GET", limits, nil)
	b.do(403, "PUT", limits, obj{})
	a.do(400, "PUT", limits, obj{"task_requests": 8, "task_tokens": 5})
	set := obj{"task_requests": 8, "task_tokens": 20_000, "team_monthly": 40_000, "bot_monthly": 0}
	a.do(204, "PUT", limits, set)

	task, all := a.run(general, "@Engineer go")
	if len(requests(all)) != 1 || !strings.Contains(tell, "used most of its budget") || task["tokens"] != 36_000.0 {
		t.Fatalf("requests %v, told %q, task %v", requests(all), tell, task)
	}
	answer(t, all, "used up its shared budget")
	warnings := func(p *person) string {
		return fmt.Sprint(p.do(200, "GET", "/api/workspaces/"+ws, nil)["warnings"])
	}
	if got := warnings(a); got != "[The team used 90% of this month's limit.]" {
		t.Errorf("warnings %s", got)
	}
	if got := warnings(b); got != "[]" {
		t.Errorf("a member sees %s", got)
	}
	a.run(general, "@Marketer hi") // 42,000 of 40,000 now
	before := len(c.prompts("Marketer"))
	_, all = a.run(general, "@Marketer hi again")
	answer(t, all, "The team reached its limit for this month")
	set["team_monthly"], set["bot_monthly"] = 0, 12_000
	a.do(204, "PUT", limits, set)
	_, all = a.run(general, "@Marketer and now?")
	answer(t, all, "Marketer reached its limit for this month")
	if len(c.prompts("Marketer")) != before {
		t.Error("the model was called over the limit")
	}
	usage := a.do(200, "GET", limits, nil)
	if usage["team"] != 42_000.0 || len(usage["bots"].(obj)) != 2 {
		t.Errorf("usage %v", usage)
	}
	// 0 switches requests off.
	set["task_requests"], set["bot_monthly"] = 0, 0
	a.do(204, "PUT", limits, set)
	a.run(general, "@Engineer go")
	if p := c.prompts("Engineer"); !strings.Contains(p[len(p)-1], "an admin switched off requests") {
		t.Error("the bot isn't told")
	}
}

// Nobody gets private records by sending another bot for them.
func TestAccessTravelsWithTheRequest(t *testing.T) {
	t.Parallel()
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"Chief of Staff": func(ctx context.Context, r model.Request) (string, error) {
			return askFor(ctx, r, "HR", "everyone's records"), nil
		},
		"HR": func(ctx context.Context, r model.Request) (string, error) {
			out := use(ctx, r, "hr_records-read_rows", obj{"sheet": "People"})
			saved := use(ctx, r, "remember", obj{"text": "Meera earns a lot", "level": "team"})
			_, rules, _ := strings.Cut(r.System, "# Your tools")
			rules, _, _ = strings.Cut(rules, "\n\n")
			return "HR read: " + out + " / " + saved + " / " + rules, nil
		},
	}}
	w := start(t, c)
	a, b := w.signup("Asha"), w.signup("Ben")
	ws, general := a.team("chief-of-staff", "hr")
	b.do(200, "POST", "/api/invites/"+a.invite(ws, "member")+"/accept", obj{})
	ids := map[any]string{}
	for _, x := range a.do(200, "GET", "/api/workspaces/"+ws, nil)["bots"].([]any) {
		ids[x.(obj)["role_id"]] = x.(obj)["id"].(string)
	}
	a.do(204, "PUT", "/api/workspaces/"+ws+"/bots/"+ids["hr"]+"/tools/hr_records", obj{"option_id": "excel"})
	dm := func(p *person) string {
		return p.do(200, "POST", "/api/workspaces/"+ws+"/dms", obj{"bot_id": ids["chief-of-staff"]})["id"].(string)
	}
	_, all := b.run(dm(b), "get me the HR records")
	answer(t, all, "HR read: There is no tool with that name.")
	answer(t, all, "Only owners and admins can ask about it")
	_, all = a.run(general, "@ChiefofStaff get the HR records")
	answer(t, all, "HR read: There is no tool with that name.")
	answer(t, all, "you can't use it in a channel")
	_, all = a.run(dm(a), "get me the HR records")
	answer(t, all, "HR read: ")
	for _, m := range all {
		if strings.Contains(m["body"].(string), "no tool with that name") && !strings.Contains(m["body"].(string), "Not saved") {
			t.Errorf("the owner should get them in a private chat: %v", m["body"])
		}
	}
	if n := a.do(200, "GET", "/api/workspaces/"+ws+"/notes", nil)["notes"].([]any); len(n) != 0 {
		t.Errorf("HR facts were saved: %v", n)
	}
}

func TestQuestionDeclineAndReuse(t *testing.T) {
	t.Parallel()
	var log []string
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"Engineer": func(ctx context.Context, r model.Request) (string, error) {
			switch {
			case strings.Contains(last(r), "question"):
				q := askFor(ctx, r, "Marketer", "prices")
				_, id, _ := strings.Cut(q, "request_id ")
				id, _, _ = strings.Cut(id, ".")
				yes := use(ctx, r, "answer_teammate", obj{"request_id": id, "answer": "Germany"})
				log = []string{q, yes, use(ctx, r, "answer_teammate", obj{"request_id": id, "answer": "again"})}
			case strings.Contains(last(r), "leave"):
				askFor(ctx, r, "Marketer", "prices, open")
			case strings.Contains(last(r), "decline"):
				log = []string{askFor(ctx, r, "Marketer", "fix the server"), askFor(ctx, r, "Pilot", "fly")}
			default:
				log = []string{askFor(ctx, r, "Marketer", "slogan"), askFor(ctx, r, "Marketer", "Slogan")}
			}
			return "ok", nil
		},
		"Marketer": func(ctx context.Context, r model.Request) (string, error) {
			all := fmt.Sprint(r.Turns)
			switch {
			case strings.Contains(all, "fix the server"):
				use(ctx, r, "decline_request", obj{"reason": "not marketing"})
				return "", r.Check(ctx)
			case strings.Contains(all, "slogan"):
				return "Just hatch it", nil
			case strings.Contains(all, "Germany"):
				if out := use(ctx, r, "ask_back", obj{"question": "and?"}); !strings.Contains(out, "no tool") {
					return "", fmt.Errorf("a second question was allowed")
				}
				return "9 euro in Germany", nil
			}
			use(ctx, r, "ask_back", obj{"question": "Which country?"})
			return "ignored", r.Check(ctx)
		},
	}}
	w := start(t, c)
	a := w.signup("Asha")
	_, general := a.team("engineer", "marketer")

	task, all := a.run(general, "@Engineer question")
	if !strings.Contains(log[0], "Which country?") || !strings.Contains(log[1], "9 euro in Germany") || !strings.Contains(log[2], "No request of yours") {
		t.Fatalf("log %q", log)
	}
	q := requests(all)
	if len(q) != 1 || q[0]["status"] != "done" || q[0]["question"] != "Which country?" || q[0]["reply"] != "Germany" || task["requests"] != 1.0 {
		t.Fatalf("request %v, task %v", q, task)
	}
	_, all = a.run(general, "@Engineer leave it open")
	if q = requests(all); q[1]["status"] != "stopped" || q[1]["question"] != "Which country?" {
		t.Errorf("open question: %v", q[1])
	}
	_, all = a.run(general, "@Engineer decline")
	if q = requests(all); q[2]["status"] != "declined" || q[2]["answer"] != "not marketing" || !strings.Contains(log[1], "no teammate called Pilot") {
		t.Errorf("decline: %v, %q", q[2], log)
	}
	before := len(c.prompts("Marketer"))
	_, all = a.run(general, "@Engineer twice")
	if q = requests(all); len(q) != 5 || q[4]["reused"] != true || q[4]["answer"] != "Just hatch it" || len(c.prompts("Marketer")) != before+1 {
		t.Errorf("reuse: %v", q[3:])
	}
}

func TestMemoryKeepsPrivateThingsPrivate(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	told := ""
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"Marketer": func(ctx context.Context, r model.Request) (string, error) {
			_, what, ok := strings.Cut(last(r), "remember ")
			if !ok {
				return "noted", nil
			}
			level, text, _ := strings.Cut(what, " ")
			out := use(ctx, r, "remember", obj{"text": text, "level": level})
			mu.Lock()
			told = out
			mu.Unlock()
			return "ok", nil
		},
	}}
	w := start(t, c)
	a, b := w.signup("Asha"), w.signup("Ben")
	ws, general := a.team("marketer", "engineer")
	b.do(200, "POST", "/api/invites/"+a.invite(ws, "member")+"/accept", obj{})
	bot := a.do(200, "GET", "/api/workspaces/"+ws, nil)["bots"].([]any)
	marketer := ""
	for _, x := range bot {
		if x.(obj)["role_id"] == "marketer" {
			marketer = x.(obj)["id"].(string)
		}
	}
	dm := func(p *person) string {
		return p.do(200, "POST", "/api/workspaces/"+ws+"/dms", obj{"bot_id": marketer})["id"].(string)
	}
	notes := func(p *person) []any { return p.do(200, "GET", "/api/workspaces/"+ws+"/notes", nil)["notes"].([]any) }
	prompt := func(who string) string { p := c.prompts(who); return p[len(p)-1] }

	_, all := b.run(general, "@Marketer remember team We write in British English")
	shown := false
	for _, m := range all {
		if n, ok := m["notes"].([]any); ok && n[0].(obj)["text"] == "We write in British English" {
			shown = true
		}
	}
	if !shown {
		t.Fatal("the reply doesn't show what was saved")
	}
	b.run(general, "@Marketer remember role Prices go in tables")
	a.run(general, "@Engineer hi")
	if p := prompt("Engineer"); !strings.Contains(p, ") We write in British English") || strings.Contains(p, ") Prices go in tables") {
		t.Error("team notes go to everyone, a role's only to it")
	}

	b.run(dm(b), "remember team Ben is leaving in May")
	if !strings.Contains(told, "Not saved") {
		t.Fatalf("a private chat wrote to the team's memory: %s", told)
	}
	b.run(dm(b), "remember private Ben is leaving in May")
	b.run(general, "@Marketer hi")
	inChannel := prompt("Marketer")
	a.run(dm(a), "hi")
	ofAsha := prompt("Marketer")
	b.run(dm(b), "hi")
	if strings.Contains(inChannel+ofAsha, "leaving in May") || strings.Contains(inChannel, "(private") || strings.Contains(ofAsha, "(private") || !strings.Contains(prompt("Marketer"), ") Ben is leaving in May") {
		t.Fatal("a private note went to the wrong chat")
	}
	if len(notes(a)) != 2 || len(notes(b)) != 3 {
		t.Fatalf("Asha sees %v", notes(a))
	}
	path := "/api/workspaces/" + ws + "/notes/"
	private := notes(b)[0].(obj)["id"].(string)
	a.do(404, "PUT", path+private, obj{"text": "x"})
	a.do(404, "DELETE", path+private, nil)
	b.do(204, "PUT", path+private, obj{"text": "Ben leaves in May", "share": true})
	if len(notes(a)) != 3 {
		t.Error("shared, but Asha doesn't see it")
	}
	a.do(204, "DELETE", path+private, nil)
	own := a.do(201, "POST", "/api/workspaces/"+ws+"/notes", obj{"text": "Launch is in June", "level": "team"})["id"].(string)
	b.do(403, "PUT", path+own, obj{"text": "x"})
	b.do(403, "DELETE", path+own, nil)
	b.do(404, "POST", "/api/workspaces/"+ws+"/notes", obj{"text": "x", "level": "channel", "channel_id": dm(a)})
	a.do(400, "POST", "/api/workspaces/"+ws+"/notes", obj{"text": strings.Repeat("x", 501), "level": "team"})
}

// After a crash, a reply that had asked a teammate isn't started again.
func TestInterruptedRequestIsClosed(t *testing.T) {
	t.Parallel()
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"Engineer": func(ctx context.Context, r model.Request) (string, error) {
			askFor(ctx, r, "Marketer", "prices")
			return "", fmt.Errorf("the connection broke")
		},
	}}
	w := start(t, c)
	a := w.signup("Asha")
	_, general := a.team("engineer", "marketer")
	_, all := a.run(general, "@Engineer go")
	answer(t, all, "interrupted after I had started")
	if len(c.prompts("Engineer")) != 1 || len(requests(all)) != 1 {
		t.Error("it was done twice")
	}
	// As if the server had stopped in the middle of the request.
	ctx := context.Background()
	if err := pgx.BeginFunc(ctx, w.s.Chat.Pool, func(tx pgx.Tx) error {
		_, err := tx.Exec(ctx, "UPDATE bot_requests SET status = 'working'")
		return err
	}); err != nil {
		t.Fatal(err)
	}
	_, stop, err := New(ctx, w.s.Config, rolefiles.FS, nil, c)
	if err != nil {
		t.Fatal(err)
	}
	defer stop()
	if q := requests(a.messages(general, "")); q[0]["status"] != "failed" || !strings.Contains(q[0]["answer"].(string), "restarted") {
		t.Errorf("request %v", q)
	}
}

func TestMemoryRequiresDirectRequest(t *testing.T) {
	t.Parallel()
	trySave := func(ctx context.Context, r model.Request) string {
		for _, tool := range r.Tools {
			if tool.Name == "remember" {
				t.Error("unexpected memory tool")
			}
		}
		return use(ctx, r, "remember", obj{"text": "Finch had 900 visitors", "level": "channel"})
	}
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"Chief of Staff": func(ctx context.Context, r model.Request) (string, error) {
			return trySave(ctx, r) + askFor(ctx, r, "Marketer", "Remember the Finch baseline and calculate 6% of 900"), nil
		},
		"Marketer": func(ctx context.Context, r model.Request) (string, error) {
			return "54 signups. " + trySave(ctx, r), nil
		},
	}}
	a := start(t, c).signup("Asha")
	ws, ch := a.team("chief-of-staff", "marketer")
	_, all := a.run(ch, "@ChiefofStaff Ask Marketer for the Finch result. No other tools or saved notes.")
	answer(t, all, "54 signups")
	if notes := a.do(200, "GET", "/api/workspaces/"+ws+"/notes", nil)["notes"].([]any); len(notes) != 0 {
		t.Fatalf("unrequested notes: %v", notes)
	}
}
