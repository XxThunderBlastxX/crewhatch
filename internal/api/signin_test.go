package api

import (
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/crewhatch/crewhatch/e2e/pretend"
	"github.com/crewhatch/crewhatch/internal/auth"
	"github.com/crewhatch/crewhatch/internal/config"
)

func withMail(t *testing.T) (*pretend.Mail, func(*config.Config)) {
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { l.Close() })
	m := &pretend.Mail{}
	go m.Serve(l)
	return m, func(c *config.Config) { c.SMTPHost, c.MailFrom = l.Addr().String(), "crew@example.com" }
}

func withGoogle(t *testing.T) (*pretend.Google, func(*config.Config)) {
	g := &pretend.Google{ID: "id", Secret: "secret"}
	srv := httptest.NewServer(g)
	t.Cleanup(srv.Close)
	g.URL = srv.URL
	return g, func(c *config.Config) { c.GoogleID, c.GoogleSecret, c.GoogleIssuer = g.ID, g.Secret, g.URL }
}

var resetLink = regexp.MustCompile(`/reset#(\S+)`)

func TestPasswordReset(t *testing.T) {
	t.Parallel()
	box, mail := withMail(t)
	w := start(t, scripted(echo), mail)
	asha, ben := w.signup("Asha"), w.signup("Ben")
	ws, _ := asha.team("hr")
	tab := asha.watch(ws)
	code := asha.do(201, "POST", "/api/workspaces/"+ws+"/runners/pair", obj{})["code"].(string)
	link := func(n int) string {
		t.Helper()
		eventually(t, "the email arrives", func() bool { return len(box.Inbox()) == n })
		m := box.Inbox()[n-1]
		if !strings.Contains(m, "To: <asha@example.com>") || !strings.Contains(m, w.s.Config.PublicURL+"/reset#") {
			t.Fatalf("wrong email: %s", m)
		}
		return resetLink.FindStringSubmatch(m)[1]
	}

	x := w.anon()
	x.do(400, "POST", "/api/auth/forgot", obj{"email": "a@example.com>\r\nbcc: b@example.com"})
	x.do(204, "POST", "/api/auth/forgot", obj{"email": "nobody@example.com"})
	x.do(204, "POST", "/api/auth/forgot", obj{"email": "ASHA@example.com"})
	first := link(1)
	x.do(204, "POST", "/api/auth/forgot", obj{"email": "asha@example.com"})
	second := link(2)

	// Asking changes nothing by itself, and a bad try doesn't use up the link.
	asha.do(200, "GET", "/api/me", nil)
	x.do(400, "POST", "/api/auth/reset", obj{"token": first, "password": "short"})
	x.do(404, "POST", "/api/auth/reset", obj{"token": "guess", "password": "a brand new one"})
	x.do(204, "POST", "/api/auth/reset", obj{"token": first, "password": "a brand new one"})
	if x.do(200, "GET", "/api/me", nil)["id"] != asha.id {
		t.Fatal("signed in as someone else")
	}
	asha.do(401, "GET", "/api/me", nil)
	eventually(t, "the open tab is closed", func() bool { return tab.count("closed", nil) == 1 })
	ben.do(200, "GET", "/api/me", nil)
	for _, used := range []string{first, second} {
		w.anon().do(404, "POST", "/api/auth/reset", obj{"token": used, "password": "another new one"})
	}
	if r, err := w.s.Chat.Pool.Exec(t.Context(), "SELECT 1 FROM runner_pairings WHERE code_hash = $1", auth.Hash(auth.NormalCode(code))); err != nil || r.RowsAffected() != 0 {
		t.Fatalf("a code for pairing a computer outlived the reset: %v %v", r, err)
	}
	w.anon().do(401, "POST", "/api/auth/login", obj{"email": "asha@example.com", "password": "long enough pw"})
	w.anon().do(200, "POST", "/api/auth/login", obj{"email": "asha@example.com", "password": "a brand new one"})
	eventually(t, "the owner hears about the change", func() bool {
		in := box.Inbox()
		return len(in) == 3 && strings.Contains(in[2], "was changed")
	})

	// A flood stops, also for an email without an account.
	x.do(204, "POST", "/api/auth/forgot", obj{"email": "asha@example.com"})
	third := link(4)
	x.do(429, "POST", "/api/auth/forgot", obj{"email": "Asha@example.com"})
	x.do(204, "POST", "/api/auth/forgot", obj{"email": "nobody@example.com"})
	x.do(204, "POST", "/api/auth/forgot", obj{"email": "nobody@example.com"})
	x.do(429, "POST", "/api/auth/forgot", obj{"email": "nobody@example.com"})

	if _, err := w.s.Chat.Pool.Exec(t.Context(), "UPDATE resets SET expires_at = now()"); err != nil {
		t.Fatal(err)
	}
	w.anon().do(404, "POST", "/api/auth/reset", obj{"token": third, "password": "a brand new one"})
}

func TestResetWithoutMail(t *testing.T) {
	t.Parallel()
	w := start(t, scripted(echo))
	w.signup("Asha")
	w.anon().do(400, "POST", "/api/auth/forgot", obj{"email": "asha@example.com"})
	if _, err := ResetLink(t.Context(), w.s.Config, "nobody@example.com"); err == nil {
		t.Fatal("made a link for nobody")
	}
	link, err := ResetLink(t.Context(), w.s.Config, "asha@example.com")
	if err != nil {
		t.Fatal(err)
	}
	w.anon().do(204, "POST", "/api/auth/reset", obj{"token": resetLink.FindStringSubmatch(link)[1], "password": "a brand new one"})
}

// google presses the button and follows it to the end, as a browser would.
func (p *person) google(query string) string {
	p.t.Helper()
	res, err := p.http.Get(p.srv.URL + "/api/auth/google" + query)
	if err != nil {
		p.t.Fatal(err)
	}
	res.Body.Close()
	return res.Request.URL.RequestURI()
}

func (p *person) lands(query, want string) {
	p.t.Helper()
	if got := p.google(query); got != want {
		p.t.Fatalf("landed on %s, want %s", got, want)
	}
}

func TestGoogleSignIn(t *testing.T) {
	t.Parallel()
	g, google := withGoogle(t)
	box, mail := withMail(t)
	w := start(t, scripted(echo), google, mail, func(c *config.Config) { c.Signup = "invite" })
	as := func(sub, email string) {
		g.As = pretend.Claims{"sub": sub, "email": email, "email_verified": true, "name": "Asha  Rao"}
	}

	as("1", "asha@example.com")
	asha := w.anon()
	asha.lands("", "/") // the first person can always join
	me := asha.do(200, "GET", "/api/me", nil)
	if me["name"] != "Asha Rao" || me["email"] != "asha@example.com" {
		t.Fatalf("got %v", me)
	}
	// The account follows Google's number, not the email.
	as("1", "asha.new@example.com")
	again := w.anon()
	again.lands("", "/")
	if again.do(200, "GET", "/api/me", nil)["id"] != me["id"] {
		t.Fatal("made a second account")
	}
	as("2", "asha@example.com")
	w.anon().lands("", "/sign-in?google=other")
	// Without a password nobody gets in with one, not even an empty one.
	w.anon().do(401, "POST", "/api/auth/login", obj{"email": "asha@example.com", "password": ""})

	// Invite only counts here too, and the invite survives the trip.
	as("3", "ben@example.com")
	w.anon().lands("", "/sign-in?google=invite")
	ws, _ := asha.team("hr")
	token := asha.invite(ws, "member")
	w.anon().lands("?invite="+strings.Repeat("x", 43), "/join/"+strings.Repeat("x", 43)+"?google=invite")
	w.anon().lands("?invite=//evil.example", "/sign-in?google=invite")
	ben := w.anon()
	ben.lands("?invite="+token, "/join/"+token)
	ben.do(200, "POST", "/api/invites/"+token+"/accept", obj{})

	// Someone made an account with Cleo's email before Cleo came.
	other := w.anon()
	other.do(201, "POST", "/api/auth/signup", obj{"name": "Not Cleo", "email": "Cleo@example.com", "password": "long enough pw", "invite": token})
	as("4", "cleo@example.com")
	cleo := w.anon()
	cleo.lands("?invite="+token, "/join/"+token+"?google=password")
	cleo.do(401, "GET", "/api/me", nil)
	cleo.do(204, "POST", "/api/auth/forgot", obj{"email": "cleo@example.com"})
	eventually(t, "the email arrives", func() bool { return len(box.Inbox()) == 1 })
	cleo.do(204, "POST", "/api/auth/reset", obj{"token": resetLink.FindStringSubmatch(box.Inbox()[0])[1], "password": "only cleo knows"})
	other.do(401, "GET", "/api/me", nil)
	// Signed in with the password, Google connects to the same account.
	as("5", "someone@example.com")
	cleo.lands("", "/sign-in?google=other")
	as("4", "cleo@example.com")
	cleo.lands("", "/")
	back := w.anon()
	back.lands("", "/")
	if back.do(200, "GET", "/api/me", nil)["id"] != cleo.do(200, "GET", "/api/me", nil)["id"] {
		t.Fatal("Google opened another account")
	}
}

func TestGoogleAnswersAreChecked(t *testing.T) {
	t.Parallel()
	g, google := withGoogle(t)
	w := start(t, scripted(echo), google)
	g.As = pretend.Claims{"sub": "1", "email": "asha@example.com", "email_verified": true}
	refused := func(what, want string) {
		t.Helper()
		p := w.anon()
		if got := p.google(""); got != "/sign-in?google="+want {
			t.Fatalf("%s: landed on %s", what, got)
		}
		p.do(401, "GET", "/api/me", nil)
	}
	for what, change := range map[string]func(pretend.Claims){
		"for another app": func(c pretend.Claims) { c["aud"] = "other" },
		"another issuer":  func(c pretend.Claims) { c["iss"] = "https://evil.example" },
		"an old answer":   func(c pretend.Claims) { c["exp"] = time.Now().Add(-time.Hour).Unix() },
		"another try":     func(c pretend.Claims) { c["nonce"] = "other" },
		"nobody":          func(c pretend.Claims) { c["sub"] = "" },
	} {
		g.Change = change
		refused(what, "failed")
	}
	g.Change = func(c pretend.Claims) { c["email_verified"] = false }
	refused("an email Google didn't check", "unverified")
	g.Change, g.Forge = nil, true
	refused("signed by someone else", "failed")
	g.Forge = false

	// Someone sends their own finished sign-in to another browser.
	mine := w.anon()
	var sent string
	mine.http.CheckRedirect = func(r *http.Request, _ []*http.Request) error {
		if strings.HasSuffix(r.URL.Path, "/callback") {
			sent = r.URL.String()
			return http.ErrUseLastResponse
		}
		return nil
	}
	mine.google("")
	u, _ := url.Parse(sent)
	theirs := w.anon()
	for range 2 { // with no try open, then with their own open
		res, err := theirs.http.Get(u.String())
		if err != nil {
			t.Fatal(err)
		}
		res.Body.Close()
		if res.Request.URL.RequestURI() != "/sign-in?google=expired" {
			t.Fatalf("landed on %s", res.Request.URL)
		}
		theirs.do(401, "GET", "/api/me", nil)
		theirs.http.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
		theirs.google("")
		theirs.http.CheckRedirect = nil
	}

	off := start(t, scripted(echo))
	if o := off.anon().do(200, "GET", "/api/auth/options", nil); o["google"] != false || o["mail"] != false {
		t.Fatalf("got %v", o)
	}
	off.anon().do(404, "GET", "/api/auth/google", nil)
	off.anon().do(404, "GET", "/api/auth/google/callback", nil)
}
