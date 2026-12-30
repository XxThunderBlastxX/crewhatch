package api

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"time"

	"github.com/gin-gonic/gin"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/crewhatch/crewhatch/internal/auth"
	"github.com/crewhatch/crewhatch/internal/config"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/mail"
)

func (s *Server) send(to, subject, body string) {
	c := s.Config
	m := mail.Server{Host: c.SMTPHost, User: c.SMTPUser, Password: c.SMTPPassword, From: c.MailFrom}
	if err := m.Send(context.Background(), to, subject, body); err != nil {
		slog.Error("couldn't send an email. Check the CREWHATCH_SMTP settings", "error", err)
	}
}

func newReset(ctx context.Context, q *db.Queries, cfg *config.Config, u *db.User, last time.Duration) (string, error) {
	token, hash := auth.NewToken()
	err := q.CreateReset(ctx, db.CreateResetParams{TokenHash: hash, UserID: u.ID, ExpiresAt: time.Now().Add(last)})
	// Browsers keep what follows # to themselves, so the token stays out of logs.
	return cfg.PublicURL + "/reset#" + token, err
}

// ResetLink makes a link for whoever runs the server to pass on. Admins of a
// team can't make one: it opens the person's private chats and other teams too.
func ResetLink(ctx context.Context, cfg *config.Config, email string) (string, error) {
	pool, err := pgxpool.New(ctx, cfg.DatabaseURL)
	if err != nil {
		return "", err
	}
	defer pool.Close()
	q := db.New(pool)
	u, err := q.GetUserByEmail(ctx, strings.TrimSpace(email))
	if errors.Is(err, pgx.ErrNoRows) {
		return "", fmt.Errorf("nobody here has the email %s", email)
	}
	if err != nil {
		return "", err
	}
	return newReset(ctx, q, cfg, &u, 24*time.Hour)
}

func (s *Server) forgot(c *gin.Context) {
	var in struct{ Email string }
	if !read(c, &in) || s.slowDown(c, "") {
		return
	}
	if s.Config.SMTPHost == "" {
		refuse(c, 400, "This server can't send email. Ask whoever runs it for a reset link.")
		return
	}
	in.Email = strings.TrimSpace(in.Email)
	if !goodEmail(in.Email) {
		refuse(c, 400, "Enter a valid email address.")
		return
	}
	// Counted the same for emails without an account, so it tells nothing.
	if !s.perReset.Allow(strings.ToLower(in.Email)) {
		refuse(c, 429, "Too many tries for this email. Look in your inbox and spam folder, or try again in an hour.")
		return
	}
	// The answer never waits for the lookup, so neither its words nor its timing
	// show who has an account.
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		u, err := s.Q.GetUserByEmail(ctx, in.Email)
		if errors.Is(err, pgx.ErrNoRows) {
			return
		}
		var link string
		if err == nil {
			link, err = newReset(ctx, s.Q, s.Config, &u, time.Hour)
		}
		if err != nil {
			slog.Error("couldn't make a reset link", "error", err)
			return
		}
		// No name in here: whoever signed up could have typed anything as one.
		s.send(u.Email, "Choose a new Crewhatch password", "Someone asked to choose a new password for your Crewhatch account.\n\n"+
			"Open this link to do it. It works once, for one hour:\n"+link+"\n\n"+
			"If it wasn't you, ignore this email. Your password stays the same.\n")
	}()
	c.Status(204)
}

func (s *Server) reset(c *gin.Context) {
	var in struct{ Token, Password string }
	if !read(c, &in) || s.slowDown(c, "") || !goodPassword(c, in.Password) {
		return
	}
	hash := auth.HashPassword(in.Password)
	var u db.User
	err := pgx.BeginFunc(c, s.Chat.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		id, err := q.UseReset(c, auth.Hash(in.Token))
		if err != nil {
			return err
		}
		if u, err = q.SetPassword(c, db.SetPasswordParams{ID: id, PasswordHash: hash}); err != nil {
			return err
		}
		return q.SignOutEverywhere(c, id)
	})
	if errors.Is(err, pgx.ErrNoRows) {
		refuse(c, 404, "This link has expired or was used already. Ask for a new one.")
		return
	}
	if err == nil {
		s.Hub.KickEverywhere(u.ID)
		err = s.startSession(c, &u)
	}
	if err != nil {
		fail(c, err)
		return
	}
	if s.Config.SMTPHost != "" {
		go s.send(u.Email, "Your Crewhatch password was changed", "The password of your Crewhatch account was just changed, and every other browser was signed out.\n\n"+
			"If it wasn't you, choose a new one now:\n"+s.Config.PublicURL+"/forgot\n")
	}
	c.Status(204)
}
