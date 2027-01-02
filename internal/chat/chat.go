// Package chat stores messages and tells the right people about them.
package chat

import (
	"context"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"sync"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/hub"
)

// Message is a message as browsers see it.
type Message struct {
	db.Message
	Job    *Job         `json:"job,omitempty"`
	Action *db.ToolCall `json:"action,omitempty"`
	// Task is what a person's message set off, Request is one bot asking
	// another, and Notes are what a bot saved to memory in this message.
	Task    *db.Task       `json:"task,omitempty"`
	Request *db.BotRequest `json:"request,omitempty"`
	Notes   []db.Note      `json:"notes,omitempty"`
	Files   []db.File      `json:"files,omitempty"`
	// Used is what a bot really read with its tools for this message. Untooled
	// is set when it gives a link and no tool stands behind the message, so a
	// source the model made up doesn't look like one it read.
	Used     []Used `json:"used,omitempty"`
	Untooled bool   `json:"untooled,omitempty"`
	// Thread is set on a message people replied to.
	Thread *db.ListThreadsForMessagesRow `json:"thread,omitempty"`
}

// Used is one tool, and how often it worked and didn't.
type Used struct {
	Source string `json:"source"`
	Done   int64  `json:"done"`
	Failed int64  `json:"failed"`
}

func worked(used []Used) bool {
	return slices.ContainsFunc(used, func(u Used) bool { return u.Done > 0 })
}

var link = regexp.MustCompile(`(?i)\bhttps?://`)

// Job is the coding job a message carries.
type Job struct {
	db.Job
	RunnerName string `json:"runner_name"`
}

type Service struct {
	Pool  *pgxpool.Pool
	Q     *db.Queries
	Hub   *hub.Hub
	locks sync.Map // channel id to *sync.Mutex
}

func New(pool *pgxpool.Pool, h *hub.Hub) *Service {
	return &Service{Pool: pool, Q: db.New(pool), Hub: h}
}

// inChannel runs fn in a transaction with the next change number, then publishes
// the message fn returns. The lock keeps events in the same order as their
// numbers, so a client that has seen number 7 has also been sent 6.
func (s *Service) inChannel(ctx context.Context, channel uuid.UUID, fn func(tx pgx.Tx, q *db.Queries, rev int64) (*db.Message, error)) (*Message, error) {
	l, _ := s.locks.LoadOrStore(channel, &sync.Mutex{})
	mu := l.(*sync.Mutex)
	mu.Lock()
	defer mu.Unlock()
	var m *db.Message
	err := pgx.BeginFunc(ctx, s.Pool, func(tx pgx.Tx) error {
		q := s.Q.WithTx(tx)
		rev, err := q.BumpChannel(ctx, channel)
		if err != nil {
			return err
		}
		m, err = fn(tx, q, rev)
		return err
	})
	if err != nil {
		return nil, err
	}
	views, err := s.Views(ctx, []db.Message{*m})
	if err != nil {
		return nil, err
	}
	s.Publish(ctx, channel, "message", views[0])
	return &views[0], nil
}

type Draft struct {
	Channel  uuid.UUID
	User     *uuid.UUID
	Bot      *uuid.UUID
	Body     string
	Status   string
	ClientID *string
	Thread   *uuid.UUID // the message whose thread this belongs in
	// With runs in the same transaction, so a message and the work it starts
	// are saved together or not at all.
	With func(tx pgx.Tx, q *db.Queries, m db.Message) error
}

func (s *Service) Post(ctx context.Context, d Draft) (*Message, error) {
	if d.Status == "" {
		d.Status = "done"
	}
	posted, err := s.inChannel(ctx, d.Channel, func(tx pgx.Tx, q *db.Queries, rev int64) (*db.Message, error) {
		m, err := q.InsertMessage(ctx, db.InsertMessageParams{
			ChannelID: d.Channel, Rev: rev, UserID: d.User, BotID: d.Bot, Body: d.Body, Status: d.Status, ClientID: d.ClientID, ThreadID: d.Thread,
		})
		if err != nil {
			return nil, err
		}
		if d.With != nil {
			if err := d.With(tx, q, m); err != nil {
				return nil, err
			}
		}
		return &m, nil
	})
	if err == nil && d.Thread != nil {
		// Where the thread started shows how many replies there are.
		if err := s.Touch(ctx, d.Channel, *d.Thread); err != nil {
			slog.Error("a thread's first message wasn't updated", "error", err)
		}
	}
	return posted, err
}

func (s *Service) Update(ctx context.Context, channel, id uuid.UUID, body, status string) (*Message, error) {
	return s.inChannel(ctx, channel, func(_ pgx.Tx, q *db.Queries, rev int64) (*db.Message, error) {
		m, err := q.UpdateMessage(ctx, db.UpdateMessageParams{ID: id, Body: body, Status: status, Rev: rev})
		return &m, err
	})
}

// Touch sends a message again because something it carries changed.
func (s *Service) Touch(ctx context.Context, channel, id uuid.UUID) error {
	_, err := s.inChannel(ctx, channel, func(_ pgx.Tx, q *db.Queries, rev int64) (*db.Message, error) {
		m, err := q.TouchMessage(ctx, db.TouchMessageParams{ID: id, Rev: rev})
		return &m, err
	})
	return err
}

// Views adds what a message carries: a coding job, a tool action, a request
// and so on.
func (s *Service) Views(ctx context.Context, list []db.Message) ([]Message, error) {
	out := make([]Message, len(list))
	var ids, people []uuid.UUID
	at := map[uuid.UUID]int{}
	for i, m := range list {
		out[i].Message = m
		at[m.ID] = i
		if m.BotID != nil {
			ids = append(ids, m.ID)
		} else {
			people = append(people, m.ID)
		}
	}
	if len(list) == 0 {
		return out, nil
	}
	everyone := append(slices.Clone(ids), people...)
	threads, err := s.Q.ListThreadsForMessages(ctx, everyone)
	if err != nil {
		return nil, err
	}
	for i, t := range threads {
		out[at[t.ThreadID]].Thread = &threads[i]
	}
	files, err := s.Q.ListFilesForMessages(ctx, everyone)
	if err != nil {
		return nil, err
	}
	for _, f := range files {
		m := &out[at[*f.MessageID]]
		m.Files = append(m.Files, f)
	}
	if len(people) > 0 {
		tasks, err := s.Q.ListTasksForMessages(ctx, people)
		if err != nil {
			return nil, err
		}
		for i, t := range tasks {
			out[at[t.MessageID]].Task = &tasks[i]
		}
	}
	if len(ids) == 0 {
		return out, nil
	}
	jobs, err := s.Q.ListJobsForMessages(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, j := range jobs {
		v := &Job{Job: j}
		if j.RunnerID != nil {
			if r, err := s.Q.GetRunner(ctx, *j.RunnerID); err == nil {
				v.RunnerName = r.Name
			}
		}
		out[at[j.MessageID]].Job = v
	}
	actions, err := s.Q.ListToolCallsForMessages(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i, a := range actions {
		out[at[*a.MessageID]].Action = &actions[i]
	}
	requests, err := s.Q.ListRequestsForMessages(ctx, ids)
	if err != nil {
		return nil, err
	}
	for i, r := range requests {
		out[at[r.MessageID]].Request = &requests[i]
	}
	notes, err := s.Q.ListNotesForMessages(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, n := range notes {
		m := &out[at[*n.SourceID]]
		m.Notes = append(m.Notes, n)
	}
	lookups, err := s.Q.ListLookupsForMessages(ctx, ids)
	if err != nil {
		return nil, err
	}
	for _, l := range lookups {
		m := &out[at[l.ReplyID]]
		m.Used = append(m.Used, Used{l.Source, l.Done, l.Failed})
	}
	var links []uuid.UUID
	for _, id := range ids {
		m := &out[at[id]]
		if m.Status != "working" && !worked(m.Used) && (link.MatchString(m.Body) || m.Request != nil && link.MatchString(m.Request.Answer)) {
			links = append(links, id)
		}
	}
	if len(links) == 0 {
		return out, nil
	}
	without, err := s.Q.ListMessagesWithoutTools(ctx, links)
	if err != nil {
		return nil, err
	}
	for _, id := range without {
		out[at[id]].Untooled = true
	}
	return out, nil
}

// Publish sends an event to everyone who may see the channel.
func (s *Service) Publish(ctx context.Context, channel uuid.UUID, kind string, data any) {
	c, err := s.Q.GetChannel(ctx, channel)
	if err != nil {
		return
	}
	users, err := s.Q.ListChannelViewers(ctx, channel)
	if err != nil {
		return
	}
	if users == nil { // nil would mean everyone
		users = []uuid.UUID{}
	}
	s.Hub.Publish(c.WorkspaceID, users, hub.Event{Type: kind, Data: data})
}

// ErrNotFound covers both "doesn't exist" and "not yours to see", so an answer
// never confirms that a private channel exists.
var ErrNotFound = errors.New("not found")

// Visible returns the channel if this person may see it.
func (s *Service) Visible(ctx context.Context, user, channel uuid.UUID) (*db.Channel, error) {
	c, err := s.Q.GetVisibleChannel(ctx, db.GetVisibleChannelParams{UserID: user, ChannelID: channel})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, ErrNotFound
	}
	return &c, err
}
