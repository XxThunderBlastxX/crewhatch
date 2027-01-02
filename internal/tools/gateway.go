// Package tools is the one way bots reach tools. For every use it checks the
// bot, the person who asked and the rule for that action, adds the key, and
// writes it down. Bots and models never see a key.
package tools

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"regexp"
	"strings"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/chat"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/hub"
	"github.com/crewhatch/crewhatch/internal/model"
	"github.com/crewhatch/crewhatch/internal/roles"
)

const (
	maxInput    = 32 << 10 // bytes in one request to a tool
	maxForBot   = 40 << 10 // bytes of an answer the model reads
	maxForCard  = 4 << 10  // bytes of an answer kept with a card
	maxCards    = 10       // changes in one reply
	maxFailures = 2        // of one connected tool for one question, before it is left alone
	maxOn       = 40       // actions switched on when a tool is connected
)

// What an admin lets a bot do with one action.
const (
	Allow = "allow"
	Ask   = "ask"
	Off   = "off"
)

// Mistake is an error whose words are for the person or the bot.
type Mistake struct{ Message string }

func (m *Mistake) Error() string { return m.Message }

func mistake(format string, a ...any) error { return &Mistake{fmt.Sprintf(format, a...)} }

// Action is one thing a tool can do.
type Action struct {
	Name        string          `json:"name"`
	Title       string          `json:"title"`
	Description string          `json:"description"`
	Schema      json.RawMessage `json:"schema,omitempty"`
	Changes     bool            `json:"changes"`
}

type Service struct {
	Chat    *chat.Service
	Catalog *roles.Catalog
	// Enqueue saves an approved action to run, in the transaction that approves it.
	Enqueue func(ctx context.Context, tx pgx.Tx, call uuid.UUID) error
	// Settled is told when an action on a reply was decided or finished.
	Settled func(ctx context.Context, reply uuid.UUID)

	box *Box
	net *dialer
}

func New(c *chat.Service, cat *roles.Catalog, box *Box, local []string) *Service {
	return &Service{Chat: c, Catalog: cat, box: box, net: newDialer(local)}
}

// Guest is someone from outside the team, who sees only the channels they were
// added to.
const Guest = "guest"

func IsAdmin(role string) bool { return role == "owner" || role == "admin" }

// Rules starts a tool off carefully: what only reads goes ahead, and what
// changes something asks first.
func Rules(actions []Action) map[string]string {
	out := map[string]string{}
	for _, a := range actions {
		if len(out) == maxOn {
			break
		}
		if !a.Changes {
			out[a.Name] = Allow
		}
	}
	for _, a := range actions {
		if len(out) == maxOn {
			break
		}
		if a.Changes {
			out[a.Name] = Ask
		}
	}
	return out
}

// Actions lists what the tool behind a choice can do. conn is nil for a
// built-in one.
func Actions(conn *db.Connection) []Action {
	if conn == nil {
		return excelActions
	}
	var out []Action
	json.Unmarshal(conn.Tools, &out)
	return out
}

// Offer is an action a bot may use for this person, in this chat, right now.
type Offer struct {
	Action
	Category string
	As       string // the name the model uses
	Rule     string
	Option   *roles.Option
	Conn     *db.Connection // nil for a built-in tool
}

func (o *Offer) source() string {
	if o.Conn != nil {
		return o.Conn.Name
	}
	return o.Option.Name
}

func (o *Offer) asks() bool { return o.Rule != Allow }

// Turn is who is asking which bot, and where.
type Turn struct {
	Failures            map[uuid.UUID]int // how often each connected tool failed, shared by everyone working on one question
	OnApprovalRequested func()            // called only after a waiting card has been committed
	Channel             *db.Channel
	Bot                 *db.Bot
	User                uuid.UUID
	Reply               uuid.UUID  // the bot's message this belongs to
	Thread              *uuid.UUID // the thread that message is in, if any
}

// category returns what a bot may do in one category, or why it can't. All
// permission checks for tools are here, and run again right before every use.
func (s *Service) category(ctx context.Context, t Turn, id string) ([]Offer, string, error) {
	cat, role := s.Catalog.Category(id), s.Catalog.Role(t.Bot.RoleID)
	fits := false
	if role != nil {
		for _, n := range append(append([]string{}, role.Needs...), role.Extras...) {
			fits = fits || n == id
		}
	}
	if cat == nil || !fits || t.Bot.WorkspaceID != t.Channel.WorkspaceID {
		return nil, "this teammate doesn't use it", nil
	}
	bt, err := s.Chat.Q.GetBotTool(ctx, db.GetBotToolParams{BotID: t.Bot.ID, Category: id})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "nothing is set up yet. An owner or admin can choose a tool under Skills and tools", nil
	}
	if err != nil {
		return nil, "", err
	}
	o := s.Catalog.Option(id, bt.OptionID)
	if o == nil {
		return nil, "the chosen tool is no longer offered", nil
	}
	var conn *db.Connection
	if !o.BuiltIn {
		if bt.ConnectionID == nil {
			return nil, fmt.Sprintf("the team chose %s, but it isn't connected yet, so you can't use it", o.Name), nil
		}
		c, err := s.Chat.Q.GetConnection(ctx, db.GetConnectionParams{ID: *bt.ConnectionID, WorkspaceID: t.Channel.WorkspaceID})
		if err != nil {
			return nil, "", err
		}
		conn = &c
	}
	m, err := s.Chat.Q.GetMember(ctx, db.GetMemberParams{WorkspaceID: t.Channel.WorkspaceID, UserID: t.User})
	if errors.Is(err, pgx.ErrNoRows) {
		return nil, "the person who asked isn't on the team any more", nil
	}
	if err != nil {
		return nil, "", err
	}
	if m.Role == Guest {
		return nil, "the person who asked is a guest, and guests can't use the team's tools through you", nil
	}
	if cat.Private && !bt.Shared {
		if !IsAdmin(m.Role) {
			return nil, "it is private. Only owners and admins can ask about it, and this person isn't one", nil
		}
		if t.Channel.Kind != "dm" {
			return nil, "it is private, so you can't use it in a channel, where others read along. Ask the person to message you directly", nil
		}
	}
	rules := map[string]string{}
	json.Unmarshal(bt.Rules, &rules)
	var out []Offer
	for _, a := range Actions(conn) {
		if r := rules[a.Name]; r == Allow || r == Ask {
			out = append(out, Offer{Action: a, Category: id, Rule: r, Option: o, Conn: conn})
		}
	}
	if len(out) == 0 {
		return nil, "an admin switched off everything it can do", nil
	}
	return out, "", nil
}

var unsafe = regexp.MustCompile(`[^A-Za-z0-9_-]+`)

// Offers returns everything a bot may use this turn, and a line about each
// category for its instructions.
func (s *Service) Offers(ctx context.Context, t Turn) (offers []Offer, notes []string, err error) {
	role := s.Catalog.Role(t.Bot.RoleID)
	taken := map[string]bool{}
	for _, id := range append(append([]string{}, role.Needs...), role.Extras...) {
		if id == "coding_agent" {
			continue
		}
		list, why, err := s.category(ctx, t, id)
		if err != nil {
			return nil, nil, err
		}
		name := s.Catalog.Category(id).Name
		if why != "" {
			notes = append(notes, fmt.Sprintf("%s: %s.", name, why))
			continue
		}
		asks := ""
		for i := range list {
			// Services allow only short, plain names.
			as := unsafe.ReplaceAllString(id+"-"+list[i].Name, "_")
			as = as[:min(len(as), 60)]
			for n, base := 2, as; taken[as]; n++ {
				as = fmt.Sprintf("%s_%d", base, n)
			}
			taken[as] = true
			list[i].As = as
			if list[i].asks() {
				asks = " Some actions wait for a person's yes."
			}
		}
		offers = append(offers, list...)
		notes = append(notes, fmt.Sprintf("%s: %s is connected. Its actions start with %q.%s", name, oneLine(list[0].source()), id+"-", asks))
	}
	return offers, notes, nil
}

func oneLine(s string) string { return strings.Join(strings.Fields(s), " ") }

// ForModel describes an offer to the model.
func (o *Offer) ForModel() model.Tool {
	t := model.Tool{Name: o.As, Description: o.Description, Properties: map[string]any{}}
	if t.Description == "" {
		t.Description = o.Title
	}
	if o.asks() {
		t.Description += "\n\nThis waits for a person's yes. Call it when it is needed instead of asking in words first."
	}
	all := map[string]any{}
	json.Unmarshal(o.Schema, &all)
	for k, v := range all {
		switch k {
		case "type", "$schema", "$id":
		case "properties":
			if p, ok := v.(map[string]any); ok {
				t.Properties = p
			}
		case "required":
			list, _ := v.([]any)
			for _, r := range list {
				if r, ok := r.(string); ok {
					t.Required = append(t.Required, r)
				}
			}
		default:
			if t.Extra == nil {
				t.Extra = map[string]any{}
			}
			t.Extra[k] = v
		}
	}
	return t
}

// Use is a bot using a tool. It returns what the model should read.
func (s *Service) Use(ctx context.Context, t Turn, o Offer, input json.RawMessage) (string, bool) {
	text, failed, err := s.use(ctx, t, o, input)
	var m *Mistake
	if errors.As(err, &m) {
		return m.Message, true
	}
	if err != nil {
		slog.Error("a tool couldn't be used", "tool", o.Name, "error", err)
		return "Something went wrong inside Crewhatch, so this may not have happened. Say so.", true
	}
	return clip(text, maxForBot), failed
}

func (s *Service) use(ctx context.Context, t Turn, o Offer, input json.RawMessage) (string, bool, error) {
	if len(bytes.TrimSpace(input)) == 0 {
		input = json.RawMessage("{}")
	}
	var fields map[string]any
	if len(input) > maxInput || bytes.Contains(input, []byte(`\u0000`)) || json.Unmarshal(input, &fields) != nil || fields == nil {
		return "", true, mistake("The input wasn't a JSON object, or it was too long.")
	}
	// The rules may have changed since this reply started.
	now, err := s.find(ctx, t, o.Category, o.Name, o.Option.ID, connID(o.Conn))
	if err != nil {
		return "", true, err
	}
	// Every try can take a while, and people only see that the bot is working.
	if now.Conn != nil && t.Failures[now.Conn.ID] >= maxFailures {
		return "", true, mistake("%s isn't working right now. It failed %d times for this question, so it wasn't tried again. Don't use it again in this reply. Tell the person it is down.", now.Conn.Name, maxFailures)
	}
	title := now.Title
	if now.Conn == nil && now.Changes {
		if title, err = s.preview(ctx, t.Channel.WorkspaceID, now, input); err != nil {
			return "", true, err
		}
	}
	p := db.CreateToolCallParams{
		WorkspaceID: t.Channel.WorkspaceID, ChannelID: t.Channel.ID, ReplyID: t.Reply, BotID: t.Bot.ID, RequestedBy: t.User,
		Category: now.Category, OptionID: now.Option.ID, ConnectionID: connID(now.Conn), Source: now.source(),
		Tool: now.Name, Title: title, Input: input, Changes: now.Changes, Status: "running",
	}
	if !now.Changes && !now.asks() {
		c, err := s.Chat.Q.CreateToolCall(ctx, p)
		if err != nil {
			return "", true, err
		}
		return s.run(ctx, c, now, t.Failures)
	}

	n, err := s.Chat.Q.CountChangesInReply(ctx, t.Reply)
	if err != nil {
		return "", true, err
	}
	if n >= maxCards {
		return "", true, mistake("That is %d changes in one reply, which is the most allowed. Tell the person what is left.", maxCards)
	}
	if now.asks() {
		p.Status = "waiting"
	}
	var c db.ToolCall
	card, err := s.Chat.Post(ctx, chat.Draft{
		Channel: t.Channel.ID, Bot: &t.Bot.ID, Status: "working", Thread: t.Thread,
		With: func(_ pgx.Tx, q *db.Queries, m db.Message) (err error) {
			p.MessageID = &m.ID
			c, err = q.CreateToolCall(ctx, p)
			return err
		},
	})
	if err != nil {
		return "", true, err
	}
	if now.asks() {
		if t.OnApprovalRequested != nil {
			t.OnApprovalRequested()
		}
		s.Chat.Notify(ctx, &card.Message, chat.Approval, t.User)
		return "Not done yet. The person sees this below your reply, with a button to approve it. Don't call it again and don't say it is done. You get to carry on after they approve.", false, nil
	}
	return s.run(ctx, c, now, t.Failures)
}

func connID(c *db.Connection) *uuid.UUID {
	if c == nil {
		return nil
	}
	return &c.ID
}

// find checks everything again and returns the action if it is still the same
// one, in the same tool.
func (s *Service) find(ctx context.Context, t Turn, category, name, option string, conn *uuid.UUID) (*Offer, error) {
	list, why, err := s.category(ctx, t, category)
	if err != nil {
		return nil, err
	}
	if why != "" {
		return nil, mistake("This can't be used: %s.", why)
	}
	for i, o := range list {
		same := o.Option.ID == option && (conn == nil) == (o.Conn == nil) && (conn == nil || *conn == o.Conn.ID)
		if o.Name == name && same {
			return &list[i], nil
		}
	}
	return nil, mistake("This can't be used any more, because the tool or its rules changed.")
}

// run does the work and writes down how it went. The call must be 'running'.
func (s *Service) run(ctx context.Context, c db.ToolCall, o *Offer, failures map[uuid.UUID]int) (string, bool, error) {
	text, failed, err := s.do(ctx, c, o, failures)
	var m *Mistake
	if errors.As(err, &m) {
		text, failed, err = m.Message, true, nil
	}
	if err != nil {
		slog.Error("a tool stopped working halfway", "tool", c.Tool, "error", err)
		text, failed = "Something went wrong inside Crewhatch, so this may not have happened.", true
	}
	// What was read isn't kept, because it can be private.
	keep := ""
	if c.MessageID != nil || failed {
		keep = clip(text, maxForCard)
	}
	status := "done"
	if failed {
		status = "failed"
	}
	// Written down even when the person closed the page or time ran out.
	ctx = context.WithoutCancel(ctx)
	if _, err := s.Chat.Q.FinishToolCall(ctx, db.FinishToolCallParams{ID: c.ID, Status: status, Result: keep}); err != nil {
		return "", true, err
	}
	s.card(ctx, c, status)
	return text, failed, nil
}

func (s *Service) card(ctx context.Context, c db.ToolCall, status string) {
	if c.MessageID == nil {
		return
	}
	state := map[string]string{"done": "done", "declined": "done", "failed": "error"}[status]
	if state == "" {
		state = "working"
	}
	if _, err := s.Chat.Update(ctx, c.ChannelID, *c.MessageID, "", state); err != nil {
		slog.Error("an action's card wasn't updated", "error", err)
	}
}

func (s *Service) do(ctx context.Context, c db.ToolCall, o *Offer, failures map[uuid.UUID]int) (string, bool, error) {
	if o.Conn == nil {
		text, err := s.excel(ctx, c.WorkspaceID, c.Category, c.Tool, c.Input)
		return text, err != nil, err
	}
	t, err := s.target(o.Conn)
	if err != nil {
		return "", true, err
	}
	text, failed, broken := s.net.call(ctx, *t, c.Tool, c.Input)
	if broken != nil && ctx.Err() != nil {
		// Someone pressed Stop or time ran out. That says nothing about the tool.
		text = "Stopped before " + o.Conn.Name + " answered."
		if c.Changes {
			text += " It may still have happened, so check there before trying again."
		}
		return text, true, nil
	}
	problem := ""
	if broken != nil {
		problem = broken.Error()
		text = o.Conn.Name + " didn't work. " + problem
		if failures != nil {
			failures[o.Conn.ID]++
		}
		if c.Changes {
			text += " It may still have happened, so check there before trying again."
		}
	}
	// People see on the teammate that a tool stopped working, or works again.
	if n, err := s.Chat.Q.SetConnectionProblem(context.WithoutCancel(ctx), db.SetConnectionProblemParams{ID: o.Conn.ID, Problem: problem}); err == nil && n > 0 {
		s.Changed(c.WorkspaceID)
	}
	return text, failed, nil
}

// Changed asks every open tab to load the workspace again.
func (s *Service) Changed(workspace uuid.UUID) {
	s.Chat.Hub.Publish(workspace, nil, hub.Event{Type: "workspace", Data: map[string]any{}})
}

// --- built-in Excel files ---

func excelFields(input json.RawMessage) (in excelInput, err error) {
	if json.Unmarshal(input, &in) != nil {
		return in, mistake("The input doesn't fit this action.")
	}
	in.Skip = max(in.Skip, 0)
	return in, nil
}

func (s *Service) preview(ctx context.Context, workspace uuid.UUID, o *Offer, input json.RawMessage) (string, error) {
	in, err := excelFields(input)
	if err != nil {
		return "", err
	}
	w, err := s.Chat.Q.GetWorkbook(ctx, db.GetWorkbookParams{WorkspaceID: workspace, Category: o.Category})
	if err != nil {
		return "", err
	}
	_, said, err := changeBook(w.Data, o.Name, in)
	return clip(said, maxForCard), err
}

func (s *Service) excel(ctx context.Context, workspace uuid.UUID, category, action string, input json.RawMessage) (string, error) {
	in, err := excelFields(input)
	if err != nil {
		return "", err
	}
	if action == "read_rows" {
		w, err := s.Chat.Q.GetWorkbook(ctx, db.GetWorkbookParams{WorkspaceID: workspace, Category: category})
		if err != nil {
			return "", err
		}
		return readRows(w.Data, in)
	}
	said := ""
	err = pgx.BeginFunc(ctx, s.Chat.Pool, func(tx pgx.Tx) error {
		q := s.Chat.Q.WithTx(tx)
		w, err := q.LockWorkbook(ctx, db.LockWorkbookParams{WorkspaceID: workspace, Category: category})
		if err != nil {
			return err
		}
		data, what, err := changeBook(w.Data, action, in)
		if err != nil {
			return err
		}
		said = what
		return q.SaveWorkbook(ctx, db.SaveWorkbookParams{WorkspaceID: workspace, Category: category, Data: data})
	})
	if err != nil {
		return "", err
	}
	return "Saved. " + said, nil
}

// EnsureWorkbook makes a category's Excel file when it is first chosen. An
// earlier one is kept, so switching away and back loses nothing.
func (s *Service) EnsureWorkbook(ctx context.Context, q *db.Queries, workspace uuid.UUID, cat *roles.Category) error {
	data, err := newBook(cat.Sheets)
	if err != nil {
		return err
	}
	return q.CreateWorkbook(ctx, db.CreateWorkbookParams{WorkspaceID: workspace, Category: cat.ID, Data: data})
}

// --- approvals ---

// Decide is a person's yes or no to an action that waits.
func (s *Service) Decide(ctx context.Context, id, user uuid.UUID, yes bool) error {
	c, err := s.Chat.Q.GetToolCall(ctx, id)
	if err != nil {
		return err
	}
	ch, err := s.Chat.Visible(ctx, user, c.ChannelID)
	if err != nil {
		return err
	}
	if user != c.RequestedBy {
		m, err := s.Chat.Q.GetMember(ctx, db.GetMemberParams{WorkspaceID: c.WorkspaceID, UserID: user})
		if err != nil {
			return err
		}
		if !IsAdmin(m.Role) {
			return mistake("Only the person who asked, or an admin, can decide this.")
		}
	}
	status := "declined"
	if yes {
		status = "approved"
		if _, err := s.recheck(ctx, c, ch); err != nil {
			return err
		}
	}
	err = pgx.BeginFunc(ctx, s.Chat.Pool, func(tx pgx.Tx) error {
		if _, err := s.Chat.Q.WithTx(tx).DecideToolCall(ctx, db.DecideToolCallParams{ID: id, Status: status, DecidedBy: &user}); err != nil {
			return err
		}
		if yes {
			return s.Enqueue(ctx, tx, id)
		}
		return nil
	})
	if errors.Is(err, pgx.ErrNoRows) {
		return mistake("This was already decided, or it is more than a day old. Ask again if you still want it.")
	}
	if err != nil {
		return err
	}
	s.card(ctx, c, status)
	if !yes {
		s.Settled(context.WithoutCancel(ctx), c.ReplyID)
	}
	return nil
}

// DeclineTask says no to everything in a task that still waits for a yes.
func (s *Service) DeclineTask(ctx context.Context, task, user uuid.UUID) error {
	list, err := s.Chat.Q.DeclineTaskActions(ctx, db.DeclineTaskActionsParams{TaskID: task, DecidedBy: &user})
	for _, c := range list {
		s.card(ctx, c, "declined")
	}
	return err
}

// recheck asks whether the person who asked could still have this done.
func (s *Service) recheck(ctx context.Context, c db.ToolCall, ch *db.Channel) (*Offer, error) {
	bot, err := s.Chat.Q.GetBot(ctx, c.BotID)
	if err != nil {
		return nil, err
	}
	return s.find(ctx, Turn{Channel: ch, Bot: &bot, User: c.RequestedBy, Reply: c.ReplyID}, c.Category, c.Tool, c.OptionID, c.ConnectionID)
}

// RunApproved does an action after its yes. It runs at most once: a call that
// was interrupted is never repeated, because it may already have happened.
func (s *Service) RunApproved(ctx context.Context, id uuid.UUID) error {
	c, err := s.Chat.Q.BeginToolCall(ctx, id)
	if errors.Is(err, pgx.ErrNoRows) {
		return nil
	}
	if err != nil {
		return err
	}
	s.card(ctx, c, "running")
	var o *Offer
	ch, err := s.Chat.Q.GetChannel(ctx, c.ChannelID)
	if err == nil {
		o, err = s.recheck(ctx, c, &ch)
	}
	if err != nil {
		s.giveUp(ctx, c, "Not done. "+forPeople(err))
	} else if _, _, err = s.run(ctx, c, o, nil); err != nil {
		return err
	}
	s.Settled(context.WithoutCancel(ctx), c.ReplyID)
	return nil
}

func forPeople(err error) string {
	var m *Mistake
	if errors.As(err, &m) {
		return m.Message
	}
	slog.Error("an approved action couldn't start", "error", err)
	return "Something went wrong on the server."
}

func (s *Service) giveUp(ctx context.Context, c db.ToolCall, why string) {
	ctx = context.WithoutCancel(ctx)
	if _, err := s.Chat.Q.FinishToolCall(ctx, db.FinishToolCallParams{ID: c.ID, Status: "failed", Result: why}); err != nil {
		slog.Error("an action wasn't closed", "error", err)
		return
	}
	s.card(ctx, c, "failed")
}

// CloseInterrupted ends what was running when the server last stopped.
func (s *Service) CloseInterrupted(ctx context.Context) error {
	list, err := s.Chat.Q.ListInterruptedToolCalls(ctx)
	for _, c := range list {
		s.giveUp(ctx, c, "The server stopped while this was running. Check whether it happened before trying again.")
	}
	return err
}
