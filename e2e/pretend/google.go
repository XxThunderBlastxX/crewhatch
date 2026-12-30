package pretend

import (
	"crypto"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"html/template"
	"math/big"
	"net/http"
	"net/url"
	"sync"
	"time"
)

type Claims = map[string]any

// Google signs in whoever you choose on its page, or whoever As names.
type Google struct {
	URL, ID, Secret string
	As              Claims       // skips the page
	Change          func(Claims) // spoils an answer before it is signed
	Forge           bool         // signs with a key that isn't Google's

	once    sync.Once
	key     *rsa.PrivateKey
	mu      sync.Mutex
	waiting map[string]waiting
}

type waiting struct {
	ask url.Values
	who Claims
}

var page = template.Must(template.New("").Parse(`<!doctype html><title>Pretend Google</title><meta name="viewport" content="width=device-width">
<h1>Pretend Google</h1><form>{{range $k, $v := .}}<input type="hidden" name="{{$k}}" value="{{index $v 0}}">{{end}}
<p><label>Email <input name="as_email" value="{{.Get "login_hint"}}"></label><p><label>Name <input name="as_name"></label>
<p><button>Continue</button> <button name="as_cancel" value="1">Cancel</button></form>`))

func (g *Google) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	g.once.Do(func() {
		g.key, _ = rsa.GenerateKey(rand.Reader, 2048)
		g.waiting = map[string]waiting{}
	})
	b64 := base64.RawURLEncoding.EncodeToString
	answer := func(v any) {
		w.Header().Set("Content-Type", "application/json")
		json.NewEncoder(w).Encode(v)
	}
	switch r.URL.Path {
	case "/.well-known/openid-configuration":
		answer(Claims{"issuer": g.URL, "authorization_endpoint": g.URL + "/auth", "token_endpoint": g.URL + "/token", "jwks_uri": g.URL + "/keys", "id_token_signing_alg_values_supported": []string{"RS256"}})
	case "/keys":
		answer(Claims{"keys": []Claims{{"kty": "RSA", "alg": "RS256", "use": "sig", "kid": "1", "n": b64(g.key.N.Bytes()), "e": b64(big.NewInt(int64(g.key.E)).Bytes())}}})
	case "/auth":
		q, who := r.URL.Query(), g.As
		if email := q.Get("as_email"); who == nil && email != "" {
			who = Claims{"sub": "google-" + email, "email": email, "email_verified": true, "name": q.Get("as_name")}
		}
		back := url.Values{"state": {q.Get("state")}}
		if q.Get("as_cancel") != "" {
			back.Set("error", "access_denied")
		} else if who == nil {
			page.Execute(w, q)
			return
		} else {
			code := rand.Text()
			g.mu.Lock()
			g.waiting[code] = waiting{q, who}
			g.mu.Unlock()
			back.Set("code", code)
		}
		http.Redirect(w, r, q.Get("redirect_uri")+"?"+back.Encode(), http.StatusSeeOther)
	case "/token":
		r.ParseForm()
		id, secret, ok := r.BasicAuth()
		if !ok {
			id, secret = r.Form.Get("client_id"), r.Form.Get("client_secret")
		}
		g.mu.Lock()
		it, found := g.waiting[r.Form.Get("code")]
		delete(g.waiting, r.Form.Get("code"))
		g.mu.Unlock()
		proof := sha256.Sum256([]byte(r.Form.Get("code_verifier")))
		if !found || id != g.ID || secret != g.Secret || r.Form.Get("redirect_uri") != it.ask.Get("redirect_uri") || b64(proof[:]) != it.ask.Get("code_challenge") {
			w.WriteHeader(400)
			answer(Claims{"error": "invalid_grant"})
			return
		}
		c := Claims{"iss": g.URL, "aud": g.ID, "nonce": it.ask.Get("nonce"), "iat": time.Now().Unix(), "exp": time.Now().Add(time.Hour).Unix()}
		for k, v := range it.who {
			c[k] = v
		}
		if g.Change != nil {
			g.Change(c)
		}
		key := g.key
		if g.Forge {
			key, _ = rsa.GenerateKey(rand.Reader, 2048)
		}
		body, _ := json.Marshal(c)
		text := b64([]byte(`{"alg":"RS256","kid":"1"}`)) + "." + b64(body)
		sum := sha256.Sum256([]byte(text))
		sig, _ := rsa.SignPKCS1v15(rand.Reader, key, crypto.SHA256, sum[:])
		answer(Claims{"access_token": "none", "token_type": "Bearer", "id_token": text + "." + b64(sig)})
	default:
		http.NotFound(w, r)
	}
}
