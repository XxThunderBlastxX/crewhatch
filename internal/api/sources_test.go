package api

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/crewhatch/crewhatch/internal/config"
	"github.com/crewhatch/crewhatch/internal/model"
)

const madeUp = "People are listed at https://hr.example.com/made-up."

// A model can name a source it never opened. What is shown under an answer
// comes from the tool records, never from its words.
func TestSourcesAreWhatToolsDid(t *testing.T) {
	t.Parallel()
	look := func(ctx context.Context, r model.Request) (string, bool) {
		for _, tool := range r.Tools {
			if strings.HasSuffix(tool.Name, "-list_people") {
				return r.CallTool(ctx, tool.Name, json.RawMessage(`{}`))
			}
		}
		return "no such tool", true
	}
	var tries []string
	c := &cast{play: map[string]func(context.Context, model.Request) (string, error){
		"HR": func(ctx context.Context, r model.Request) (string, error) {
			switch said := last(r); {
			case strings.Contains(said, "keep trying"):
				for range 5 {
					out, _ := look(ctx, r)
					tries = append(tries, out)
				}
				return madeUp, nil
			case strings.Contains(said, "look it up"):
				look(ctx, r)
				return madeUp, nil
			case strings.Contains(said, "hello"):
				return "Hello.", nil
			}
			return madeUp, nil
		},
		"Marketer": func(ctx context.Context, r model.Request) (string, error) {
			goal := "say it from memory"
			if strings.Contains(last(r), "properly") {
				goal = "look it up"
			}
			return askFor(ctx, r, "HR", goal), nil
		},
	}}
	hr := newHR(t)
	h := &hrTeam{world: start(t, c, func(c *config.Config) {
		c.Secret, c.LocalTools = strings.Repeat("k", 32), []string{strings.TrimPrefix(hr.url, "http://")}
	})}
	h.asha = h.signup("Asha")
	h.ws, h.general = h.asha.team("hr", "marketer")
	h.bot = h.state()["id"].(string)
	conn := h.asha.do(201, "POST", "/api/workspaces/"+h.ws+"/connections", obj{"name": "Our HR", "url": hr.url, "header": "X-Key", "key": "s3cret-key"})
	h.asha.do(204, "PUT", h.tool(), obj{"option_id": "custom-mcp", "connection_id": conn["id"]})
	h.asha.do(204, "PUT", h.tool()+"/rules", obj{"shared": true, "rules": obj{"list_people": "allow"}})

	// after returns every finished message of a bot that followed this one.
	after := func(body string) (list []obj) {
		t.Helper()
		sent := h.asha.say(h.general, body)
		_, all := h.asha.settled(h.general, sent["id"].(string))
		for _, m := range all {
			if m["seq"].(float64) > sent["seq"].(float64) {
				list = append(list, m)
			}
		}
		return list
	}
	check := func(what string, m obj, source string, done, failed float64, untooled bool) {
		t.Helper()
		used, _ := m["used"].([]any)
		if source == "" && len(used) != 0 || source != "" && (len(used) != 1 || used[0].(obj)["source"] != source || used[0].(obj)["done"] != done || used[0].(obj)["failed"] != failed) {
			t.Errorf("%s: used %v", what, used)
		}
		if got := m["untooled"] == true; got != untooled {
			t.Errorf("%s: untooled %v, want %v", what, got, untooled)
		}
	}
	pick := func(list []obj, card bool) obj {
		t.Helper()
		for _, m := range list {
			if m["bot_id"] != nil && (m["request"] != nil) == card {
				return m
			}
		}
		t.Fatalf("no such message in %v", list)
		return nil
	}
	check("made up", pick(after("@HR who works here?"), false), "", 0, 0, true)
	check("looked up", pick(after("@HR look it up"), false), "Our HR", 1, 0, false)
	check("no link", pick(after("@HR hello"), false), "", 0, 0, false)

	// The lookup belongs to the asked teammate, and covers the one who asked.
	list := after("@Marketer ask HR properly")
	check("asked card", pick(list, true), "Our HR", 1, 0, false)
	check("asking bot", pick(list, false), "", 0, 0, false)
	list = after("@Marketer ask HR quickly")
	check("asked card from memory", pick(list, true), "", 0, 0, true)
	check("asking bot from memory", pick(list, false), "", 0, 0, true)

	hr.set(true)
	check("down", pick(after("@HR keep trying"), false), "Our HR", 0, 2, true)
	if len(tries) != 5 || !strings.Contains(tries[1], "Our HR didn't work") {
		t.Fatalf("tries %q", tries)
	}
	for _, out := range tries[2:] {
		if !strings.Contains(out, "wasn't tried again") {
			t.Errorf("tried a broken tool again: %s", out)
		}
	}
	// The next question may try again.
	hr.set(false)
	check("back", pick(after("@HR look it up"), false), "Our HR", 1, 0, false)
}
