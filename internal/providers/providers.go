// Package providers keeps which AI provider and model each team uses. Keys are
// stored encrypted, and leave only for the provider they belong to.
package providers

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/model"
	"github.com/crewhatch/crewhatch/internal/tools"
)

// Custom is any other address that speaks one of the two formats.
const Custom = "custom"

type known struct{ name, format, url, check string }

type Service struct {
	pool  *pgxpool.Pool
	q     *db.Queries
	tools *tools.Service
	known map[string]known
}

func New(pool *pgxpool.Pool, t *tools.Service) *Service {
	return &Service{pool: pool, q: db.New(pool), tools: t, known: map[string]known{
		"anthropic": {"Anthropic", "anthropic", "https://api.anthropic.com", ""},
		"openai":    {"OpenAI", "openai", "https://api.openai.com/v1", ""},
		"google":    {"Google", "openai", "https://generativelanguage.googleapis.com/v1beta/openai", ""},
		// Anyone may read OpenRouter's list of models, so that doesn't test a key.
		"openrouter": {"OpenRouter", "openai", "https://openrouter.ai/api/v1", "/key"},
	}}
}

// CanKeepKeys is false until whoever runs the server set CREWHATCH_SECRET.
func (s *Service) CanKeepKeys() bool { return s.tools.Box() != nil }

func problem(words string) error { return &model.Problem{Message: words} }

func (s *Service) ready(p *db.Provider) (model.Provider, error) {
	out := model.Provider{Name: "Your model server", Format: p.Format, URL: p.Url, HTTP: s.tools.ModelClient()}
	if k, ok := s.known[p.Kind]; ok {
		out.Name = k.name
	}
	if len(p.Secret) > 0 {
		key, err := s.tools.Box().Open(p.ID, p.Secret)
		if err != nil {
			return out, explain(out.Name, err)
		}
		out.Key = key
	}
	return out, nil
}

// ModelFor returns the model a team's bots think with, or the stand-in.
func (s *Service) ModelFor(ctx context.Context, workspace uuid.UUID) (model.Model, error) {
	w, err := s.q.GetChosenModel(ctx, workspace)
	if errors.Is(err, pgx.ErrNoRows) {
		return model.StandIn{}, nil
	}
	if err != nil {
		return nil, err
	}
	p, err := s.ready(&w.Provider)
	if err != nil {
		return nil, err
	}
	return speaking{model.New(p, w.Model), p.Name}, nil
}

// speaking explains trouble on the way to the provider.
type speaking struct {
	model.Model
	provider string
}

func (m speaking) Reply(ctx context.Context, r model.Request) (string, error) {
	text, err := m.Model.Reply(ctx, r)
	return text, explain(m.provider, err)
}

func (s *Service) List(ctx context.Context, workspace uuid.UUID) ([]db.Provider, error) {
	return s.q.ListProviders(ctx, workspace)
}

// What an admin typed. Format and URL only count for a custom one.
type Entry struct{ Kind, Key, Format, URL string }

// Connect saves a provider once it has accepted the key, and returns its models.
func (s *Service) Connect(ctx context.Context, workspace, user uuid.UUID, in Entry) (*db.Provider, []string, error) {
	in.Key = strings.TrimSpace(in.Key)
	k, ok := s.known[in.Kind]
	switch {
	case ok:
		if in.Key == "" {
			return nil, nil, problem("Paste a key from " + k.name + ".")
		}
	case in.Kind == Custom:
		url, err := s.tools.CheckAddress(in.URL)
		if err != nil {
			return nil, nil, err
		}
		if in.Format != "anthropic" && in.Format != "openai" {
			return nil, nil, problem("Choose the format that the server speaks.")
		}
		k = known{format: in.Format, url: strings.TrimRight(url, "/")}
	default:
		return nil, nil, problem("Crewhatch doesn't know that provider.")
	}
	if err := tools.CheckKey(in.Key); err != nil {
		return nil, nil, err
	}
	row := db.SaveProviderParams{ID: uuid.New(), WorkspaceID: workspace, Kind: in.Kind, Format: k.format, Url: k.url, CreatedBy: &user}
	if in.Key != "" {
		if !s.CanKeepKeys() {
			return nil, nil, problem("This server can't keep keys yet. Whoever runs it needs to set CREWHATCH_SECRET first.")
		}
		row.Secret = s.tools.Box().Seal(row.ID, in.Key)
	}
	p, err := s.ready(&db.Provider{ID: row.ID, Kind: row.Kind, Format: row.Format, Url: row.Url, Secret: row.Secret})
	if err != nil {
		return nil, nil, err
	}
	models, err := s.models(ctx, in.Kind, p)
	if err != nil {
		return nil, nil, err
	}
	var saved db.Provider
	err = pgx.BeginFunc(ctx, s.pool, func(tx pgx.Tx) error {
		q := s.q.WithTx(tx)
		if err := q.DropMovedProvider(ctx, db.DropMovedProviderParams{WorkspaceID: workspace, Kind: in.Kind, Url: k.url, Format: k.format}); err != nil {
			return err
		}
		saved, err = q.SaveProvider(ctx, row)
		return err
	})
	return &saved, models, err
}

// Models asks a connected provider what it has now.
func (s *Service) Models(ctx context.Context, workspace, id uuid.UUID) ([]string, error) {
	row, err := s.q.GetProvider(ctx, db.GetProviderParams{ID: id, WorkspaceID: workspace})
	if err != nil {
		return nil, err
	}
	p, err := s.ready(&row)
	if err != nil {
		return nil, err
	}
	return s.models(ctx, row.Kind, p)
}

func (s *Service) models(ctx context.Context, kind string, p model.Provider) ([]string, error) {
	ctx, cancel := context.WithTimeout(ctx, 30*time.Second)
	defer cancel()
	if path := s.known[kind].check; path != "" {
		if err := accepts(ctx, p, path); err != nil {
			return nil, explain(p.Name, err)
		}
	}
	list, err := model.List(ctx, p)
	if err = explain(p.Name, err); err != nil {
		var known *model.Problem
		if !errors.As(err, &known) {
			slog.Warn("a model provider answered in another format", "error", err)
			err = problem(p.Name + " answered, but not with a list of models. Check the address and its format.")
		}
		return nil, err
	}
	out := []string{}
	for _, id := range list {
		if id = strings.TrimPrefix(id, "models/"); id != "" && len(id) <= maxName && len(out) < 2000 {
			out = append(out, id)
		}
	}
	slices.Sort(out)
	return slices.Compact(out), nil
}

const maxName = 200

func accepts(ctx context.Context, p model.Provider, path string) error {
	r, err := http.NewRequestWithContext(ctx, "GET", p.URL+path, nil)
	if err != nil {
		return err
	}
	r.Header.Set("Authorization", "Bearer "+p.Key)
	res, err := p.HTTP.Do(r)
	if err != nil {
		return err
	}
	defer res.Body.Close()
	io.Copy(io.Discard, io.LimitReader(res.Body, 64<<10))
	if res.StatusCode != 200 {
		return model.Refused(p, res.StatusCode)
	}
	return nil
}

// Choose switches a team to a model, once that model has answered.
func (s *Service) Choose(ctx context.Context, workspace, id uuid.UUID, name string) error {
	name = strings.TrimSpace(name)
	if name == "" || len(name) > maxName || strings.ContainsFunc(name, func(r rune) bool { return r <= ' ' || r == 127 }) {
		return problem("Pick a model, or type its exact name.")
	}
	row, err := s.q.GetProvider(ctx, db.GetProviderParams{ID: id, WorkspaceID: workspace})
	if err != nil {
		return err
	}
	p, err := s.ready(&row)
	if err != nil {
		return err
	}
	try, cancel := context.WithTimeout(ctx, 4*time.Minute)
	defer cancel()
	if err := model.Try(try, model.New(p, name)); err != nil {
		return explain(p.Name, err)
	}
	n, err := s.q.ChooseModel(ctx, db.ChooseModelParams{WorkspaceID: workspace, ProviderID: id, Model: name})
	if err == nil && n == 0 {
		return pgx.ErrNoRows
	}
	return err
}

func (s *Service) Remove(ctx context.Context, workspace, id uuid.UUID) error {
	n, err := s.q.DeleteProvider(ctx, db.DeleteProviderParams{ID: id, WorkspaceID: workspace})
	if err == nil && n == 0 {
		return pgx.ErrNoRows
	}
	return err
}

// Chosen returns the provider and model in use, if any.
func (s *Service) Chosen(ctx context.Context, workspace uuid.UUID) (id *uuid.UUID, name string, err error) {
	w, err := s.q.GetChosenModel(ctx, workspace)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "", nil
	}
	if err != nil {
		return nil, "", err
	}
	return &w.Provider.ID, w.Model, nil
}

func explain(name string, err error) error {
	var p *model.Problem
	var m *tools.Mistake
	var web interface{ Timeout() bool } // every error of a failed connection has it
	switch {
	case err == nil, errors.As(err, &p), errors.Is(err, context.Canceled):
		return err
	case errors.As(err, &m):
		return problem(m.Message)
	case errors.Is(err, tools.ErrInside):
		return problem("That address is inside a private network. Whoever runs this server can allow it with CREWHATCH_LOCAL_TOOLS.")
	case errors.Is(err, tools.ErrMoved):
		return problem("That address sends visitors somewhere else. Use the final address.")
	case errors.Is(err, context.DeadlineExceeded):
		return problem(name + " took too long to answer. Try again.")
	case errors.As(err, &web):
		slog.Warn("a model provider couldn't be reached", "error", err)
		return problem(name + " couldn't be reached. Try again in a minute.")
	}
	return err
}
