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

// Choice is the coding agent for a job and what it thinks with. An empty model
// or effort is the agent's own default.
type Choice struct {
	Agent  string `json:"agent"`
	Model  string `json:"model"`
	Effort string `json:"effort"`
}

type Ask struct {
	Channel *db.Channel
	Bot     uuid.UUID
	User    uuid.UUID
	Runner  uuid.UUID
	Repo    string
	Choice
	Task string
	// Proposed jobs wait for the requester to press Start. Every job a bot
	// suggests is one, because other people's words can end up in it.
	Proposed bool
	Thread   *uuid.UUID // where it was asked for
}

// Agents returns every coding agent a runner found, also those that can't be
// used yet.
func Agents(r db.Runner) (agents []protocol.Agent) {
	json.Unmarshal(r.Agents, &agents)
	return
}

// Offers returns what can be used on a runner's computer.
func Offers(r db.Runner) (agents []protocol.Agent, repos []protocol.Repo) {
	for _, a := range Agents(r) {
		if a.Problem == "" {
			agents = append(agents, a)
		}
	}
	json.Unmarshal(r.Repos, &repos)
	return
}

// check says in words for the person what is wrong with a choice.
func (c Choice) check(r db.Runner) error {
	for _, a := range Agents(r) {
		switch {
		case a.ID != c.Agent:
			continue
		case a.Problem != "":
			return mistake("%s can't be used on %s. %s Then restart the runner.", a.Name, r.Name, a.Problem)
		case !a.Offers(c.Model, c.Effort):
			return mistake("%s on %s doesn't offer that model or effort. Pick another.", a.Name, r.Name)
		}
		return nil
	}
	return mistake("%s doesn't have that coding agent.", r.Name)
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
	_, repos := Offers(r)
	if err := a.Choice.check(r); err != nil {
		return nil, err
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
				RunnerID: &r.ID, Agent: a.Agent, Model: a.Model, Effort: a.Effort, Repo: a.Repo, Task: a.Task, Status: status,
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

func hasRepo(list []protocol.Repo, name string) bool {
	for _, r := range list {
		if r.Name == name {
			return true
		}
	}
	return false
}

// Approve starts a job a bot proposed. Only the person who asked can, and they
// can pick another agent or model than the one proposed.
func (s *Service) Approve(ctx context.Context, j db.Job, user uuid.UUID, c *Choice) error {
	notTheirs := mistake("Only the person who asked can start this job, and only once.")
	if j.RequestedBy != user || j.Status != "proposed" {
		return notTheirs
	}
	if j.RunnerID == nil {
		return mistake("The computer for this job was removed. Ask for the job again.")
	}
	r, err := s.Chat.Q.GetRunner(ctx, *j.RunnerID)
	if err != nil {
		return err
	}
	if c == nil || *c == (Choice{}) {
		c = &Choice{j.Agent, j.Model, j.Effort}
	}
	if err := c.check(r); err != nil {
		return err
	}
	j, err = s.Chat.Q.ApproveJob(ctx, db.ApproveJobParams{ID: j.ID, RequestedBy: user, Agent: c.Agent, Model: c.Model, Effort: c.Effort})
	if errors.Is(err, pgx.ErrNoRows) {
		return notTheirs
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
	if j.RunnerID != nil && j.Status != "proposed" {
		s.mu.Lock()
		c := s.conns[*j.RunnerID]
		s.mu.Unlock()
		if c != nil {
			// Also for one that waits its turn there, or it would still run.
			c.push(protocol.Message{Type: protocol.JobStop, JobID: j.ID.String()})
			if j.Status == "running" {
				return nil
			}
		}
	}
	why := "Stopped before it finished."
	switch j.Status {
	case "proposed":
		why = "Declined, so nothing ran."
	case "queued":
		why = "Stopped before it started."
	}
	return s.finish(ctx, j.ID, protocol.Message{Status: "stopped", Summary: why}, true)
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
	return protocol.Message{Type: protocol.JobRun, JobID: j.ID.String(), Agent: j.Agent, Model: j.Model, Effort: j.Effort, Repo: j.Repo, Task: j.Task}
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
			if err := s.finish(ctx, j.ID, protocol.Message{Status: "failed", Summary: "The runner restarted while this job was running. Work it had saved is still on its branch."}, true); err != nil {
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
		return s.finish(ctx, id, m, false)
	}
	return nil
}

// finish closes a job. Set keepBranch when the runner hasn't said what is left.
func (s *Service) finish(ctx context.Context, id uuid.UUID, m protocol.Message, keepBranch bool) error {
	j, err := s.Chat.Q.FinishJob(ctx, db.FinishJobParams{
		ID: id, Status: m.Status, Summary: clip(m.Summary, maxText), Diffstat: clip(m.Diffstat, maxText), Branch: clip(m.Branch, 200), KeepBranch: keepBranch,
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
