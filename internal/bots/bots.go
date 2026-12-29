// Package bots makes bots answer.
package bots

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"regexp"
	"strings"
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
)

const (
	history    = 40 // messages a bot reads before it answers
	maxAnswers = 4  // bots that answer one message
	replyTime  = 5 * time.Minute
)

type Engine struct {
	Chat    *chat.Service
	Jobs    *jobs.Service
	Catalog *roles.Catalog
	Model   model.Model
	queue   *river.Client[pgx.Tx]
}

// ReplyArgs is a bot's turn to answer. It is saved in the database with the
// message, so a restart doesn't lose it.
type ReplyArgs struct {
	Reply uuid.UUID `json:"reply"` // the bot's empty message, already in the chat
	To    uuid.UUID `json:"to"`    // the message it answers
}

func (ReplyArgs) Kind() string { return "bot_reply" }

type worker struct {
	river.WorkerDefaults[ReplyArgs]
	e *Engine
}

func (w *worker) Timeout(*river.Job[ReplyArgs]) time.Duration { return replyTime + 30*time.Second }

func (w *worker) Work(ctx context.Context, job *river.Job[ReplyArgs]) error {
	err := w.e.answer(ctx, job.Args)
	if err != nil && job.Attempt >= job.MaxAttempts {
		w.e.fail(context.WithoutCancel(ctx), job.Args.Reply, "", err)
	}
	return err
}

func New(c *chat.Service, j *jobs.Service, cat *roles.Catalog, m model.Model) (*Engine, error) {
	e := &Engine{Chat: c, Jobs: j, Catalog: cat, Model: m}
	workers := river.NewWorkers()
	river.AddWorker(workers, &worker{e: e})
	q, err := river.NewClient(riverpgxv5.New(c.Pool), &river.Config{
		Queues:               map[string]river.QueueConfig{river.QueueDefault: {MaxWorkers: 20}},
		Workers:              workers,
		MaxAttempts:          3,
		RescueStuckJobsAfter: replyTime + time.Minute,
		Logger:               slog.New(slog.DiscardHandler),
	})
	e.queue = q
	return e, err
}

func (e *Engine) Run(ctx context.Context) error  { return e.queue.Start(ctx) }
func (e *Engine) Stop(ctx context.Context) error { return e.queue.Stop(ctx) }

var mention = regexp.MustCompile(`(?:^|[^\p{L}\p{N}_@.])@([\p{L}\p{N}_]+)`)

// Tags inside code are examples, not calls for someone.
var code = regexp.MustCompile("(?s)```.*?(?:```|$)|`[^`\n]*`")

// Mentioned returns the bots tagged in a message, in the order they're tagged.
func Mentioned(body string, list []db.Bot) []db.Bot {
	var out []db.Bot
	seen := map[uuid.UUID]bool{}
	for _, m := range mention.FindAllStringSubmatch(code.ReplaceAllString(body, " "), -1) {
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
// can't set each other off.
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
	for _, b := range who {
		_, err := e.Chat.Post(ctx, chat.Draft{
			Channel: c.ID, Bot: &b.ID, Status: "working",
			With: func(tx pgx.Tx, _ *db.Queries, reply db.Message) error {
				_, err := e.queue.InsertTx(ctx, tx, ReplyArgs{Reply: reply.ID, To: m.ID}, nil)
				return err
			},
		})
		if err != nil {
			return err
		}
	}
	return nil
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
	scene, err := e.scene(ctx, &channel, &bot, &to)
	if err != nil {
		return err
	}

	ctx, cancel := context.WithTimeout(ctx, replyTime)
	defer cancel()
	var last time.Time
	req := model.Request{
		System: scene.system(role),
		Turns:  scene.turns,
		OnText: func(text string) {
			if time.Since(last) < 80*time.Millisecond {
				return
			}
			last = time.Now()
			// Not saved and not numbered: each one replaces the one before, and
			// the finished message replaces them all.
			e.Chat.Publish(ctx, channel.ID, "partial", map[string]any{"id": reply.ID, "channel_id": channel.ID, "body": text})
		},
	}
	if to.UserID != nil {
		if t := e.codingTool(&channel, &bot, *to.UserID, role, scene.computers); t != nil {
			req.Tools = []model.Tool{t.Tool}
			req.CallTool = t.call
		}
	}
	text, err := e.Model.Reply(ctx, req)
	if err != nil {
		var p *model.Problem
		if errors.As(err, &p) || errors.Is(err, context.DeadlineExceeded) {
			// Trying again won't help, so say so now.
			e.fail(context.WithoutCancel(ctx), reply.ID, text, err)
			return nil
		}
		slog.Error("bot couldn't answer", "bot", bot.Handle, "error", err)
		return err
	}
	if strings.TrimSpace(text) == "" {
		text = "I don't have anything to add."
	}
	_, err = e.Chat.Update(ctx, channel.ID, reply.ID, text, "done")
	return err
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
	if _, err := e.Chat.Update(ctx, m.ChannelID, reply, body, "error"); err != nil {
		slog.Error("couldn't mark a reply as failed", "error", err)
	}
}

type codingTool struct {
	model.Tool
	call func(context.Context, string, json.RawMessage) (string, bool)
}

// codingTool lets a bot whose role needs a coding agent propose a job on the
// requester's own computer. It proposes and never starts one.
func (e *Engine) codingTool(c *db.Channel, bot *db.Bot, user uuid.UUID, role *roles.Role, computers []db.Runner) *codingTool {
	needs := false
	for _, n := range role.Needs {
		needs = needs || n == "coding_agent"
	}
	if !needs {
		return nil
	}
	used := false
	return &codingTool{
		Tool: model.Tool{
			Name:        "propose_coding_job",
			Description: "Propose a coding job on the requester's own computer. They see the task and press Start. Use it when they ask for code to be written or changed.",
			Properties: map[string]any{
				"computer": map[string]any{"type": "string", "description": "The computer's name, exactly as listed"},
				"repo":     map[string]any{"type": "string", "description": "The repository's name, exactly as listed"},
				"agent":    map[string]any{"type": "string", "description": "The coding agent's id, exactly as listed"},
				"task":     map[string]any{"type": "string", "description": "The whole task for the coding agent: the goal, the limits people gave, and how to check the result"},
			},
			Required: []string{"computer", "repo", "agent", "task"},
		},
		call: func(ctx context.Context, name string, input json.RawMessage) (string, bool) {
			var in struct{ Computer, Repo, Agent, Task string }
			if name != "propose_coding_job" {
				return "There is no tool with that name.", true
			}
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
					Repo: in.Repo, Agent: in.Agent, Task: in.Task, Proposed: true,
				})
				var m *jobs.Mistake
				if errors.As(err, &m) {
					return m.Message, true
				}
				if err != nil {
					slog.Error("job not proposed", "error", err)
					return "The job couldn't be created.", true
				}
				used = true
				return "Proposed. The requester sees the task below your reply, with a Start button. Nothing runs until they press it.", false
			}
			return "The requester has no computer with that name.", true
		},
	}
}
