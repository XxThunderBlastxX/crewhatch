package tools

import (
	"context"
	"encoding/json"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"github.com/crewhatch/crewhatch/internal/db"
)

// New connection details, as an admin typed them.
type Address struct{ Name, URL, Header, Key string }

func (s *Service) target(c *db.Connection) (*target, error) {
	t := &target{url: c.Url, header: c.Header}
	if len(c.Secret) > 0 {
		key, err := s.box.Open(c.ID, c.Secret)
		if err != nil {
			return nil, err
		}
		t.key = key
	}
	return t, nil
}

func CheckKey(key string) error {
	if len(key) > 8000 || strings.ContainsFunc(key, func(r rune) bool { return r < ' ' || r > '~' }) {
		return mistake("That key holds characters a key can't have. Copy it again.")
	}
	return nil
}

// CheckAddress returns a tidy address that people may connect to.
func (s *Service) CheckAddress(raw string) (string, error) { return s.net.checkAddress(raw) }

// Box is nil when the server can't keep keys.
func (s *Service) Box() *Box { return s.box }

// ModelClient reaches AI providers with the same guard as tool servers: nothing
// inside the private network unless it was allowed, and no redirects.
func (s *Service) ModelClient() *http.Client { return s.net.models }

// Connect saves a tool server, but only once it has answered.
func (s *Service) Connect(ctx context.Context, workspace, user uuid.UUID, a Address) (*db.Connection, error) {
	a.Key, a.Header = strings.TrimSpace(a.Key), strings.TrimSpace(a.Header)
	url, err := s.CheckAddress(a.URL)
	if err != nil {
		return nil, err
	}
	if a.Header != "" && !headerName.MatchString(a.Header) {
		return nil, mistake("A header name can only hold letters, numbers and dashes.")
	}
	if err := CheckKey(a.Key); err != nil {
		return nil, err
	}
	id := uuid.New()
	var secret []byte
	if a.Key != "" {
		if s.box == nil {
			return nil, mistake("This server can't keep keys yet. Whoever runs it needs to set CREWHATCH_SECRET first.")
		}
		secret = s.box.Seal(id, a.Key)
	}
	actions, err := s.net.list(ctx, target{url, a.Header, a.Key})
	if err != nil {
		return nil, err
	}
	saved, err := json.Marshal(actions)
	if err != nil {
		return nil, err
	}
	c, err := s.Chat.Q.CreateConnection(ctx, db.CreateConnectionParams{
		ID: id, WorkspaceID: workspace, Name: a.Name, Url: url, Header: a.Header, Secret: secret, Tools: saved, CreatedBy: &user,
	})
	return &c, err
}

// Check asks a tool server again what it can do. Until then bots keep the
// descriptions an admin saw, so a server can't quietly change what one means.
func (s *Service) Check(ctx context.Context, c *db.Connection) error {
	t, err := s.target(c)
	var actions []Action
	if err == nil {
		actions, err = s.net.list(ctx, *t)
	}
	if err != nil {
		if _, e := s.Chat.Q.SetConnectionProblem(ctx, db.SetConnectionProblemParams{ID: c.ID, Problem: forPeople(err)}); e != nil {
			return e
		}
		return err
	}
	saved, err := json.Marshal(actions)
	if err != nil {
		return err
	}
	return s.Chat.Q.SetConnectionTools(ctx, db.SetConnectionToolsParams{ID: c.ID, Tools: saved})
}
