package bots

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"github.com/jackc/pgx/v5"

	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/model"
	"github.com/crewhatch/crewhatch/internal/tools"
)

const (
	MaxNote  = 500     // characters in a note
	maxNotes = 3       // notes a bot saves in one reply
	maxTold  = 8 << 10 // bytes of notes a bot reads
)

func (e *Engine) private(category string) bool {
	c := e.Catalog.Category(category)
	return c != nil && c.Private
}

// levels returns where a bot may save a note in this turn. What is said in a
// private chat stays with that person. Bots that work with private records, and
// tasks that read some, never write to the team's memory. What is said in a
// private channel stays there, and a guest can't teach bots things for others.
func (e *Engine) levels(ctx context.Context, r *run) ([]string, error) {
	if r.channel.Kind == "dm" {
		return []string{"private"}, nil
	}
	used, err := e.Chat.Q.UsedCategories(ctx, r.task.ID)
	if err != nil {
		return nil, err
	}
	for _, id := range append(append(used, r.role.Needs...), r.role.Extras...) {
		if e.private(id) {
			return nil, nil
		}
	}
	if guest, err := e.guest(ctx, r.channel.WorkspaceID, r.task.RequestedBy); err != nil {
		return nil, err
	} else if guest || r.channel.Private {
		return []string{"channel"}, nil
	}
	return []string{"team", "channel", "role"}, nil
}

// Accept a leading instruction only. Mentioning memory in a question,
// quoting an earlier message or reading a tool result cannot grant access.
func memoryRequested(body, handle string) bool {
	if strings.HasSuffix(strings.TrimSpace(body), "?") {
		return false
	}
	words := strings.Fields(strings.ToLower(body))
	if len(words) > 0 && strings.TrimRight(words[0], ",:") == "@"+strings.ToLower(handle) {
		words = words[1:]
	}
	if len(words) > 0 && words[0] == "please" {
		words = words[1:]
	}
	return len(words) >= 2 && strings.TrimSuffix(words[0], ":") == "remember"
}

func (e *Engine) rememberTool(r *run, s *scene) *tool {
	if len(s.levels) == 0 {
		return nil
	}
	about := "Save a short fact for later: a decision, a preference or how the team works. Save only the fact the person explicitly asked you to remember in their latest message. If they ask for recall, prohibit saving or their intent is unclear, do not save anything. Never save passwords, keys, or anyone's pay, health, contracts or other HR, finance or legal facts."
	if r.channel.Kind == "dm" {
		about += " This is a private chat, so only this person gets it back, and only in their private chats."
	} else if len(s.levels) == 1 {
		about += " It is kept for this channel only."
	} else {
		about += ` Use "team" for what everyone's work needs, "channel" for what matters only in this channel, and "role" for what matters only to you.`
	}
	return &tool{
		Tool: model.Tool{
			Name: "remember", Description: about,
			Properties: map[string]any{
				"text":  map[string]any{"type": "string", "description": "The fact in one or two sentences that make sense on their own"},
				"level": map[string]any{"type": "string", "enum": s.levels},
			},
			Required: []string{"text", "level"},
		},
		call: func(ctx context.Context, input json.RawMessage) (string, bool) {
			var in struct{ Text, Level string }
			json.Unmarshal(input, &in)
			in.Text = oneLine(strings.ReplaceAll(in.Text, "\x00", ""))
			if in.Text == "" || utf8.RuneCountInString(in.Text) > MaxNote {
				return "Write the fact in up to 500 characters.", true
			}
			// Asked again now, because a private record may have been read since.
			levels, err := e.levels(ctx, r)
			ok := false
			for _, l := range levels {
				ok = ok || l == in.Level
			}
			if err == nil && !ok {
				return "Not saved. Facts from HR, finance and legal records, and from private chats, don't go into the team's memory.", true
			}
			for _, n := range s.memory {
				if strings.EqualFold(n.Text, in.Text) {
					return "That is already saved.", false
				}
			}
			var n int64
			if err == nil {
				n, err = e.Chat.Q.CountNotesFrom(ctx, &r.reply.ID)
			}
			if err == nil && n >= maxNotes {
				return "Not saved. You saved enough in this reply.", true
			}
			if err == nil {
				p := db.CreateNoteParams{
					WorkspaceID: r.channel.WorkspaceID, Level: in.Level, UserID: r.task.RequestedBy, Text: in.Text, WrittenBy: &r.bot.ID, SourceID: &r.reply.ID,
				}
				switch in.Level {
				case "channel":
					p.ChannelID = &r.channel.ID
				case "role":
					p.Level, p.BotID = "bot", &r.bot.ID
				}
				var note db.Note
				if note, err = e.Chat.Q.CreateNote(ctx, p); err == nil {
					s.memory = append(s.memory, note)
					err = e.Chat.Touch(ctx, r.channel.ID, r.reply.ID)
					e.Tools.Changed(r.channel.WorkspaceID)
				}
			}
			if err != nil {
				slog.Error("a note wasn't saved", "error", err)
				return "Something went wrong inside Crewhatch, so this may not be saved.", true
			}
			return "Saved. The person sees it under your message and can remove it.", false
		},
	}
}

// told is the part of the instructions with the selected notes, in retrieval order.
func told(notes []db.Note) string {
	var b strings.Builder
	for _, n := range notes {
		line := "- (" + map[string]string{"bot": "for you", "private": "private"}[n.Level]
		if n.Level == "team" || n.Level == "channel" {
			line = "- (" + n.Level
		}
		line += ", " + n.UpdatedAt.Format("2 Jan 2006") + ") " + oneLine(n.Text) + "\n"
		if b.Len()+len(line) > maxTold {
			break
		}
		b.WriteString(line)
	}
	return b.String()
}

// guest says whether to treat someone as an outsider. So is a person who left.
func (e *Engine) guest(ctx context.Context, workspace, user uuid.UUID) (bool, error) {
	m, err := e.Chat.Q.GetMember(ctx, db.GetMemberParams{WorkspaceID: workspace, UserID: user})
	if errors.Is(err, pgx.ErrNoRows) {
		return true, nil
	}
	return m.Role == tools.Guest, err
}

// loadMemory keeps the full authorized window for duplicate checks. Only the
// selected subset goes into the prompt.
func (s *scene) loadMemory(ctx context.Context, user uuid.UUID, query string) error {
	e := s.engine
	semantic := e.semantic != nil && strings.TrimSpace(query) != ""
	limit := int32(100)
	if semantic {
		limit = 500
	}
	notes, err := e.Chat.Q.ListNotesForTurn(ctx, db.ListNotesForTurnParams{
		MaxNotes: limit, WorkspaceID: s.channel.WorkspaceID, ChannelID: &s.channel.ID,
		BotID: &s.bot.ID, UserID: user, InPrivate: s.channel.Kind == "dm", ForGuest: s.guest,
	})
	if err != nil {
		return err
	}
	s.memory = notes
	s.selected = notes[:min(len(notes), 100)]
	if semantic && len(notes) > 0 {
		ranked, err := e.semantic.rank(ctx, query, notes)
		if err == nil {
			s.selected = ranked
		} else if ctx.Err() == nil {
			slog.Warn("semantic memory unavailable, using recent notes", "error", err)
		}
	}
	return ctx.Err()
}
