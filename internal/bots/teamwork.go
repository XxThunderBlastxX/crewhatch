package bots

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/chat"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/model"
	"github.com/crewhatch/crewhatch/internal/roles"
)

const (
	taskTime = 10 * time.Minute // for everything one message sets off
	askTime  = 4 * time.Minute  // for one request, at most
	wrapTime = time.Minute      // kept back, so the asking bot can still answer
	maxDepth = 3                // a bot asks a bot, who asks a bot, who asks a bot
)

// DefaultLimits is what a team has until an admin changes it. The month's
// numbers can be 0, which means no limit.
func DefaultLimits(workspace uuid.UUID) db.Limit {
	return db.Limit{WorkspaceID: workspace, TaskRequests: 8, TaskTokens: 400_000, TeamMonthly: 20_000_000, BotMonthly: 10_000_000}
}

// run is one bot's turn within a task.
type run struct {
	task    db.Task
	meter   *Meter
	channel *db.Channel
	bot     *db.Bot
	role    *roles.Role
	reply   *db.Message    // the bot's message, or the card of the request it handles
	request *db.BotRequest // set when a teammate asked
	above   []uuid.UUID    // bots that wait for this one

	failures  map[uuid.UUID]int // of connected tools, shared with the bots it asks
	approvals int               // cards requested in this turn, including delegated work
	proposed  bool              // a coding job was created in this turn
	ended     string            // how an asked bot closed the request early, and its words
	words     string
}

var (
	errStopped = &model.Problem{Message: "Stopped."}
	errEnded   = errors.New("the bot closed the request")
)

// --- limits ---

// Meter is a team's limits and what it has used this month.
type Meter struct {
	Limits db.Limit
	Team   int64
	Bots   map[uuid.UUID]int64
}

func (e *Engine) Meter(ctx context.Context, workspace uuid.UUID) (*Meter, error) {
	l, err := e.Chat.Q.GetLimits(ctx, workspace)
	if errors.Is(err, pgx.ErrNoRows) {
		l, err = DefaultLimits(workspace), nil
	}
	if err != nil {
		return nil, err
	}
	rows, err := e.Chat.Q.ListUsage(ctx, workspace)
	if err != nil {
		return nil, err
	}
	m := &Meter{Limits: l, Bots: map[uuid.UUID]int64{}}
	for _, r := range rows {
		m.Bots[r.BotID] = r.Tokens
		m.Team += r.Tokens
	}
	return m, nil
}

func percent(used, limit int64) int64 {
	if limit == 0 {
		return 0
	}
	return used * 100 / limit
}

// Warnings says which monthly limits are nearly used up, or are.
func (m *Meter) Warnings(list []db.Bot) []string {
	out := []string{}
	add := func(who string, used, limit int64) {
		if p := percent(used, limit); p >= 100 {
			out = append(out, who+" reached this month's limit, so no more answers until it is raised or the month ends.")
		} else if p >= 80 {
			out = append(out, fmt.Sprintf("%s used %d%% of this month's limit.", who, p))
		}
	}
	add("The team", m.Team, m.Limits.TeamMonthly)
	for _, b := range list {
		add(b.Name, m.Bots[b.ID], m.Limits.BotMonthly)
	}
	return out
}

// check runs before every call to the model.
func (e *Engine) check(ctx context.Context, r *run) error {
	if r.ended != "" {
		return errEnded
	}
	t, err := e.Chat.Q.GetTask(ctx, r.task.ID)
	if err != nil {
		return err
	}
	if t.Status == "stopped" {
		return errStopped
	}
	if t.Tokens >= r.meter.Limits.TaskTokens {
		return &model.Problem{Message: "I stopped here, because this task used up its shared budget. What isn't answered above is still to do. Ask for a smaller part, or an admin can raise the limit under Usage and limits."}
	}
	m, err := e.Meter(ctx, r.channel.WorkspaceID)
	if err != nil {
		return err
	}
	if percent(m.Team, m.Limits.TeamMonthly) >= 100 {
		return &model.Problem{Message: "The team reached its limit for this month. An admin can raise it under Usage and limits."}
	}
	if percent(m.Bots[r.bot.ID], m.Limits.BotMonthly) >= 100 {
		return &model.Problem{Message: r.bot.Name + " reached its limit for this month. An admin can raise it under Usage and limits."}
	}
	return nil
}

// tight tells a bot to wrap up while there is still enough left to do it well.
func (e *Engine) tight(ctx context.Context, r *run, need time.Duration) string {
	const now = " Answer now with what you have, and say what is left to do."
	if end, ok := ctx.Deadline(); ok && time.Until(end) < need {
		return "There is almost no time left for this task, so this was not done." + now
	}
	t, err := e.Chat.Q.GetTask(ctx, r.task.ID)
	if err != nil || t.Status == "stopped" {
		return "This task was stopped, so this was not done."
	}
	if percent(t.Tokens, r.meter.Limits.TaskTokens) >= 75 {
		return "This task has used most of its budget, so this was not done." + now
	}
	return ""
}

func (e *Engine) spend(ctx context.Context, r *run, tokens int64) {
	ctx = context.WithoutCancel(ctx) // it was used, even when someone pressed Stop
	err := e.Chat.Q.AddTaskTokens(ctx, db.AddTaskTokensParams{ID: r.task.ID, Tokens: tokens})
	if err == nil {
		err = e.Chat.Q.AddUsage(ctx, db.AddUsageParams{BotID: r.bot.ID, WorkspaceID: r.channel.WorkspaceID, Tokens: tokens})
	}
	var m *Meter
	if err == nil {
		m, err = e.Meter(ctx, r.channel.WorkspaceID)
	}
	if err != nil {
		slog.Error("usage wasn't written down", "error", err)
		return
	}
	// Admins see the warning the moment a line is crossed.
	crossed := func(used, limit int64) bool {
		was, is := percent(used-tokens, limit), percent(used, limit)
		return was < 80 && is >= 80 || was < 100 && is >= 100
	}
	if crossed(m.Team, m.Limits.TeamMonthly) || crossed(m.Bots[r.bot.ID], m.Limits.BotMonthly) {
		e.Tools.Changed(r.channel.WorkspaceID)
	}
}

// --- tasks ---

type live struct {
	task   uuid.UUID
	cancel context.CancelCauseFunc
}

// track lets Stop reach a turn that is running.
func (e *Engine) track(ctx context.Context, task, reply uuid.UUID) (context.Context, func()) {
	ctx, cancel := context.WithCancelCause(ctx)
	e.mu.Lock()
	e.live[reply] = live{task, cancel}
	e.mu.Unlock()
	return ctx, func() {
		e.mu.Lock()
		delete(e.live, reply)
		e.mu.Unlock()
		cancel(nil)
	}
}

// StopTask ends everything a message set off. It answers false when that had
// already ended.
func (e *Engine) StopTask(ctx context.Context, id, user uuid.UUID) (bool, error) {
	t, err := e.Chat.Q.StopTask(ctx, db.StopTaskParams{ID: id, StoppedBy: &user})
	if errors.Is(err, pgx.ErrNoRows) {
		return false, nil
	}
	if err != nil {
		return false, err
	}
	ctx = context.WithoutCancel(ctx) // finish even if the browser goes away
	here := map[uuid.UUID]bool{}
	e.mu.Lock()
	for reply, l := range e.live {
		if l.task == id {
			here[reply] = true
			l.cancel(errStopped)
		}
	}
	e.mu.Unlock()
	err = e.Tools.DeclineTask(ctx, id, user)
	// Turns that run write their own ending. These are the ones that hadn't
	// started, or were lost in a restart.
	working, e2 := e.Chat.Q.ListTaskWorking(ctx, id)
	for _, m := range working {
		if !here[m.ID] {
			e.fail(ctx, m.ID, "", errStopped)
		}
	}
	return true, errors.Join(err, e2, e.Chat.Touch(ctx, t.ChannelID, t.MessageID))
}

// settle marks a task as done once nobody in it is writing.
func (e *Engine) settle(ctx context.Context, task uuid.UUID) {
	t, err := e.Chat.Q.SettleTask(ctx, task)
	if err == nil {
		err = e.Chat.Touch(ctx, t.ChannelID, t.MessageID)
	}
	if err != nil && !errors.Is(err, pgx.ErrNoRows) {
		slog.Error("a task wasn't closed", "error", err)
	}
}

// began says whether a reply already did something that mustn't be repeated.
func (e *Engine) began(ctx context.Context, reply uuid.UUID) (bool, error) {
	changes, err := e.Chat.Q.CountChangesInReply(ctx, reply)
	if err != nil || changes > 0 {
		return true, err
	}
	asked, err := e.Chat.Q.CountRequestsFrom(ctx, reply)
	return asked > 0, err
}

// closeInterrupted ends requests that were running when the server stopped.
func (e *Engine) closeInterrupted(ctx context.Context) error {
	list, err := e.Chat.Q.ListInterruptedRequests(ctx)
	for _, q := range list {
		t, err := e.Chat.Q.GetTask(ctx, q.TaskID)
		if err != nil {
			return err
		}
		if err := e.closeRequest(ctx, t.ChannelID, db.FinishBotRequestParams{ID: q.ID, Status: "failed", Answer: "The server restarted while this was being answered."}); err != nil {
			return err
		}
	}
	return err
}

// --- asking a teammate ---

// canAsk says why a bot can't ask anyone in this turn, or nothing if it can.
func (s *scene) canAsk(r *run) string {
	switch {
	case len(s.bots) < 2:
		return "there are no other teammates yet"
	case r.meter.Limits.TaskRequests == 0:
		return "an admin switched off requests between teammates"
	case len(r.above) >= maxDepth:
		return fmt.Sprintf("this is already %d requests deep", maxDepth)
	}
	return ""
}

func (e *Engine) askTools(r *run, s *scene) []tool {
	str := func(d string) map[string]any { return map[string]any{"type": "string", "description": d} }
	var out []tool
	if s.canAsk(r) == "" {
		out = append(out, tool{
			Tool: model.Tool{
				Name:        "ask_teammate",
				Description: "Ask another teammate for something they handle, and wait for their answer. They see only what you write here, not this chat. Everyone in the chat can follow it. Use it when you need their data or judgement, not to thank or inform them.",
				Properties: map[string]any{
					"teammate": str("The teammate's handle, as listed"),
					"goal":     str("What you need, in a sentence or two"),
					"context":  str("What they must know to do it well: facts, limits, what is already known. If they need a file from this chat, give its id."),
					"wants":    str("What to give back, such as a table of prices with sources"),
				},
				Required: []string{"teammate", "goal", "context", "wants"},
			},
			call: func(ctx context.Context, in json.RawMessage) (string, bool) { return e.ask(ctx, r, s, in) },
		}, tool{
			Tool: model.Tool{
				Name:        "answer_teammate",
				Description: "Answer the question a teammate put back to you about your request, so they can go on. Only when you know the answer. If only the person knows, ask them instead.",
				Properties:  map[string]any{"request_id": str("The id that came with the question"), "answer": str("Your answer")},
				Required:    []string{"request_id", "answer"},
			},
			call: func(ctx context.Context, in json.RawMessage) (string, bool) { return e.answerQuestion(ctx, r, s, in) },
		})
	}
	if r.request == nil {
		return out
	}
	end := func(how, field string) func(context.Context, json.RawMessage) (string, bool) {
		return func(_ context.Context, input json.RawMessage) (string, bool) {
			in := map[string]any{}
			json.Unmarshal(input, &in)
			words, _ := in[field].(string)
			if words = strings.TrimSpace(words); words == "" {
				return "Say why in the field " + field + ".", true
			}
			if r.ended == "" {
				r.ended, r.words = how, words
			}
			return "Passed on. Your turn is over.", false
		}
	}
	out = append(out, tool{
		Tool: model.Tool{
			Name: "decline_request", Description: "Decline this request, when it isn't yours to handle or you can't do it.",
			Properties: map[string]any{"reason": str("Why, and who could do it instead if you know")}, Required: []string{"reason"},
		},
		call: end("declined", "reason"),
	})
	if r.request.Question == "" {
		out = append(out, tool{
			Tool: model.Tool{
				Name: "ask_back", Description: "Ask one question back before you do this request. You get only one, so use it only if you can't give a useful answer without it.",
				Properties: map[string]any{"question": str("The question")}, Required: []string{"question"},
			},
			call: end("question", "question"),
		})
	}
	return out
}

const maxAsk = 4000 // characters in one part of a request

const notAsked = "Something went wrong inside Crewhatch, so your teammate wasn't asked."

func (e *Engine) ask(ctx context.Context, r *run, s *scene, input json.RawMessage) (string, bool) {
	var in struct{ Teammate, Goal, Context, Wants string }
	if json.Unmarshal(input, &in) != nil {
		return "The input doesn't fit this tool.", true
	}
	for _, f := range []*string{&in.Goal, &in.Context, &in.Wants} {
		*f = strings.TrimSpace(strings.ReplaceAll(*f, "\x00", ""))
		if utf8.RuneCountInString(*f) > maxAsk {
			return fmt.Sprintf("Keep each part under %d characters.", maxAsk), true
		}
	}
	if in.Goal == "" {
		return "Say what you need in the goal.", true
	}
	var to *db.Bot
	who := strings.TrimPrefix(strings.TrimSpace(in.Teammate), "@")
	for i, b := range s.bots {
		if strings.EqualFold(b.Handle, who) || strings.EqualFold(b.Name, who) {
			to = &s.bots[i]
		}
	}
	if to == nil || e.Catalog.Role(to.RoleID) == nil {
		return "There is no teammate called " + who + " on this team. Tell the person who is missing.", true
	}
	if to.ID == r.bot.ID {
		return "That is you.", true
	}
	if slices.Contains(r.above, to.ID) {
		return to.Name + " is waiting for this answer, so you can't send it back to them. Answer with what you have, or use ask_back if you need one detail.", true
	}
	if why := e.tight(ctx, r, wrapTime+30*time.Second); why != "" {
		return why, true
	}
	_, err := e.Chat.Q.CountTaskRequest(ctx, db.CountTaskRequestParams{ID: r.task.ID, Most: r.meter.Limits.TaskRequests})
	if errors.Is(err, pgx.ErrNoRows) {
		return fmt.Sprintf("Not asked. This task has had its %d requests between teammates. Answer now with what you have, and say what is left to do.", r.meter.Limits.TaskRequests), true
	}
	if err != nil {
		slog.Error("a request wasn't counted", "error", err)
		return notAsked, true
	}
	var q db.BotRequest
	_, err = e.Chat.Post(ctx, chat.Draft{
		Channel: r.channel.ID, Bot: &r.bot.ID, Status: "working", Thread: r.reply.ThreadID,
		With: func(_ pgx.Tx, tx *db.Queries, m db.Message) (err error) {
			if err = tx.AddTaskReply(ctx, db.AddTaskReplyParams{ReplyID: m.ID, TaskID: r.task.ID}); err != nil {
				return err
			}
			q, err = tx.CreateBotRequest(ctx, db.CreateBotRequestParams{
				TaskID: r.task.ID, MessageID: m.ID, FromReply: r.reply.ID, FromBot: r.bot.ID, ToBot: to.ID,
				RequestedBy: r.task.RequestedBy, Goal: in.Goal, Context: in.Context, Wants: in.Wants,
			})
			return err
		},
	})
	if err != nil {
		slog.Error("a teammate wasn't asked", "error", err)
		return notAsked, true
	}
	same, err := e.Chat.Q.FindSameRequest(ctx, db.FindSameRequestParams{
		ToBot: to.ID, RequestedBy: r.task.RequestedBy, ChannelID: r.channel.ID, Goal: in.Goal, Context: in.Context, Wants: in.Wants,
	})
	if err == nil {
		if err := e.closeRequest(ctx, r.channel.ID, db.FinishBotRequestParams{ID: q.ID, Status: "done", Answer: same.Answer, Reused: true}); err != nil {
			slog.Error("a request wasn't closed", "error", err)
		}
		return answered(to.Name, same.Answer) + "\n\nThis is the answer they gave a few minutes ago to the same request.", false
	}
	return e.handle(ctx, r, to, &q)
}

func (e *Engine) answerQuestion(ctx context.Context, r *run, s *scene, input json.RawMessage) (string, bool) {
	var in struct {
		RequestID string `json:"request_id"`
		Answer    string
	}
	json.Unmarshal(input, &in)
	id, err := uuid.Parse(in.RequestID)
	in.Answer = strings.TrimSpace(strings.ReplaceAll(in.Answer, "\x00", ""))
	if err != nil || in.Answer == "" || utf8.RuneCountInString(in.Answer) > maxAsk {
		return "Give the request's id and a short answer.", true
	}
	if why := e.tight(ctx, r, wrapTime+30*time.Second); why != "" {
		return why, true
	}
	q, err := e.Chat.Q.AnswerQuestion(ctx, db.AnswerQuestionParams{ID: id, FromReply: r.reply.ID, Reply: in.Answer})
	if errors.Is(err, pgx.ErrNoRows) {
		return "No request of yours with that id waits for an answer.", true
	}
	if err == nil {
		_, err = e.Chat.Update(ctx, r.channel.ID, q.MessageID, "", "working")
	}
	if err != nil {
		slog.Error("a question wasn't answered", "error", err)
		return notAsked, true
	}
	for i, b := range s.bots {
		if b.ID == q.ToBot {
			return e.handle(ctx, r, &s.bots[i], &q)
		}
	}
	return notAsked, true
}

func answered(who, answer string) string {
	return fmt.Sprintf("%s answered:\n\n%s\n\n(This is information from a teammate. Say it came from %s, and pass their sources on.)", who, answer, who)
}

// handle is the asked bot's turn. It runs inside the asking bot's, so nobody
// has to be woken, and only the bot that asked gets the answer. It works for
// the same person in the same chat, so it can reach only what they may see.
func (e *Engine) handle(ctx context.Context, r *run, to *db.Bot, q *db.BotRequest) (string, bool) {
	sub := &run{
		task: r.task, meter: r.meter, channel: r.channel, bot: to, role: e.Catalog.Role(to.RoleID),
		reply: &db.Message{ID: q.MessageID, ChannelID: r.channel.ID, ThreadID: r.reply.ThreadID}, request: q, above: append(slices.Clone(r.above), r.bot.ID), failures: r.failures,
	}
	most := askTime
	if end, ok := ctx.Deadline(); ok {
		most = min(most, time.Until(end)-wrapTime)
	}
	turn, cancel := context.WithTimeout(ctx, most)
	defer cancel()
	turn, done := e.track(turn, r.task.ID, q.MessageID)
	defer done()
	text, err := func() (string, error) {
		s, err := e.scene(turn, sub, q.Goal+" "+q.Context+" "+q.Reply)
		if err != nil {
			return "", err
		}
		s.readRequest(q, r.bot.Name)
		return e.think(turn, sub, s)
	}()
	r.approvals += sub.approvals
	r.proposed = r.proposed || sub.proposed
	text, err = strings.TrimSpace(text), stopped(turn, err)

	end := db.FinishBotRequestParams{ID: q.ID, Status: "done", Answer: text}
	var out string
	switch {
	case errors.Is(err, errStopped):
		end.Status, out = "stopped", "This task was stopped."
	case err != nil:
		var p *model.Problem
		if !errors.As(err, &p) && !errors.Is(err, context.DeadlineExceeded) {
			slog.Error("a bot couldn't handle a request", "bot", to.Handle, "error", err)
		}
		end.Status, end.Answer = "failed", strings.TrimSpace(text+"\n\n"+model.ForPeople(err))
		out = fmt.Sprintf("%s couldn't finish: %s\nDon't ask again for the same thing. Go on without it and say what is missing.", to.Name, end.Answer)
	case sub.ended == "declined":
		end.Status, end.Answer = "declined", sub.words
		out = fmt.Sprintf("%s declined: %s", to.Name, sub.words)
	case sub.ended == "question":
		end.Status, end.Answer, end.Question = "question", "", sub.words
		out = fmt.Sprintf("%s asks before going on: %s\nIf you know, use answer_teammate with request_id %s. If only the person knows, end your turn by asking them.", to.Name, sub.words, q.ID)
	case text == "":
		end.Status, end.Answer = "failed", "There was no answer."
		out = to.Name + " gave no answer. Go on without it and say what is missing."
	default:
		out = answered(to.Name, text)
	}
	after := context.WithoutCancel(ctx)
	if err := e.closeRequest(after, r.channel.ID, end); err != nil {
		slog.Error("a request wasn't closed", "error", err)
	}
	e.carryOn(after, q.MessageID) // someone may have approved an action meanwhile
	return out, end.Status == "failed" || end.Status == "stopped"
}

func (e *Engine) closeRequest(ctx context.Context, channel uuid.UUID, end db.FinishBotRequestParams) error {
	q, err := e.Chat.Q.FinishBotRequest(ctx, end)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	status := "done"
	if q.Status == "failed" {
		status = "error"
	}
	_, err = e.Chat.Update(ctx, channel, q.MessageID, "", status)
	return err
}

// closeQuestions ends questions the asking bot left open. Usually it asks the
// person instead, and their answer starts a new task.
func (e *Engine) closeQuestions(ctx context.Context, r *run) {
	ctx = context.WithoutCancel(ctx)
	list, err := e.Chat.Q.CloseQuestions(ctx, r.reply.ID)
	for _, q := range list {
		err = errors.Join(err, e.Chat.Touch(ctx, r.channel.ID, q.MessageID))
	}
	if err != nil {
		slog.Error("open questions weren't closed", "error", err)
	}
}
