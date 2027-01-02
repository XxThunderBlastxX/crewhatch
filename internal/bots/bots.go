// Package bots makes bots answer.
package bots

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"
	"github.com/riverqueue/river"
	"github.com/riverqueue/river/riverdriver/riverpgxv5"

	"github.com/crewhatch/crewhatch/internal/chat"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/jobs"
	"github.com/crewhatch/crewhatch/internal/model"
	"github.com/crewhatch/crewhatch/internal/roles"
	"github.com/crewhatch/crewhatch/internal/tools"
)

const (
	history    = 40 // messages a bot reads before it answers
	maxAnswers = 4  // bots that answer one message
)

type Engine struct {
	Chat    *chat.Service
	Jobs    *jobs.Service
	Tools   *tools.Service
	Catalog *roles.Catalog
	// ModelFor finds the model a team's bots think with.
	ModelFor func(ctx context.Context, workspace uuid.UUID) (model.Model, error)
	semantic *semanticMemory
	queue    *river.Client[pgx.Tx]

	mu   sync.Mutex
	live map[uuid.UUID]live // by the message each turn is written to
}

// ReplyArgs is a bot's turn to answer. It is saved in the database with the
// message, so a restart doesn't lose it.
type ReplyArgs struct {
	Reply uuid.UUID `json:"reply"` // the bot's empty message, already in the chat
	// To is the message it answers. When the bot carries on after a person
	// approved an action, it is that action's card.
	To uuid.UUID `json:"to"`
}

func (ReplyArgs) Kind() string { return "bot_reply" }

type worker struct {
	river.WorkerDefaults[ReplyArgs]
	e *Engine
}

func (w *worker) Timeout(*river.Job[ReplyArgs]) time.Duration { return taskTime + time.Minute }

func (w *worker) Work(ctx context.Context, job *river.Job[ReplyArgs]) error {
	err := w.e.answer(ctx, job.Args)
	if err != nil && job.Attempt >= job.MaxAttempts {
		w.e.fail(context.WithoutCancel(ctx), job.Args.Reply, "", err)
	}
	return err
}

// ActionArgs is an approved action waiting to run.
type ActionArgs struct {
	Call uuid.UUID `json:"call"`
}

func (ActionArgs) Kind() string { return "tool_action" }

type actionWorker struct {
	river.WorkerDefaults[ActionArgs]
	e *Engine
}

func (w *actionWorker) Timeout(*river.Job[ActionArgs]) time.Duration { return 2 * time.Minute }

func (w *actionWorker) Work(ctx context.Context, job *river.Job[ActionArgs]) error {
	return w.e.Tools.RunApproved(ctx, job.Args.Call)
}

func New(c *chat.Service, j *jobs.Service, t *tools.Service, cat *roles.Catalog, modelFor func(context.Context, uuid.UUID) (model.Model, error)) (*Engine, error) {
	e := &Engine{Chat: c, Jobs: j, Tools: t, Catalog: cat, ModelFor: modelFor, live: map[uuid.UUID]live{}}
	t.Settled = e.carryOn
	t.Enqueue = func(ctx context.Context, tx pgx.Tx, call uuid.UUID) error {
		// Safe to try again: only the first try finds the action waiting to run.
		_, err := e.queue.InsertTx(ctx, tx, ActionArgs{Call: call}, nil)
		return err
	}
	workers := river.NewWorkers()
	river.AddWorker(workers, &worker{e: e})
	river.AddWorker(workers, &actionWorker{e: e})
	q, err := river.NewClient(riverpgxv5.New(c.Pool), &river.Config{
		Queues:               map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 20}},
		Workers:              workers,
		MaxAttempts:          3,
		RescueStuckJobsAfter: taskTime + 2*time.Minute,
		Logger:               slog.New(slog.DiscardHandler),
	})
	e.queue = q
	return e, err
}

func (e *Engine) Run(ctx context.Context) error {
	if err := e.closeInterrupted(ctx); err != nil {
		return err
	}
	return e.queue.Start(ctx)
}

func (e *Engine) Stop(ctx context.Context) error { return e.queue.Stop(ctx) }

var mention = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_@.])@([\p{L}\p{N}_]+)`)

// Mentioned returns the bots tagged in a message, in the order they're tagged.
func Mentioned(body string, list []db.Bot) []db.Bot {
	var out []db.Bot
	seen := map[uuid.UUID]bool{}
	for _, m := range mention.FindAllStringSubmatch(chat.WithoutCode(body), -1) {
		for _, b := range list {
			if strings.EqualFold(b.Handle, m[1]) && !seen[b.ID] {
				seen[b.ID] = true
				out = append(out, b)
			}
		}
	}
	return out
}

// Wake lets the right bots answer a person's message: the ones tagged, or the
// bot in a direct message. Only people's messages come through here, so bots
// can't set each other off by talking. They ask each other with a tool instead,
// which has limits.
func (e *Engine) Wake(ctx context.Context, c *db.Channel, m *chat.Message) error {
	all, err := e.Chat.Q.ListBots(ctx, c.WorkspaceID)
	if err != nil {
		return err
	}
	who := Mentioned(m.Body, all)
	if c.Kind == "dm" {
		// Tagging someone else in a private chat doesn't bring them in.
		if who, err = e.Chat.Q.ListChannelBots(ctx, c.ID); err != nil {
			return err
		}
	}
	if len(who) > maxAnswers {
		who = who[:maxAnswers]
	}
	var task db.Task
	for i, b := range who {
		_, err := e.Chat.Post(ctx, chat.Draft{
			Channel: c.ID, Bot: &b.ID, Status: "working", Thread: m.ThreadID,
			With: func(tx pgx.Tx, q *db.Queries, reply db.Message) (err error) {
				if i == 0 {
					task, err = q.CreateTask(ctx, db.CreateTaskParams{
						WorkspaceID: c.WorkspaceID, ChannelID: c.ID, MessageID: m.ID, RequestedBy: *m.UserID, Deadline: time.Now().Add(taskTime),
					})
					if err != nil {
						return err
					}
				}
				if err = q.AddTaskReply(ctx, db.AddTaskReplyParams{ReplyID: reply.ID, TaskID: task.ID}); err != nil {
					return err
				}
				_, err = e.queue.InsertTx(ctx, tx, ReplyArgs{Reply: reply.ID, To: m.ID}, nil)
				return err
			},
		})
		if err != nil {
			return err
		}
	}
	if len(who) == 0 {
		return nil
	}
	return e.Chat.Touch(ctx, c.ID, m.ID) // it has a Stop button now
}

func (e *Engine) answer(ctx context.Context, a ReplyArgs) error {
	reply, err := e.Chat.Q.GetMessage(ctx, a.Reply)
	if errors.Is(err, pgx.ErrNoRows) || (err == nil && (reply.Status != "working" || reply.BotID == nil)) {
		return nil
	}
	if err != nil {
		return err
	}
	to, err := e.Chat.Q.GetMessage(ctx, a.To)
	if err != nil {
		return err
	}
	bot, err := e.Chat.Q.GetBot(ctx, *reply.BotID)
	if err != nil {
		return err
	}
	channel, err := e.Chat.Q.GetChannel(ctx, reply.ChannelID)
	if err != nil {
		return err
	}
	role := e.Catalog.Role(bot.RoleID)
	if role == nil {
		e.fail(ctx, reply.ID, "", &model.Problem{Message: "This role is no longer part of Crewhatch."})
		return nil
	}
	task, err := e.Chat.Q.GetTaskOfReply(ctx, reply.ID)
	if errors.Is(err, pgx.ErrNoRows) {
		e.fail(ctx, reply.ID, "", &model.Problem{Message: "This server was updated before I could answer. Ask me again."})
		return nil
	}
	if err != nil {
		return err
	}
	// A tool may already have changed something, so never do this twice.
	if used, err := e.began(ctx, reply.ID); err != nil {
		return err
	} else if used {
		e.fail(ctx, reply.ID, "", errHalfway)
		return nil
	}
	if time.Now().After(task.Deadline) {
		// The server was down. Nothing was done yet, so start the clock again.
		task.Deadline = time.Now().Add(taskTime)
		if _, err := e.Chat.Q.ResumeTask(ctx, db.ResumeTaskParams{ID: task.ID, Deadline: task.Deadline}); err != nil {
			return err
		}
	}
	after := context.WithoutCancel(ctx) // for what must be written down in any case
	ctx, cancel := context.WithDeadline(ctx, task.Deadline)
	defer cancel()
	ctx, done := e.track(ctx, task.ID, reply.ID)
	defer done()

	r := &run{task: task, channel: &channel, bot: &bot, role: role, reply: &reply, failures: map[uuid.UUID]int{}}
	text, err := func() (string, error) {
		var err error
		if r.meter, err = e.Meter(ctx, channel.WorkspaceID); err != nil {
			return "", err
		}
		s, err := e.scene(ctx, r, to.Body)
		if err != nil {
			return "", err
		}
		// Only the person starting this turn can grant a memory write.
		// Delegation and tool continuations never inherit that permission.
		if to.UserID != nil && *to.UserID == task.RequestedBy && memoryRequested(to.Body, bot.Handle) {
			if s.levels, err = e.levels(ctx, r); err != nil {
				return "", err
			}
		}
		if err := s.readChannel(ctx, &reply, &to); err != nil {
			return "", err
		}
		return e.think(ctx, r, s)
	}()
	if err = stopped(ctx, err); err != nil {
		var p *model.Problem
		if errors.As(err, &p) || errors.Is(err, context.DeadlineExceeded) {
			// Trying again won't help, so say so now.
			e.fail(after, reply.ID, text, err)
			return nil
		}
		slog.Error("bot couldn't answer", "bot", bot.Handle, "error", err)
		if used, e2 := e.began(after, reply.ID); e2 != nil || used {
			e.fail(after, reply.ID, text, errHalfway)
			return nil
		}
		return err
	}
	if strings.TrimSpace(text) == "" {
		text = "I don't have anything to add."
	}
	said, err := e.Chat.Update(after, channel.ID, reply.ID, text, "done")
	if err == nil {
		e.Chat.Notify(after, &said.Message, chat.Answer, task.RequestedBy)
		if people, err := e.Chat.Q.ListMembers(after, channel.WorkspaceID); err == nil {
			// The person who asked already heard, so this adds only others.
			e.Chat.Notify(after, &said.Message, chat.Mention, slices.DeleteFunc(chat.People(text, people), func(u uuid.UUID) bool { return u == task.RequestedBy })...)
		}
		e.carryOn(after, reply.ID) // someone may have approved while this was written
		e.settle(after, task.ID)
	}
	return err
}

type tool struct {
	model.Tool
	call func(context.Context, json.RawMessage) (string, bool)
}

const (
	approvalNotice  = "Approval requested. Review the action card below. The action can only run after approval."
	approvalNotices = "Approval requested. Review the action cards below. Each action needs separate approval."
)

func isApprovalNotice(text string) bool {
	text = strings.TrimSpace(text)
	return text == approvalNotice || text == approvalNotices
}

// think lets the model answer, with every tool this bot may use right now.
func (e *Engine) think(ctx context.Context, r *run, s *scene) (string, error) {
	// A tool can require approval even if its rule changed after the model
	// saw it. Use the gateway's actual decision, never the model's wording.
	s.turn.OnApprovalRequested = func() { r.approvals++ }
	var last time.Time
	req := model.Request{
		System: s.system(r),
		Turns:  s.turns,
		OnText: func(text string) {
			if r.approvals > 0 || isApprovalNotice(text) || time.Since(last) < 80*time.Millisecond {
				return
			}
			last = time.Now()
			text, _ = withoutNews(text)
			// Not saved and not numbered: each one replaces the one before, and
			// the finished message replaces them all.
			e.Chat.Publish(ctx, r.channel.ID, "partial", map[string]any{"id": r.reply.ID, "channel_id": r.channel.ID, "body": text})
		},
		Check: func(ctx context.Context) error { return e.check(ctx, r) },
		Used:  func(tokens int64) { e.spend(ctx, r, tokens) },
	}
	calls := map[string]func(context.Context, json.RawMessage) (string, bool){}
	add := func(t tool) {
		req.Tools = append(req.Tools, t.Tool)
		calls[t.Name] = t.call
	}
	if t := e.codingTool(r, s.computers); t != nil {
		add(*t)
	}
	for _, o := range s.offers {
		add(tool{o.ForModel(), func(ctx context.Context, in json.RawMessage) (string, bool) {
			if why := e.tight(ctx, r, wrapTime/2); why != "" {
				return why, true
			}
			return e.Tools.Use(ctx, s.turn, o, in)
		}})
	}
	for _, t := range e.askTools(r, s) {
		add(t)
	}
	if s.files {
		add(e.fileTool(r))
	}
	if t := e.rememberTool(r, s); t != nil {
		add(*t)
	}
	req.CallTool = func(ctx context.Context, name string, in json.RawMessage) (string, bool) {
		f := calls[name]
		switch {
		case f == nil && name == "remember":
			return "Not saved. Memory is read-only for this turn.", true
		case f == nil:
			return "There is no tool with that name.", true
		case ctx.Err() != nil:
			return "Stopped.", true
		case r.ended != "":
			return "Your turn is over.", true
		}
		return f(ctx, in)
	}
	err := e.check(ctx, r)
	text := ""
	var m model.Model
	if err == nil {
		m, err = e.ModelFor(ctx, r.channel.WorkspaceID)
	}
	if err == nil {
		if text, err = m.Reply(ctx, req); err == nil && r.approvals == 0 {
			text = e.secondChance(ctx, r, s, m, req, text)
		}
		e.closeQuestions(ctx, r)
	}
	if errors.Is(err, errEnded) {
		err = nil
	}
	// A person can decide while the model is still writing. Keep this
	// receipt true even then. The card shows the current state and carryOn
	// reports the result in a separate turn.
	switch {
	case r.approvals == 1:
		text = approvalNotice
	case r.approvals > 1:
		text = approvalNotices
	case isApprovalNotice(text):
		text = "I didn't create an approval request in this reply. Check the activity log before retrying."
	case err == nil:
		text = r.honest(text, s)
	}
	return text, err
}

// stopped tells a turn someone ended apart from one that went wrong.
func stopped(ctx context.Context, err error) error {
	if err != nil && errors.Is(context.Cause(ctx), errStopped) {
		return errStopped
	}
	return err
}

var errHalfway = &model.Problem{Message: "I was interrupted after I had started using a tool or asking a teammate. Look at what is below before you ask again, because some of it may be done."}

// carryOn gives a bot another turn once everything it asked for in a reply is
// settled and a person approved some of it. Without a new yes there is no new
// turn, so this can't go round on its own.
func (e *Engine) carryOn(ctx context.Context, reply uuid.UUID) {
	err := func() error {
		done, err := e.Chat.Q.ClaimResume(ctx, reply)
		if err != nil || len(done) == 0 {
			return err
		}
		last := done[len(done)-1]
		from, err := e.Chat.Q.GetMessage(ctx, reply)
		if err != nil {
			return err
		}
		var task db.Task
		_, err = e.Chat.Post(ctx, chat.Draft{
			Channel: last.ChannelID, Bot: &last.BotID, Status: "working", Thread: from.ThreadID,
			With: func(tx pgx.Tx, q *db.Queries, m db.Message) error {
				ends := time.Now().Add(taskTime)
				var err error
				task, err = q.GetTaskOfReply(ctx, reply)
				if errors.Is(err, pgx.ErrNoRows) { // asked before tasks existed
					task, err = q.CreateTask(ctx, db.CreateTaskParams{
						WorkspaceID: last.WorkspaceID, ChannelID: last.ChannelID, MessageID: *last.MessageID, RequestedBy: last.RequestedBy, Deadline: ends,
					})
				}
				if err != nil {
					return err
				}
				// The same task goes on, with what is left of its limits.
				if n, err := q.ResumeTask(ctx, db.ResumeTaskParams{ID: task.ID, Deadline: ends}); err != nil {
					return err
				} else if n == 0 {
					return errStopped
				}
				if err := q.AddTaskReply(ctx, db.AddTaskReplyParams{ReplyID: m.ID, TaskID: task.ID}); err != nil {
					return err
				}
				_, err = e.queue.InsertTx(ctx, tx, ReplyArgs{Reply: m.ID, To: *last.MessageID}, nil)
				return err
			},
		})
		if err != nil {
			return err
		}
		return e.Chat.Touch(ctx, task.ChannelID, task.MessageID)
	}()
	if err != nil && !errors.Is(err, errStopped) {
		slog.Error("a bot couldn't carry on after an action", "error", err)
	}
}

func (e *Engine) fail(ctx context.Context, reply uuid.UUID, said string, cause error) {
	m, err := e.Chat.Q.GetMessage(ctx, reply)
	if err != nil {
		return
	}
	body := model.ForPeople(cause)
	if said != "" {
		body = said + "\n\n" + body
	}
	status := "error"
	if errors.Is(cause, errStopped) {
		status = "done" // someone wanted this
	}
	if q, err := e.Chat.Q.ListRequestsForMessages(ctx, []uuid.UUID{reply}); err == nil && len(q) > 0 {
		// A request's words are kept with the request.
		err = e.closeRequest(ctx, m.ChannelID, db.FinishBotRequestParams{ID: q[0].ID, Status: "stopped"})
		if err != nil {
			slog.Error("couldn't close a request", "error", err)
		}
		return
	}
	ended, err := e.Chat.Update(ctx, m.ChannelID, reply, body, status)
	if err != nil {
		slog.Error("couldn't mark a reply as failed", "error", err)
	}
	if t, e2 := e.Chat.Q.GetTaskOfReply(ctx, reply); e2 == nil {
		if err == nil && status == "error" {
			e.Chat.Notify(ctx, &ended.Message, chat.Answer, t.RequestedBy)
		}
		e.settle(ctx, t.ID)
	}
}

// codingTool lets a bot whose role needs a coding agent propose a job on the
// requester's own computer. It proposes and never starts one.
func (e *Engine) codingTool(run *run, computers []db.Runner) *tool {
	c, bot, user, thread := run.channel, run.bot, run.task.RequestedBy, run.reply.ThreadID
	if !slices.Contains(run.role.Needs, "coding_agent") {
		return nil
	}
	used := false
	return &tool{
		Tool: model.Tool{
			Name:        "propose_coding_job",
			Description: "Propose a coding job on the requester's own computer. They see the task and press Start. Use it when they ask for code to be written or changed.",
			Properties: map[string]any{
				"computer": map[string]any{"type": "string", "description": "The computer's name, exactly as listed"},
				"repo":     map[string]any{"type": "string", "description": "The repository's name, exactly as listed"},
				"agent":    map[string]any{"type": "string", "description": "The coding agent's id, exactly as listed. Use the one they asked for, or else the first. They can change it and pick its model before they press Start."},
				"task":     map[string]any{"type": "string", "description": "The whole task for the coding agent: the goal, the limits people gave, and how to check the result"},
			},
			Required: []string{"computer", "repo", "agent", "task"},
		},
		call: func(ctx context.Context, input json.RawMessage) (string, bool) {
			var in struct{ Computer, Repo, Agent, Task string }
			if err := json.Unmarshal(input, &in); err != nil {
				return "The input wasn't valid JSON.", true
			}
			if used {
				return "One job was already proposed in this reply.", true
			}
			if len(computers) == 0 {
				return "The requester has no computer connected. Tell them to press \"Connect a computer\" in the sidebar.", true
			}
			for _, r := range computers {
				if r.Name != in.Computer {
					continue
				}
				_, err := e.Jobs.Start(ctx, jobs.Ask{
					Channel: c, Bot: bot.ID, User: user, Runner: r.ID,
					Repo: in.Repo, Choice: jobs.Choice{Agent: in.Agent}, Task: in.Task, Proposed: true, Thread: thread,
				})
				var m *jobs.Mistake
				if errors.As(err, &m) {
					return m.Message, true
				}
				if err != nil {
					slog.Error("job not proposed", "error", err)
					return "The job couldn't be created.", true
				}
				used, run.proposed = true, true
				return "Proposed. The requester sees the task below your reply, with a Start button. Nothing runs until they press it. The card then shows the result.", false
			}
			return "The requester has no computer with that name.", true
		},
	}
}
