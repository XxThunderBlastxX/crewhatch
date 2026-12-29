// Package jobs starts coding jobs and passes them to the runner on the
// requester's own computer.
package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/coder/websocket"
	"github.com/coder/websocket/wsjson"
	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/chat"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/hub"
	"github.com/crewhatch/crewhatch/internal/protocol"
)

const (
	maxEvents = 5000
	maxText   = 8000
)

type Service struct {
	Chat *chat.Service

	mu    sync.Mutex
	conns map[uuid.UUID]*conn
}

type conn struct {
	runner db.Runner
	send   chan protocol.Message
	cancel context.CancelFunc
}

func New(c *chat.Service) *Service {
	return &Service{Chat: c, conns: map[uuid.UUID]*conn{}}
}

func (s *Service) Online(runner uuid.UUID) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.conns[runner] != nil
}

// Mistake is something the person can fix, in words for them.
type Mistake struct{ Message string }

func (m *Mistake) Error() string { return m.Message }

func mistake(format string, a ...any) error { return &Mistake{fmt.Sprintf(format, a...)} }

type Ask struct {
	Channel *db.Channel
	Bot     uuid.UUID
	User    uuid.UUID
	Runner  uuid.UUID
	Repo    string
	Agent   string
	Task    string
	// Proposed jobs wait for the requester to press Start. Every job a bot
	// suggests is one, because other people's words can end up in it.
	Proposed bool
	Thread   *uuid.UUID // where it was asked for
}

// Offers returns what a runner said it has.
func Offers(r db.Runner) (agents []protocol.Agent, repos []protocol.Repo) {
	json.Unmarshal(r.Agents, &agents)
	json.Unmarshal(r.Repos, &repos)
	return
}

func (s *Service) Start(ctx context.Context, a Ask) (*chat.Message, error) {
	a.Task = strings.TrimSpace(a.Task)
	if a.Task == "" {
		return nil, mistake("Say what the job should do.")
	}
	if utf8.RuneCountInString(a.Task) > 10000 {
		return nil, mistake("Keep the task under 10,000 characters.")
	}
	r, err := s.Chat.Q.GetRunner(ctx, a.Runner)
	// The rule that a job only runs on the requester's own computer lives here,
	// and every way to start a job goes through this function.
	if err != nil || r.UserID != a.User || r.WorkspaceID != a.Channel.WorkspaceID {
		return nil, mistake("Pick one of your own connected computers.")
	}
	agents, repos := Offers(r)
	if !hasAgent(agents, a.Agent) {
		return nil, mistake("%s doesn't have that coding agent.", r.Name)
	}
	if !hasRepo(repos, a.Repo) {
		return nil, mistake("%s hasn't allowed a repository called %q.", r.Name, a.Repo)
	}
	status := "queued"
	if a.Proposed {
		status = "proposed"
	}
	m, err := s.Chat.Post(ctx, chat.Draft{
		Channel: a.Channel.ID, Bot: &a.Bot, Status: "working", Thread: a.Thread,
		With: func(_ pgx.Tx, q *db.Queries, m db.Message) error {
			_, err := q.CreateJob(ctx, db.CreateJobParams{
				WorkspaceID: a.Channel.WorkspaceID, ChannelID: a.Channel.ID, MessageID: m.ID, RequestedBy: a.User,
				RunnerID: &r.ID, Agent: a.Agent, Repo: a.Repo, Task: a.Task, Status: status,
			})
			return err
		},
	})
	if err != nil {
		return nil, err
	}
	if !a.Proposed {
		s.send(m.Job.Job)
	}
	return m, nil
}

func hasAgent(list []protocol.Agent, id string) bool {
	for _, a := range list {
		if a.ID == id {
			return true
		}
	}
	return false
}

func hasRepo(list []protocol.Repo, name string) bool {
	for _, r := range list {
		if r.Name == name {
			return true
		}
	}
	return false
}

// Approve starts a job a bot proposed. Only the person who asked can.
func (s *Service) Approve(ctx context.Context, job, user uuid.UUID) error {
	j, err := s.Chat.Q.ApproveJob(ctx, db.ApproveJobParams{ID: job, RequestedBy: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return mistake("Only the person who asked can start this job, and only once.")
	}
	if err != nil {
		return err
	}
	if _, err := s.Chat.Update(ctx, j.ChannelID, j.MessageID, "", "working"); err != nil {
		return err
	}
	s.send(j)
	return nil
}

// Stop ends a job. If its computer is away, the job is closed here and the
// runner is told as soon as it is back.
func (s *Service) Stop(ctx context.Context, j db.Job) error {
	if j.Status == "running" && j.RunnerID != nil {
		s.mu.Lock()
		c := s.conns[*j.RunnerID]
		s.mu.Unlock()
		if c != nil {
			c.push(protocol.Message{Type: protocol.JobStop, JobID: j.ID.String()})
			return nil
		}
	}
	return s.finish(ctx, j.ID, protocol.Message{Status: "stopped", Summary: "Stopped before it finished."})
}

func (s *Service) send(j db.Job) {
	if j.RunnerID == nil {
		return
	}
	s.mu.Lock()
	c := s.conns[*j.RunnerID]
	s.mu.Unlock()
	if c != nil {
		c.push(run(j))
	}
}

func run(j db.Job) protocol.Message {
	return protocol.Message{Type: protocol.JobRun, JobID: j.ID.String(), Agent: j.Agent, Repo: j.Repo, Task: j.Task}
}

func (c *conn) push(m protocol.Message) {
	select {
	case c.send <- m:
	default: // stuck: drop it, and it gets everything again when it reconnects
		c.cancel()
	}
}

// Disconnect drops a runner that was removed.
func (s *Service) Disconnect(runner uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if c := s.conns[runner]; c != nil {
		c.cancel()
	}
}

// DisconnectUser drops every runner a person has in a workspace.
func (s *Service) DisconnectUser(workspace, user uuid.UUID) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, c := range s.conns {
		if c.runner.WorkspaceID == workspace && c.runner.UserID == user {
			c.cancel()
		}
	}
}

// Serve talks to one runner until it goes away.
func (s *Service) Serve(ctx context.Context, ws *websocket.Conn, r db.Runner) error {
	ctx, cancel := context.WithCancel(ctx)
	defer cancel()
	ws.SetReadLimit(1 << 20)

	first, stop := context.WithTimeout(ctx, 15*time.Second)
	var hi protocol.Message
	err := wsjson.Read(first, ws, &hi)
	stop()
	if err != nil {
		return err
	}
	if hi.Type != protocol.Hello {
		return errors.New("the first message wasn't hello")
	}
	if hi.Version != protocol.Version {
		wsjson.Write(ctx, ws, protocol.Message{Type: protocol.Refused, Text: "This runner is a different version from the server. Install the one your server offers."})
		return errors.New("runner version doesn't match")
	}
	agents, _ := json.Marshal(append([]protocol.Agent{}, hi.Agents...))
	repos, _ := json.Marshal(append([]protocol.Repo{}, hi.Repos...))
	if err := s.Chat.Q.UpdateRunner(ctx, db.UpdateRunnerParams{ID: r.ID, Agents: agents, Repos: repos}); err != nil {
		return err
	}

	c := &conn{runner: r, send: make(chan protocol.Message, 64), cancel: cancel}
	s.mu.Lock()
	if old := s.conns[r.ID]; old != nil {
		old.cancel()
	}
	s.conns[r.ID] = c
	s.mu.Unlock()
	s.changed(r)
	defer func() {
		s.mu.Lock()
		if s.conns[r.ID] == c {
			delete(s.conns, r.ID)
		}
		s.mu.Unlock()
		s.changed(r)
	}()

	go func() {
		defer cancel()
		ping := time.NewTicker(20 * time.Second)
		defer ping.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case m := <-c.send:
				if wsjson.Write(ctx, ws, m) != nil {
					return
				}
			case <-ping.C:
				pctx, done := context.WithTimeout(ctx, 10*time.Second)
				err := ws.Ping(pctx)
				done()
				if err != nil {
					return
				}
			}
		}
	}()
	if err := s.resume(ctx, c, hi); err != nil {
		return err
	}
	for {
		var m protocol.Message
		if err := wsjson.Read(ctx, ws, &m); err != nil {
			return err
		}
		if err := s.receive(ctx, r, m); err != nil {
			slog.Error("runner message not saved", "runner", r.ID, "type", m.Type, "error", err)
			return err // no confirmation, so the runner sends it again
		}
		if m.ID > 0 {
			c.push(protocol.Message{Type: protocol.Ack, ID: m.ID})
		}
	}
}

// resume lines the server and runner up again after a connection.
func (s *Service) resume(ctx context.Context, c *conn, hi protocol.Message) error {
	has := map[string]bool{}
	for _, id := range hi.Jobs {
		has[id] = true
		job, err := uuid.Parse(id)
		if err != nil {
			continue
		}
		if j, err := s.Chat.Q.GetJob(ctx, job); err == nil && (j.Status == "stopped" || j.Status == "failed") {
			c.push(protocol.Message{Type: protocol.JobStop, JobID: id})
		}
	}
	running, err := s.Chat.Q.ListRunningJobs(ctx, &c.runner.ID)
	if err != nil {
		return err
	}
	for _, j := range running {
		if !has[j.ID.String()] {
			if err := s.finish(ctx, j.ID, protocol.Message{Status: "failed", Summary: "The runner restarted while this job was running. Work it had saved is still on its branch."}); err != nil {
				return err
			}
		}
	}
	queued, err := s.Chat.Q.ListQueuedJobs(ctx, &c.runner.ID)
	if err != nil {
		return err
	}
	for _, j := range queued {
		c.push(run(j))
	}
	return nil
}

func clip(s string, n int) string {
	s = strings.ToValidUTF8(strings.ReplaceAll(s, "\x00", ""), "")
	if len(s) <= n {
		return s
	}
	for n > 0 && !utf8.RuneStart(s[n]) {
		n--
	}
	return s[:n] + "…"
}

func (s *Service) receive(ctx context.Context, r db.Runner, m protocol.Message) error {
	id, err := uuid.Parse(m.JobID)
	if err != nil {
		return nil
	}
	j, err := s.Chat.Q.GetJob(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	if j.RunnerID == nil || *j.RunnerID != r.ID {
		return nil // not this runner's job
	}
	switch m.Type {
	case protocol.JobStarted:
		_, err := s.Chat.Q.StartJob(ctx, db.StartJobParams{ID: id, Branch: clip(m.Branch, 200)})
		if errors.Is(err, pgx.ErrNoRows) {
			return nil // said twice, or stopped in the meantime
		}
		if err != nil {
			return err
		}
		_, err = s.Chat.Update(ctx, j.ChannelID, j.MessageID, "", "working")
		return err
	case protocol.JobEvent:
		if m.N <= 0 || m.N > maxEvents {
			return nil
		}
		e := db.AddJobEventParams{JobID: id, N: int32(m.N), Kind: clip(m.Kind, 20), Text: clip(m.Text, maxText)}
		n, err := s.Chat.Q.AddJobEvent(ctx, e)
		if err != nil || n == 0 {
			return err
		}
		s.Chat.Publish(ctx, j.ChannelID, "job.event", map[string]any{
			"job_id": id, "n": e.N, "kind": e.Kind, "text": e.Text, "created_at": time.Now(),
		})
		return nil
	case protocol.JobFinished:
		if m.Status != "done" && m.Status != "stopped" {
			m.Status = "failed"
		}
		return s.finish(ctx, id, m)
	}
	return nil
}

func (s *Service) finish(ctx context.Context, id uuid.UUID, m protocol.Message) error {
	j, err := s.Chat.Q.FinishJob(ctx, db.FinishJobParams{
		ID: id, Status: m.Status, Summary: clip(m.Summary, maxText), Diffstat: clip(m.Diffstat, maxText), Branch: clip(m.Branch, 200),
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	status := "done"
	if m.Status == "failed" {
		status = "error"
	}
	card, err := s.Chat.Update(ctx, j.ChannelID, j.MessageID, "", status)
	if err == nil && m.Status != "stopped" {
		s.Chat.Notify(ctx, &card.Message, chat.Ended, j.RequestedBy)
	}
	return err
}

// changed tells the owner's tabs to look at their computers again.
func (s *Service) changed(r db.Runner) {
	s.Chat.Hub.Publish(r.WorkspaceID, []uuid.UUID{r.UserID}, hub.Event{Type: "runners", Data: map[string]any{"runner_id": r.ID}})
}
