package api

import (
	"context"
	"errors"
	"net/http"
	"net/mail"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/auth"
	"github.com/crewhatch/crewhatch/internal/db"
)

const sessionFor = 30 * 24 * time.Hour

// The __Host- prefix makes browsers insist on HTTPS and on this exact host.
func (s *Server) cookieName() string {
	if s.Config.Secure() {
		return "__Host-crewhatch"
	}
	return "crewhatch"
}

func (s *Server) setCookie(c *gin.Context, value string, age time.Duration) {
	http.SetCookie(c.Writer, &http.Cookie{
		Name: s.cookieName(), Value: value, Path: "/", MaxAge: int(age.Seconds()),
		HttpOnly: true, Secure: s.Config.Secure(), SameSite: http.SameSiteLaxMode,
	})
}

func (s *Server) needUser(c *gin.Context) {
	token, err := c.Cookie(s.cookieName())
	if err != nil || token == "" {
		refuse(c, 401, "Sign in first.")
		return
	}
	u, err := s.Q.GetSessionUser(c, auth.Hash(token))
	if errors.Is(err, pgx.ErrNoRows) {
		refuse(c, 401, "Sign in first.")
		return
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.Set("user", &u)
}

func (s *Server) startSession(c *gin.Context, u *db.User) error {
	token, hash := auth.NewToken()
	if err := s.Q.CreateSession(c, db.CreateSessionParams{TokenHash: hash, UserID: u.ID, ExpiresAt: time.Now().Add(sessionFor)}); err != nil {
		return err
	}
	s.setCookie(c, token, sessionFor)
	return nil
}

func name(s string, max int) (string, bool) {
	s = strings.Join(strings.Fields(s), " ")
	return s, s != "" && utf8.RuneCountInString(s) <= max
}

func (s *Server) slowDown(c *gin.Context, account string) bool {
	if !s.perAddress.Allow(c.ClientIP()) || account != "" && !s.perAccount.Allow(strings.ToLower(account)) {
		refuse(c, 429, "Too many tries. Wait ten minutes and try again.")
		return true
	}
	return false
}

func goodPassword(c *gin.Context, password string) bool {
	if n := utf8.RuneCountInString(password); n < 10 || n > 200 {
		refuse(c, 400, "Use a password of 10 to 200 characters.")
		return false
	}
	return true
}

func goodEmail(email string) bool {
	a, err := mail.ParseAddress(email)
	return err == nil && a.Address == email && len(email) <= 254
}

// mayJoin reports whether someone new can make an account here.
func (s *Server) mayJoin(ctx context.Context, invite string) (bool, error) {
	if s.Config.Signup != "invite" {
		return true, nil
	}
	if n, err := s.Q.CountUsers(ctx); err != nil || n == 0 {
		return err == nil, err
	}
	_, err := s.Q.GetInvite(ctx, auth.Hash(invite))
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}

// signInOptions tells the sign-in screens what this server can do, and everyone
// where its source code is.
func (s *Server) signInOptions(c *gin.Context) {
	c.JSON(200, gin.H{"google": s.Config.GoogleID != "", "mail": s.Config.SMTPHost != "", "source": s.Config.Source})
}

func (s *Server) signup(c *gin.Context) {
	var in struct{ Name, Email, Password, Invite string }
	if !read(c, &in) || s.slowDown(c, "") {
		return
	}
	var ok bool
	if in.Name, ok = name(in.Name, 60); !ok {
		refuse(c, 400, "Enter your name, up to 60 characters.")
		return
	}
	in.Email = strings.TrimSpace(in.Email)
	if !goodEmail(in.Email) {
		refuse(c, 400, "Enter a valid email address.")
		return
	}
	if !goodPassword(c, in.Password) {
		return
	}
	if ok, err := s.mayJoin(c, in.Invite); err != nil {
		fail(c, err)
		return
	} else if !ok {
		refuse(c, 403, "This server is invite only. Open the invite link a teammate sent you.")
		return
	}
	u, err := s.Q.CreateUser(c, db.CreateUserParams{Email: in.Email, Name: in.Name, PasswordHash: auth.HashPassword(in.Password)})
	if taken(err) {
		refuse(c, 409, "That email already has an account. Sign in instead.")
		return
	}
	if err == nil {
		err = s.startSession(c, &u)
	}
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(201, gin.H{"id": u.ID})
}

func (s *Server) login(c *gin.Context) {
	var in struct{ Email, Password string }
	if !read(c, &in) || s.slowDown(c, in.Email) {
		return
	}
	u, err := s.Q.GetUserByEmail(c, strings.TrimSpace(in.Email))
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		fail(c, err)
		return
	}
	good := false
	if err == nil && u.PasswordHash != "" {
		good, _ = auth.CheckPassword(in.Password, u.PasswordHash)
	} else {
		auth.Decoy(in.Password)
	}
	if !good {
		refuse(c, 401, "That email and password don't match.")
		return
	}
	if err := s.startSession(c, &u); err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"id": u.ID})
}

func (s *Server) logout(c *gin.Context) {
	if token, err := c.Cookie(s.cookieName()); err == nil {
		if err := s.Q.DeleteSession(c, auth.Hash(token)); err != nil {
			fail(c, err)
			return
		}
	}
	s.setCookie(c, "", -time.Second)
	c.Status(204)
}

func (s *Server) me(c *gin.Context) {
	list, err := s.Q.ListWorkspacesForUser(c, me(c).ID)
	if err != nil {
		fail(c, err)
		return
	}
	u := me(c)
	c.JSON(200, gin.H{"id": u.ID, "name": u.Name, "email": u.Email, "workspaces": list})
}
