package api

import (
	"fmt"
	"log/slog"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"

	"github.com/crewhatch/crewhatch/internal/bots"
	"github.com/crewhatch/crewhatch/internal/db"
	"github.com/crewhatch/crewhatch/internal/tools"
)

// stopTask ends everything one message set off.
func (s *Server) stopTask(c *gin.Context) {
	id, ok := param(c, "task")
	if !ok {
		return
	}
	t, err := s.Q.GetTask(c, id)
	if err == nil {
		_, err = s.Chat.Visible(c, me(c).ID, t.ChannelID)
	}
	if err != nil {
		fail(c, err)
		return
	}
	if t.RequestedBy != me(c).ID {
		m, err := s.Q.GetMember(c, db.GetMemberParams{WorkspaceID: t.WorkspaceID, UserID: me(c).ID})
		if err != nil || !tools.IsAdmin(m.Role) {
			refuse(c, 403, "Only the person who asked, or an admin, can stop this.")
			return
		}
	}
	was, err := s.Bots.StopTask(c, id, me(c).ID)
	if err != nil {
		fail(c, err)
		return
	}
	if !was {
		refuse(c, 409, "This had already ended.")
		return
	}
	c.Status(204)
}

// --- memory ---

func (s *Server) listNotes(c *gin.Context) {
	list, err := s.Q.ListNotes(c, db.ListNotesParams{WorkspaceID: member(c).WorkspaceID, UserID: me(c).ID})
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"notes": list})
}

func noteText(c *gin.Context, text string) (string, bool) {
	text = strings.TrimSpace(strings.ReplaceAll(text, "\x00", ""))
	if text == "" || utf8.RuneCountInString(text) > bots.MaxNote {
		refuse(c, 400, fmt.Sprintf("Write a note of up to %d characters.", bots.MaxNote))
		return "", false
	}
	return text, true
}

func (s *Server) addNote(c *gin.Context) {
	var in struct {
		Text      string     `json:"text"`
		Level     string     `json:"level"`
		ChannelID *uuid.UUID `json:"channel_id"`
		BotID     *uuid.UUID `json:"bot_id"`
	}
	if !read(c, &in) {
		return
	}
	var ok bool
	if in.Text, ok = noteText(c, in.Text); !ok {
		return
	}
	p := db.CreateNoteParams{WorkspaceID: member(c).WorkspaceID, Level: in.Level, UserID: me(c).ID, Text: in.Text}
	switch {
	case in.Level == "team" || in.Level == "private":
	case in.Level == "channel" && in.ChannelID != nil:
		ch, err := s.Chat.Visible(c, me(c).ID, *in.ChannelID)
		if err != nil {
			fail(c, err)
			return
		}
		if ch.WorkspaceID != p.WorkspaceID || ch.Kind != "channel" {
			refuse(c, 400, "Pick a channel of this team.")
			return
		}
		p.ChannelID = &ch.ID
	case in.Level == "bot" && in.BotID != nil:
		list, err := s.Q.ListBots(c, p.WorkspaceID)
		if err != nil {
			fail(c, err)
			return
		}
		if !slices.ContainsFunc(list, func(b db.Bot) bool { return b.ID == *in.BotID }) {
			refuse(c, 400, "Pick a teammate on this team.")
			return
		}
		p.BotID = in.BotID
	default:
		refuse(c, 400, "Say who the note is for.")
		return
	}
	n, err := s.Q.CreateNote(c, p)
	if err != nil {
		fail(c, err)
		return
	}
	s.changed(p.WorkspaceID)
	c.JSON(201, n)
}

// myNote finds a note this person may change: their own, or as an admin any
// that is shared. Someone else's private note doesn't exist for them.
func (s *Server) myNote(c *gin.Context) (*db.Note, bool) {
	id, ok := param(c, "note")
	if !ok {
		return nil, false
	}
	n, err := s.Q.GetNote(c, db.GetNoteParams{ID: id, WorkspaceID: member(c).WorkspaceID})
	if err != nil {
		fail(c, err)
		return nil, false
	}
	if n.Level == "channel" { // only for people in that channel, admins too
		if _, err := s.Chat.Visible(c, me(c).ID, *n.ChannelID); err != nil {
			fail(c, err)
			return nil, false
		}
	}
	if n.UserID != me(c).ID {
		if n.Level == "private" {
			refuse(c, 404, "Not found.")
			return nil, false
		}
		if !tools.IsAdmin(member(c).Role) {
			refuse(c, 403, "Only the person this note came from, or an admin, can change it.")
			return nil, false
		}
	}
	return &n, true
}

func (s *Server) changeNote(c *gin.Context) {
	var in struct {
		Text  string `json:"text"`
		Share bool   `json:"share"` // gives a private note to the whole team
	}
	if !read(c, &in) {
		return
	}
	n, ok := s.myNote(c)
	if !ok {
		return
	}
	if in.Text, ok = noteText(c, in.Text); !ok {
		return
	}
	level := n.Level
	if in.Share && level == "private" {
		level = "team"
	}
	if err := s.Q.UpdateNote(c, db.UpdateNoteParams{ID: n.ID, Text: in.Text, Level: level}); err != nil {
		fail(c, err)
		return
	}
	s.noteChanged(c, n)
}

func (s *Server) removeNote(c *gin.Context) {
	n, ok := s.myNote(c)
	if !ok {
		return
	}
	if err := s.Q.DeleteNote(c, n.ID); err != nil {
		fail(c, err)
		return
	}
	s.noteChanged(c, n)
}

func (s *Server) noteChanged(c *gin.Context, n *db.Note) {
	if n.SourceID != nil { // it is also shown under the message it came from
		m, err := s.Q.GetMessage(c, *n.SourceID)
		if err == nil {
			err = s.Chat.Touch(c, m.ChannelID, m.ID)
		}
		if err != nil {
			slog.Warn("a message wasn't updated after its note changed", "error", err)
		}
	}
	s.changed(n.WorkspaceID)
	c.Status(204)
}

// --- usage and limits ---

func (s *Server) showLimits(c *gin.Context) {
	m, err := s.Bots.Meter(c, member(c).WorkspaceID)
	if err != nil {
		fail(c, err)
		return
	}
	c.JSON(200, gin.H{"limits": m.Limits, "team": m.Team, "bots": m.Bots})
}

func (s *Server) setLimits(c *gin.Context) {
	var in db.Limit
	if !read(c, &in) {
		return
	}
	const most = 1_000_000_000_000
	switch {
	case in.TaskRequests < 0 || in.TaskRequests > 50:
		refuse(c, 400, "Allow between 0 and 50 requests in one task.")
		return
	case in.TaskTokens < 10_000 || in.TaskTokens > most:
		refuse(c, 400, "Give a task a budget of at least 10,000 tokens.")
		return
	case in.TeamMonthly < 0 || in.TeamMonthly > most || in.BotMonthly < 0 || in.BotMonthly > most:
		refuse(c, 400, "A month's limit is a number of tokens, or 0 for no limit.")
		return
	}
	id := member(c).WorkspaceID
	err := s.Q.SetLimits(c, db.SetLimitsParams{
		WorkspaceID: id, TaskRequests: in.TaskRequests, TaskTokens: in.TaskTokens, TeamMonthly: in.TeamMonthly, BotMonthly: in.BotMonthly,
	})
	if err != nil {
		fail(c, err)
		return
	}
	s.changed(id)
	c.Status(204)
}
