package api

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"

	"github.com/crewhatch/crewhatch/internal/config"
)

// pretendProvider speaks OpenAI's format and takes one key.
type pretendProvider struct {
	mu   sync.Mutex
	key  string
	seen []string // the keys it was sent
}

func (p *pretendProvider) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	p.mu.Lock()
	key := strings.TrimPrefix(r.Header.Get("Authorization"), "Bearer ")
	p.seen = append(p.seen, key)
	good := key == p.key
	p.mu.Unlock()
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("X-Should-Retry", "false")
	switch {
	case !good:
		w.WriteHeader(401)
		io.WriteString(w, `{"error":{"message":"secret detail"}}`)
	case r.URL.Path == "/v1/models":
		io.WriteString(w, `{"object":"list","data":[{"id":"models/big","object":"model"},{"id":"small","object":"model"}]}`)
	case r.URL.Path == "/moved/models":
		http.Redirect(w, r, "https://example.com/", http.StatusFound)
	case r.URL.Path == "/page/models":
		w.Header().Set("Content-Type", "text/html")
		io.WriteString(w, "<h1>hello</h1>")
	case r.URL.Path == "/v1/chat/completions":
		var in struct{ Model string }
		json.NewDecoder(r.Body).Decode(&in)
		if in.Model != "big" && in.Model != "small" {
			w.WriteHeader(404)
			io.WriteString(w, `{"error":{"message":"no such model"}}`)
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		fmt.Fprintf(w, "data: {\"id\":\"c\",\"object\":\"chat.completion.chunk\",\"model\":\"m\",\"choices\":[{\"index\":0,\"delta\":{\"role\":\"assistant\",\"content\":\"This is %s.\"},\"finish_reason\":\"stop\"}]}\n\ndata: [DONE]\n\n", in.Model)
	default:
		w.WriteHeader(404)
		io.WriteString(w, `{}`)
	}
}

func TestTeamsConnectTheirOwnProvider(t *testing.T) {
	// A key in the server's environment must never reach an address a team typed.
	t.Setenv("OPENAI_API_KEY", "server-key")
	t.Setenv("ANTHROPIC_API_KEY", "server-key")
	fake := &pretendProvider{key: "team-key"}
	srv := httptest.NewServer(fake)
	t.Cleanup(srv.Close)
	host := strings.TrimPrefix(srv.URL, "http://")
	w := start(t, nil, func(c *config.Config) { c.Secret, c.LocalTools = strings.Repeat("k", 32), []string{host} })
	asha, ben, eve := w.signup("Asha"), w.signup("Ben"), w.signup("Eve")
	ws, general := asha.team("engineer")
	other, _ := eve.team("engineer")
	ben.do(200, "POST", "/api/invites/"+asha.invite(ws, "member")+"/accept", obj{})
	at, model := "/api/workspaces/"+ws+"/providers", "/api/workspaces/"+ws+"/model"
	custom := func(key, path string) obj {
		return obj{"kind": "custom", "format": "openai", "key": key, "url": srv.URL + path}
	}
	real := func() bool {
		return ben.do(200, "GET", "/api/workspaces/"+ws, nil)["model"].(obj)["real"].(bool)
	}
	says := func(words string) {
		t.Helper()
		asha.say(general, "@Engineer hello")
		eventually(t, "the bot says "+words, func() bool {
			list := ben.messages(general, "")
			last := list[len(list)-1]
			return last["status"] != "working" && strings.Contains(last["body"].(string), words)
		})
	}

	says("no AI model yet")
	if real() {
		t.Fatal("claims to have a model")
	}
	// Only admins of this team.
	for _, p := range []*person{ben, eve} {
		want := map[*person]int{ben: 403, eve: 404}[p]
		p.do(want, "GET", at, nil)
		p.do(want, "POST", at, custom("team-key", "/v1"))
		p.do(want, "PUT", model, obj{})
	}
	// What can't work isn't saved, and the provider's own words stay in the log.
	refused := func(in obj, words string) {
		t.Helper()
		if e := asha.do(400, "POST", at, in)["error"].(string); !strings.Contains(e, words) || strings.Contains(e, "secret detail") {
			t.Fatalf("got %q, want something about %q", e, words)
		}
	}
	refused(custom("wrong", "/v1"), "refused this key")
	refused(custom("", "/v1"), "refused this key")
	refused(custom("team-key", "/moved"), "somewhere else")
	refused(custom("team-key", "/page"), "list of models")
	refused(custom("team-key", "/nothing"), "Check the address")
	refused(custom("a\nb", "/v1"), "characters")
	refused(obj{"kind": "custom", "format": "openai", "url": "http://127.0.0.1:5432/v1"}, "https://")
	refused(obj{"kind": "custom", "format": "openai", "url": "https://localhost:9/v1"}, "private network")
	refused(obj{"kind": "custom", "format": "other", "url": srv.URL}, "format")
	refused(obj{"kind": "openai"}, "Paste a key")
	refused(obj{"kind": "nobody", "key": "k"}, "doesn't know")
	if len(asha.do(200, "GET", at, nil)["providers"].([]any)) != 0 {
		t.Fatal("kept a provider that didn't work")
	}

	made := asha.do(201, "POST", at, custom("team-key", "/v1"))
	if fmt.Sprint(made["models"]) != "[big small]" {
		t.Fatalf("got %v", made["models"])
	}
	id := made["provider"].(obj)["id"].(string)
	asha.do(400, "PUT", model, obj{"provider_id": id, "model": "missing"})
	if real() {
		t.Fatal("switched to a model that doesn't answer")
	}
	asha.do(204, "PUT", model, obj{"provider_id": id, "model": "big"})
	if !real() {
		t.Fatal("still on the stand-in")
	}
	says("This is big.")

	// Nobody can read the key back, and another team can't use the provider.
	shown, _ := json.Marshal(asha.do(200, "GET", at, nil))
	var kept []byte
	if err := w.s.Chat.Pool.QueryRow(t.Context(), "SELECT secret FROM providers").Scan(&kept); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(shown), "team-key") || strings.Contains(string(kept), "team-key") || !strings.Contains(string(shown), `"has_key":true`) {
		t.Fatalf("the key shows: %s", shown)
	}
	eve.do(404, "PUT", "/api/workspaces/"+other+"/model", obj{"provider_id": id, "model": "big"})
	eve.do(404, "GET", "/api/workspaces/"+other+"/providers/"+id+"/models", nil)
	eve.do(404, "DELETE", "/api/workspaces/"+other+"/providers/"+id, nil)

	// A changed key keeps the model.
	fake.mu.Lock()
	fake.key = "new-key"
	fake.mu.Unlock()
	says("refused the team's key")
	again := asha.do(201, "POST", at, custom("new-key", "/v1"))["provider"].(obj)["id"].(string)
	says("This is big.")
	if now := asha.do(200, "GET", at, nil); now["provider_id"] != again || now["model"] != "big" || len(now["providers"].([]any)) != 1 {
		t.Fatalf("got %v", now)
	}
	asha.do(204, "DELETE", at+"/"+again, nil)
	says("no AI model yet")

	fake.mu.Lock()
	defer fake.mu.Unlock()
	for _, k := range fake.seen {
		if k == "server-key" {
			t.Fatal("the server's own key was sent to a team's address")
		}
	}
}

func TestProvidersWithoutASecret(t *testing.T) {
	t.Parallel()
	srv := httptest.NewServer(&pretendProvider{key: "none"})
	t.Cleanup(srv.Close)
	w := start(t, nil, func(c *config.Config) { c.LocalTools = []string{strings.TrimPrefix(srv.URL, "http://")} })
	asha := w.signup("Asha")
	ws, _ := asha.team("engineer")
	at := "/api/workspaces/" + ws + "/providers"
	if asha.do(200, "GET", at, nil)["can_keep_keys"] != false {
		t.Fatal("promises to keep keys")
	}
	if e := asha.do(400, "POST", at, obj{"kind": "openai", "key": "k"})["error"].(string); !strings.Contains(e, "CREWHATCH_SECRET") {
		t.Fatal(e)
	}
	// A server of your own without a key needs no secret.
	asha.do(201, "POST", at, obj{"kind": "custom", "format": "openai", "url": srv.URL + "/v1/"})
}
