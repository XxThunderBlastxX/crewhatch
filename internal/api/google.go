package api

import (
	"context"
	"crypto/rand"
	"crypto/subtle"
	"errors"
	"log/slog"
	"net/http"
	"regexp"
	"strings"
	"sync"
	"time"

	"github.com/coreos/go-oidc/v3/oidc"
	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"golang.org/x/oauth2"

	"github.com/crewhatch/crewhatch/internal/auth"
	"github.com/crewhatch/crewhatch/internal/db"
)

// google holds what Google says about itself. It is asked at the first sign-in,
// so the server starts without it.
type google struct {
	mu       sync.Mutex
	provider *oidc.Provider
}

var googleClient = &http.Client{Timeout: 10 * time.Second}

func (s *Server) askGoogle(ctx context.Context) (*oidc.Provider, *oauth2.Config, error) {
	s.google.mu.Lock()
	defer s.google.mu.Unlock()
	if s.google.provider == nil {
		p, err := oidc.NewProvider(oidc.ClientContext(ctx, googleClient), s.Config.GoogleIssuer)
		if err != nil {
			return nil, nil, err
		}
		s.google.provider = p
	}
	return s.google.provider, &oauth2.Config{
		ClientID: s.Config.GoogleID, ClientSecret: s.Config.GoogleSecret, Endpoint: s.google.provider.Endpoint(),
		RedirectURL: s.Config.PublicURL + "/api/auth/google/callback", Scopes: []string{oidc.ScopeOpenID, "email", "profile"},
	}, nil
}

var inviteForm = regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`)

func (s *Server) googleCookie(c *gin.Context, value string, age time.Duration) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: s.cookieName() + "-google", Value: value, Path: "/", MaxAge: int(age.Seconds()),
		HttpOnly: true, Secure: s.Config.Secure(), SameSite: http.SameSiteLaxMode,
	})
}

// back returns to the screen where the person pressed the button. The address
// carries a word for the problem, never the text, so a link can't put words on
// the sign-in screen.
func back(c *gin.Context, invite, problem string) {
	to := "/sign-in"
	if invite != "" {
		to = "/join/" + invite
	}
	c.Redirect(http.StatusSeeOther, to+"?google="+problem)
}

func (s *Server) googleStart(c *gin.Context) {
	invite := c.Query("invite")
	if !inviteForm.MatchString(invite) {
		invite = ""
	}
	if s.Config.GoogleID == "" {
		refuse(c, 404, "Google sign-in isn't set up on this server.")
		return
	}
	_, conf, err := s.askGoogle(c)
	if err != nil {
		slog.Error("couldn't reach Google", "error", err)
		back(c, invite, "failed")
		return
	}
	// These tie Google's answer to this browser and this try.
	state, nonce, verifier := rand.Text(), rand.Text(), oauth2.GenerateVerifier()
	s.googleCookie(c, strings.Join([]string{state, nonce, verifier, invite}, "."), 10*time.Minute)
	options := []oauth2.AuthCodeOption{oidc.Nonce(nonce), oauth2.S256ChallengeOption(verifier)}
	if u := s.signedIn(c); u != nil { // connecting Google to this account
		options = append(options, oauth2.SetAuthURLParam("login_hint", u.Email))
	} else {
		options = append(options, oauth2.SetAuthURLParam("prompt", "select_account"))
	}
	c.Redirect(http.StatusSeeOther, conf.AuthCodeURL(state, options...))
}

func (s *Server) signedIn(c *gin.Context) *db.User {
	token, err := c.Cookie(s.cookieName())
	if err != nil {
		return nil
	}
	u, err := s.Q.GetSessionUser(c, auth.Hash(token))
	if err != nil {
		return nil
	}
	return &u
}

type googlePerson struct {
	ID       string `json:"sub"`
	Email    string `json:"email"`
	Verified bool   `json:"email_verified"`
	Name     string `json:"name"`
}

func (s *Server) googleCallback(c *gin.Context) {
	if s.Config.GoogleID == "" {
		refuse(c, 404, "Google sign-in isn't set up on this server.")
		return
	}
	saved, _ := c.Cookie(s.cookieName() + "-google")
	s.googleCookie(c, "", -time.Second) // each try works once
	parts := strings.Split(saved, ".")
	if len(parts) != 4 || subtle.ConstantTimeCompare([]byte(parts[0]), []byte(c.Query("state"))) != 1 {
		back(c, "", "expired")
		return
	}
	nonce, verifier, invite := parts[1], parts[2], parts[3]
	if !inviteForm.MatchString(invite) {
		invite = ""
	}
	if !s.perAddress.Allow(c.ClientIP()) {
		back(c, invite, "wait")
		return
	}
	if c.Query("error") != "" {
		back(c, invite, "cancelled")
		return
	}
	g, err := s.whoIs(c, c.Query("code"), nonce, verifier)
	if err != nil {
		slog.Error("Google sign-in failed", "error", err)
		back(c, invite, "failed")
		return
	}
	if !g.Verified || !goodEmail(g.Email) {
		back(c, invite, "unverified")
		return
	}
	u, problem, err := s.googleUser(c, g, invite)
	if err == nil && problem == "" {
		err = s.startSession(c, u)
	}
	if err != nil {
		slog.Error("Google sign-in failed", "error", err)
		problem = "failed"
	}
	switch {
	case problem != "":
		back(c, invite, problem)
	case invite != "":
		c.Redirect(http.StatusSeeOther, "/join/"+invite)
	default:
		c.Redirect(http.StatusSeeOther, "/")
	}
}

// whoIs trades Google's code for who the person is, and checks that the answer
// was signed by Google, for this server and for this try.
func (s *Server) whoIs(ctx context.Context, code, nonce, verifier string) (*googlePerson, error) {
	p, conf, err := s.askGoogle(ctx)
	if err != nil {
		return nil, err
	}
	ctx = oidc.ClientContext(ctx, googleClient)
	token, err := conf.Exchange(ctx, code, oauth2.VerifierOption(verifier))
	if err != nil {
		return nil, err
	}
	raw, _ := token.Extra("id_token").(string)
	id, err := p.Verifier(&oidc.Config{ClientID: conf.ClientID}).Verify(ctx, raw)
	if err != nil {
		return nil, err
	}
	if subtle.ConstantTimeCompare([]byte(id.Nonce), []byte(nonce)) != 1 {
		return nil, errors.New("the answer belongs to another try")
	}
	var g googlePerson
	if err := id.Claims(&g); err != nil {
		return nil, err
	}
	if g.ID == "" {
		return nil, errors.New("the answer names nobody")
	}
	return &g, nil
}

// googleUser finds or makes the account, or says why it can't.
func (s *Server) googleUser(c *gin.Context, g *googlePerson, invite string) (*db.User, string, error) {
	here := s.signedIn(c)
	u, err := s.Q.GetUserByGoogle(c, g.ID)
	if err == nil {
		if here != nil && here.ID != u.ID {
			return nil, "other", nil
		}
		return &u, "", nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, "", err
	}
	if here != nil {
		if !strings.EqualFold(here.Email, g.Email) {
			return nil, "other", nil
		}
		n, err := s.Q.ConnectGoogle(c, db.ConnectGoogleParams{ID: here.ID, GoogleID: g.ID})
		if err == nil && n == 0 {
			return nil, "other", nil
		}
		return here, "", err
	}
	u, err = s.Q.GetUserByEmail(c, g.Email)
	if err == nil {
		if u.GoogleID != nil { // the address passed to someone else
			return nil, "other", nil
		}
		// Nobody checked this email when the account was made, so someone else
		// may have made it and be waiting inside. The password settles it: the
		// owner knows it, or sets a new one by email, which signs others out.
		return nil, "password", nil
	}
	if !errors.Is(err, pgx.ErrNoRows) {
		return nil, "", err
	}
	if ok, err := s.mayJoin(c, invite); err != nil || !ok {
		return nil, "invite", err
	}
	called, ok := name(g.Name, 60)
	if !ok {
		called, _, _ = strings.Cut(g.Email, "@")
		called = string([]rune(called)[:min(60, len([]rune(called)))])
	}
	u, err = s.Q.CreateGoogleUser(c, db.CreateGoogleUserParams{Email: g.Email, Name: called, GoogleID: g.ID})
	return &u, "", err
}
