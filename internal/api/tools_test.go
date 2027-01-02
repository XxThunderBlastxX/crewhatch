package api

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/modelcontextprotocol/go-sdk/mcp"

	"github.com/crewhatch/crewhatch/internal/config"
	"github.com/crewhatch/crewhatch/internal/model"
)

// hrServer stands in for a company's own HR software.
type hrServer struct {
	mu    sync.Mutex
	added []string
	down  bool
	url   string
}

func newHR(t *testing.T) *hrServer {
	h := &hrServer{}
	s := mcp.NewServer(&mcp.Implementation{Name: "hr", Version: "1"}, nil)
	type who struct {
		Name string `json:"name"`
	}
	mcp.AddTool(s, &mcp.Tool{Name: "list_people", Description: "Everyone", Annotations: &mcp.ToolAnnotations{ReadOnlyHint: true}},
		func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "Meera, Engineer"}}}, nil, nil
		})
	mcp.AddTool(s, &mcp.Tool{Name: "add_person", Description: "Adds someone"},
		func(_ context.Context, _ *mcp.CallToolRequest, in who) (*mcp.CallToolResult, any, error) {
			h.mu.Lock()
			h.added = append(h.added, in.Name)
			h.mu.Unlock()
			return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "added " + in.Name}}}, nil, nil
		})
	mh := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s }, nil)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		h.mu.Lock()
		down := h.down
		h.mu.Unlock()
		if down || r.Header.Get("X-Key") != "s3cret-key" {
			w.WriteHeader(map[bool]int{true: 503, false: 401}[down])
			return
		}
		mh.ServeHTTP(w, r)
	}))
	t.Cleanup(srv.Close)
	h.url = srv.URL
	return h
}

func (h *hrServer) set(down bool) { h.mu.Lock(); h.down = down; h.mu.Unlock() }
func (h *hrServer) names() string {
	h.mu.Lock()
	defer h.mu.Unlock()
	return strings.Join(h.added, ",")
}

// hands is a model that uses whichever tool the person's message names, with
// the JSON after it, like "@HR use add_row {...}".
func hands(ctx context.Context, r model.Request) (string, error) {
	last := r.Turns[len(r.Turns)-1].Text
	if strings.Contains(last, "[Crewhatch] The actions you asked for were decided") {
		all := ""
		for _, turn := range r.Turns {
			all += turn.Text + "\n"
		}
		return "carried on after: " + all, nil
	}
	i := strings.LastIndex(last, "use ")
	if i < 0 {
		return "nothing to use", nil
	}
	name, input, _ := strings.Cut(last[i+4:], " ")
	for _, t := range r.Tools {
		if strings.HasSuffix(t.Name, "-"+name) {
			out, failed := r.CallTool(ctx, t.Name, json.RawMessage(input))
			if failed {
				return "failed: " + out, nil
			}
			return "tool said: " + out, nil
		}
	}
	_, rules, _ := strings.Cut(r.System, "# Your tools")
	return "no such tool. " + rules, nil
}

type hrTeam struct {
	*world
	asha, ben            *person // owner and member
	ws, general, bot, dm string
}

func newHRTeam(t *testing.T, change ...func(*config.Config)) *hrTeam {
	w := start(t, scripted(hands), change...)
	h := &hrTeam{world: w, asha: w.signup("Asha"), ben: w.signup("Ben")}
	h.ws, h.general = h.asha.team("hr", "marketer")
	h.ben.do(200, "POST", "/api/invites/"+h.asha.invite(h.ws, "member")+"/accept", obj{})
	h.bot = h.state()["id"].(string)
	h.dm = h.asha.do(200, "POST", "/api/workspaces/"+h.ws+"/dms", obj{"bot_id": h.bot})["id"].(string)
	return h
}

func (h *hrTeam) state() obj {
	for _, b := range h.asha.do(200, "GET", "/api/workspaces/"+h.ws, nil)["bots"].([]any) {
		if b.(obj)["role_id"] == "hr" {
			return b.(obj)
		}
	}
	return nil
}

func (h *hrTeam) tool() string {
	return "/api/workspaces/" + h.ws + "/bots/" + h.bot + "/tools/hr_records"
}

// ask sends a message and waits for the bot's answer to it.
func (h *hrTeam) ask(p *person, channel, body string) (reply string, card obj) {
	h.t.Helper()
	seq := p.say(channel, "@HR "+body)["seq"].(float64)
	eventually(h.t, "an answer to "+body, func() bool {
		reply, card = "", nil
		for _, m := range p.messages(channel, "") {
			if m["seq"].(float64) <= seq || m["bot_id"] == nil {
				continue
			}
			if a, ok := m["action"].(obj); ok {
				card = a
			} else if m["status"] != "working" && reply == "" {
				reply = m["body"].(string)
			}
		}
		return reply != ""
	})
	return reply, card
}

func (h *hrTeam) card(id string) obj {
	for _, m := range h.asha.messages(h.dm, "") {
		if a, ok := m["action"].(obj); ok && a["id"] == id {
			return a
		}
	}
	return nil
}

const addPriya = `use add_row {"sheet":"People","values":{"Name":"Priya","Role":"Designer"}}`

// The plan's test for this phase: HR runs on an Excel file, then on a connected
// HR tool, with nothing else changed.
func TestHROnExcelThenOnConnectedTool(t *testing.T) {
	t.Parallel()
	hr := newHR(t)
	h := newHRTeam(t, func(c *config.Config) {
		c.Secret = strings.Repeat("s", 40)
		c.LocalTools = []string{strings.TrimPrefix(hr.url, "http://")}
	})
	if r, _ := h.ask(h.asha, h.dm, "use read_rows {}"); !strings.Contains(r, "HR records: nothing is set up yet") {
		t.Fatalf("before setup: %s", r)
	}
	h.asha.do(204, "PUT", h.tool(), obj{"option_id": "excel"})
	if s := h.state()["state"]; s != "ready" {
		t.Fatalf("state %v", s)
	}
	reply, card := h.ask(h.asha, h.dm, addPriya)
	if !strings.HasPrefix(reply, "Approval requested.") || card["status"] != "waiting" || card["title"] != "Add to People\nName: Priya\nRole: Designer" {
		t.Fatalf("got %q, %v", reply, card)
	}
	if r, _ := h.ask(h.asha, h.dm, `use read_rows {"sheet":"People"}`); strings.Contains(r, "Priya") {
		t.Fatalf("it was written before the yes: %s", r)
	}
	h.asha.do(204, "POST", "/api/actions/"+card["id"].(string)+"/approve", nil)
	eventually(t, "it is written", func() bool { return h.card(card["id"].(string))["status"] == "done" })
	eventually(t, "the bot carries on once", func() bool {
		n := 0
		for _, m := range h.asha.messages(h.dm, "") {
			if strings.HasPrefix(m["body"].(string), "carried on after:") && strings.Contains(m["body"].(string), "Result: Saved.") {
				n++
			}
		}
		return n == 1
	})
	if r, _ := h.ask(h.asha, h.dm, `use read_rows {"sheet":"People"}`); !strings.Contains(r, `2 ["Priya","Designer"`) {
		t.Fatalf("not in the file: %s", r)
	}

	conns := "/api/workspaces/" + h.ws + "/connections"
	h.asha.do(400, "POST", conns, obj{"name": "Our HR", "url": hr.url, "header": "X-Key", "key": "wrong"})
	conn := h.asha.do(201, "POST", conns, obj{"name": "Our HR", "url": hr.url, "header": "X-Key", "key": "s3cret-key"})
	if b, _ := json.Marshal(conn); strings.Contains(string(b), "s3cret") || conn["has_key"] != true {
		t.Fatalf("the key came back: %s", b)
	}
	h.asha.do(204, "PUT", h.tool(), obj{"option_id": "custom-mcp", "connection_id": conn["id"]})
	if r, _ := h.ask(h.asha, h.dm, "use list_people {}"); r != "tool said: Meera, Engineer" {
		t.Fatalf("connected tool: %s", r)
	}
	if r, _ := h.ask(h.asha, h.dm, `use read_rows {}`); !strings.Contains(r, "no such tool") || !strings.Contains(r, "Our HR is connected") {
		t.Fatalf("the Excel file should be out of reach now: %s", r)
	}
	_, card = h.ask(h.asha, h.dm, `use add_person {"name":"Ravi"}`)
	if hr.names() != "" {
		t.Fatal("added before the yes")
	}
	h.asha.do(204, "POST", "/api/actions/"+card["id"].(string)+"/approve", nil)
	h.asha.do(400, "POST", "/api/actions/"+card["id"].(string)+"/approve", nil)
	eventually(t, "added", func() bool { return h.card(card["id"].(string))["result"] == "added Ravi" })
	if hr.names() != "Ravi" {
		t.Fatalf("added %q, want Ravi once", hr.names())
	}

	// The card finishes before the approval follow-up. Don't mistake the
	// follow-up for the answer to the next question when the server is busy.
	eventually(t, "the bot reports the approved MCP action", func() bool {
		for _, m := range h.asha.messages(h.dm, "") {
			body, _ := m["body"].(string)
			if strings.HasPrefix(body, "carried on after:") && strings.Contains(body, "Result: added Ravi") {
				return true
			}
		}
		return false
	})

	hr.set(true)
	if r, _ := h.ask(h.asha, h.dm, "use list_people {}"); !strings.Contains(r, "failed: Our HR didn't work") {
		t.Errorf("a broken tool: %s", r)
	}
	if s := h.state()["state"]; s != "limited" {
		t.Errorf("state %v, want limited", s)
	}
	hr.set(false)
	h.asha.do(200, "POST", conns+"/"+conn["id"].(string)+"/check", nil)
	if s := h.state()["state"]; s != "ready" {
		t.Errorf("state %v after the check, want ready", s)
	}
	h.asha.do(204, "DELETE", conns+"/"+conn["id"].(string), nil)
	if s := h.state()["state"]; s != "needs_setup" {
		t.Errorf("state %v without its tool", s)
	}
	// Switching back finds the same file.
	h.asha.do(204, "PUT", h.tool(), obj{"option_id": "excel"})
	if r, _ := h.ask(h.asha, h.dm, `use read_rows {"sheet":"People"}`); !strings.Contains(r, "Priya") {
		t.Errorf("the Excel file was lost: %s", r)
	}
}

func TestPrivateRecordsStayPrivate(t *testing.T) {
	t.Parallel()
	h := newHRTeam(t)
	h.asha.do(204, "PUT", h.tool(), obj{"option_id": "excel"})
	bens := h.ben.do(200, "POST", "/api/workspaces/"+h.ws+"/dms", obj{"bot_id": h.bot})["id"].(string)
	if r, _ := h.ask(h.ben, bens, "use read_rows {}"); !strings.Contains(r, "Only owners and admins") {
		t.Fatalf("a member reached HR records: %s", r)
	}
	if r, _ := h.ask(h.asha, h.general, "use read_rows {}"); !strings.Contains(r, "it is private") {
		t.Fatalf("HR records in an open channel: %s", r)
	}
	h.ben.do(403, "GET", h.tool(), nil)
	h.ben.do(403, "PUT", h.tool()+"/rules", obj{"shared": true})
	h.ben.do(403, "GET", "/api/workspaces/"+h.ws+"/workbooks/hr_records", nil)
	h.ben.do(403, "GET", "/api/workspaces/"+h.ws+"/connections", nil)
	h.ben.do(403, "GET", "/api/workspaces/"+h.ws+"/activity", nil)

	// Ben can't decide what waits in Asha's private chat.
	_, card := h.ask(h.asha, h.dm, addPriya)
	approve := "/api/actions/" + card["id"].(string) + "/approve"
	h.ben.do(404, "POST", approve, nil)
	// A yes doesn't count once the rules say no.
	h.asha.do(204, "PUT", h.tool()+"/rules", obj{"rules": obj{"read_rows": "allow"}})
	h.asha.do(400, "POST", approve, nil)
	h.asha.do(204, "POST", "/api/actions/"+card["id"].(string)+"/decline", nil)
	if h.card(card["id"].(string))["status"] != "declined" {
		t.Error("not declined")
	}

	// Shared on purpose: now Ben may, and his private chat isn't in Asha's log.
	h.asha.do(204, "PUT", h.tool()+"/rules", obj{"rules": obj{"read_rows": "allow", "add_row": "allow"}, "shared": true})
	if r, _ := h.ask(h.ben, bens, `use read_rows {"find":"my secret worry"}`); !strings.HasPrefix(r, "tool said:") {
		t.Fatalf("shared: %s", r)
	}
	if r, card := h.ask(h.asha, h.general, addPriya); !strings.HasPrefix(r, "tool said: Saved.") || card["status"] != "done" {
		t.Fatalf("an allowed change should go ahead and show a card: %s %v", r, card)
	}
	log := h.asha.do(200, "GET", "/api/workspaces/"+h.ws+"/activity", nil)
	b, _ := json.Marshal(log)
	if strings.Contains(string(b), "secret worry") || !strings.Contains(string(b), `"private":true`) || !strings.Contains(string(b), "Priya") {
		t.Errorf("log: %s", b)
	}
	if n := len(log["activity"].([]any)); n != 3 {
		t.Errorf("%d entries in the log, want 3", n)
	}
}

func TestOnlyTheAskerOrAnAdminDecides(t *testing.T) {
	t.Parallel()
	h := newHRTeam(t)
	cara := h.signup("Cara")
	cara.do(200, "POST", "/api/invites/"+h.asha.invite(h.ws, "member")+"/accept", obj{})
	h.asha.do(204, "PUT", h.tool(), obj{"option_id": "excel"})
	h.asha.do(204, "PUT", h.tool()+"/rules", obj{"rules": obj{"add_row": "ask", "read_rows": "allow"}, "shared": true})
	_, card := h.ask(h.ben, h.general, addPriya)
	approve := "/api/actions/" + card["id"].(string) + "/approve"
	cara.do(400, "POST", approve, nil)
	// Many at once still means one row.
	var wg sync.WaitGroup
	for range 6 {
		wg.Go(func() {
			req, _ := http.NewRequest("POST", h.srv.URL+approve, nil)
			if res, err := h.asha.http.Do(req); err == nil {
				res.Body.Close()
			}
		})
	}
	wg.Wait()
	eventually(t, "one row", func() bool {
		r, _ := h.ask(h.ben, h.general, `use read_rows {"sheet":"People"}`)
		return strings.Contains(r, "1 of 1 matching")
	})
}

func (p *person) upload(want int, path string, data []byte) {
	p.t.Helper()
	req, _ := http.NewRequest("PUT", p.srv.URL+path, bytes.NewReader(data))
	res, err := p.http.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	if b, _ := io.ReadAll(res.Body); res.StatusCode != want {
		p.t.Fatalf("upload: got %d, want %d: %s", res.StatusCode, want, b)
	}
}

func TestWorkbookFileAndUndo(t *testing.T) {
	t.Parallel()
	h := newHRTeam(t)
	file := "/api/workspaces/" + h.ws + "/workbooks/hr_records"
	h.asha.do(404, "GET", file, nil)
	h.asha.do(204, "PUT", h.tool(), obj{"option_id": "excel"})
	h.asha.do(409, "POST", file+"/undo", nil)
	h.asha.do(204, "PUT", h.tool()+"/rules", obj{"rules": obj{"add_row": "allow", "read_rows": "allow"}})
	h.ask(h.asha, h.dm, addPriya)
	res, err := h.asha.http.Get(h.srv.URL + file)
	if err != nil {
		t.Fatal(err)
	}
	saved, _ := io.ReadAll(res.Body)
	res.Body.Close()
	h.asha.do(204, "POST", file+"/undo", nil)
	if r, _ := h.ask(h.asha, h.dm, `use read_rows {"sheet":"People"}`); strings.Contains(r, "Priya") {
		t.Errorf("undo: %s", r)
	}
	h.asha.upload(400, file, []byte("nope"))
	h.asha.upload(413, file, make([]byte, 6<<20))
	h.asha.upload(204, file, saved)
	if r, _ := h.ask(h.asha, h.dm, `use read_rows {"sheet":"People"}`); !strings.Contains(r, "Priya") {
		t.Errorf("upload: %s", r)
	}
}

func TestConnectingIsCareful(t *testing.T) {
	t.Parallel()
	hr := newHR(t)
	h := newHRTeam(t)
	conns := "/api/workspaces/" + h.ws + "/connections"
	h.asha.do(400, "POST", conns, obj{"name": "x", "url": hr.url})                                        // plain http
	h.asha.do(400, "POST", conns, obj{"name": "x", "url": strings.Replace(hr.url, "http:", "https:", 1)}) // this machine
	h.asha.do(400, "POST", conns, obj{"name": "x", "url": "https://example.com/mcp", "key": "abc"})       // nowhere to keep a key
	h.ben.do(403, "POST", conns, obj{"name": "x", "url": "https://example.com/mcp"})
}

// A reply that broke off after a change must not run again and repeat it.
func TestInterruptedReplyIsNotRepeated(t *testing.T) {
	t.Parallel()
	var mu sync.Mutex
	runs := 0
	w := start(t, scripted(func(ctx context.Context, r model.Request) (string, error) {
		mu.Lock()
		runs++
		mu.Unlock()
		for _, tl := range r.Tools {
			if strings.HasSuffix(tl.Name, "-add_row") {
				r.CallTool(ctx, tl.Name, json.RawMessage(`{"sheet":"Deals","values":{"Company":"Northwind"}}`))
			}
		}
		return "", io.ErrUnexpectedEOF
	}))
	a := w.signup("Asha")
	ws, general := a.team("sales")
	bot := a.do(200, "GET", "/api/workspaces/"+ws, nil)["bots"].([]any)[0].(obj)["id"].(string)
	tool := "/api/workspaces/" + ws + "/bots/" + bot + "/tools/crm"
	a.do(204, "PUT", tool, obj{"option_id": "spreadsheet"})
	a.do(204, "PUT", tool+"/rules", obj{"rules": obj{"add_row": "allow"}})
	a.say(general, "@Sales add Northwind")
	eventually(t, "it says it was interrupted", func() bool {
		for _, m := range a.messages(general, "") {
			if m["status"] == "error" && strings.Contains(m["body"].(string), "interrupted") {
				return true
			}
		}
		return false
	})
	mu.Lock()
	defer mu.Unlock()
	if runs != 1 {
		t.Errorf("ran %d times, want once", runs)
	}
}

// A model can describe a submitted change as completed even when the workbook
// hasn't changed. Check both the saved message and live WebSocket text.
func TestPendingSalesApproval(t *testing.T) {
	t.Parallel()
	const misleading = "Added Northwind to Deals."
	w := start(t, scripted(func(ctx context.Context, r model.Request) (string, error) {
		for _, turn := range r.Turns {
			if turn.Bot && strings.Contains(turn.Text, "Approval requested.") {
				t.Error("server receipt shown as model output")
			}
		}
		if strings.Contains(last(r), "actions you asked for were decided") {
			return "The deal is saved.", nil
		}
		company := "Northwind"
		if strings.Contains(last(r), "Birch") {
			company = "Birch"
		}
		use(ctx, r, "crm-add_row", obj{"sheet": "Deals", "values": obj{"Company": company}})
		r.OnText(misleading)
		return misleading, nil
	}))
	a := w.signup("Asha")
	ws, ch := a.team("sales")
	bot := a.do(200, "GET", "/api/workspaces/"+ws, nil)["bots"].([]any)[0].(obj)["id"].(string)
	a.do(204, "PUT", "/api/workspaces/"+ws+"/bots/"+bot+"/tools/crm", obj{"option_id": "spreadsheet"})
	live := a.watch(ws)
	seq := a.say(ch, "@Sales add Northwind")["seq"].(float64)
	var id string
	eventually(t, "the approval card and reply", func() bool {
		var reply string
		for _, m := range a.messages(ch, "") {
			if card, ok := m["action"].(obj); ok && card["status"] == "waiting" {
				id = card["id"].(string)
			} else if m["seq"].(float64) > seq && m["bot_id"] == bot && m["status"] == "done" {
				reply = m["body"].(string)
			}
		}
		if id == "" || reply == "" {
			return false
		}
		if strings.Contains(reply, misleading) || !strings.Contains(reply, "Approval requested") {
			t.Errorf("pending reply: %s", reply)
		}
		return true
	})
	if live.count("partial", func(d obj) bool { return d["body"] == misleading }) != 0 {
		t.Error("streamed a false success")
	}
	a.do(204, "POST", "/api/actions/"+id+"/approve", nil)
	eventually(t, "normal follow-up after approval", func() bool {
		for _, m := range a.messages(ch, "") {
			if m["body"] == "The deal is saved." {
				return true
			}
		}
		return false
	})
	seq = a.say(ch, "@Sales add Birch")["seq"].(float64)
	eventually(t, "a separate approval for the second deal", func() bool {
		for _, m := range a.messages(ch, "") {
			if card, ok := m["action"].(obj); ok && m["seq"].(float64) > seq && card["id"] != id && card["status"] == "waiting" && strings.Contains(card["title"].(string), "Birch") {
				return true
			}
		}
		return false
	})
}

func TestModelCannotReplayApprovalReceipt(t *testing.T) {
	t.Parallel()
	w := start(t, scripted(func(ctx context.Context, r model.Request) (string, error) {
		const copied = "Approval requested. Review the action card below. The action can only run after approval."
		r.OnText(copied)
		return copied, nil
	}))
	a := w.signup("Asha")
	_, ch := a.team("sales")
	_, messages := a.run(ch, "@Sales add Birch")
	answer(t, messages, "I didn't create an approval request")
}
