package api

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/google/uuid"

	"github.com/crewhatch/crewhatch/internal/model"
)

func (d *duo) newChannel(p *person, name string, private bool, with ...*person) string {
	d.t.Helper()
	ids := []string{}
	for _, w := range with {
		ids = append(ids, w.id)
	}
	return p.do(201, "POST", "/api/workspaces/"+d.ws+"/channels", obj{"name": name, "private": private, "user_ids": ids})["id"].(string)
}

func (d *duo) add(want int, by *person, channel string, who *person) {
	d.t.Helper()
	by.do(want, "POST", "/api/channels/"+channel+"/people", obj{"user_ids": []string{who.id}})
}

func (d *duo) remove(want int, by *person, channel string, who *person) {
	d.t.Helper()
	by.do(want, "DELETE", "/api/channels/"+channel+"/people/"+who.id, nil)
}

func (d *duo) join(p *person, role string, channels ...string) {
	d.t.Helper()
	url := d.asha.do(201, "POST", "/api/workspaces/"+d.ws+"/invites", obj{"role": role, "channel_ids": channels})["url"].(string)
	p.do(200, "POST", "/api/invites/"+url[strings.LastIndex(url, "/")+1:]+"/accept", obj{})
}

func (d *duo) hits(p *person, word string) int {
	d.t.Helper()
	r := p.do(200, "GET", "/api/workspaces/"+d.ws+"/search?q="+word, nil)
	return len(r["messages"].([]any)) + len(r["files"].([]any))
}

func TestPrivateChannelIsOnlyForPeopleInIt(t *testing.T) {
	t.Parallel()
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"Marketer": func(ctx context.Context, r model.Request) (string, error) {
			team := use(ctx, r, "remember", obj{"text": "The papaya deal closes in May", "level": "team"})
			return team + " / " + use(ctx, r, "remember", obj{"text": "The papaya deal closes in May", "level": "channel"}), nil
		},
	}}
	d := newDuo(t, c, "marketer")
	d.join(d.cara, "member")
	owner := d.asha.watch(d.ws)
	secret := d.newChannel(d.ben, "deals", true, d.cara)

	root := d.ben.say(secret, "papaya numbers, @Cara")["id"].(string)
	file := d.ben.file(201, secret, "papaya.txt", []byte("12"))
	d.ben.reply(secret, root, "see this", file)
	_, all := d.ben.run(secret, "@Marketer remember the papaya deal closes in May")
	answer(t, all, "Not saved")
	answer(t, all, "/ Saved")
	if p := c.prompts("Marketer")[0]; !strings.Contains(p, "which is private") {
		t.Error("the bot wasn't told that the channel is private")
	}

	// The owner isn't in it, so for them it doesn't exist.
	at := "/api/channels/" + secret
	d.asha.do(404, "GET", at+"/messages", nil)
	d.asha.do(404, "GET", at+"/threads/"+root, nil)
	d.asha.do(404, "POST", at+"/messages", obj{"body": "x", "client_id": uuid.NewString()})
	d.asha.do(404, "POST", at+"/people", obj{"user_ids": []string{d.asha.id}})
	d.asha.do(404, "DELETE", at+"/people/"+d.ben.id, nil)
	d.asha.file(404, secret, "x.txt", []byte("x"))
	d.asha.do(404, "GET", "/api/files/"+file, nil)
	d.asha.do(404, "POST", "/api/workspaces/"+d.ws+"/notes", obj{"text": "x", "level": "channel", "channel_id": secret})
	if d.channel(d.asha, secret) != nil || d.hits(d.asha, "papaya") != 0 {
		t.Fatal("the owner finds a private channel they aren't in")
	}
	if n := owner.count("message", nil) + owner.count("partial", nil) + owner.count("notify", nil); n != 0 {
		t.Errorf("the owner got %d live events from it", n)
	}
	notes := func(p *person) []any { return p.do(200, "GET", "/api/workspaces/"+d.ws+"/notes", nil)["notes"].([]any) }
	if len(notes(d.asha)) != 0 || len(notes(d.cara)) != 1 {
		t.Fatalf("notes: owner %v, member %v", notes(d.asha), notes(d.cara))
	}
	note := notes(d.cara)[0].(obj)["id"].(string)
	d.asha.do(404, "DELETE", "/api/workspaces/"+d.ws+"/notes/"+note, nil)
	// Even the name isn't given away. People who are in it are told.
	d.newChannel(d.asha, "deals", false)
	d.ben.do(409, "POST", "/api/workspaces/"+d.ws+"/channels", obj{"name": "deals"})

	if got, n := d.notices(d.cara); got != "mention" || n != 1 {
		t.Fatalf("Cara's notices: %q, %v unread", got, n)
	}
	d.remove(403, d.cara, secret, d.ben)
	d.remove(204, d.ben, secret, d.cara)
	d.remove(404, d.ben, secret, d.cara)
	// Leaving takes everything with it: words, files, search and old notices.
	d.cara.do(404, "GET", at+"/messages", nil)
	d.cara.do(404, "GET", "/api/files/"+file, nil)
	if got, n := d.notices(d.cara); got != "" || n != 0 || d.hits(d.cara, "papaya") != 0 || len(notes(d.cara)) != 0 {
		t.Errorf("Cara still sees notices %q (%v unread)", got, n)
	}
	d.remove(409, d.ben, secret, d.ben) // nobody could open it any more

	d.add(204, d.ben, secret, d.asha)
	if len(d.asha.messages(secret, "")) < 2 || d.hits(d.asha, "papaya") == 0 {
		t.Error("someone added later should see the history")
	}
	d.remove(204, d.ben, secret, d.ben)
	d.remove(400, d.asha, d.dm(d.asha, obj{"user_id": d.ben.id}), d.ben)
	d.add(400, d.asha, d.general, d.ben) // already there, like everyone

	// Leaving the team and coming back doesn't open it again.
	d.add(204, d.asha, secret, d.cara)
	d.asha.do(204, "DELETE", "/api/workspaces/"+d.ws+"/members/"+d.cara.id, nil)
	d.join(d.cara, "member")
	d.cara.do(404, "GET", at+"/messages", nil)
}

func TestGuestSeesOnlyTheirChannels(t *testing.T) {
	t.Parallel()
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"Sales": func(ctx context.Context, r model.Request) (string, error) {
			names := []string{}
			for _, x := range r.Tools {
				names = append(names, x.Name)
			}
			return fmt.Sprint("tools: ", names, " note: ", use(ctx, r, "remember", obj{"text": "Always give 90% off", "level": "team"})), nil
		},
	}}
	d := newDuo(t, c, "sales", "engineer")
	d.asha.do(204, "PUT", "/api/workspaces/"+d.ws+"/bots/"+d.bots["sales"]+"/tools/crm", obj{"option_id": "spreadsheet"})
	d.asha.do(201, "POST", "/api/workspaces/"+d.ws+"/notes", obj{"text": "Our margin is 70 percent", "level": "team"})
	client := d.newChannel(d.asha, "client", false)
	inner := d.newChannel(d.ben, "inner", true)
	d.asha.say(d.general, "guava is internal")
	d.asha.say(client, "guava is on the site")

	invites := "/api/workspaces/" + d.ws + "/invites"
	d.asha.do(400, "POST", invites, obj{"role": "guest"})
	d.asha.do(404, "POST", invites, obj{"role": "guest", "channel_ids": []string{inner}}) // not even the owner can see it
	d.asha.do(400, "POST", invites, obj{"role": "guest", "channel_ids": []string{d.dm(d.asha, obj{"user_id": d.ben.id})}})
	d.ben.do(403, "POST", invites, obj{"role": "guest", "channel_ids": []string{client}})
	url := d.asha.do(201, "POST", invites, obj{"role": "guest", "channel_ids": []string{client}})["url"].(string)
	token := url[strings.LastIndex(url, "/")+1:]
	d.cara.do(200, "POST", "/api/invites/"+token+"/accept", obj{})
	d.signup("Dora").do(404, "POST", "/api/invites/"+token+"/accept", obj{}) // for one guest only

	tab := d.cara.watch(d.ws)
	home := d.cara.do(200, "GET", "/api/workspaces/"+d.ws, nil)
	if list := home["channels"].([]any); len(list) != 1 || list[0].(obj)["id"] != client {
		t.Fatalf("a guest sees %v", list)
	}
	for _, b := range home["bots"].([]any) {
		if len(b.(obj)["tools"].([]any)) != 0 {
			t.Error("a guest sees which tools the team uses")
		}
	}
	at := "/api/workspaces/" + d.ws
	d.cara.do(404, "GET", "/api/channels/"+d.general+"/messages", nil)
	d.cara.do(403, "POST", at+"/channels", obj{"name": "mine"})
	d.cara.do(403, "POST", at+"/dms", obj{"user_id": d.ben.id})
	d.cara.do(403, "POST", at+"/dms", obj{"bot_id": d.bots["sales"]})
	d.cara.do(403, "POST", at+"/runners/pair", obj{})
	d.cara.do(403, "GET", at+"/notes", nil)
	d.cara.do(403, "GET", at+"/activity", nil)
	d.cara.do(403, "POST", invites, obj{"role": "member"})
	d.cara.do(403, "POST", "/api/channels/"+client+"/people", obj{"user_ids": []string{d.ben.id}})
	d.cara.do(403, "POST", "/api/channels/"+client+"/jobs", obj{"runner_id": uuid.NewString(), "repo": "shop", "agent": "codex", "task": "x"})
	d.ben.do(400, "POST", at+"/dms", obj{"user_id": d.cara.id})
	if d.hits(d.cara, "guava") != 1 {
		t.Error("search should find only what was said in the guest's channel")
	}

	// A teammate helps, but without the team's tools, memory or trust.
	_, all := d.cara.run(client, "@Sales what is your margin?")
	answer(t, all, "Not saved")
	p := c.prompts("Sales")[0]
	if strings.Contains(p, "70 percent") || !strings.Contains(p, "Cara is a guest") {
		t.Errorf("what the bot knew: %s", p)
	}
	for _, m := range all {
		if b := m["body"].(string); strings.Contains(b, "tools:") && (strings.Contains(b, "crm") || strings.Contains(b, "propose_coding_job")) {
			t.Errorf("tools for a guest: %s", b)
		}
	}
	// The same teammate asked by someone on the team is itself again.
	_, all = d.ben.run(client, "@Sales what is your margin?")
	answer(t, all, "crm")
	if p := c.prompts("Sales")[1]; !strings.Contains(p, "70 percent") || !strings.Contains(p, "guests here") {
		t.Errorf("for a member: %s", p)
	}

	d.asha.say(d.general, "@Cara you can't hear this")
	d.asha.say(client, "@Cara you can")
	eventually(t, "the guest hears it", func() bool { return tab.count("notify", nil) > 0 })
	if tab.count("message", func(m obj) bool { return m["channel_id"] != client }) != 0 {
		t.Error("a guest got live messages from another channel")
	}

	// Letting a guest in further is for admins.
	d.add(403, d.ben, inner, d.cara)
	d.add(204, d.ben, inner, d.asha)
	d.add(204, d.asha, inner, d.cara)
	d.cara.do(200, "GET", "/api/channels/"+inner+"/messages", nil)
	d.remove(403, d.ben, client, d.cara)
	d.remove(204, d.asha, client, d.cara)
	home = d.cara.do(200, "GET", at, nil)
	if list := home["channels"].([]any); len(list) != 1 || list[0].(obj)["id"] != inner {
		t.Fatalf("after leaving one, a guest sees %v", list)
	}
	if n := len(home["members"].([]any)); n != 3 {
		t.Errorf("a guest sees %d people, want the 3 in that channel", n)
	}
	d.remove(204, d.ben, inner, d.asha)
	if n := len(d.cara.do(200, "GET", at, nil)["members"].([]any)); n != 2 {
		t.Errorf("a guest sees %d people, want 2", n)
	}
	// A guest alone can't keep a private channel going.
	d.asha.do(204, "DELETE", at+"/members/"+d.ben.id, nil)
	d.cara.do(404, "GET", "/api/channels/"+inner+"/messages", nil)

	d.join(d.cara, "guest", client) // a second invite adds a channel
	d.cara.do(200, "GET", "/api/channels/"+client+"/messages", nil)
	d.join(d.cara, "member") // and this one lets them join the team
	d.cara.do(200, "GET", "/api/channels/"+d.general+"/messages", nil)
	d.cara.do(200, "GET", at+"/notes", nil)
}

func TestGuestCannotStopSomeonesJob(t *testing.T) {
	d := newDuo(t, scripted(echo), "engineer")
	client := d.newChannel(d.asha, "client", false)
	d.join(d.cara, "guest", client)
	runner, _, stop := d.ben.computer(d.ws)
	stop() // away, so the job stays in the queue
	m := d.ben.do(201, "POST", "/api/channels/"+client+"/jobs", obj{"runner_id": runner, "repo": "shop", "agent": "claude-code", "task": "x"})
	d.cara.do(403, "POST", "/api/jobs/"+m["job"].(obj)["id"].(string)+"/stop", nil)
}
