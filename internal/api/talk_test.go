package api

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"

	"github.com/xuri/excelize/v2"

	"github.com/google/uuid"

	"github.com/crewhatch/crewhatch/internal/model"
)

type duo struct {
	*world
	asha, ben, cara *person // owner, member, and someone outside the team
	ws, general     string
	bots            map[string]string // by role
}

func newDuo(t *testing.T, m model.Model, roles ...string) *duo {
	d := &duo{world: start(t, m), bots: map[string]string{}}
	d.asha, d.ben, d.cara = d.signup("Asha"), d.signup("Ben"), d.signup("Cara")
	d.ws, d.general = d.asha.team(roles...)
	d.ben.do(200, "POST", "/api/invites/"+d.asha.invite(d.ws, "member")+"/accept", obj{})
	for _, b := range d.asha.do(200, "GET", "/api/workspaces/"+d.ws, nil)["bots"].([]any) {
		d.bots[b.(obj)["role_id"].(string)] = b.(obj)["id"].(string)
	}
	return d
}

func (d *duo) dm(p *person, to obj) string {
	return p.do(200, "POST", "/api/workspaces/"+d.ws+"/dms", to)["id"].(string)
}

func (p *person) reply(channel, thread, body string, files ...any) obj {
	p.t.Helper()
	in := obj{"body": body, "client_id": uuid.NewString(), "files": files}
	if thread != "" {
		in["thread_id"] = thread
	}
	return p.do(201, "POST", "/api/channels/"+channel+"/messages", in)
}

func (p *person) thread(channel, id string) (out []obj) {
	p.t.Helper()
	for _, m := range p.do(200, "GET", "/api/channels/"+channel+"/threads/"+id, nil)["messages"].([]any) {
		out = append(out, m.(obj))
	}
	return out
}

func (d *duo) notices(p *person) (kinds string, unread float64) {
	d.t.Helper()
	r := p.do(200, "GET", "/api/workspaces/"+d.ws+"/notices", nil)
	var list []string
	for _, n := range r["notices"].([]any) {
		list = append(list, n.(obj)["kind"].(string))
	}
	return strings.Join(list, " "), r["unread"].(float64)
}

func (d *duo) channel(p *person, id string) obj {
	for _, c := range p.do(200, "GET", "/api/workspaces/"+d.ws, nil)["channels"].([]any) {
		if c.(obj)["id"] == id {
			return c.(obj)
		}
	}
	return nil
}

func TestThreadsKeepToThemselves(t *testing.T) {
	t.Parallel()
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"Engineer": func(ctx context.Context, r model.Request) (string, error) {
			return "Asked: " + askFor(ctx, r, "Marketer", "a name"), nil
		},
		"Marketer": func(context.Context, model.Request) (string, error) { return "Hatchling", nil },
	}}
	d := newDuo(t, c, "engineer", "marketer")
	tab := d.ben.watch(d.ws)
	d.asha.say(d.general, "the channel word is papaya")
	root := d.asha.say(d.general, "what do we call it?")["id"].(string)
	top := d.channel(d.ben, d.general)["top_seq"]
	first := d.ben.reply(d.general, root, "something with eggs")
	if first["thread_id"] != root {
		t.Fatalf("reply %v", first)
	}
	if d.channel(d.ben, d.general)["top_seq"] != top {
		t.Error("a reply in a thread marked the channel unread")
	}
	id := d.ben.reply(d.general, root, "@Engineer ideas?")["id"].(string)
	var all []obj
	eventually(t, "the bot answers in the thread", func() bool {
		all = d.ben.thread(d.general, root)
		for _, m := range all {
			if task, ok := m["task"].(obj); ok && m["id"] == id {
				return task["status"] == "done"
			}
		}
		return false
	})
	// The first message, two from Ben, the answer and the request's card.
	if len(all) != 5 || all[0]["id"] != root || !strings.Contains(all[3]["body"].(string), "Hatchling") || all[4]["request"] == nil {
		t.Fatalf("thread %v", all)
	}
	p := c.prompts("Engineer")[0]
	if !strings.Contains(p, "something with eggs") || !strings.Contains(p, "what do we call it?") || strings.Contains(p, "papaya") {
		t.Errorf("the bot should see the thread and nothing else: %s", p)
	}
	for _, m := range d.ben.messages(d.general, "") {
		if m["thread_id"] != nil {
			t.Fatal("a reply shows up in the channel")
		}
		if th, ok := m["thread"].(obj); m["id"] == root && (!ok || th["replies"] != 4.0 || len(th["user_ids"].([]any)) != 1 || len(th["bot_ids"].([]any)) != 1) {
			t.Fatalf("the first message says %v", m["thread"])
		}
	}
	if tab.count("message", func(x obj) bool { return x["id"] == root && x["thread"] != nil }) == 0 {
		t.Error("the count didn't update live")
	}
	// A tab that was away gets replies too.
	missed := 0
	for _, m := range d.asha.messages(d.general, "?since=0") {
		if m["thread_id"] == root {
			missed++
		}
	}
	if missed != 4 {
		t.Errorf("caught up on %d replies, want 4", missed)
	}
	send := func(want int, channel, thread string) {
		d.asha.do(want, "POST", "/api/channels/"+channel+"/messages", obj{"body": "x", "client_id": uuid.NewString(), "thread_id": thread})
	}
	send(400, d.general, first["id"].(string)) // threads are one deep
	send(404, d.general, uuid.NewString())
	other := d.asha.do(201, "POST", "/api/workspaces/"+d.ws+"/channels", obj{"name": "other"})["id"].(string)
	send(404, other, root)
	d.asha.do(404, "GET", "/api/channels/"+other+"/threads/"+root, nil)
	d.cara.do(404, "GET", "/api/channels/"+d.general+"/threads/"+root, nil)
}

func (p *person) file(want int, channel, name string, data []byte) string {
	p.t.Helper()
	req, _ := http.NewRequest("POST", p.srv.URL+"/api/channels/"+channel+"/files?name="+url.QueryEscape(name), bytes.NewReader(data))
	res, err := p.http.Do(req)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	if res.StatusCode != want {
		p.t.Fatalf("upload: got %d, want %d: %s", res.StatusCode, want, b)
	}
	if want != 201 {
		return ""
	}
	_, id, _ := strings.Cut(string(b), `"id":"`)
	return id[:36]
}

func (p *person) fetch(id, query string) (*http.Response, string) {
	p.t.Helper()
	res, err := p.http.Get(p.srv.URL + "/api/files/" + id + query)
	if err != nil {
		p.t.Fatal(err)
	}
	defer res.Body.Close()
	b, _ := io.ReadAll(res.Body)
	return res, string(b)
}

func TestFilesAreSentReadAndGuarded(t *testing.T) {
	t.Parallel()
	d := newDuo(t, scripted(echo), "engineer")
	png := append([]byte("\x89PNG\r\n\x1a\n"), make([]byte, 64)...)
	pic := d.ben.file(201, d.general, "../../हैलो.png", png)
	page := d.ben.file(201, d.general, "x.png", []byte("<html><script>alert(1)</script>"))
	draw := d.ben.file(201, d.general, "a\u202egnp.svg", []byte(`<svg xmlns="http://www.w3.org/2000/svg"/>`))
	d.ben.file(400, d.general, "empty.txt", nil)
	d.ben.file(413, d.general, "big.bin", make([]byte, maxFile+1))
	d.cara.file(404, d.general, "x.txt", []byte("x"))

	// Until it is sent, only its owner has it, and only they can send it.
	if res, _ := d.asha.fetch(pic, ""); res.StatusCode != 404 {
		t.Error("an unsent file was shown to someone else")
	}
	d.asha.do(400, "POST", "/api/channels/"+d.general+"/messages", obj{"client_id": uuid.NewString(), "files": []any{pic}})
	dm := d.dm(d.ben, obj{"user_id": d.asha.id})
	d.ben.do(400, "POST", "/api/channels/"+dm+"/messages", obj{"client_id": uuid.NewString(), "files": []any{pic}})
	before := len(d.ben.messages(d.general, ""))
	m := d.ben.reply(d.general, "", "", pic, page, draw)
	if got := len(d.ben.messages(d.general, "")); got != before+1 {
		t.Fatalf("a refused message was saved: %d", got-before)
	}
	files := m["files"].([]any)
	if len(files) != 3 || files[0].(obj)["name"] != "हैलो.png" || files[0].(obj)["kind"] != "image/png" || files[1].(obj)["kind"] != "" || files[2].(obj)["name"] != "agnp.svg" {
		t.Fatalf("files %v", files)
	}
	d.ben.do(400, "POST", "/api/channels/"+d.general+"/messages", obj{"client_id": uuid.NewString(), "files": []any{pic}}) // not twice

	res, body := d.asha.fetch(pic, "")
	if res.StatusCode != 200 || body != string(png) || res.Header.Get("Content-Type") != "image/png" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "inline") {
		t.Errorf("picture: %d %v", res.StatusCode, res.Header)
	}
	for _, id := range []string{page, draw} {
		res, _ := d.asha.fetch(id, "")
		if res.Header.Get("Content-Type") != "application/octet-stream" || !strings.HasPrefix(res.Header.Get("Content-Disposition"), "attachment") || !strings.Contains(res.Header.Get("Content-Security-Policy"), "sandbox") {
			t.Errorf("a page could run as our own site: %v", res.Header)
		}
	}
	if res, _ := d.cara.fetch(pic, ""); res.StatusCode != 404 {
		t.Error("someone outside the team got a file")
	}

	secret := d.ben.file(201, dm, "salary.txt", []byte("private"))
	d.ben.reply(dm, "", "for you", secret)
	eve := d.signup("Eve")
	eve.do(200, "POST", "/api/invites/"+d.asha.invite(d.ws, "admin")+"/accept", obj{})
	if res, _ := eve.fetch(secret, ""); res.StatusCode != 404 {
		t.Error("an admin got a file from someone else's private chat")
	}
	eve.do(404, "DELETE", "/api/files/"+secret, nil)

	dan := d.signup("Dan")
	dan.do(200, "POST", "/api/invites/"+d.asha.invite(d.ws, "member")+"/accept", obj{})
	dan.do(403, "DELETE", "/api/files/"+pic, nil)
	d.asha.do(204, "DELETE", "/api/files/"+pic, nil)
	if res, _ := d.ben.fetch(pic, ""); res.StatusCode != 404 {
		t.Error("a deleted file can still be opened")
	}
	for _, x := range d.ben.messages(d.general, "") {
		if x["id"] == m["id"] && x["files"].([]any)[0].(obj)["deleted"] != true {
			t.Error("the message doesn't say the file was deleted")
		}
	}
}

func TestBotsReadFilesFromTheirChatOnly(t *testing.T) {
	t.Parallel()
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"Engineer": func(ctx context.Context, r model.Request) (string, error) {
			_, id, _ := strings.Cut(last(r), "open ")
			from := 0
			if len(id) > 37 && id[36] == ' ' {
				fmt.Sscan(id[37:], &from)
			}
			return "read: " + use(ctx, r, "read_file", obj{"id": id[:36], "from": from}), nil
		},
	}}
	d := newDuo(t, c, "engineer")
	x := excelize.NewFile()
	x.SetSheetRow("Sheet1", "A1", &[]any{"Plan", "Price"})
	x.SetSheetRow("Sheet1", "A2", &[]any{"Pro", 29})
	book, _ := x.WriteToBuffer()
	var word bytes.Buffer
	z := zip.NewWriter(&word)
	f, _ := z.Create("word/document.xml")
	io.WriteString(f, `<w:document xmlns:w="w"><w:p><w:r><w:t>Terms &amp; dates</w:t></w:r></w:p><w:p><w:r><w:t>नमस्ते</w:t></w:r></w:p></w:document>`)
	z.Close()
	ask := func(p *person, channel, id, more string) string {
		t.Helper()
		_, all := p.run(channel, "@Engineer open "+id+more)
		out := ""
		for _, m := range all {
			if m["bot_id"] != nil && strings.HasPrefix(m["body"].(string), "read: ") {
				out = m["body"].(string)
			}
		}
		return out
	}
	send := func(p *person, channel, name string, data []byte) string {
		id := p.file(201, channel, name, data)
		p.reply(channel, "", "", id)
		return id
	}
	long := send(d.ben, d.general, "log.txt", []byte(strings.Repeat("é", 20<<10)+"THE END"))
	if got := ask(d.ben, d.general, long, ""); !strings.Contains(got, "Read more with from 30720 of 40967") || strings.Contains(got, "�") {
		t.Errorf("long: …%s", got[max(0, len(got)-120):])
	}
	if got := ask(d.ben, d.general, long, " 30720"); !strings.HasSuffix(got, "THE END") {
		t.Errorf("the rest: …%s", got[max(0, len(got)-120):])
	}
	if got := ask(d.ben, d.general, send(d.ben, d.general, "prices.xlsx", book.Bytes()), ""); !strings.Contains(got, "Pro\t29") {
		t.Errorf("excel: %s", got)
	}
	if got := ask(d.ben, d.general, send(d.ben, d.general, "terms.docx", word.Bytes()), ""); !strings.Contains(got, "Terms & dates\nनमस्ते") {
		t.Errorf("word: %s", got)
	}
	if got := ask(d.ben, d.general, send(d.ben, d.general, "x.pdf", []byte("%PDF-1.7\x00\xff")), ""); !strings.Contains(got, "can't read this kind") {
		t.Errorf("pdf: %s", got)
	}
	p := c.prompts("Engineer")
	if !strings.Contains(p[len(p)-1], `[file "prices.xlsx"`) {
		t.Error("the bot isn't told about files")
	}
	mine := send(d.asha, d.dm(d.asha, obj{"user_id": d.ben.id}), "secret.txt", []byte("hush"))
	if got := ask(d.ben, d.general, mine, ""); !strings.Contains(got, "no file with that id in this chat") {
		t.Errorf("a file left its private chat: %s", got)
	}
}

func TestSearchFindsOnlyWhatYouMaySee(t *testing.T) {
	t.Parallel()
	d := newDuo(t, scripted(echo), "engineer")
	d.asha.say(d.general, "The Launch is on Friday, 100% sure")
	root := d.asha.say(d.general, "plan_b is ready")["id"].(string)
	d.ben.reply(d.general, root, "is the launch on MONDAY then?")
	d.ben.say(d.general, "नमस्ते, कल मिलते हैं")
	dm := d.dm(d.ben, obj{"bot_id": d.bots["engineer"]})
	d.ben.say(dm, "my launch worry")
	d.ben.reply(d.general, "", "", d.ben.file(201, d.general, "Launch plan.txt", []byte("x")))
	find := func(p *person, q, more string) (out []string, files int) {
		t.Helper()
		r := p.do(200, "GET", "/api/workspaces/"+d.ws+"/search?q="+url.QueryEscape(q)+more, nil)
		for _, m := range r["messages"].([]any) {
			out = append(out, m.(obj)["text"].(string))
		}
		return out, len(r["files"].([]any))
	}
	eventually(t, "the bot answered", func() bool { m, _ := find(d.ben, "heard launch", ""); return len(m) == 1 })
	for q, want := range map[string]int{"launch": 2, "LAUNCH on": 2, "friday launch": 1, "100%": 1, "0%": 1, "%": 1, "plan_b": 1, "planxb": 0, "मिलते": 1, "unch": 2} {
		if got, _ := find(d.asha, q, ""); len(got) != want {
			t.Errorf("%q: Asha found %v, want %d", q, got, want)
		}
	}
	if got, files := find(d.ben, "launch", ""); len(got) != 4 || files != 1 {
		t.Errorf("Ben found %v and %d files", got, files)
	}
	if got, files := find(d.ben, "launch", "&channel="+dm); len(got) != 2 || files != 0 {
		t.Errorf("in one chat: %v", got)
	}
	if got, _ := find(d.asha, "launch", "&channel="+dm); len(got) != 0 {
		t.Errorf("Asha searched Ben's private chat: %v", got)
	}
	d.asha.do(400, "GET", "/api/workspaces/"+d.ws+"/search?q=+", nil)
	d.cara.do(404, "GET", "/api/workspaces/"+d.ws+"/search?q=launch", nil)
	if got := around(strings.Repeat("a ", 200)+"Needle"+strings.Repeat(" b", 200), []string{"needle"}); !strings.Contains(got, "Needle") || len(got) > 260 || !strings.HasPrefix(got, "…") {
		t.Errorf("cut to %q", got)
	}
	// Far back in one go.
	if got := d.asha.do(200, "GET", "/api/channels/"+d.general+"/messages?limit=2", nil)["messages"].([]any); len(got) != 5 {
		t.Errorf("got %d messages", len(got))
	}
}

func TestNoticesReachTheRightPerson(t *testing.T) {
	t.Parallel()
	d := newDuo(t, scripted(echo), "engineer")
	tabs := map[*person]*tab{d.asha: d.asha.watch(d.ws), d.ben: d.ben.watch(d.ws)}
	pops := func(p *person, kind string) int {
		return tabs[p].count("notify", func(x obj) bool { return x["kind"] == kind })
	}
	want := func(p *person, kinds string, unread float64) {
		t.Helper()
		if k, n := d.notices(p); k != kinds || n != unread {
			t.Errorf("got %q with %v unread, want %q with %v", k, n, kinds, unread)
		}
	}
	root := d.asha.say(d.general, "hello @Ben and @Asha")
	want(d.ben, "mention", 1)
	want(d.asha, "", 0) // not for what you wrote yourself
	d.ben.reply(d.general, root["id"].(string), "hi")
	want(d.asha, "reply", 1)
	d.asha.reply(d.general, root["id"].(string), "@Ben once, not twice")
	want(d.ben, "mention mention", 2)

	// Reading the channel doesn't read its threads.
	read := func(p *person, thread any) {
		p.do(204, "POST", "/api/channels/"+d.general+"/read", obj{"seq": 1000, "thread_id": thread})
	}
	read(d.ben, nil)
	want(d.ben, "mention mention", 1)
	read(d.ben, root["id"])
	want(d.ben, "mention mention", 0)

	d.ben.run(d.general, "@Engineer hi @Asha")
	want(d.ben, "answer mention mention", 1)
	eventually(t, "Ben's tab hears about the answer", func() bool { return pops(d.ben, "answer") == 1 })

	// A private message pops up, and the sidebar counts it.
	dm := d.dm(d.ben, obj{"user_id": d.asha.id})
	before, _ := d.notices(d.asha)
	d.ben.say(dm, "@Asha psst")
	eventually(t, "a private message pops up", func() bool { return pops(d.asha, "message") == 1 })
	if after, _ := d.notices(d.asha); after != before {
		t.Errorf("kept twice: %q", after)
	}
	if pops(d.ben, "message") != 0 {
		t.Error("the writer was told too")
	}
	d.asha.do(204, "POST", "/api/workspaces/"+d.ws+"/notices/read", nil)
	if _, n := d.notices(d.asha); n != 0 {
		t.Errorf("%v unread after reading all", n)
	}
	d.cara.do(404, "GET", "/api/workspaces/"+d.ws+"/notices", nil)
}
